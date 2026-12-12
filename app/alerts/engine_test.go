package alerts

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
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
	call := func(token, body string, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/eval/ticks", strings.NewReader(body))
		req.Header.Set("Authorization", token)
		w := httptest.NewRecorder()
		API{Engine: engine, Token: "fixture"}.Routes().ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("POST returned %d, want %d: %s", w.Code, want, w.Body.String())
		}
	}
	wire := func(a, b string) string {
		return `{"ticks":[{"symbol":"EVAL:A","price":99,"timestamp":"` + a + `"},{"symbol":"EVAL:A","price":101,"timestamp":"` + b + `"}]}`
	}
	call("", wire(first, t1), 401)
	call("Bearer fixture", wire(t2, t1), 400)
	call("Bearer fixture", wire(first, t1), 200)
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
	call("Bearer fixture", `{"ticks":[{"symbol":"EVAL:A","price":101,"timestamp":"`+t1+`"}]}`, 200)
	call("Bearer fixture", wire(t2, t3), 200)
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
