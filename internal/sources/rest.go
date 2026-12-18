package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/divyanshAgarwal123/market-alert-engine/app/alerts"
)

type cacheEntry struct {
	data          []byte
	err           error
	ownerCanceled bool
	expiry        time.Time
	ready         chan struct{}
}

type REST struct {
	key   string
	base  string
	http  *http.Client
	mu    sync.Mutex
	cache map[string]*cacheEntry
	// Only network attempts consume credits. Cache hits and in-flight followers do not.
	start     time.Time
	used      int
	blockedTo time.Time
	parallel  chan struct{}
	requests  atomic.Uint64
	throttled atomic.Uint64
}

func NewREST(key, base string) *REST {
	if base == "" {
		base = "https://api.twelvedata.com"
	}
	return &REST{
		base: strings.TrimRight(base, "/"), key: key,
		http: &http.Client{
			Timeout:       15 * time.Second,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
		cache: make(map[string]*cacheEntry), parallel: make(chan struct{}, 8),
	}
}

func (r *REST) Metrics() (uint64, uint64) { return r.requests.Load(), r.throttled.Load() }

func (r *REST) takeCredit(ctx context.Context) error {
	for {
		now := time.Now()
		minute := now.Truncate(time.Minute)
		r.mu.Lock()
		if r.start != minute {
			r.start, r.used = minute, 0
		}
		waitUntil := r.blockedTo
		if r.used >= 610 && minute.Add(time.Minute).After(waitUntil) {
			waitUntil = minute.Add(time.Minute)
		}
		if !now.Before(waitUntil) {
			r.used++
			r.mu.Unlock()
			return nil
		}
		r.mu.Unlock()
		timer := time.NewTimer(time.Until(waitUntil))
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		}
	}
}

var errNotAvailable = errors.New("provider data unavailable for symbol")

func (r *REST) load(ctx context.Context, endpoint string, params url.Values, ttl time.Duration) ([]byte, error) {
	if r.key == "" {
		return nil, errors.New("market data API key is not configured")
	}
	cacheKey := endpoint + "?" + params.Encode()
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r.mu.Lock()
		if entry := r.cache[cacheKey]; entry != nil && (entry.expiry.IsZero() || time.Now().Before(entry.expiry)) {
			r.mu.Unlock()
			select {
			case <-entry.ready:
				if entry.ownerCanceled {
					// The request owner's context ended. A caller still waiting can try again.
					continue
				}
				return entry.data, entry.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		for key, entry := range r.cache {
			if len(r.cache) < 20_000 {
				break
			}
			if !entry.expiry.IsZero() {
				delete(r.cache, key)
			}
		}
		entry := &cacheEntry{ready: make(chan struct{})}
		r.cache[cacheKey] = entry
		r.mu.Unlock()
		data, err := r.fetch(ctx, endpoint, params)
		r.mu.Lock()
		entry.data, entry.err, entry.expiry = data, err, time.Now().Add(ttl)
		entry.ownerCanceled = err != nil && errors.Is(err, ctx.Err())
		if err != nil && !errors.Is(err, errNotAvailable) {
			delete(r.cache, cacheKey)
		}
		close(entry.ready)
		r.mu.Unlock()
		return data, err
	}
}

func (r *REST) fetch(ctx context.Context, endpoint string, params url.Values) ([]byte, error) {
	address := r.base + "/" + endpoint + "?" + params.Encode()
	for range 2 {
		select {
		case r.parallel <- struct{}{}:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if err := r.takeCredit(ctx); err != nil {
			<-r.parallel
			return nil, err
		}
		r.requests.Add(1)
		data, status, err := r.request(ctx, address)
		<-r.parallel
		if err != nil {
			return nil, fmt.Errorf("%s: %w", endpoint, err)
		}
		if status == http.StatusNotFound {
			return nil, errNotAvailable
		}
		var envelope struct {
			Code    int    `json:"code"`
			Status  string `json:"status"`
			Message string `json:"message"`
		}
		if err := json.Unmarshal(data, &envelope); err != nil && status != http.StatusTooManyRequests {
			return nil, fmt.Errorf("%s returned invalid JSON", endpoint)
		}
		if status == 429 || envelope.Code == 429 {
			r.throttled.Add(1)
			r.mu.Lock()
			r.blockedTo = time.Now().Truncate(time.Minute).Add(time.Minute)
			r.mu.Unlock()
			continue
		}
		if envelope.Code == http.StatusNotFound {
			return nil, errNotAvailable
		}
		if status/100 != 2 || envelope.Status == "error" {
			message := strings.ToLower(envelope.Message)
			if (status == 400 || envelope.Code == 400) && (strings.Contains(message, "no data") || strings.Contains(message, "not available") || strings.Contains(message, "not supported")) {
				return nil, errNotAvailable
			}
			return nil, fmt.Errorf("%s request failed (HTTP %d, provider code %d)", endpoint, status, envelope.Code)
		}
		return data, nil
	}
	return nil, fmt.Errorf("%s rate limited; retry after the current minute", endpoint)
}

func (r *REST) request(ctx context.Context, address string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, 0, errors.New("invalid provider request")
	}
	req.Header.Set("Authorization", "apikey "+r.key)
	resp, err := r.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, 0, ctx.Err()
		}
		return nil, 0, errors.New("provider connection failed")
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	return data, resp.StatusCode, err
}

