package alerts

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
)

type Rule struct {
	ID        string    `json:"rule_id,omitempty"`
	Name      string    `json:"name"`
	Symbols   []string  `json:"symbols"`
	Condition Condition `json:"condition"`
}

type Condition struct {
	News  *struct{}    `json:"news,omitempty"`
	All   *[]Condition `json:"all,omitempty"`
	Any   *[]Condition `json:"any,omitempty"`
	Left  *Operand     `json:"left,omitempty"`
	Op    string       `json:"op,omitempty"`
	Right *Operand     `json:"right,omitempty"`
}

type Operand struct {
	Value     *float64   `json:"value,omitempty"`
	Price     *struct{}  `json:"price,omitempty"`
	Indicator *Indicator `json:"indicator,omitempty"`
	Field     string     `json:"field,omitempty"`
	lookup    string
}

type Indicator map[string]json.RawMessage

func (i Indicator) string(name string) string {
	var value string
	_ = json.Unmarshal(i[name], &value)
	return value
}

func (i Indicator) Name() string     { return i.string("name") }
func (i Indicator) Interval() string { return i.string("interval") }

var indicatorLines = map[string][]string{
	"macd":   {"macd", "macd_signal", "macd_hist"},
	"bbands": {"upper_band", "middle_band", "lower_band"},
}

func (i Indicator) Output() string {
	if output := i.string("output"); output != "" {
		return output
	}
	// Earlier rule definitions used component for the same selector.
	if legacy := i.string("component"); legacy != "" {
		switch legacy {
		case "upper", "middle", "lower":
			return legacy + "_band"
		case "signal", "hist":
			return "macd_" + legacy
		}
		return legacy
	}
	if lines := indicatorLines[i.Name()]; len(lines) != 0 {
		return lines[0]
	}
	return i.Name()
}

func (i Indicator) Period() int {
	fallback := 9
	switch i.Name() {
	case "bbands":
		fallback = 20
	case "rsi":
		fallback = 14
	}
	return i.Param("time_period", fallback)
}

func (i Indicator) needsStudyRefresh() bool {
	switch i.Name() {
	case "bbands":
		return i["time_period"] == nil || i["output"] != nil || i["component"] == nil || i["sd"] != nil
	case "macd":
		return i["output"] != nil
	case "sma", "ema", "roc":
		return i["time_period"] == nil
	}
	return false
}

func (i Indicator) deviations() float64 {
	var sd float64
	if json.Unmarshal(i["sd"], &sd) == nil && sd > 0 {
		return sd
	}
	return 2
}

func (i Indicator) Param(name string, fallback int) int {
	var value int
	if json.Unmarshal(i[name], &value) == nil {
		return value
	}
	return fallback
}

func (i Indicator) Key() string {
	key, _ := json.Marshal(i)
	return string(key)
}

