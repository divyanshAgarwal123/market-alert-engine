package sources

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/divyanshAgarwal123/market-alert-engine/app/alerts"
)

func TestNewsKeepsValidItemsWhenAnotherTimestampIsMalformed(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"press_releases":[
			{"id":3,"datetime":"2026-12-18T10:00:00Z","title":"Later"},
			{"id":2,"datetime":"not a timestamp","title":"Incomplete"},
			{"id":"release-1","datetime":"2026-12-18T09:00:00Z","title":"Earlier"},
			{"id":4,"datetime":null,"title":"Undated"}
		]}`)
	}))
	defer server.Close()
	client := NewREST("fixture", server.URL)
	items, err := client.news(t.Context(), "TEST")
	want := []alerts.NewsItem{
		{ID: "release-1", Time: time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC), Title: "Earlier"},
		{ID: "3", Time: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC), Title: "Later"},
	}
	if err != nil || !slices.Equal(items, want) {
		t.Fatalf("expected the two dated items in chronological order, got %v, %v", items, err)
	}
}

func TestNewsSkipsInvalidRowsWithoutDiscardingValidReleases(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, `{"press_releases":[
			false,
			{"id":1,"datetime":"2026-12-18T09:00:00Z","title":17},
			{"id":2,"datetime":"2026-12-18T10:00:00Z","title":"Quarterly results"}
		]}`)
	}))
	defer server.Close()
	client := NewREST("fixture", server.URL)
	items, err := client.news(t.Context(), "TEST")
	want := []alerts.NewsItem{
		{ID: "2", Time: time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC), Title: "Quarterly results"},
	}
	if err != nil || !slices.Equal(items, want) {
		t.Fatalf("expected the valid release from the mixed feed, got %v, %v", items, err)
	}
}
