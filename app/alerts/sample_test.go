package alerts

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"
)

func TestCrossingReplay(t *testing.T) {
	handler := API{}.Routes()
	for _, tc := range []struct {
		query  string
		status int
		fired  []int
	}{
		{"", 200, []int{2, 5}}, {"?threshold=101", 200, []int{3, 5}},
		{"?threshold=104", 200, nil}, {"?threshold=NaN", 400, nil},
	} {
		result := httptest.NewRecorder()
		handler.ServeHTTP(result, httptest.NewRequest("GET", "/demo/crossing"+tc.query, nil))
		if result.Code != tc.status {
			t.Fatalf("%s: status %d", tc.query, result.Code)
		}
		if tc.status != 200 {
			continue
		}
		var replay struct{ Steps []sampleStep }
		if err := json.Unmarshal(result.Body.Bytes(), &replay); err != nil {
			t.Fatal(err)
		}
		if len(replay.Steps) != 5 {
			t.Fatalf("got %d ticks", len(replay.Steps))
		}
		var fired []int
		seen := map[string]bool{}
		for _, s := range replay.Steps {
			if s.AlertID != "" {
				if seen[s.AlertID] {
					t.Fatal("duplicate sample alert ID")
				}
				seen[s.AlertID] = true
				fired = append(fired, s.Tick)
			}
		}
		if !slices.Equal(tc.fired, fired) {
			t.Fatalf("%s: got %v, want %v", tc.query, fired, tc.fired)
		}
	}
}