var identifier = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
var symbolPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9 ./_:@^-]{0,63}$`)

var errMixedIntervals = errors.New("condition mixes an intraday indicator with daily data; split the stream and daily conditions into separate rules")

func (r *Rule) Validate() error {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" || len(r.Name) > 240 {
		return errors.New("name must contain 1–240 bytes")
	}
	if len(r.Symbols) == 0 || len(r.Symbols) > 10000 {
		return errors.New("symbols must contain 1–10000 instrument names")
	}
	for n, symbol := range r.Symbols {
		symbol = strings.ToUpper(strings.TrimSpace(symbol))
		if !symbolPattern.MatchString(symbol) || symbol == "EVAL:" {
			return fmt.Errorf("symbols[%d] is not a valid instrument", n)
		}
		r.Symbols[n] = symbol
	}
	slices.Sort(r.Symbols)
	r.Symbols = slices.Compact(r.Symbols)
	if err := r.Condition.validate("condition"); err != nil {
		return err
	}
	var intraday, daily bool
	r.Condition.Operands(func(o Operand) {
		if o.Field != "" {
			daily = true
		}
		if o.Indicator != nil {
			if o.Indicator.Interval() == "1day" {
				daily = true
			} else {
				intraday = true
			}
		}
	})
	if intraday && daily {
		return errMixedIntervals
	}
	return nil
}

func (c Condition) validate(path string) error {
	if c.News != nil {
		if path != "condition" || c.All != nil || c.Any != nil || c.Left != nil || c.Right != nil || c.Op != "" {
			return fmt.Errorf("%s.news must be the entire condition", path)
		}
		return nil
	}
	if c.All != nil || c.Any != nil {
		if c.Left != nil || c.Right != nil || c.Op != "" || (c.All != nil && c.Any != nil) {
			return fmt.Errorf("%s must contain one group or one comparison", path)
		}
		kind, children := "all", c.All
		if c.Any != nil {
			kind, children = "any", c.Any
		}
		if len(*children) == 0 {
			return fmt.Errorf("%s.%s must contain at least one condition", path, kind)
		}
		for i, child := range *children {
			if err := child.validate(fmt.Sprintf("%s.%s[%d]", path, kind, i)); err != nil {
				return err
			}
		}
		return nil
	}
	switch c.Op {
	case "gt", "gte", "lt", "lte", "crosses_above", "crosses_below":
	default:
		return fmt.Errorf("%s.op %q is unsupported; use gt, gte, lt, lte, crosses_above or crosses_below", path, c.Op)
	}
	if err := c.Left.validate(path + ".left"); err != nil {
		return err
	}
	return c.Right.validate(path + ".right")
}

func (o *Operand) validate(path string) error {
	if o == nil {
		return fmt.Errorf("%s is required", path)
	}
	count := 0
	if o.Value != nil {
		count++
		if math.IsNaN(*o.Value) || math.IsInf(*o.Value, 0) {
			return fmt.Errorf("%s.value must be finite", path)
		}
	}
	if o.Price != nil {
		count++
	}
	if o.Field != "" {
		count++
		pieces := strings.Split(o.Field, ".")
		if len(pieces) < 2 || !identifier.MatchString(pieces[0]) || len(o.Field) > 512 {
			return fmt.Errorf("%s.field requires an endpoint and response path, such as earnings.earnings.0.eps_actual", path)
		}
	}
	if o.Indicator != nil {
		count++
		i := *o.Indicator
		if !identifier.MatchString(i.Name()) {
			return fmt.Errorf("%s.indicator.name must be a valid endpoint name", path)
		}
		switch i.Interval() {
		case "1min", "5min", "1h":
			switch i.Name() {
			case "sma", "ema", "rsi", "macd", "bbands", "roc":
			default:
				return fmt.Errorf("%s.indicator %q is unavailable on the stream; use interval 1day for API indicators", path, i.Name())
			}
		case "1day":
		default:
			return fmt.Errorf("%s.indicator.interval %q is unsupported; use 1min, 5min, 1h or 1day", path, i.Interval())
		}
		if _, present := i["output"]; present {
			output := i.string("output")
			lines := indicatorLines[i.Name()]
			switch i.Name() {
			case "sma", "ema", "rsi", "roc":
				lines = []string{i.Name()}
			}
			if !identifier.MatchString(output) || (len(lines) > 0 && !slices.Contains(lines, output)) {
				return fmt.Errorf("%s.indicator.output %q is invalid for %s; expected %v", path, output, i.Name(), lines)
			}
		}
		for _, name := range []string{"time_period", "fast_period", "slow_period", "signal_period"} {
			if _, ok := i[name]; ok {
				n := i.Param(name, 0)
				if n < 1 || n > 1000 {
					return fmt.Errorf("%s.indicator.%s must be an integer from 1 to 1000", path, name)
				}
			}
		}
		o.lookup = i.Key()
	}
	if count != 1 {
		return fmt.Errorf("%s must contain exactly one of value, price, indicator or field", path)
	}
	return nil
}

func (c Condition) Operands(visit func(Operand)) {
	switch {
	case c.News != nil:
		return
	case c.All != nil:
		for _, child := range *c.All {
			child.Operands(visit)
		}
	case c.Any != nil:
		for _, child := range *c.Any {
			child.Operands(visit)
		}
	default:
		visit(*c.Left)
		visit(*c.Right)
	}
}

type Number struct {
	Value float64 `json:"value"`
	Valid bool    `json:"valid"`
}

type Snapshot struct {
	Price  Number
	Inputs map[string]Number
}

func (o Operand) key() string {
	if o.Indicator != nil {
		if o.lookup != "" {
			return o.lookup
		}
		return o.Indicator.Key()
	}
	return o.Field
}

func (o Operand) number(s Snapshot) Number {
	switch {
	case o.Value != nil:
		return Number{*o.Value, true}
	case o.Price != nil:
		return s.Price
	default:
		return s.Inputs[o.key()]
	}
}

func (c Condition) matches(prev, curr Snapshot) bool {
	if c.All != nil {
		for _, child := range *c.All {
			if !child.matches(prev, curr) {
				return false
			}
		}
		return true
	}
	if c.Any != nil {
		for _, child := range *c.Any {
			if child.matches(prev, curr) {
				return true
			}
		}
		return false
	}
	left, right := c.Left.number(curr), c.Right.number(curr)
	if !left.Valid || !right.Valid {
		return false
	}
	switch c.Op {
	case "gt":
		return left.Value > right.Value
	case "gte":
		return left.Value >= right.Value
	case "lt":
		return left.Value < right.Value
	case "lte":
		return left.Value <= right.Value
	}
	beforeLeft, beforeRight := c.Left.number(prev), c.Right.number(prev)
	if !beforeLeft.Valid || !beforeRight.Valid {
		return false
	}
	if c.Op == "crosses_above" {
		return beforeLeft.Value <= beforeRight.Value && left.Value > right.Value
	}
	return beforeLeft.Value >= beforeRight.Value && left.Value < right.Value
}

func (c Condition) values(snapshot Snapshot) map[string]float64 {
	out := make(map[string]float64)
	if snapshot.Price.Valid {
		out["price"] = snapshot.Price.Value
	}
	c.Operands(func(o Operand) {
		if o.Value == nil && o.Price == nil {
			if v := o.number(snapshot); v.Valid {
				out[o.key()] = v.Value
			}
		}
	})
	return out
}

type Tick struct {
	SourceTime time.Time `json:"-"` // Vendor candle minute. Eval input uses Timestamp for both clocks.
	Symbol     string    `json:"symbol"`
	Price      *float64  `json:"price"`
	Timestamp  time.Time `json:"timestamp"`
}

type Alert struct {
	News        *NewsItem          `json:"news,omitempty"`
	ID          string             `json:"alert_id"`
	RuleID      string             `json:"rule_id"`
	Symbol      string             `json:"symbol"`
	TriggeredAt time.Time          `json:"triggered_at"`
	DetectedAt  time.Time          `json:"detected_at"`
	Values      map[string]float64 `json:"values"`
}

// Older RFC 3339 clients accept fractional seconds in groups of three. Retain
// sub-microsecond event precision when supplied by a producer.
func wireTime(t time.Time) string {
	layout := "2006-01-02T15:04:05.000000Z"
	if t.Nanosecond()%1000 != 0 {
		layout = "2006-01-02T15:04:05.000000000Z"
	}
	return t.UTC().Format(layout)
}

func (a Alert) MarshalJSON() ([]byte, error) {
	type plain Alert
	return json.Marshal(struct {
		plain
		Triggered string `json:"triggered_at"`
		Detected  string `json:"detected_at"`
	}{plain(a), wireTime(a.TriggeredAt), wireTime(a.DetectedAt)})
}

func evalSymbol(symbol string) bool { return strings.HasPrefix(symbol, "EVAL:") }
