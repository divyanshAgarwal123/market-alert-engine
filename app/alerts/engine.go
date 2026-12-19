package alerts

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	bolt "go.etcd.io/bbolt"
)

var (
	ErrMissing  = errors.New("rule not found")
	ErrCapacity = errors.New("engine capacity reached")
	ruleBucket  = []byte("rules")
	stateBucket = []byte("symbols")
	alertBucket = []byte("alerts")
	newsBucket  = []byte("news_receipts")
)

const maxRules = 100_000
const maxSymbols = 20_000

type State struct {
	SourceTime time.Time         `json:"source_time,omitempty"`
	Time       time.Time         `json:"time"`
	Price      float64           `json:"price"`
	Active     map[string]bool   `json:"active,omitempty"`
	Frames     map[string]*Frame `json:"frames,omitempty"`
}

func (s State) clone() State {
	s.Active = maps.Clone(s.Active)
	s.Frames = maps.Clone(s.Frames)
	for interval, frame := range s.Frames {
		s.Frames[interval] = frame.clone()
	}
	return s
}

type savedRule struct {
	Created time.Time `json:"created,omitempty"`
	User    string    `json:"user"`
	Rule    Rule      `json:"rule"`
}

type indexedRule struct {
	savedRule
	signature string
}

type Engine struct {
	inspect   inspector
	db        *bolt.DB
	mu        sync.RWMutex
	rules     map[string]indexedRule
	byUser    map[string]map[string]Rule
	bySymbol  map[string]*symbolPlan
	newsRules map[string]map[string]savedRule
	states    map[string]State
	changes   chan struct{}
	ticks     atomic.Uint64
	fired     atomic.Uint64
}

func Open(path string) (*Engine, error) {
	db, err := bolt.Open(path, 0600, &bolt.Options{Timeout: 2 * time.Second})
	if err != nil {
		return nil, err
	}
	e := &Engine{
		db: db, rules: make(map[string]indexedRule), byUser: make(map[string]map[string]Rule),
		bySymbol: make(map[string]*symbolPlan), newsRules: make(map[string]map[string]savedRule), states: make(map[string]State),
		changes: make(chan struct{}, 1),
	}
	if err = db.Update(func(tx *bolt.Tx) error {
		for _, name := range [][]byte{ruleBucket, stateBucket, alertBucket, newsBucket} {
			if _, err := tx.CreateBucketIfNotExists(name); err != nil {
				return err
			}
		}
		return nil
	}); err == nil {
		err = db.View(func(tx *bolt.Tx) error {
			if err := tx.Bucket(ruleBucket).ForEach(func(_, data []byte) error {
				var rule savedRule
				if err := json.Unmarshal(data, &rule); err != nil {
					return err
				}
				// Older databases may contain mixed-interval rules. Keep them
				// visible and deletable. A backtest explains the interval conflict.
				if err := rule.Rule.Validate(); err != nil && !errors.Is(err, errMixedIntervals) {
					return err
				}
				e.index(rule)
				return nil
			}); err != nil {
				return err
			}
			return tx.Bucket(stateBucket).ForEach(func(key, data []byte) error {
				var state State
				if err := json.Unmarshal(data, &state); err != nil {
					return err
				}
				e.states[string(key)] = state
				return nil
			})
		})
	}
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return e, nil
}

func (e *Engine) Close() error { return e.db.Close() }

func (e *Engine) index(rule savedRule) {
	encoded, _ := json.Marshal(rule.Rule.Condition)
	item := indexedRule{savedRule: rule, signature: string(encoded)}
	daily := false
	rule.Rule.Condition.Operands(func(o Operand) {
		if o.Field != "" || (o.Indicator != nil && o.Indicator.Interval() == "1day") {
			daily = true
		}
	})
	e.rules[rule.Rule.ID] = item
	if e.byUser[rule.User] == nil {
		e.byUser[rule.User] = make(map[string]Rule)
	}
	e.byUser[rule.User][rule.Rule.ID] = rule.Rule
	if rule.Rule.Condition.News != nil {
		for _, sym := range rule.Rule.Symbols {
			if e.newsRules[sym] == nil {
				e.newsRules[sym] = make(map[string]savedRule)
			}
			e.newsRules[sym][rule.Rule.ID] = rule
		}
		return
	}
	if daily {
		return
	}
	for _, symbol := range rule.Rule.Symbols {
		if e.bySymbol[symbol] == nil {
			e.bySymbol[symbol] = &symbolPlan{groups: make(map[string]*conditionGroup)}
		}
		e.bySymbol[symbol].add(item)
	}
}

