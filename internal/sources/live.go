package sources

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/divyanshAgarwal123/market-alert-engine/app/alerts"
)

type Live struct {
	Key          string
	Endpoint     string
	REST         *REST
	Engine       *alerts.Engine
	Online       atomic.Bool
	Last         atomic.Int64
	SourceAge    atomic.Int64
	CommitMicros atomic.Int64
}

type incoming struct {
	Event     string          `json:"event"`
	Symbol    string          `json:"symbol"`
	Price     json.RawMessage `json:"price"`
	Timestamp float64         `json:"timestamp"`
	Status    string          `json:"status"`
}

type warmJob struct {
	symbol, interval string
}

func (l *Live) Run(ctx context.Context) {
	if l.Key == "" {
		return
	}
	endpoint := l.Endpoint
	if endpoint == "" {
		endpoint = "wss://ws.twelvedata.com/v1/quotes/price"
	}
	address, err := url.Parse(endpoint)
	if err != nil || (address.Scheme != "wss" && address.Scheme != "ws") {
		slog.Error("invalid WebSocket endpoint")
		return
	}

	jobs := make(chan warmJob, 128)
	var workers sync.WaitGroup
	defer workers.Wait()
	for range 4 {
		workers.Go(func() { l.warm(ctx, jobs) })
	}
	for delay := time.Second; ctx.Err() == nil; {
		if len(l.Engine.Subscriptions()) == 0 {
			select {
			case <-ctx.Done():
				return
			case <-l.Engine.Changes():
				continue
			}
		}
		started := time.Now()
		err := l.connect(ctx, address.String(), jobs)
		if ctx.Err() != nil {
			return
		}
		slog.Warn("market stream reconnecting", "reason", err)
		if time.Since(started) > 20*time.Second {
			delay = time.Second
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		delay = min(8*time.Second, delay*2)
	}
}

func (l *Live) warm(ctx context.Context, jobs <-chan warmJob) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-jobs:
			call, cancel := context.WithTimeout(ctx, 75*time.Second)
			candles, err := l.REST.Series(call, job.symbol, job.interval)
			cancel()
			if err == nil {
				err = l.Engine.Warmup(job.symbol, job.interval, candles)
			}
			if err != nil && ctx.Err() == nil {
				slog.Warn("indicator warm-up will retry", "symbol", job.symbol, "interval", job.interval, "error", err)
			}
		}
	}
}

func (l *Live) connect(ctx context.Context, address string, jobs chan<- warmJob) error {
	dial, cancel := context.WithTimeout(ctx, 8*time.Second)
	conn, _, err := websocket.Dial(dial, address, &websocket.DialOptions{HTTPClient: &http.Client{CheckRedirect: l.REST.http.CheckRedirect}, HTTPHeader: http.Header{"X-Td-Apikey": []string{l.Key}}})
	cancel()
	if err != nil {
		return errors.New("WebSocket handshake failed")
	}
	defer func() { _ = conn.CloseNow() }()
	l.Online.Store(true)
	defer l.Online.Store(false)
	conn.SetReadLimit(4 << 20)
	streamContext, stop := context.WithCancel(ctx)
	defer stop()
	ticks := make(chan alerts.Tick, 2048)
	readErrors := make(chan error, 1)
	go l.read(streamContext, conn, ticks, readErrors)

	current := make(map[string]bool)
	warming := make(map[warmJob]time.Time)
	refresh := func() error {
		target := make(map[string]bool)
		for _, sub := range l.Engine.Subscriptions() {
			target[sub.Symbol] = true
			for _, interval := range sub.Intervals {
				job := warmJob{sub.Symbol, interval}
				if l.Engine.Warmed(sub.Symbol, interval) {
					delete(warming, job)
					continue
				}
				if time.Since(warming[job]) < 90*time.Second {
					continue
				}
				select {
				case jobs <- job:
					warming[job] = time.Now()
				default:
				}
			}
		}
		if err := sendSubscriptions(ctx, conn, "unsubscribe", current, target); err != nil {
			return err
		}
		if err := sendSubscriptions(ctx, conn, "subscribe", target, current); err != nil {
			return err
		}
		for job := range warming {
			if !target[job.symbol] {
				delete(warming, job)
			}
		}
		current = target
		return nil
	}
	if err := refresh(); err != nil {
		return err
	}
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	writeTick := time.NewTicker(15 * time.Millisecond)
	defer writeTick.Stop()
	batch := make([]alerts.Tick, 0, 256)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		start := time.Now()
		accepted, err := l.Engine.Apply(ctx, batch, false)
		l.CommitMicros.Store(time.Since(start).Microseconds())
		if accepted > 0 {
			l.Last.Store(time.Now().UnixMilli())
		}
		batch = batch[:0]
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-readErrors:
			for len(ticks) > 0 {
				batch = append(batch, <-ticks)
			}
			return errors.Join(err, flush())
		case <-l.Engine.Changes():
			if err := refresh(); err != nil {
				return errors.Join(err, flush())
			}
		case <-heartbeat.C:
			if err := writeMessage(ctx, conn, map[string]string{"action": "heartbeat"}); err != nil {
				return errors.Join(err, flush())
			}
			if err := refresh(); err != nil {
				return errors.Join(err, flush())
			}
		case tick := <-ticks:
			batch = append(batch, tick)
			if len(batch) >= cap(batch) {
				if err := flush(); err != nil {
					return err
				}
			}
		case <-writeTick.C:
			if err := flush(); err != nil {
				return err
			}
		}
	}
}

func (l *Live) read(ctx context.Context, conn *websocket.Conn, ticks chan<- alerts.Tick, result chan<- error) {
	for {
		var message incoming
		readCtx, cancel := context.WithTimeout(ctx, 26*time.Second)
		messageType, data, err := conn.Read(readCtx)
		received := time.Now().UTC().Truncate(time.Microsecond)
		cancel()
		if err != nil {
			result <- errors.New("WebSocket read ended")
			return
		}
		if messageType != websocket.MessageText || json.Unmarshal(data, &message) != nil || message.Event != "price" {
			continue
		}
		price := number(message.Price)
		symbol := strings.ToUpper(message.Symbol)
		if !price.Valid || message.Timestamp <= 0 || symbol == "" || strings.HasPrefix(symbol, "EVAL:") {
			continue
		}
		seconds := int64(message.Timestamp)
		nanos := int64((message.Timestamp - float64(seconds)) * 1e9)
		t := alerts.Tick{Symbol: symbol, Price: &price.Value, Timestamp: received, SourceTime: time.Unix(seconds, nanos).UTC()}
		l.SourceAge.Store(received.Sub(t.SourceTime).Milliseconds())
		select {
		case ticks <- t:
		case <-ctx.Done():
			return
		}
	}
}

func sendSubscriptions(ctx context.Context, conn *websocket.Conn, action string, wanted, existing map[string]bool) error {
	names := make([]string, 0, len(wanted))
	for name := range maps.Keys(wanted) {
		if !existing[name] {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	for group := range slices.Chunk(names, 500) {
		data := map[string]any{"action": action, "params": map[string]string{"symbols": strings.Join(group, ",")}}
		if err := writeMessage(ctx, conn, data); err != nil {
			return err
		}
	}
	return nil
}

func writeMessage(ctx context.Context, conn *websocket.Conn, message any) error {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := wsjson.Write(ctx, conn, message); err != nil {
		return errors.New("WebSocket write failed")
	}
	return nil
}
