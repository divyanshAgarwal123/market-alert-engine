package alerts

import (
	"context"
	"fmt"
	"testing"
	"time"
)

type sparseBacktestSource struct{}

func (sparseBacktestSource) Series(_ context.Context, symbol, _ string) ([]Candle, error) {
	if symbol == "EMPTY" {
		return nil, nil
	}
	return []Candle{{Time: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC), Close: 5}}, nil
}

func (sparseBacktestSource) DailyIndicator(_ context.Context, symbol string, _ Indicator) (map[string]Number, error) {
	if symbol == "EMPTY" {
		return nil, fmt.Errorf("unexpected indicator request for %s", symbol)
	}
	return map[string]Number{"2026-12-23": {Value: 1, Valid: true}}, nil
}

func (sparseBacktestSource) Fundamental(_ context.Context, symbol, _ string) (Number, error) {
	if symbol == "EMPTY" {
		return Number{}, fmt.Errorf("unexpected fundamental request for %s", symbol)
	}
	return Number{Value: 2, Valid: true}, nil
}

func TestBacktestSkipsAncillaryDataWithoutCandles(t *testing.T) {
	rule := fixtureRule(t, `{
		"name":"Daily test",
		"symbols":["EMPTY","READY"],
		"condition":{"all":[
			{"left":{"price":{}},"op":"gt","right":{"indicator":{"name":"sma","interval":"1day","time_period":2}}},
			{"left":{"field":"earnings.earnings.0.surprise_prc"},"op":"gt","right":{"value":0}}
		]}
	}`)
	if err := rule.Validate(); err != nil {
		t.Fatal(err)
	}
	alerts, err := Backtest(t.Context(), sparseBacktestSource{}, rule, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 || alerts[0].Symbol != "READY" || alerts[0].TriggeredAt != "2026-12-23" {
		t.Fatalf("expected only READY to produce an alert, got %+v", alerts)
	}
}