func putJSON(bucket *bolt.Bucket, key []byte, value any) error {
	payload, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return bucket.Put(key, payload)
}

func (e *Engine) Create(user string, rule Rule) (string, error) {
	if err := rule.Validate(); err != nil {
		return "", err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.rules) >= maxRules {
		return "", ErrCapacity
	}
	rule.ID = rand.Text()
	item := savedRule{User: user, Rule: rule, Created: time.Now().UTC()}
	if err := e.db.Update(func(tx *bolt.Tx) error {
		return putJSON(tx.Bucket(ruleBucket), []byte(rule.ID), item)
	}); err != nil {
		return "", fmt.Errorf("save rule: %w", err)
	}
	e.index(item)
	e.signal()
	return rule.ID, nil
}

func (e *Engine) signal() {
	select {
	case e.changes <- struct{}{}:
	default:
	}
}

func (e *Engine) Changes() <-chan struct{} { return e.changes }

func (e *Engine) Delete(user, id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	item, ok := e.rules[id]
	if !ok || item.User != user {
		return ErrMissing
	}
	changed := make(map[string]State)
	for _, symbol := range item.Rule.Symbols {
		if state := e.states[symbol]; state.Active[id] {
			state.Active = maps.Clone(state.Active)
			delete(state.Active, id)
			changed[symbol] = state
		}
	}
	if err := e.db.Update(func(tx *bolt.Tx) error {
		for symbol, state := range changed {
			if err := putJSON(tx.Bucket(stateBucket), []byte(symbol), state); err != nil {
				return err
			}
		}
		if b := tx.Bucket(newsBucket); b.Bucket([]byte(id)) != nil {
			if err := b.DeleteBucket([]byte(id)); err != nil {
				return err
			}
		}
		return tx.Bucket(ruleBucket).Delete([]byte(id))
	}); err != nil {
		return err
	}
	for symbol, state := range changed {
		e.states[symbol] = state
	}
	if c := e.inspect.byUser[user]; c != nil && c.rule.ID == id {
		e.inspect.remove(user)
	}
	delete(e.rules, id)
	delete(e.byUser[user], id)
	if len(e.byUser[user]) == 0 {
		delete(e.byUser, user)
	}
	for _, symbol := range item.Rule.Symbols {
		delete(e.newsRules[symbol], id)
		if len(e.newsRules[symbol]) == 0 {
			delete(e.newsRules, symbol)
		}
		if plan := e.bySymbol[symbol]; plan != nil {
			plan.remove(item)
			if len(plan.groups) == 0 {
				delete(e.bySymbol, symbol)
			}
		}
	}
	e.signal()
	return nil
}

func (e *Engine) Rules(user string) []Rule {
	e.mu.RLock()
	defer e.mu.RUnlock()
	rules := make([]Rule, 0, len(e.byUser[user]))
	for _, rule := range e.byUser[user] {
		rules = append(rules, rule)
	}
	slices.SortFunc(rules, func(a, b Rule) int { return strings.Compare(a.ID, b.ID) })
	return rules
}

func (e *Engine) Rule(user, id string) (Rule, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	rule, ok := e.byUser[user][id]
	return rule, ok
}

type Subscription struct {
	Symbol    string
	Intervals []string
}

func (e *Engine) Subscriptions() []Subscription {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]Subscription, 0, len(e.bySymbol))
	for symbol, rules := range e.bySymbol {
		if evalSymbol(symbol) {
			continue
		}
		out = append(out, Subscription{symbol, slices.Sorted(maps.Keys(rules.frames))})
	}
	slices.SortFunc(out, func(a, b Subscription) int { return strings.Compare(a.Symbol, b.Symbol) })
	return out
}

type delivery struct {
	user  string
	alert Alert
}

func detectedKey(t time.Time) []byte {
	key := make([]byte, 8)
	binary.BigEndian.PutUint64(key, uint64(t.UnixNano())^(uint64(1)<<63))
	return key
}

func (e *Engine) Alerts(user string, since time.Time) ([]Alert, error) {
	out := make([]Alert, 0)
	// The on-disk index stores signed Unix nanoseconds. Bounds outside that
	// range can match every row or no rows without converting them to keys.
	if since.After(time.Unix(0, math.MaxInt64)) {
		return out, nil
	}
	err := e.db.View(func(tx *bolt.Tx) error {
		b := tx.Bucket(alertBucket).Bucket([]byte(user))
		if b == nil {
			return nil
		}
		cursor := b.Cursor()
		key, value := cursor.First()
		if !since.Before(time.Unix(0, math.MinInt64)) {
			key, value = cursor.Seek(detectedKey(since))
		}
		for ; key != nil; key, value = cursor.Next() {
			var alert Alert
			if err := json.Unmarshal(value, &alert); err != nil {
				return err
			}
			out = append(out, alert)
		}
		return nil
	})
	return out, err
}

