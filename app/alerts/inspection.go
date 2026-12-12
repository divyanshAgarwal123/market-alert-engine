package alerts

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"
)

const captureLimit = 64
const maxCaptures = 32
const captureLifetime = 15 * time.Minute

type candleEdit struct {
	Interval string    `json:"interval"`
	Candle   time.Time `json:"candle"`
	From     float64   `json:"from"`
	To       float64   `json:"to"`
}
type revision struct {
	candleEdit
	Decision int    `json:"decision,omitempty"`
	Original string `json:"original,omitempty"`
	Revised  string `json:"revised,omitempty"`
}
type observation struct {
	at            time.Time
	before, after Snapshot
	active        bool
	alertID       string
	closed        map[string]time.Time
	revisions     []revision
}
type inspection struct {
	rule    Rule
	symbol  string
	expires time.Time
	events  []observation
}
type inspector struct {
	byUser   map[string]*inspection
	bySymbol map[string]map[string]*inspection
}

func (i *inspector) remove(user string) {
	c := i.byUser[user]
	if c == nil {
		return
	}
	delete(i.byUser, user)
	delete(i.bySymbol[c.symbol], user)
	if len(i.bySymbol[c.symbol]) == 0 {
		delete(i.bySymbol, c.symbol)
	}
}
func (e *Engine) startInspection(user, id, symbol string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	rule, ok := e.byUser[user][id]
	if !ok {
		return ErrMissing
	}
	if !slices.Contains(rule.Symbols, symbol) {
		return errors.New("select a symbol watched by this rule")
	}
	p := e.bySymbol[symbol]
	if p == nil || p.groups[e.rules[id].signature] == nil {
		return errors.New("select a streaming price or indicator rule")
	}
	leaves := 0
	rule.Condition.Operands(func(Operand) { leaves++ })
	if leaves > 32 {
		return errors.New("inspection supports up to 16 comparisons per rule")
	}
	now := time.Now()
	for owner, c := range e.inspect.byUser {
		if !c.expires.After(now) {
			e.inspect.remove(owner)
		}
	}
	if e.inspect.byUser[user] == nil && len(e.inspect.byUser) >= maxCaptures {
		return ErrCapacity
	}
	e.inspect.remove(user)
	if e.inspect.byUser == nil {
		e.inspect.byUser = make(map[string]*inspection)
		e.inspect.bySymbol = make(map[string]map[string]*inspection)
	}
	c := &inspection{rule: rule, symbol: symbol, expires: now.Add(captureLifetime)}
	e.inspect.byUser[user] = c
	if e.inspect.bySymbol[symbol] == nil {
		e.inspect.bySymbol[symbol] = make(map[string]*inspection)
	}
	e.inspect.bySymbol[symbol][user] = c
	return nil
}
func snapshotFor(c Condition, s Snapshot) Snapshot {
	out := Snapshot{Price: s.Price, Inputs: make(map[string]Number)}
	c.Operands(func(o Operand) {
		if o.Indicator != nil {
			out.Inputs[o.key()] = o.number(s)
		}
	})
	return out
}

// Observations remain staged until the same database transaction as their alerts commits.
type observations map[*inspection][]observation

func (staged observations) available(c *inspection, now time.Time) bool {
	return now.Before(c.expires) && len(c.events)+len(staged[c]) < captureLimit
}
func (staged observations) addDecisions(watches map[string]*inspection, now time.Time, tick Tick, prior map[string]bool, before, after Snapshot, closed map[string]time.Time, deliveries []delivery) {
	for _, c := range watches {
		if !staged.available(c, now) {
			continue
		}
		o := observation{at: tick.Timestamp, before: snapshotFor(c.rule.Condition, before), after: snapshotFor(c.rule.Condition, after), active: prior[c.rule.ID], closed: closed}
		for _, d := range deliveries {
			if d.alert.RuleID == c.rule.ID {
				o.alertID = d.alert.ID
				break
			}
		}
		staged[c] = append(staged[c], o)
	}
}
func (staged observations) addCorrections(watches map[string]*inspection, now time.Time, tick Tick, state State, edits []candleEdit) {
	for _, c := range watches {
		if !staged.available(c, now) {
			continue
		}
		prior := slices.Concat(c.events, staged[c])
		obs := observation{at: tick.Timestamp}
		for _, edit := range edits {
			inputs := make(map[string]Indicator)
			c.rule.Condition.Operands(func(o Operand) {
				if o.Indicator != nil && o.Indicator.Interval() == edit.Interval {
					inputs[o.key()] = *o.Indicator
				}
			})
			if len(inputs) == 0 {
				continue
			}
			rev := revision{candleEdit: edit}
			// Only attribute an effect to the tick that actually sealed this bar.
			for j, old := range prior {
				if !old.closed[edit.Interval].Equal(edit.Candle) {
					continue
				}
				revised := old.after
				revised.Inputs = maps.Clone(old.after.Inputs)
				for key, indicator := range inputs {
					study := Study{Spec: indicator}
					for _, bar := range state.Frames[edit.Interval].Closed {
						if bar.Time.After(edit.Candle) {
							break
						}
						study.step(bar.Close)
					}
					revised.Inputs[key] = study.Result
				}
				rev.Decision = j + 1
				rev.Original = outcome(c.rule.Condition.matches(old.before, old.after), old.active)
				rev.Revised = outcome(c.rule.Condition.matches(old.before, revised), old.active)
				break
			}
			obs.revisions = append(obs.revisions, rev)
		}
		if len(obs.revisions) > 0 {
			staged[c] = append(staged[c], obs)
		}
	}
}
func outcome(matches, active bool) string {
	if !matches {
		return "blocked"
	}
	if active {
		return "already active"
	}
	return "fired"
}

