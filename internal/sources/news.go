package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/divyanshAgarwal123/market-alert-engine/app/alerts"
)

func (r *REST) news(ctx context.Context, symbol string) ([]alerts.NewsItem, error) {
	data, err := r.load(ctx, "press_releases", url.Values{"symbol": {symbol}, "outputsize": {"100"}}, time.Minute)
	if errors.Is(err, errNotAvailable) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var feed struct {
		Items []json.RawMessage `json:"press_releases"`
	}
	if err := json.Unmarshal(data, &feed); err != nil {
		return nil, fmt.Errorf("parse press releases: %w", err)
	}
	items := make([]alerts.NewsItem, 0, len(feed.Items))
	for _, row := range feed.Items {
		var i struct {
			ID    json.RawMessage `json:"id"`
			Date  time.Time       `json:"datetime"`
			Title string          `json:"title"`
		}
		if err := json.Unmarshal(row, &i); err != nil || i.Date.IsZero() {
			continue
		}
		var id string
		if err := json.Unmarshal(i.ID, &id); err != nil {
			var numericID json.Number
			if err := json.Unmarshal(i.ID, &numericID); err != nil {
				continue
			}
			id = numericID.String()
		}
		if id != "" && id != "null" {
			items = append(items, alerts.NewsItem{ID: id, Time: i.Date, Title: i.Title})
		}
	}
	slices.SortFunc(items, func(a, b alerts.NewsItem) int { return a.Time.Compare(b.Time) })
	return items, nil
}

func (r *REST) WatchNews(ctx context.Context, e *alerts.Engine) {
	if r.key == "" {
		return
	}
	timer := time.NewTicker(time.Minute)
	defer timer.Stop()
	for {
		r.pollNews(ctx, e)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}

func (r *REST) pollNews(ctx context.Context, e *alerts.Engine) {
	symbols := e.NewsSymbols()
	jobs := make(chan string, len(symbols))
	for _, symbol := range symbols {
		jobs <- symbol
	}
	close(jobs)

	// Leave room in the shared REST pool for backtests and indicator warmup.
	var workers sync.WaitGroup
	for range min(4, len(symbols)) {
		workers.Go(func() {
			for symbol := range jobs {
				if ctx.Err() != nil {
					return
				}
				items, err := r.news(ctx, symbol)
				if err == nil {
					err = e.DeliverNews(symbol, items)
				}
				if err != nil && ctx.Err() == nil {
					slog.Warn("news poll failed", "symbol", symbol, "error", err)
				}
			}
		})
	}
	workers.Wait()
}
