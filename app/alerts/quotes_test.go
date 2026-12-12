package alerts

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestQuotesOnlyIncludeOwnLiveRules(t *testing.T) {
	e, err := Open(filepath.Join(t.TempDir(), "quotes.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = e.Close() }()
	live := fixtureRule(t, `{"name":"Live","symbols":["BTC/USD","ETH/USD"],"condition":{"left":{"price":{}},"op":"gt","right":{"value":0}}}`)
	id, err := e.Create("live", live)
	if err != nil {
		t.Fatal(err)
	}
	daily := fixtureRule(t, `{"name":"Daily","symbols":["BTC/USD"],"condition":{"left":{"indicator":{"name":"rsi","interval":"1day"}},"op":"lt","right":{"value":30}}}`)
	if _, err = e.Create("daily", daily); err != nil {
		t.Fatal(err)
	}
	news := fixtureRule(t, `{"name":"News","symbols":["BTC/USD"],"condition":{"news":{}}}`)
	if _, err = e.Create("news", news); err != nil {
		t.Fatal(err)
	}
	eval := live
	eval.Symbols = []string{"EVAL:QUOTES"}
	if _, err = e.Create("live", eval); err != nil {
		t.Fatal(err)
	}
	for _, user := range []string{"daily", "news", "absent"} {
		if q := e.Quotes(user); len(q) != 0 {
			t.Fatalf("%s got quotes: %+v", user, q)
		}
	}
	q := e.Quotes("live")
	if len(q) != 2 || q[0].Symbol != "BTC/USD" || q[0].Price != nil || q[1].Symbol != "ETH/USD" {
		t.Fatalf("awaiting: %+v", q)
	}
	arrival := time.Now().UTC()
	source := arrival.Truncate(time.Minute)
	price := 101.5
	if _, err = e.Apply(context.Background(), []Tick{{Symbol: "BTC/USD", Price: &price, Timestamp: arrival, SourceTime: source}}, false); err != nil {
		t.Fatal(err)
	}
	q = e.Quotes("live")
	if q[0].Price == nil || *q[0].Price != price || !q[0].ReceivedAt.Equal(arrival) || !q[0].SourceTime.Equal(source) || q[1].Price != nil {
		t.Fatalf("quote clocks: %+v", q)
	}
	*q[0].Price = 0
	if *e.Quotes("live")[0].Price != price {
		t.Fatal("caller modified engine state")
	}
	if err = e.Delete("live", id); err != nil {
		t.Fatal(err)
	}
	if len(e.Quotes("live")) != 0 {
		t.Fatal("deleted rules retained in watchlist")
	}
}
