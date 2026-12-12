package alerts

import (
	"crypto/rand"
	"sort"
	"time"
)

// Rules with the same predicate share one comparison per tick. Each trader
// still owns an independent arm bit, alert ID and durable alert history.
type conditionGroup struct {
	condition Condition
	users     map[string]string // rule ID to owner
}
type thresholdGroup struct {
	level float64
	group *conditionGroup
}

type symbolPlan struct {
	dirty        bool
	above, below []thresholdGroup
	generic      []*conditionGroup
	groups       map[string]*conditionGroup
	frames       map[string]map[string]Indicator
}

func (p *symbolPlan) includeIndicators(c Condition) {
	c.Operands(func(o Operand) {
		if o.Indicator == nil {
			return
		}
		interval := o.Indicator.Interval()
		if p.frames == nil {
			p.frames = make(map[string]map[string]Indicator)
		}
		if p.frames[interval] == nil {
			p.frames[interval] = make(map[string]Indicator)
		}
		p.frames[interval][o.key()] = *o.Indicator
	})
}
func (p *symbolPlan) add(r indexedRule) {
	g := p.groups[r.signature]
	if g == nil {
		g = &conditionGroup{condition: r.Rule.Condition, users: make(map[string]string)}
		p.groups[r.signature] = g
		p.dirty = true
		p.includeIndicators(g.condition)
	}
	g.users[r.Rule.ID] = r.User
}
func (p *symbolPlan) remove(r indexedRule) {
	g := p.groups[r.signature]
	if g == nil {
		return
	}
	delete(g.users, r.Rule.ID)
	if len(g.users) > 0 {
		return
	}
	delete(p.groups, r.signature)
	p.dirty = true
	p.frames = nil
	for _, remaining := range p.groups {
		p.includeIndicators(remaining.condition)
	}
}

// Plain price crossings can only fire for thresholds between two tick prices.
func (p *symbolPlan) compile() {
	p.above, p.below, p.generic = nil, nil, nil
	for _, group := range p.groups {
		c := group.condition
		if c.Left != nil && c.Right != nil && c.Left.Price != nil && c.Right.Value != nil {
			threshold := thresholdGroup{*c.Right.Value, group}
			switch c.Op {
			case "crosses_above":
				p.above = append(p.above, threshold)
				continue
			case "crosses_below":
				p.below = append(p.below, threshold)
				continue
			}
		}
		p.generic = append(p.generic, group)
	}
	for _, levels := range [][]thresholdGroup{p.above, p.below} {
		sort.Slice(levels, func(i, j int) bool { return levels[i].level < levels[j].level })
	}
	p.dirty = false
}

func appendMatches(out []delivery, p *symbolPlan, state *State, tick Tick, before, after Snapshot) []delivery {
	var active map[string]bool
	if p.dirty {
		p.compile()
	}
	match := func(g *conditionGroup) {
		if active == nil {
			active = make(map[string]bool, len(g.users))
		}
		var values map[string]float64
		for id, user := range g.users {
			active[id] = true
			if state.Active[id] {
				continue
			}
			if values == nil {
				values = g.condition.values(after)
			}
			alert := Alert{ID: rand.Text(), RuleID: id, Symbol: tick.Symbol, TriggeredAt: tick.Timestamp.UTC(), DetectedAt: time.Now().UTC().Truncate(time.Microsecond), Values: values}
			out = append(out, delivery{user, alert})
		}
	}
	for _, g := range p.generic {
		if g.condition.matches(before, after) {
			match(g)
		}
	}
	if before.Price.Valid {
		prev, curr := before.Price.Value, after.Price.Value
		var crossed []thresholdGroup
		if curr > prev {
			lo := sort.Search(len(p.above), func(i int) bool { return p.above[i].level >= prev })
			hi := sort.Search(len(p.above), func(i int) bool { return p.above[i].level >= curr })
			crossed = p.above[lo:hi]
		} else if curr < prev {
			lo := sort.Search(len(p.below), func(i int) bool { return p.below[i].level > curr })
			hi := sort.Search(len(p.below), func(i int) bool { return p.below[i].level > prev })
			crossed = p.below[lo:hi]
		}
		for _, group := range crossed {
			match(group.group)
		}
	}
	state.Active = active
	return out
}

func (state *State) evaluateTick(tick Tick, plan *symbolPlan, pending []delivery) []delivery {
	if plan == nil {
		state.Time, state.Price = tick.Timestamp, *tick.Price
		return pending
	}
	before, after := state.advance(tick, plan.frames)
	return appendMatches(pending, plan, state, tick, before, after)
}
