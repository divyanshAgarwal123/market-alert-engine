package alerts

import (
	"maps"
	"math"
	"slices"
	"time"

	bolt "go.etcd.io/bbolt"
)

const historyLimit = 1200

type Candle struct {
	LastTick time.Time `json:"last_tick,omitempty"`
	Time     time.Time `json:"time"`
	Close    float64   `json:"close"`
}

type Frame struct {
	Open    Candle            `json:"open"`
	Closed  []Candle          `json:"closed,omitempty"`
	Studies map[string]*Study `json:"studies,omitempty"`
	Warmed  bool              `json:"warmed,omitempty"`
}

func (f *Frame) clone() *Frame {
	out := *f
	out.Closed = slices.Clone(f.Closed)
	out.Studies = maps.Clone(f.Studies)
	for key, study := range out.Studies {
		copy := *study
		copy.Window = slices.Clone(study.Window)
		out.Studies[key] = &copy
	}
	return &out
}

type Average struct {
	Count int     `json:"count"`
	Value float64 `json:"value"`
}

func (a *Average) step(value float64, period int, alpha float64) Number {
	if a.Count < period {
		a.Count++
		a.Value += (value - a.Value) / float64(a.Count)
	} else {
		a.Value += alpha * (value - a.Value)
	}
	return Number{a.Value, a.Count >= period}
}

type Study struct {
	Version                  int       `json:"version,omitempty"`
	Spec                     Indicator `json:"spec"`
	Result                   Number    `json:"result"`
	Window                   []float64 `json:"window,omitempty"`
	Position                 int       `json:"position,omitempty"`
	Sum, Squares, Last       float64
	Seen                     bool
	Main, Fast, Slow, Signal Average
	Gain, Loss               Average
}

func (s *Study) step(close float64) {
	period := s.Spec.Period()
	switch s.Spec.Name() {
	case "sma", "bbands":
		if len(s.Window) < period {
			s.Window = append(s.Window, close)
		} else {
			old := s.Window[s.Position]
			s.Sum -= old
			s.Squares -= old * old
			s.Window[s.Position] = close
			s.Position = (s.Position + 1) % period
		}
		s.Sum += close
		s.Squares += close * close
		if len(s.Window) == period {
			mean := s.Sum / float64(period)
			result := mean
			dev := math.Sqrt(math.Max(0, s.Squares/float64(period)-mean*mean))
			switch s.Spec.Output() {
			case "upper_band":
				result = mean + s.Spec.deviations()*dev
			case "lower_band":
				result = mean - s.Spec.deviations()*dev
			}
			s.Result = Number{result, true}
		}
	case "ema":
		s.Result = s.Main.step(close, period, 2/float64(period+1))
	case "rsi":
		if s.Seen {
			change := close - s.Last
			gain := s.Gain.step(math.Max(0, change), period, 1/float64(period))
			loss := s.Loss.step(math.Max(0, -change), period, 1/float64(period))
			if gain.Valid && loss.Valid {
				rsi := 0.0
				if total := gain.Value + loss.Value; total != 0 {
					rsi = 100 * gain.Value / total
				}
				s.Result = Number{rsi, true}
			}
		}
		s.Last, s.Seen = close, true
	case "roc":
		s.Result = Number{}
		if len(s.Window) < period {
			s.Window = append(s.Window, close)
		} else {
			old := s.Window[s.Position]
			if old != 0 {
				s.Result = Number{100 * (close/old - 1), true}
			}
			s.Window[s.Position] = close
			s.Position = (s.Position + 1) % period
		}
	case "macd":
		fast, slow, signal := s.Spec.Param("fast_period", 12), s.Spec.Param("slow_period", 26), s.Spec.Param("signal_period", 9)
		f := s.Fast.step(close, fast, 2/float64(fast+1))
		l := s.Slow.step(close, slow, 2/float64(slow+1))
		if f.Valid && l.Valid {
			line := f.Value - l.Value
			trigger := s.Signal.step(line, signal, 2/float64(signal+1))
			switch s.Spec.Output() {
			case "macd_signal":
				s.Result = trigger
			case "macd_hist":
				s.Result = Number{line - trigger.Value, trigger.Valid}
			default:
				s.Result = Number{line, true}
			}
		}
	}
}

func frameDuration(interval string) time.Duration {
	switch interval {
	case "1min":
		return time.Minute
	case "5min":
		return 5 * time.Minute
	default:
		return time.Hour
	}
}

func frameStudy(frame *Frame, key string, indicator Indicator) *Study {
	if frame.Studies == nil {
		frame.Studies = make(map[string]*Study)
	}
	// A pre-update study may carry an old implicit period or output. Rebuild it
	// from the retained closed bars before using its previous value for a crossing.
	if state := frame.Studies[key]; state != nil && (state.Version >= 1 || !indicator.needsStudyRefresh()) {
		return state
	}
	state := &Study{Spec: indicator, Version: 1}
	for _, candle := range frame.Closed {
		state.step(candle.Close)
	}
	frame.Studies[key] = state
	return state
}