func number(raw json.RawMessage) alerts.Number {
	var v float64
	if len(raw) == 0 || string(raw) == "null" {
		return alerts.Number{}
	}
	if json.Unmarshal(raw, &v) != nil {
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return alerts.Number{}
		}
		var err error
		v, err = strconv.ParseFloat(s, 64)
		if err != nil {
			return alerts.Number{}
		}
	}
	return alerts.Number{Value: v, Valid: !math.IsInf(v, 0) && !math.IsNaN(v)}
}

func stringValue(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func jsonRows(data []byte) ([]map[string]json.RawMessage, error) {
	var response struct {
		Values []map[string]json.RawMessage `json:"values"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, err
	}
	return response.Values, nil
}

const dailyTTL = 24 * time.Hour

func dailyParams(symbol string) url.Values {
	return url.Values{
		"symbol": {symbol}, "interval": {"1day"}, "outputsize": {"500"},
		"end_date": {time.Now().UTC().AddDate(0, 0, -1).Format("2006-01-02") + " 23:59:59"},
	}
}

func (r *REST) Series(ctx context.Context, symbol, interval string) ([]alerts.Candle, error) {
	params, ttl, layout := dailyParams(symbol), dailyTTL, "2006-01-02"
	cutoff := time.Now().UTC().Truncate(24 * time.Hour)
	if interval != "1day" {
		params = url.Values{"symbol": {symbol}, "interval": {interval}, "outputsize": {"1200"}, "timezone": {"UTC"}}
		ttl, layout = time.Minute, "2006-01-02 15:04:05"
		duration := time.Minute
		if interval == "5min" {
			duration = 5 * time.Minute
		}
		if interval == "1h" {
			duration = time.Hour
		}
		cutoff = time.Now().UTC().Truncate(duration)
	}
	data, err := r.load(ctx, "time_series", params, ttl)
	if errors.Is(err, errNotAvailable) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := jsonRows(data)
	if err != nil {
		return nil, err
	}
	out := make([]alerts.Candle, 0, len(rows))
	for _, row := range rows {
		at, err := time.Parse(layout, stringValue(row["datetime"]))
		close := number(row["close"])
		if err == nil && at.Before(cutoff) && close.Valid {
			out = append(out, alerts.Candle{Time: at, Close: close.Value})
		}
	}
	slices.SortFunc(out, func(a, b alerts.Candle) int { return a.Time.Compare(b.Time) })
	return slices.CompactFunc(out, func(a, b alerts.Candle) bool { return a.Time.Equal(b.Time) }), nil
}

func (r *REST) DailyIndicator(ctx context.Context, symbol string, indicator alerts.Indicator) (map[string]alerts.Number, error) {
	params := dailyParams(symbol)
	for key, raw := range indicator {
		switch key {
		case "name", "interval", "component", "output", "symbol", "outputsize", "apikey", "end_date", "format":
			continue
		}
		value := stringValue(raw)
		if value == "" {
			value = string(raw)
		}
		params.Set(key, value)
	}
	data, err := r.load(ctx, indicator.Name(), params, dailyTTL)
	if errors.Is(err, errNotAvailable) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := jsonRows(data)
	if err != nil {
		return nil, err
	}
	out := make(map[string]alerts.Number, len(rows))
	component := indicator.Output()
	explicit := indicator["output"] != nil || indicator["component"] != nil
	foundOutput := false
	for _, row := range rows {
		date := stringValue(row["datetime"])
		raw, exists := row[component]
		foundOutput = foundOutput || exists
		if explicit && !exists {
			continue
		}
		if !exists && len(row) == 2 {
			for key, candidate := range row {
				if key != "datetime" {
					raw = candidate
				}
			}
		}
		if val := number(raw); date != "" && val.Valid {
			out[date] = val
		}
	}
	if explicit && len(rows) != 0 && !foundOutput {
		return nil, alerts.BacktestRequestError{Message: fmt.Sprintf("indicator.output %q is unavailable for %s", component, indicator.Name())}
	}
	return out, nil
}

func (r *REST) Fundamental(ctx context.Context, symbol, path string) (alerts.Number, error) {
	endpoint, suffix, _ := strings.Cut(path, ".")
	raw, err := r.load(ctx, endpoint, url.Values{"symbol": {symbol}}, dailyTTL)
	if errors.Is(err, errNotAvailable) {
		return alerts.Number{}, nil
	}
	if err != nil {
		return alerts.Number{}, err
	}
	for _, key := range strings.Split(suffix, ".") {
		if len(raw) == 0 || string(raw) == "null" {
			return alerts.Number{}, nil
		}
		if raw[0] == '[' {
			var values []json.RawMessage
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || json.Unmarshal(raw, &values) != nil || i >= len(values) {
				return alerts.Number{}, nil
			}
			raw = values[i]
		} else {
			var values map[string]json.RawMessage
			if json.Unmarshal(raw, &values) != nil {
				return alerts.Number{}, nil
			}
			raw = values[key]
		}
	}
	return number(raw), nil
}
