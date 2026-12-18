package sources

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"slices"
	"strings"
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
		Items []struct {
			ID    json.RawMessage `json:"id"`
			Date  json.RawMessage `json:"datetime"`
			Title string          `json:"title"`
		} `json:"press_releases"`
	}
	if err := json.Unmarshal(data, &feed); err != nil {
		return nil, fmt.Errorf("parse press releases: %w", err)
	}
	items := make([]alerts.NewsItem, 0, len(feed.Items))
	for _, i := range feed.Items {
		var date time.Time
		if err := json.Unmarshal(i.Date, &date); err != nil || date.IsZero() {
			continue
		}
		id := strings.Trim(string(i.ID), "\"")
		if id != "" && id != "null" {
			items = append(items, alerts.NewsItem{ID: id, Time: date, Title: i.Title})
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
		for _, symbol := range e.NewsSymbols() {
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
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
	}
}
