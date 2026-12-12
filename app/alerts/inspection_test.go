package alerts

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestInspectionUsesCommittedDecisions(t *testing.T) {
	e, err := Open(filepath.Join(t.TempDir(), "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close() }()
	rule := exampleInspection().rule
	rule.ID = ""
	id, err := e.Create("one", rule)
	if err != nil {
		t.Fatal(err)
	}
	sym := rule.Symbols[0]
	if e.startInspection("other", id, sym) == nil {
		t.Fatal("foreign rule inspected")
	}
	if err = e.startInspection("one", id, sym); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Minute)
	var ticks []Tick
	for i, price := range []float64{98, 100, 99, 101, 96, 95, 101} {
		ticks = append(ticks, Tick{Symbol: sym, Price: &price, Timestamp: now.Add(time.Minute * time.Duration(i))})
	}
	if _, err = e.Apply(context.Background(), append(ticks, ticks[0]), true); err == nil {
		t.Fatal("backward batch accepted")
	}
	c := e.inspect.byUser["one"]
	if len(c.events) != 0 {
		t.Fatal("rejected batch left trace")
	}
	if _, err = e.Apply(context.Background(), ticks, true); err != nil {
		t.Fatal(err)
	}
	threshold := 70.
	v, err := c.view("1.2", &threshold)
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Events) != 7 || v.Events[0].Clauses[1].Status != "waiting" || v.Events[3].Result != "blocked" || v.Events[3].Alternative != "fired" || v.Events[6].Result != "fired" {
		t.Fatalf("unexpected trace: %+v", v.Events)
	}
	inbox, err := e.Alerts("one", time.Time{})
	if err != nil || len(inbox) != 1 || inbox[0].ID != v.Events[6].AlertID {
		t.Fatal("trace and inbox disagree")
	}
	if _, err = c.view("2.9", &threshold); err == nil {
		t.Fatal("bad leaf path accepted")
	}
	for i := 0; i < 100; i++ {
		ticks = append(ticks, Tick{Symbol: sym, Price: ticks[6].Price, Timestamp: now.Add(time.Hour * 2)})
	}
	if _, err = e.Apply(context.Background(), ticks[7:], true); err != nil {
		t.Fatal(err)
	}
	if len(c.events) != captureLimit || len(e.inspect.bySymbol[sym]) != 0 {
		t.Fatal("capture did not stop at limit")
	}
	if err = e.Delete("one", id); err != nil || e.inspect.byUser["one"] != nil {
		t.Fatal("deleted rule retained capture")
	}
}

func TestInspectionCorrectionPreservesOriginal(t *testing.T) {
	example := exampleInspection()
	v, err := example.view("", nil)
	if err != nil {
		t.Fatal(err)
	}
	r := v.Events[7].Revisions
	if len(r) != 1 || r[0].From != 99 || r[0].To != 96 || r[0].Decision != 4 || r[0].Original != "blocked" || r[0].Revised != "fired" {
		t.Fatalf("wrong correction attribution: %+v", r)
	}
	if v.Events[3].AlertID != "" || v.Events[3].Result != "blocked" || v.Events[6].AlertID == "" {
		t.Fatal("original decisions changed")
	}
}
