package alerts

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"
)

func (api API) beginCapture(w http.ResponseWriter, r *http.Request, user string) {
	var body struct {
		RuleID string `json:"rule_id"`
		Symbol string `json:"symbol"`
	}
	if err := decode(w, r, &body, 2048); err != nil {
		apiError(w, 400, "provide rule_id and symbol")
		return
	}
	if err := api.Engine.startInspection(user, body.RuleID, body.Symbol); err != nil {
		status := 400
		if errors.Is(err, ErrMissing) {
			status = 404
		} else if errors.Is(err, ErrCapacity) {
			status = 503
		}
		apiError(w, status, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (api API) readCapture(w http.ResponseWriter, r *http.Request, user string) {
	engine := api.Engine
	engine.mu.RLock()
	c := engine.inspect.byUser[user]
	if c == nil || !time.Now().Before(c.expires) {
		engine.mu.RUnlock()
		apiError(w, 404, "no active inspection; start one from a streaming rule")
		return
	}
	copy := *c
	copy.events = slices.Clone(c.events)
	engine.mu.RUnlock()
	writeInspection(w, r, copy)
}
func writeInspection(w http.ResponseWriter, r *http.Request, c inspection) {
	var threshold *float64
	query := r.URL.Query()
	if query.Has("threshold") || query.Has("path") {
		n, err := strconv.ParseFloat(query.Get("threshold"), 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || query.Get("path") == "" {
			apiError(w, 400, "provide a comparison path and finite threshold")
			return
		}
		threshold = &n
	}
	view, err := c.view(query.Get("path"), threshold)
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	jsonResponse(w, 200, view)
}
func exampleInspection() inspection {
	const symbol = "EVAL:RELAY:INSPECT"
	rule := Rule{ID: "inspect-example", Name: "Breakout with low RSI", Symbols: []string{symbol}}
	// Compact fixture definition uses the same input shape as the public rules API.
	err := json.Unmarshal([]byte(`{"all":[{"left":{"price":{}},"op":"crosses_above","right":{"value":100}},{"left":{"indicator":{"name":"rsi","interval":"1min","time_period":2}},"op":"lt","right":{"value":40}}]}`), &rule.Condition)
	if err != nil {
		panic(err)
	}
	c := inspection{rule: rule, symbol: symbol}
	start := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	c.expires = start.Add(captureLifetime)
	watches := map[string]*inspection{"sample": &c}
	staged := make(observations)
	plan := symbolPlan{groups: make(map[string]*conditionGroup)}
	plan.add(indexedRule{savedRule: savedRule{User: "sample", Rule: rule}, signature: "sample"})
	var state State
	for i, price := range []float64{98, 100, 99, 101, 96, 95, 101} {
		at := start.Add(time.Minute * time.Duration(i))
		tick := Tick{Symbol: symbol, Price: &price, Timestamp: at, SourceTime: at}
		staged.recordTick(watches, start, tick, at, &state, &plan, nil)
	}
	corrected := 96.0
	tick := Tick{Symbol: symbol, Price: &corrected, Timestamp: start.Add(7 * time.Minute), SourceTime: start.Add(2 * time.Minute)}
	edits := state.correctCandle(tick)
	staged.addCorrections(watches, start, tick, state, edits)
	c.events = staged[&c]
	return c
}