func (s *State) advance(tick Tick, byFrame map[string]map[string]Indicator) (Snapshot, Snapshot) {
	before := Snapshot{Price: Number{s.Price, !s.Time.IsZero()}}
	after := Snapshot{Price: Number{*tick.Price, true}}
	s.Time, s.Price = tick.Timestamp, *tick.Price
	if len(byFrame) == 0 {
		return before, after
	}
	before.Inputs, after.Inputs = make(map[string]Number), make(map[string]Number)
	if s.Frames == nil {
		s.Frames = make(map[string]*Frame)
	}
	for interval, indicators := range byFrame {
		frame := s.Frames[interval]
		if frame == nil {
			frame = &Frame{}
			s.Frames[interval] = frame
		}
		for key, indicator := range indicators {
			before.Inputs[key] = frameStudy(frame, key, indicator).Result
		}
		for key := range frame.Studies {
			if _, ok := indicators[key]; !ok {
				delete(frame.Studies, key)
			}
		}
		sourceTime := tick.Timestamp
		if !tick.SourceTime.IsZero() {
			sourceTime = tick.SourceTime
		}
		bucket := sourceTime.UTC().Truncate(frameDuration(interval))
		if !frame.Open.Time.IsZero() && bucket.After(frame.Open.Time) {
			if len(frame.Closed) == historyLimit {
				frame.Closed = slices.Clone(frame.Closed[1:])
			}
			frame.Closed = append(frame.Closed, frame.Open)
			for _, study := range frame.Studies {
				study.step(frame.Open.Close)
			}
		}
		frame.Open = Candle{Time: bucket, Close: *tick.Price, LastTick: sourceTime}
		for key, study := range frame.Studies {
			after.Inputs[key] = study.Result
		}
	}
	return before, after
}

func (e *Engine) Warmed(symbol, interval string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	frame := e.states[symbol].Frames[interval]
	return frame != nil && frame.Warmed
}

// Warmup merges closed historical bars with bars already built from the live stream.
// A response without closed historical bars leaves the frame eligible for retry.
func (e *Engine) Warmup(symbol, interval string, candles []Candle) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	stored, exists := e.states[symbol]
	if !exists && len(e.states) >= maxSymbols {
		return ErrCapacity
	}
	state := stored.clone()
	if state.Frames == nil {
		state.Frames = make(map[string]*Frame)
	}
	frame := state.Frames[interval]
	if frame == nil {
		frame = &Frame{}
		state.Frames[interval] = frame
	}
	if frame.Warmed {
		return nil
	}
	byTime := make(map[time.Time]Candle)
	for _, candle := range candles {
		if frame.Open.Time.IsZero() || candle.Time.Before(frame.Open.Time) {
			byTime[candle.Time.UTC()] = candle
		}
	}
	if len(byTime) == 0 {
		return nil
	}
	for _, candle := range frame.Closed {
		byTime[candle.Time.UTC()] = candle
	}
	frame.Closed = slices.Collect(maps.Values(byTime))
	slices.SortFunc(frame.Closed, func(a, b Candle) int { return a.Time.Compare(b.Time) })
	if len(frame.Closed) > historyLimit {
		frame.Closed = slices.Clone(frame.Closed[len(frame.Closed)-historyLimit:])
	}
	frame.Studies = nil
	frame.Warmed = true
	if err := e.db.Update(func(tx *bolt.Tx) error {
		return putJSON(tx.Bucket(stateBucket), []byte(symbol), state)
	}); err != nil {
		return err
	}
	e.states[symbol] = state
	return nil
}

// Corrections update retained closes and derived studies without changing the
// latest quote or producing retroactive alerts. Empty intervals remain empty.
func (s *State) correctCandle(tick Tick) []candleEdit {
	var edits []candleEdit
	for interval, frame := range s.Frames {
		duration := frameDuration(interval)
		bucket := tick.SourceTime.Truncate(duration)
		changed := false
		for i := range frame.Closed {
			candle := &frame.Closed[i]
			last := candle.LastTick
			if last.IsZero() {
				last = candle.Time.Add(duration - time.Minute)
			}
			if candle.Time.Equal(bucket) && last.Truncate(time.Minute).Equal(tick.SourceTime.Truncate(time.Minute)) {
				if candle.Close == *tick.Price {
					break
				}
				edits = append(edits, candleEdit{interval, bucket, candle.Close, *tick.Price})
				candle.Close = *tick.Price
				changed = true
				break
			}
		}
		if changed {
			specs := frame.Studies
			frame.Studies = nil
			for key, study := range specs {
				frameStudy(frame, key, study.Spec)
			}
		}
	}
	return edits
}
