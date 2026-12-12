package sources

import (
	"context"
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