type comparison struct {
	Path       string    `json:"path"`
	Group      string    `json:"group,omitempty"`
	Condition  Condition `json:"condition"`
	Left       *float64  `json:"left"`
	Right      *float64  `json:"right"`
	PriorLeft  *float64  `json:"prior_left"`
	PriorRight *float64  `json:"prior_right"`
	Status     string    `json:"status"`
}

func numberPtr(n Number) *float64 {
	if !n.Valid {
		return nil
	}
	return &n.Value
}

type decision struct {
	At          time.Time    `json:"at"`
	Price       *float64     `json:"price,omitempty"`
	Result      string       `json:"result"`
	AlertID     string       `json:"alert_id,omitempty"`
	Clauses     []comparison `json:"clauses,omitempty"`
	Alternative string       `json:"alternative,omitempty"`
	Revisions   []revision   `json:"revisions,omitempty"`
}
type inspectionView struct {
	Rule    Rule       `json:"rule"`
	Symbol  string     `json:"symbol"`
	Expires time.Time  `json:"expires"`
	Limit   int        `json:"limit"`
	Events  []decision `json:"events"`
}

func walkComparison(c Condition, path, group string, visit func(Condition, string, string) Condition) Condition {
	children, join := c.All, "AND"
	if c.Any != nil {
		children, join = c.Any, "OR"
	}
	if children == nil {
		return visit(c, path, group)
	}
	out := make([]Condition, len(*children))
	for i, child := range *children {
		childPath := path + "." + strconv.Itoa(i+1)
		out[i] = walkComparison(child, childPath, join, visit)
	}
	if c.All != nil {
		c.All = &out
	} else {
		c.Any = &out
	}
	return c
}
func details(c Condition, previous, current Snapshot) []comparison {
	var clauses []comparison
	walkComparison(c, "1", "", func(leaf Condition, path, group string) Condition {
		item := comparison{Path: path, Group: group, Condition: leaf, Left: numberPtr(leaf.Left.number(current)), Right: numberPtr(leaf.Right.number(current)), PriorLeft: numberPtr(leaf.Left.number(previous)), PriorRight: numberPtr(leaf.Right.number(previous)), Status: "failed"}
		crossing := leaf.Op == "crosses_above" || leaf.Op == "crosses_below"
		if item.Left == nil || item.Right == nil || (crossing && (item.PriorLeft == nil || item.PriorRight == nil)) {
			item.Status = "waiting"
		} else if leaf.matches(previous, current) {
			item.Status = "passed"
		}
		clauses = append(clauses, item)
		return leaf
	})
	return clauses
}
func (c inspection) view(path string, value *float64) (inspectionView, error) {
	out := inspectionView{Rule: c.rule, Symbol: c.symbol, Expires: c.expires, Limit: captureLimit, Events: make([]decision, 0, len(c.events))}
	var edited Condition
	if value != nil {
		found := false
		edited = walkComparison(c.rule.Condition, "1", "", func(leaf Condition, p, _ string) Condition {
			if p == path && leaf.Right.Value != nil {
				leaf.Right = &Operand{Value: value}
				found = true
			}
			return leaf
		})
		if !found {
			return out, errors.New("choose a comparison with a numeric right-hand threshold")
		}
	}
	var active, started bool
	for _, o := range c.events {
		d := decision{At: o.at}
		if len(o.revisions) > 0 {
			d.Result = "correction"
			d.Revisions = o.revisions
			out.Events = append(out.Events, d)
			continue
		}
		d.Price = numberPtr(o.after.Price)
		d.AlertID = o.alertID
		d.Result = outcome(c.rule.Condition.matches(o.before, o.after), o.active)
		d.Clauses = details(c.rule.Condition, o.before, o.after)
		if value != nil {
			if !started {
				active = o.active
				started = true
			}
			match := edited.matches(o.before, o.after)
			d.Alternative = outcome(match, active)
			active = match
		}
		out.Events = append(out.Events, d)
	}
	return out, nil
}

func (staged observations) recordTick(watches map[string]*inspection, observedAt time.Time, tick Tick, sourceTime time.Time, state *State, plan *symbolPlan, pending []delivery) []delivery {
	closes := make(map[string]time.Time)
	for interval := range plan.frames {
		f := state.Frames[interval]
		if f != nil && !f.Open.Time.IsZero() && sourceTime.Truncate(frameDuration(interval)).After(f.Open.Time) {
			closes[interval] = f.Open.Time
		}
	}
	prior := state.Active
	before, after := state.advance(tick, plan.frames)
	start := len(pending)
	pending = appendMatches(pending, plan, state, tick, before, after)
	staged.addDecisions(watches, observedAt, tick, prior, before, after, closes, pending[start:])
	return pending
}