// Apply uses one evaluator for both evaluation ticks and the live feed.
// A batch's last ticks, armed state and alerts become durable in the same transaction.
func (e *Engine) Apply(ctx context.Context, ticks []Tick, eval bool) (int, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	times := make(map[string]time.Time)
	missing := 0
	for i, t := range ticks {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		if !symbolPattern.MatchString(t.Symbol) || t.Symbol == "EVAL:" || eval != evalSymbol(t.Symbol) {
			return 0, fmt.Errorf("ticks[%d].symbol is invalid for this input", i)
		}
		if t.Price == nil || math.IsInf(*t.Price, 0) || math.IsNaN(*t.Price) || t.Timestamp.IsZero() {
			return 0, fmt.Errorf("ticks[%d] requires a finite price and RFC 3339 timestamp", i)
		}
		prev, seen := times[t.Symbol]
		if !seen {
			state, exists := e.states[t.Symbol]
			prev = state.Time
			if !exists {
				missing++
			}
		}
		if t.Timestamp.Before(prev) && eval {
			return 0, fmt.Errorf("ticks[%d]: %s timestamp %s is before the previous tick", i, t.Symbol, t.Timestamp.UTC().Format(time.RFC3339Nano))
		}
		if !t.Timestamp.Before(prev) {
			times[t.Symbol] = t.Timestamp
		}
	}
	if len(e.states)+missing > maxSymbols {
		return 0, ErrCapacity
	}
	changed := make(map[string]State, len(times))
	var pending []delivery
	var staged observations
	if len(e.inspect.byUser) > 0 {
		staged = make(observations)
	}
	observedAt := time.Now()
	for user, c := range e.inspect.byUser {
		if !c.expires.After(observedAt) {
			e.inspect.remove(user)
		}
	}
	accepted := 0
	for _, tick := range ticks {
		state, ok := changed[tick.Symbol]
		if !ok {
			state = e.states[tick.Symbol].clone()
		}
		if tick.Timestamp.Before(state.Time) {
			continue
		}
		sourceTime := tick.Timestamp
		if !tick.SourceTime.IsZero() {
			sourceTime = tick.SourceTime
		}
		previousSource := state.SourceTime
		if previousSource.IsZero() {
			previousSource = state.Time
		}
		if !tick.SourceTime.IsZero() && sourceTime.Truncate(time.Minute).Before(previousSource.Truncate(time.Minute)) {
			edits := state.correctCandle(tick)
			if watches := e.inspect.bySymbol[tick.Symbol]; len(watches) > 0 && len(edits) > 0 {
				staged.addCorrections(watches, observedAt, tick, state, edits)
			}
		} else {
			plan := e.bySymbol[tick.Symbol]
			if watches := e.inspect.bySymbol[tick.Symbol]; len(watches) > 0 && plan != nil {
				pending = staged.recordTick(watches, observedAt, tick, sourceTime, &state, plan, pending)
			} else {
				pending = state.evaluateTick(tick, plan, pending)
			}
			state.SourceTime = sourceTime
		}
		changed[tick.Symbol] = state
		accepted++
	}
	if err := e.db.Update(func(tx *bolt.Tx) error {
		for symbol, state := range changed {
			if err := putJSON(tx.Bucket(stateBucket), []byte(symbol), state); err != nil {
				return err
			}
		}
		for _, d := range pending {
			if err := saveAlert(tx, d.user, d.alert); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return 0, fmt.Errorf("commit tick batch: %w", err)
	}
	for symbol, state := range changed {
		e.states[symbol] = state
	}
	for c, events := range staged {
		c.events = append(c.events, events...)
		if len(c.events) >= captureLimit {
			delete(e.inspect.bySymbol[c.symbol], e.rules[c.rule.ID].User)
			if len(e.inspect.bySymbol[c.symbol]) == 0 {
				delete(e.inspect.bySymbol, c.symbol)
			}
		}
	}
	e.ticks.Add(uint64(accepted))
	e.fired.Add(uint64(len(pending)))
	return accepted, nil
}

func (e *Engine) Metrics() (uint64, uint64) { return e.ticks.Load(), e.fired.Load() }
