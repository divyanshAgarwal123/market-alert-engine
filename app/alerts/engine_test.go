package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixtureRule(t *testing.T, raw string) Rule {
	t.Helper()
	var rule Rule
	if err := json.Unmarshal([]byte(raw), &rule); err != nil {
		t.Fatal(err)
	}
	return rule
}

func TestAlertHistorySinceOutsideIndexRange(t *testing.T) {
	engine, err := Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	rule := fixtureRule(t, `{"name":"Releases","symbols":["AAPL"],"condition":{"news":{}}}`)
	if _, err := engine.Create("reader", rule); err != nil {
		t.Fatal(err)
	}
	if err := engine.DeliverNews("AAPL", []NewsItem{{ID: "first", Time: time.Now(), Title: "Release"}}); err != nil {
		t.Fatal(err)
	}
	routes := API{Engine: engine}.Routes()
	for _, tc := range []struct {
		since string
		want  int
	}{
		{"1600-01-01T00:00:00Z", 1},
		{"2500-01-01T00:00:00Z", 0},
	} {
		t.Run(tc.since, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/users/reader/alerts?since="+url.QueryEscape(tc.since), nil)
			response := httptest.NewRecorder()
			routes.ServeHTTP(response, req)
			var body struct{ Alerts []Alert }
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || response.Code != http.StatusOK || body.Alerts == nil || len(body.Alerts) != tc.want {
				t.Fatalf("status %d, body %s, want %d alerts", response.Code, response.Body.String(), tc.want)
			}
		})
	}
}

func TestEvalIsAtomicAndDurable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.db")
	engine, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	rule := fixtureRule(t, `{"name":"Crossing","symbols":["EVAL:A"],"condition":{"left":{"price":{}},"op":"crosses_above","right":{"value":100}}}`)
	id, err := engine.Create("first", rule)
	if err != nil {
		t.Fatal(err)
	}
	first := "2026-12-12T12:00:00Z"
	t1 := "2026-12-12T12:00:01Z"
	t2 := "2026-12-12T12:00:02Z"
	t3 := "2026-12-12T12:00:03Z"
	call := func(body string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/eval/ticks", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		API{Engine: engine}.Routes().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("POST returned %d, want %d: %s", w.Code, want, w.Body.String())
		}
	}
	wire := func(a, b string) string {
		return `{"ticks":[{"symbol":"EVAL:A","price":99,"timestamp":"` + a + `"},{"symbol":"EVAL:A","price":101,"timestamp":"` + b + `"}]}`
	}
	call(`{"ticks":[{"symbol":"BTC/USD","price":99,"timestamp":"`+first+`"}]}`, 400)
	call(wire(t2, t1), 400)
	call(wire(first, t1), 200)
	list, err := engine.Alerts("first", time.Time{})
	if err != nil || len(list) != 1 || list[0].RuleID != id || list[0].TriggeredAt.Format(time.RFC3339Nano) != t1 {
		t.Fatalf("first crossing: %#v, %v", list, err)
	}
	oldID := list[0].ID
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	engine, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Equal timestamps are valid and a replay of the last quote creates no repeat.
	call(`{"ticks":[{"symbol":"EVAL:A","price":101,"timestamp":"`+t1+`"}]}`, 200)
	call(wire(t2, t3), 200)
	list, err = engine.Alerts("first", time.Time{})
	if err != nil || len(list) != 2 || list[0].ID != oldID || list[1].TriggeredAt.Format(time.RFC3339Nano) != t3 {
		t.Fatalf("restored crossings: %#v, %v", list, err)
	}
	other, err := engine.Alerts("other", time.Time{})
	if err != nil || len(other) > 0 {
		t.Fatalf("user isolation failed: %v, %v", other, err)
	}
}

