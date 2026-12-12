package alerts

import (
	"math"
	"net/http"
	"strconv"
	"time"
)

type sampleStep struct {
	Tick    int     `json:"tick"`
	Price   float64 `json:"price"`
	AlertID string  `json:"alert_id,omitempty"`
}

// The sample uses the same symbol plan and transition evaluator as Apply.
// All five ticks and the armed state belong to this request only.
func sampleCrossing(w http.ResponseWriter, r *http.Request) {
	threshold := 100.0
	if value := r.URL.Query().Get("threshold"); value != "" {
		var err error
		threshold, err = strconv.ParseFloat(value, 64)
		if err != nil || math.IsNaN(threshold) || threshold < 97 || threshold > 105 {
			apiError(w, 400, "threshold must be a number between 97 and 105")
			return
		}
	}
	rule := Rule{ID: "sample-cross", Name: "Price crosses above target", Symbols: []string{"EVAL:DEMO"}, Condition: Condition{Left: &Operand{Price: &struct{}{}}, Op: "crosses_above", Right: &Operand{Value: &threshold}}}
	plan := symbolPlan{groups: make(map[string]*conditionGroup)}
	plan.add(indexedRule{savedRule: savedRule{User: "sample", Rule: rule}, signature: "sample-cross"})
	var state State
	var steps []sampleStep
	start := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	for i, price := range []float64{99, 101, 102, 98, 104} {
		t := Tick{Symbol: rule.Symbols[0], Price: &price, Timestamp: start.Add(time.Second * time.Duration(i))}
		matches := state.evaluateTick(t, &plan, nil)
		step := sampleStep{Tick: i + 1, Price: price}
		if len(matches) > 0 {
			step.AlertID = matches[0].alert.ID
		}
		steps = append(steps, step)
	}
	jsonResponse(w, 200, struct {
		Threshold float64      `json:"threshold"`
		Steps     []sampleStep `json:"steps"`
	}{threshold, steps})
}
