package alerts

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
)

type DailySource interface {
	Series(context.Context, string, string) ([]Candle, error)
	DailyIndicator(context.Context, string, Indicator) (map[string]Number, error)
	Fundamental(context.Context, string, string) (Number, error)
}

type HistoricalAlert struct {
	Symbol      string             `json:"symbol"`
	TriggeredAt string             `json:"triggered_at"`
	Values      map[string]float64 `json:"values"`
}

type BacktestRequestError struct{ Message string }

func (e BacktestRequestError) Error() string { return e.Message }

func Backtest(ctx context.Context, source DailySource, rule Rule, days int) ([]HistoricalAlert, error) {
	if rule.Condition.News != nil {
		return nil, BacktestRequestError{"news watches deliver new publications after rule creation"}
	}
	if days < 1 || days > 365 {
		return nil, BacktestRequestError{"days must be between 1 and 365"}
	}
	indicators := make(map[string]Indicator)
	fields := make(map[string]struct{})
	var unsupported string
	rule.Condition.Operands(func(o Operand) {
		if o.Indicator != nil {
			if o.Indicator.Interval() != "1day" {
				unsupported = o.Indicator.Interval()
			}
			indicators[o.key()] = *o.Indicator
		}
		if o.Field != "" {
			fields[o.Field] = struct{}{}
		}
	})
	if unsupported != "" {
		return nil, BacktestRequestError{fmt.Sprintf("backtest requires 1day indicators, found %q", unsupported)}
	}
	for _, symbol := range rule.Symbols {
		if evalSymbol(symbol) {
			return nil, BacktestRequestError{"EVAL symbols have no daily history"}
		}
	}
	results := make([][]HistoricalAlert, len(rule.Symbols))
	workCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var firstError error
	var once sync.Once
	var workers sync.WaitGroup
	for worker := range min(8, len(rule.Symbols)) {
		workers.Go(func() {
			for index := worker; index < len(rule.Symbols) && workCtx.Err() == nil; index += min(8, len(rule.Symbols)) {
				symbol := rule.Symbols[index]
				result, err := runHistory(workCtx, source, rule.Condition, symbol, days, indicators, fields)
				if err != nil {
					once.Do(func() { firstError = err; cancel() })
					return
				}
				results[index] = result
			}
		})
	}
	workers.Wait()
	if firstError != nil {
		return nil, firstError
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	out := make([]HistoricalAlert, 0)
	for _, result := range results {
		out = append(out, result...)
	}
	slices.SortFunc(out, func(a, b HistoricalAlert) int {
		if a.TriggeredAt != b.TriggeredAt {
			return strings.Compare(a.TriggeredAt, b.TriggeredAt)
		}
		return strings.Compare(a.Symbol, b.Symbol)
	})
	return out, nil
}

func runHistory(ctx context.Context, source DailySource, condition Condition, symbol string, days int, indicators map[string]Indicator, fields map[string]struct{}) ([]HistoricalAlert, error) {
	if source == nil {
		return nil, errors.New("daily source is not configured")
	}
	candles, err := source.Series(ctx, symbol, "1day")
	if err != nil {
		return nil, err
	}
	if len(candles) == 0 {
		return nil, nil
	}
	daily := make(map[string]map[string]Number, len(indicators))
	for key, indicator := range indicators {
		values, err := source.DailyIndicator(ctx, symbol, indicator)
		if err != nil {
			return nil, err
		}
		daily[key] = values
	}
	fundamentals := make(map[string]Number, len(fields))
	for path := range fields {
		number, err := source.Fundamental(ctx, symbol, path)
		if err != nil {
			return nil, err
		}
		fundamentals[path] = number
	}
	out := make([]HistoricalAlert, 0)
	prev := Snapshot{}
	active := false
	first := max(0, len(candles)-days)
	// A crossing on the first requested date can depend on two preceding bars.
	for i := max(0, first-2); i < len(candles); i++ {
		candle := candles[i]
		date := candle.Time.Format("2006-01-02")
		curr := Snapshot{Price: Number{candle.Close, true}, Inputs: make(map[string]Number, len(fields)+len(indicators))}
		for key, value := range fundamentals {
			curr.Inputs[key] = value
		}
		for key, lookup := range daily {
			curr.Inputs[key] = lookup[date]
		}
		matched := condition.matches(prev, curr)
		if matched && !active && i >= first {
			out = append(out, HistoricalAlert{symbol, date, condition.values(curr)})
		}
		active = matched
		prev = curr
	}
	return out, nil
}
