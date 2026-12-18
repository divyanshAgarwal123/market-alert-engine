package sources

import (
	"github.com/divyanshAgarwal123/market-alert-engine/app/alerts"

	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentRulesShareCredits(t *testing.T) {
	var calls atomic.Uint32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = fmt.Fprint(w, `{"statistics":{"pe":24.5}}`)
	}))
	defer server.Close()
	rest := NewREST("fixture", server.URL)
	var group sync.WaitGroup
	for i := range 200 {
		group.Go(func() {
			for j := range 20 {
				v, err := rest.Fundamental(context.Background(), "TEST"+strconv.Itoa((i+j)%100), "statistics.statistics.pe")
				if err != nil || !v.Valid || v.Value != 24.5 {
					t.Errorf("%v %v", v, err)
					return
				}
			}
		})
	}
	group.Wait()
	if got := calls.Load(); got != 100 {
		t.Fatalf("4000 shared lookups require 100 provider calls, got %d", got)
	}
}

type waitingContext struct {
	context.Context
	waiting chan struct{}
}

func (c waitingContext) Done() <-chan struct{} {
	select {
	case c.waiting <- struct{}{}:
	default:
	}
	return c.Context.Done()
}

func TestCanceledSharedRequestLetsOtherCallersRetry(t *testing.T) {
	var calls atomic.Uint32
	firstStarted := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 1 {
			close(firstStarted)
			<-r.Context().Done()
			return
		}
		_, _ = fmt.Fprint(w, `{"statistics":{"pe":24.5}}`)
	}))
	defer server.Close()
	rest := NewREST("fixture", server.URL)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	leader, cancel := context.WithCancel(ctx)
	defer cancel()
	lookup := func(ctx context.Context) (alerts.Number, error) {
		return rest.Fundamental(ctx, "TEST", "statistics.statistics.pe")
	}
	first := make(chan error, 1)
	go func() { _, err := lookup(leader); first <- err }()
	select {
	case <-firstStarted:
	case <-ctx.Done():
		t.Fatal("the first request did not reach the provider")
	}
	follower := waitingContext{Context: ctx, waiting: make(chan struct{}, 1)}
	second := make(chan error, 1)
	go func() {
		value, err := lookup(follower)
		if err == nil && (!value.Valid || value.Value != 24.5) {
			err = fmt.Errorf("unexpected value: %v", value)
		}
		second <- err
	}()
	select {
	case <-follower.waiting:
	case <-ctx.Done():
		t.Fatal("the second caller did not join the shared lookup")
	}
	cancel()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("first request: %v", err)
	}
	if err := <-second; err != nil {
		t.Fatalf("second request: %v", err)
	}
	if got := calls.Load(); got != 2 {
		t.Fatalf("expected one replacement request, got %d calls", got)
	}
}

func TestHTML429BlocksAdditionalRequests(t *testing.T) {
	var calls atomic.Uint32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		http.Error(w, "busy", http.StatusTooManyRequests)
	}))
	defer s.Close()
	r := NewREST("fixture", s.URL)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { _, err := r.load(ctx, "time_series", url.Values{}, time.Minute); done <- err }()
	deadline := time.After(2 * time.Second)
	for r.throttled.Load() == 0 {
		select {
		case <-deadline:
			t.Fatal("429 not accounted for")
		case <-time.After(time.Millisecond):
		}
	}
	r.mu.Lock()
	unblock := r.blockedTo
	r.mu.Unlock()
	if !unblock.Equal(unblock.Truncate(time.Minute)) {
		t.Fatalf("not a minute boundary: %s", unblock)
	}
	cancel()
	if err := <-done; err == nil {
		t.Fatal("wait should stop when canceled")
	}
}

func TestNonJSON404IsCachedAsUnavailableData(t *testing.T) {
	var calls atomic.Uint32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.NotFound(w, r)
	}))
	defer server.Close()
	rest := NewREST("fixture", server.URL)
	for range 2 {
		value, err := rest.Fundamental(t.Context(), "MISSING", "statistics.statistics.pe")
		if err != nil || value.Valid {
			t.Fatalf("expected unavailable data, got %+v, %v", value, err)
		}
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("expected the unavailable result to be cached, got %d calls", got)
	}
}