func TestIndicatorUsesClosedCandles(t *testing.T) {
	engine, err := Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := engine.Close(); err != nil {
			t.Error(err)
		}
	}()
	rule := fixtureRule(t, `{"name":"Two minute SMA","symbols":["EVAL:A"],"condition":{"all":[{"left":{"price":{}},"op":"gt","right":{"value":0}},{"left":{"indicator":{"name":"sma","interval":"1min","time_period":2}},"op":"gte","right":{"value":105}}]}}`)
	if _, err := engine.Create("test", rule); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	makeTick := func(seconds int, price float64) Tick {
		return Tick{Symbol: "EVAL:A", Price: &price, Timestamp: base.Add(time.Duration(seconds) * time.Second)}
	}
	ticks := []Tick{makeTick(0, 90), makeTick(59, 100), makeTick(60, 90), makeTick(119, 110)}
	if n, err := engine.Apply(context.Background(), ticks, true); err != nil || n != 4 {
		t.Fatalf("initial ticks: %d, %v", n, err)
	}
	if list, _ := engine.Alerts("test", time.Time{}); len(list) != 0 {
		t.Fatal("open candle was included")
	}
	closing := makeTick(120, 80)
	if _, err := engine.Apply(context.Background(), []Tick{closing}, true); err != nil {
		t.Fatal(err)
	}
	if list, _ := engine.Alerts("test", time.Time{}); len(list) != 1 || !list[0].TriggeredAt.Equal(closing.Timestamp) {
		t.Fatalf("closed candle did not fire on arrival of next bucket: %#v", list)
	}
}

func TestPressReleasesAreFreshAndPersistAcrossRestarts(t *testing.T) {
	path := filepath.Join(t.TempDir(), "news.db")
	e, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r := fixtureRule(t, `{"name":"Releases","symbols":["AAPL"],"condition":{"news":{}}}`)
	if _, err = e.Create("reader", r); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	fixtures := []NewsItem{{"old", now.Add(-time.Hour), "Old headline"}, {"first", now, "New headline"}, {"second", now, "Same time, another item"}}
	if err = e.DeliverNews("AAPL", fixtures); err != nil {
		t.Fatal(err)
	}
	if err = e.Close(); err != nil {
		t.Fatal(err)
	}
	e, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err = e.DeliverNews("AAPL", fixtures); err != nil {
		t.Fatal(err)
	}
	rows, err := e.Alerts("reader", time.Time{})
	if err != nil || len(rows) != 2 {
		t.Fatalf("expected two distinct fresh items: %v, %v", rows, err)
	}
	seen := map[string]bool{}
	for _, row := range rows {
		if row.News == nil || !row.TriggeredAt.Equal(now) {
			t.Fatal(row)
		}
		seen[row.News.ID] = true
	}
	if !seen["first"] || !seen["second"] {
		t.Fatal(seen)
	}
}

func TestPriceCrossingIndexMatchesReference(t *testing.T) {
	e, err := Open(filepath.Join(t.TempDir(), "cross.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := e.Close(); err != nil {
			t.Error(err)
		}
	}()
	start := time.Now().UTC().Truncate(time.Second)
	prices := []float64{1, 2, 2, 3, 0, 0, -1, 3, 1, 2, -1}
	type reference struct {
		id    string
		above bool
		level float64
	}
	var refs []reference
	for _, op := range []string{"crosses_above", "crosses_below"} {
		for i := -1; i <= 3; i++ {
			payload := fmt.Sprintf(`{"name":"cross","symbols":["EVAL:IDX"],"condition":{"left":{"price":{}},"op":"%s","right":{"value":%d}}}`, op, i)
			id, err := e.Create("tester", fixtureRule(t, payload))
			if err != nil {
				t.Fatal(err)
			}
			refs = append(refs, reference{id, op == "crosses_above", float64(i)})
		}
	}
	want := map[string]int{}
	for i, price := range prices {
		when := start.Add(time.Duration(i) * time.Second)
		if _, err := e.Apply(context.Background(), []Tick{{Symbol: "EVAL:IDX", Price: &price, Timestamp: when}}, true); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			continue
		}
		for _, r := range refs {
			prev := prices[i-1]
			if r.above && prev <= r.level && price > r.level || !r.above && prev >= r.level && price < r.level {
				want[r.id+when.String()]++
			}
		}
	}
	alerts, err := e.Alerts("tester", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]int{}
	for _, a := range alerts {
		have[a.RuleID+a.TriggeredAt.String()]++
	}
	if !maps.Equal(want, have) {
		t.Fatalf("threshold index emitted %v, expected %v", have, want)
	}
}

