package alerts

import (
	"slices"
	"time"
)

// Quote is the latest observed live quote for an instrument watched by this user.
type Quote struct {
	Symbol     string     `json:"symbol"`
	Price      *float64   `json:"price"`
	ReceivedAt *time.Time `json:"received_at"`
	SourceTime *time.Time `json:"source_time"`
}

func (e *Engine) Quotes(user string) []Quote {
	e.mu.RLock()
	defer e.mu.RUnlock()
	symbols := make(map[string]bool)
	for _, rule := range e.byUser[user] {
		for _, symbol := range rule.Symbols {
			if evalSymbol(symbol) {
				continue
			}
			plan := e.bySymbol[symbol]
			if plan == nil {
				continue
			}
			group := plan.groups[e.rules[rule.ID].signature]
			if group != nil && group.users[rule.ID] == user {
				symbols[symbol] = true
			}
		}
	}
	quotes := make([]Quote, 0, len(symbols))
	for symbol := range symbols {
		q := Quote{Symbol: symbol}
		if state, ok := e.states[symbol]; ok && !state.Time.IsZero() {
			price, received, source := state.Price, state.Time, state.SourceTime
			q.Price, q.ReceivedAt = &price, &received
			if !source.IsZero() {
				q.SourceTime = &source
			}
		}
		quotes = append(quotes, q)
	}
	slices.SortFunc(quotes, func(a, b Quote) int {
		if a.Symbol < b.Symbol {
			return -1
		}
		if a.Symbol > b.Symbol {
			return 1
		}
		return 0
	})
	return quotes
}
