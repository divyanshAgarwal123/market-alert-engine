package sources

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/divyanshAgarwal123/market-alert-engine/app/alerts"
)

func TestWebSocketKeepsArrivalAndCandleClocksSeparate(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	source := time.Now().UTC().Add(-2 * time.Minute).Truncate(time.Minute)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = conn.CloseNow() }()
		_ = wsjson.Write(ctx, conn, map[string]any{"event": "price", "symbol": "BTC/USD", "price": 123.25, "timestamp": source.Unix()})
		<-ctx.Done()
	}))
	defer server.Close()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.CloseNow() }()
	live := &Live{}
	ticks := make(chan alerts.Tick, 1)
	result := make(chan error, 1)
	before := time.Now().UTC()
	go live.read(ctx, conn, ticks, result)
	select {
	case tick := <-ticks:
		if tick.Timestamp.Nanosecond()%1000 != 0 || tick.Timestamp.Before(before.Truncate(time.Microsecond)) || tick.Timestamp.After(time.Now().UTC()) {
			t.Fatalf("bad arrival: %v", tick.Timestamp)
		}
		if !tick.SourceTime.Equal(source) || *tick.Price != 123.25 {
			t.Fatalf("bad source: %+v", tick)
		}
		if live.SourceAge.Load() < 60000 {
			t.Fatal("candle age lost")
		}
	case err := <-result:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
}