func TestIndicatorOutputAndCachedStudy(t *testing.T) {
	for _, tc := range []struct {
		output string
		upper  bool
	}{{"", true}, {"upper_band", true}, {"middle_band", false}} {
		i := Indicator{"name": json.RawMessage(`"bbands"`), "interval": json.RawMessage(`"1min"`), "time_period": json.RawMessage(`2`)}
		if tc.output != "" {
			i["output"], _ = json.Marshal(tc.output)
		}
		f := Frame{Closed: []Candle{{Close: 10}, {Close: 20}}, Studies: map[string]*Study{i.Key(): {Spec: i, Result: Number{Value: -100, Valid: true}}}}
		result := frameStudy(&f, i.Key(), i).Result
		want := 15.0
		if tc.upper {
			want = 25
		}
		if !result.Valid || result.Value != want {
			t.Errorf("output %q: got %+v, want %v", tc.output, result, want)
		}
	}
	for _, interval := range []string{"1min", "1day"} {
		raw := fmt.Sprintf(`{"name":"test","symbols":["ABC"],"condition":{"left":{"indicator":{"name":"macd","interval":%q,"output":"upper_band"}},"op":"gt","right":{"value":0}}}`, interval)
		rule := fixtureRule(t, raw)
		if err := rule.Validate(); err == nil || !strings.Contains(err.Error(), "output") {
			t.Errorf("invalid output for %s: %v", interval, err)
		}
	}
}

func TestLiveArrivalTimeAndClosedCandleCorrection(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.db")
	engine, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	rule := fixtureRule(t, `{"name":"SMA","symbols":["BTC/USD"],"condition":{"left":{"indicator":{"name":"sma","interval":"1min","time_period":2}},"op":"gt","right":{"value":105}}}`)
	if _, err := engine.Create("live", rule); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Truncate(time.Minute).Add(-4 * time.Minute)
	tick := func(minute, second int, p float64) Tick {
		return Tick{Symbol: "BTC/USD", Price: &p, SourceTime: start.Add(time.Duration(minute) * time.Minute), Timestamp: start.Add(time.Duration(minute)*time.Minute + time.Duration(second)*time.Second)}
	}
	batch := []Tick{tick(0, 20, 100), tick(1, 20, 120), tick(2, 20, 80)}
	if _, err := engine.Apply(context.Background(), batch, false); err != nil {
		t.Fatal(err)
	}
	events, _ := engine.Alerts("live", time.Time{})
	if len(events) != 1 || !events[0].TriggeredAt.Equal(batch[2].Timestamp) {
		t.Fatalf("arrival timestamp not preserved: %+v", events)
	}
	correction := tick(1, 100, 90)
	if _, err := engine.Apply(context.Background(), []Tick{correction}, false); err != nil {
		t.Fatal(err)
	}
	state := engine.states["BTC/USD"]
	if state.Price != 80 || state.Frames["1min"].Closed[1].Close != 90 {
		t.Fatalf("correction changed latest quote or missed historical close: %+v", state)
	}
	if err := engine.Close(); err != nil {
		t.Fatal(err)
	}
	engine, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Apply(context.Background(), []Tick{tick(2, 45, 80), tick(3, 5, 100)}, false); err != nil {
		t.Fatal(err)
	}
	events, _ = engine.Alerts("live", time.Time{})
	if len(events) != 1 {
		t.Fatalf("correction or restart emitted another alert: %+v", events)
	}
	frame := engine.states["BTC/USD"].Frames["1min"]
	for _, study := range frame.Studies {
		if study.Result.Value != 85 {
			t.Fatalf("corrected SMA got %v", study.Result)
		}
	}
}