// Opt in for a wall-clock test across real UTC minute boundaries. The upstream
// is local. This exercises the production limiter without spending event credits.
func TestDailyInstrumentLoad(t *testing.T) {
	if os.Getenv("CHECK_CREDIT_WINDOWS") != "1" {
		t.Skip("set CHECK_CREDIT_WINDOWS=1 to run the wall-clock credit test")
	}
	var mu sync.Mutex
	buckets := make(map[int64]int)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		buckets[time.Now().Unix()/60]++
		mu.Unlock()
		_, _ = fmt.Fprint(w, `{"valuations":{"pe":25}}`)
	}))
	defer s.Close()
	r := NewREST("fixture", s.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	var wg sync.WaitGroup
	for user := range 200 {
		wg.Go(func() {
			for j := range 20 {
				// Two traders request each of 2,000 distinct instruments.
				sym := "TEST" + strconv.Itoa((user*20+j)%2000)
				x, err := r.Fundamental(ctx, sym, "statistics.valuations.pe")
				if err != nil || !x.Valid || x.Value != 25 {
					t.Errorf("lookup: %v %v", x, err)
					return
				}
			}
		})
	}
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	n := 0
	for minute, requests := range buckets {
		if requests > 610 {
			t.Errorf("UTC minute %d: %d upstream calls", minute, requests)
		}
		n += requests
	}
	if n != 2000 {
		t.Errorf("expected 2000 network calls for 4000 reads, got %d", n)
	}
	t.Logf("200 traders, 4000 lookups, 2000 instruments; actual local provider requests per UTC minute: %v", buckets)
}

func TestDailyIndicatorOutputSelection(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Has("output") || r.URL.Query().Has("component") {
			t.Error("local output selector forwarded to provider")
		}
		_, _ = fmt.Fprint(w, `{"values":[{"datetime":"2026-12-11","upper_band":"105","middle_band":"100","lower_band":"95"}]}`)
	}))
	defer s.Close()
	client := NewREST("test", s.URL)
	for _, tc := range []struct {
		args string
		want float64
	}{
		{`{"name":"bbands","interval":"1day"}`, 105},
		{`{"name":"bbands","interval":"1day","output":"lower_band"}`, 95},
		{`{"name":"bbands","interval":"1day","component":"middle_band"}`, 100},
	} {
		var i alerts.Indicator
		if err := json.Unmarshal([]byte(tc.args), &i); err != nil {
			t.Fatal(err)
		}
		rows, err := client.DailyIndicator(context.Background(), "TEST", i)
		if err != nil || !rows["2026-12-11"].Valid || rows["2026-12-11"].Value != tc.want {
			t.Fatalf("%s: got %v, %v", tc.args, rows, err)
		}
	}
}

func TestDailyIndicatorSkipsDatesMissingTheSelectedOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"values":[
			{"datetime":"2026-12-11","upper_band":"105"},
			{"datetime":"2026-12-10","upper_band":"104","lower_band":"95"}
		]}`)
	}))
	defer server.Close()
	client := NewREST("test", server.URL)
	for _, selector := range []string{"output", "component"} {
		indicator := alerts.Indicator{
			"name": json.RawMessage(`"bbands"`), "interval": json.RawMessage(`"1day"`),
			selector: json.RawMessage(`"lower_band"`),
		}
		rows, err := client.DailyIndicator(t.Context(), "TEST", indicator)
		if err != nil || len(rows) != 1 || rows["2026-12-10"] != (alerts.Number{Value: 95, Valid: true}) {
			t.Fatalf("%s: expected the lower band on its one available date, got %v, %v", selector, rows, err)
		}
		indicator[selector] = json.RawMessage(`"middle_band"`)
		var invalid alerts.BacktestRequestError
		if _, err := client.DailyIndicator(t.Context(), "TEST", indicator); !errors.As(err, &invalid) {
			t.Fatalf("%s: expected unavailable output error, got %v", selector, err)
		}
	}
}