func TestWarmupDeduplicatesEquivalentTimesAndPrefersLiveClose(t *testing.T) {
	engine, err := Open(filepath.Join(t.TempDir(), "warmup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	rule := fixtureRule(t, `{"name":"SMA","symbols":["BTC/USD"],"condition":{"left":{"indicator":{"name":"sma","interval":"1min","time_period":2}},"op":"gt","right":{"value":105}}}`)
	if _, err := engine.Create("live", rule); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	first, second := 100.0, 110.0
	ticks := []Tick{
		{Symbol: "BTC/USD", Price: &first, Timestamp: at},
		{Symbol: "BTC/USD", Price: &second, Timestamp: at.Add(time.Minute)},
	}
	if _, err := engine.Apply(t.Context(), ticks, false); err != nil {
		t.Fatal(err)
	}
	offset := time.FixedZone("UTC+0530", 5*3600+30*60)
	history := []Candle{{Time: at.Add(-time.Minute), Close: 90}, {Time: at.In(offset), Close: 95}}
	if err := engine.Warmup("BTC/USD", "1min", history); err != nil {
		t.Fatal(err)
	}
	closed := engine.states["BTC/USD"].Frames["1min"].Closed
	if len(closed) != 2 || !closed[1].Time.Equal(at) || closed[1].Close != first {
		t.Fatalf("expected one close per instant and the live close at %s, got %+v", at, closed)
	}
}

func TestWarmupCanRetryWithoutClosedHistoricalBars(t *testing.T) {
	engine, err := Open(filepath.Join(t.TempDir(), "warmup.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })

	const symbol, interval = "BTC/USD", "1min"
	rule := fixtureRule(t, `{"name":"SMA","symbols":["BTC/USD"],"condition":{"left":{"indicator":{"name":"sma","interval":"1min","time_period":2}},"op":"gt","right":{"value":105}}}`)
	if _, err := engine.Create("live", rule); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	price := 100.0
	ticks := []Tick{
		{Symbol: symbol, Price: &price, Timestamp: at.Add(-time.Minute)},
		{Symbol: symbol, Price: &price, Timestamp: at},
	}
	if _, err := engine.Apply(t.Context(), ticks, false); err != nil {
		t.Fatal(err)
	}
	for _, history := range [][]Candle{nil, {{Time: at, Close: 95}}} {
		if err := engine.Warmup(symbol, interval, history); err != nil {
			t.Fatal(err)
		}
		if engine.Warmed(symbol, interval) {
			t.Fatalf("warmup finished without closed historical bars: %+v", history)
		}
	}

	history := Candle{Time: at.Add(-2 * time.Minute), Close: 90}
	if err := engine.Warmup(symbol, interval, []Candle{history}); err != nil {
		t.Fatal(err)
	}
	frame := engine.states[symbol].Frames[interval]
	if !frame.Warmed || len(frame.Closed) != 2 || frame.Closed[0] != history ||
		frame.Closed[1].Close != price || !frame.Open.Time.Equal(at) {
		t.Fatalf("expected historical and live closes and an unchanged open candle, got %+v", frame)
	}
}

func TestClosedCandleReplayDoesNotRepeatACorrection(t *testing.T) {
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	frame := &Frame{Closed: []Candle{{Time: at, LastTick: at, Close: 100}}}
	state := State{Frames: map[string]*Frame{"1min": frame}}
	price := 99.0
	tick := Tick{SourceTime: at, Price: &price}
	if edits := state.correctCandle(tick); len(edits) != 1 || frame.Closed[0].Close != price {
		t.Fatalf("first correction did not update the close: %+v", edits)
	}
	if edits := state.correctCandle(tick); len(edits) != 0 {
		t.Fatalf("identical replay produced another correction: %+v", edits)
	}
}

func TestIndicatorCrossingLastsOnlyOnClosingTick(t *testing.T) {
	engine, err := Open(filepath.Join(t.TempDir(), "cross.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = engine.Close() }()
	rule := fixtureRule(t, `{"name":"cross","symbols":["EVAL:ONE"],"condition":{"all":[{"left":{"indicator":{"name":"sma","interval":"1min","time_period":2}},"op":"crosses_above","right":{"value":100}},{"left":{"price":{}},"op":"gt","right":{"value":0}}]}}`)
	if _, err := engine.Create("test", rule); err != nil {
		t.Fatal(err)
	}
	start := time.Now().UTC().Add(-time.Hour).Truncate(time.Minute)
	ticks := []Tick{}
	for _, sample := range []struct {
		second int
		price  float64
	}{{0, 90}, {60, 90}, {120, 120}, {180, 130}, {181, 140}, {182, 150}} {
		p := sample.price
		ticks = append(ticks, Tick{Symbol: "EVAL:ONE", Price: &p, Timestamp: start.Add(time.Duration(sample.second) * time.Second)})
	}
	if _, err := engine.Apply(context.Background(), ticks, true); err != nil {
		t.Fatal(err)
	}
	events, _ := engine.Alerts("test", time.Time{})
	if len(events) != 1 || !events[0].TriggeredAt.Equal(ticks[3].Timestamp) {
		t.Fatalf("crossing repeated: %+v", events)
	}
}
