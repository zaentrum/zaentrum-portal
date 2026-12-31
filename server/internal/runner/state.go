package runner

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Flow is what a run runs, read once: the version's definition, and what its
// commands declared as it was approved.
type Flow struct {
	Def      flow.Definition
	Commands map[string]flow.Command
	steps    map[string]flow.M // those in frames too
	starts   map[string]flow.M
	spots    map[string]spot
	inside   map[string][]string // the steps in each frame, however deep
	order    []string            // every step, as they are written
	strays   map[string]bool     // flow.Strays of a step's input, asked once
	kept     flow.Kept           // what the run has from an older one, as its start says
}

// NewFlow reads a definition that is in order.
func NewFlow(d flow.Definition, commands map[string]flow.Command) *Flow {
	f := &Flow{Def: d, Commands: commands, steps: map[string]flow.M{}, starts: map[string]flow.M{},
		spots: map[string]spot{}, inside: map[string][]string{}, strays: map[string]bool{}}
	list, _ := d["starts"].([]any)
	for _, x := range list {
		if m, ok := x.(flow.M); ok {
			id, _ := m["id"].(string)
			f.starts[id] = m
		}
	}
	f.order = f.lay(d["steps"], spot{})
	return f
}

// AtOnce is how many runs of the automation go on at once.
func (f *Flow) AtOnce() int {
	runs, _ := f.Def["runs"].(flow.M)
	if n, ok := runs["at-once"].(float64); ok {
		return int(n)
	}
	return 1
}

// Run is one run: what it runs, and where it stands by its log.
type Run struct {
	ID         string
	Automation string
	Version    int
	Approval   int64 // the one it began with
	Flow       *Flow
	Zone       *time.Location
	State      State
	Outer      string // the run it is inside, "" for none

	// Values reads the values of ended items, by their entries, which come to
	// size bytes. Without it they are loaded one by one.
	Values func(entries []int, size int64, fn func(entry int, text string)) error
	// fixed is what the progress of each frame that goes on names outside it.
	fixed map[string]map[string]json.RawMessage
	// test is set of a test of the flow (trial.go), nil of a run.
	test *trial
}

// What a run waits for.
const (
	forPlace  = "place"
	forClock  = "clock"
	forAction = "action"
	forFact   = "fact"
	forPerson = "person"
	forFlow   = "flow"
)

// State is what a run's log comes to. Nothing in it comes from anywhere else,
// and nothing changes it but Apply.
type State struct {
	Last  int       // the last entry
	At    time.Time // and its time
	Start string
	Began time.Time
	// Fact is the fact that began it, nil where none did.
	Fact *FactRef

	// How it ended: done, failed or stopped; "" while it goes on.
	Ended   string
	Reason  string
	EndedAt time.Time

	Paused bool
	Begun  bool // it had a place once
	Place  bool // it has one
	For    string
	Until  time.Time
	Asked  time.Time // since when it waits for a place

	Line        // of the steps on the top level
	Path string // of the step that began last

	// The items and the branches that go on, by their keys, and these in the
	// order they began.
	Lines map[string]*Line
	Open  []string

	Steps    int // in all
	Kept     int64
	Progress *Progress
	Changed  bool // a step found its command changed: the run ends by that
	// NotCalled is how many paths of a test ended as nothing was called.
	NotCalled int
}

// Exit is how a step ended. Reason is there where it was failed or late.
type Exit struct{ Name, Reason string }

// Current is the step that goes on.
type Current struct {
	Step  string    `json:"step"`
	Path  string    `json:"path"`
	Entry int       `json:"entry"`         // where it began, with what it was given
	Late  time.Time `json:"late,omitzero"` // when its limit is over

	Call int `json:"call,omitzero"` // the number written last
	// Open: that call's request may have been sent, and nobody knows whether it
	// was done. Request is its entry.
	Open    bool          `json:"open,omitzero"`
	Request int           `json:"request,omitzero"`
	Wait    time.Duration `json:"wait,omitzero"` // for the end of what it begins
	// Lost: a try of it was sent and nobody knows its answer, whatever comes of
	// the tries after it. Doubt: the same of the call written last, also once
	// its step has ended.
	Lost  bool `json:"lost,omitzero"`
	Doubt bool `json:"doubt,omitzero"`
	// Nothing: that call sends nothing, whenever it is made. Nobody can doubt it.
	Nothing bool `json:"nothing,omitzero"`
	// Flying: it is being sent, or whoever sent it is gone.
	Flying bool      `json:"-"`
	First  time.Time `json:"first,omitzero"` // when the request was sent first
	Sent   time.Time `json:"sent,omitzero"`  // and last
	before time.Time // and before that

	Tries int       `json:"tries,omitzero"` // made in this step
	Due   time.Time `json:"-"`              // when the next one is
	// Said is why the last try that was refused was, a plan's too.
	Said string `json:"-"`

	Answered bool `json:"answered,omitzero"` // and what it began is waited for

	// Inner is the run of another automation the step waits for, "" while there
	// is none. It is Open then.
	Inner string `json:"-"`
	Given bool   `json:"given,omitzero"` // the step was given something

	Frame *Frame `json:"frame,omitzero"` // of a step that is one

	// Of a script: what it asked for, in that order. The last one is under way
	// where it has no answer yet (wanted), and what is said above of a call and its
	// tries is of that one alone, but for the number.
	Wants []Want `json:"wants,omitzero"`

	// Of a step that goes on from an older run. Limit is how long it has from
	// then. From is the call it repeats, as that was made first, until it makes
	// one of its own. Again is the inner run it runs again in place of a new one.
	Limit time.Duration `json:"limit,omitzero"`
	From  *Origin       `json:"from,omitzero"`
	Again *InnerAgain   `json:"again,omitzero"`
}

// NewRun is a run without an entry yet.
func NewRun(id string, f *Flow, zone *time.Location) *Run {
	return &Run{ID: id, Flow: f, Zone: zone,
		State: State{Line: Line{Visits: map[string]int{}, Answers: map[string]int{}, Reasons: map[string]string{}}}}
}

func timeOf(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return clock(*t)
}

// Apply takes the next entry of the log.
func (r *Run) Apply(e Entry) error {
	s := &r.State
	if e.Number != s.Last+1 {
		return fmt.Errorf("run %s: entry %d follows %d", r.ID, e.Number, s.Last)
	}
	if s.Ended != "" {
		return fmt.Errorf("run %s: entry %d after its end", r.ID, e.Number)
	}
	var l *Line
	var c *Current
	var id string
	switch e.Kind {
	case kindStep:
		var key string
		var err error
		key, id = r.Flow.place(e.Path)
		if l = s.line(key); l == nil {
			if l, err = r.opened(key); err != nil {
				return fmt.Errorf("run %s: entry %d: %w", r.ID, e.Number, err)
			}
		}
		if l.Cur != nil {
			return fmt.Errorf("run %s: entry %d begins a step beside %s", r.ID, e.Number, l.Cur.Path)
		}
	case kindPlan, kindCall, kindAgain, kindAnswer, kindFollow, kindFollowed, kindDue, kindExit, kindAwait, kindMet, kindAsk, kindAnswered,
		kindWants, kindGave, kindRuns, kindRan, kindTaken:
		key, _ := r.Flow.place(e.Path)
		if l = s.line(key); l != nil {
			c = l.Cur
		}
		if c == nil || c.Path != e.Path {
			return fmt.Errorf("run %s: entry %d, %s, belongs to no step", r.ID, e.Number, e.Kind)
		}
		if e.Kind == kindExit && c.goesOnInside() {
			return fmt.Errorf("run %s: entry %d ends %s, in which something goes on", r.ID, e.Number, e.Path)
		}
	}
	s.Last, s.At = e.Number, e.At
	s.Kept += e.Size
	switch e.Kind {
	case kindStart:
		s.Start, s.Began, s.Next, s.Fact, r.Flow.kept = e.Start, e.At, e.Next, e.Fact, e.Holds
	case kindKept, kindHeld: // which From counts on
	case kindFrom:
		if e.Stands == nil || s.Begun || s.Steps > 0 {
			return fmt.Errorf("run %s: entry %d says where no run stands", r.ID, e.Number)
		}
		s.Line, s.Path, s.Progress = e.Stands.Line, e.Stands.Path, e.Stands.Progress
		s.Line.goesOnFrom(e.At)
	case kindBack:
		if err := r.back(e); err != nil {
			return fmt.Errorf("run %s: entry %d: %w", r.ID, e.Number, err)
		}
	case kindPlace:
		s.Place, s.Begun, s.For, s.Asked = true, true, "", time.Time{}
	case kindStep:
		l.Cur = &Current{Step: id, Path: e.Path, Entry: e.Number, Late: timeOf(e.Late), Given: e.Size > 0}
		if e.AtOnce > 0 {
			l.Cur.Frame = &Frame{Of: e.Of, Do: e.Do, AtOnce: e.AtOnce}
		}
		s.Path, l.Next = e.Path, ""
		if l.Visits == nil {
			l.Visits = map[string]int{}
		}
		l.Visits[id]++
		// What it answered the last time, and why it failed then, are of the
		// time before.
		l.begins(r.Flow, id)
		s.Steps++
		l.Straight++
		if l.Prior = l.Last; r.Flow.acts(id) {
			l.Last = e.At
		}
		if l.Before = l.Waited[id]; r.Flow.steps[id]["kind"] == "wait" {
			l.waitBegan(id, e.At)
		}
		if e.Until != nil {
			r.waited(l)
			l.Waits, l.Till = forClock, timeOf(e.Until)
		}
	case kindWants:
		if r.Flow.Kind(c.Step) != "script" || c.wanted() != nil {
			return fmt.Errorf("run %s: entry %d asks for something in %s", r.ID, e.Number, e.Path)
		}
		c.asks(e)
		// Each counts as a step.
		s.Steps++
		l.Straight++
	case kindGave:
		l.answered(c.Step, e.Number)
	case kindPlan:
		if e.Came == cameAnswered {
			if c.wanted() == nil {
				return fmt.Errorf("run %s: entry %d is a plan nobody asked for", r.ID, e.Number)
			}
			c.got(e)
			break
		}
		c.Tries++
		if e.Came == cameRefused {
			c.Said = saidBy(e.Code)
		}
		l.pause(e)
	case kindCall:
		if e.Unsent {
			c.Call = e.Call // and nothing is under way
			break
		}
		l.Waits = ""
		c.Call, c.Open, c.Flying, c.Request, c.Nothing, c.Doubt, c.From = e.Call, true, true, e.Number, e.Nothing, !e.Nothing, nil
		c.First, c.Sent, c.before = e.At, e.At, time.Time{}
		c.Wait = MostFollow
		if w := c.wanted(); w != nil {
			w.Nothing = e.Nothing
		}
		if e.Wait != "" {
			d, err := time.ParseDuration(e.Wait)
			if err != nil {
				return fmt.Errorf("run %s: entry %d waits for %q", r.ID, e.Number, e.Wait)
			}
			c.Wait = d
		}
	case kindAgain:
		l.Waits = ""
		c.Flying, c.before, c.Sent, c.Doubt = true, c.Sent, e.At, !c.Nothing
		if c.First.IsZero() {
			c.First = e.At
		}
	case kindAnswer:
		c.Flying = false
		switch e.Came {
		case cameAnswered:
			if c.Open, c.Doubt = false, false; c.wanted() != nil {
				c.got(e)
				break
			}
			c.Answered = true
			l.answered(c.Step, e.Number)
		case cameRefused, cameTooLarge:
			// A refusal says nothing of the try before, which may have been done.
			c.Doubt = c.Lost && e.Came == cameRefused && saidBy(e.Code) != selectionChanged
			c.Open, c.Lost = false, false
			c.Tries++
			c.Said = saidBy(e.Code)
		case cameNothing:
			c.Lost = true
			c.Tries++
		case cameSilent, cameHeld:
			// Nothing was sent this time.
			if c.before.IsZero() {
				c.First = time.Time{}
			}
			c.Sent, c.Doubt = c.before, !c.before.IsZero() && !c.Nothing
			if e.Came == cameSilent {
				c.Tries++
			}
		default:
			return fmt.Errorf("run %s: entry %d says %q came back", r.ID, e.Number, e.Came)
		}
		l.pause(e)
	case kindFollow:
		r.waited(l)
		l.Waits, l.Till = forAction, timeOf(e.Until)
	case kindFollowed: // its exit is the next entry
	case kindDue:
		l.Waits = ""
	case kindAwait:
		r.waited(l)
		l.Waits, l.Till = forFact, timeOf(e.Until)
	case kindMet:
		if e.Fact == nil {
			return fmt.Errorf("run %s: entry %d names no fact", r.ID, e.Number)
		}
		l.answered(c.Step, e.Number)
		l.Met = append(l.Met, e.Fact.Number)
		l.Waits = ""
	case kindAsk:
		r.waited(l)
		l.Waits, l.Till = forPerson, timeOf(e.Until)
	case kindAnswered:
		l.answered(c.Step, e.Number)
		l.Waits = ""
	case kindRuns:
		if r.Flow.Kind(c.Step) != "flow" || c.Inner != "" || e.Inner == "" {
			return fmt.Errorf("run %s: entry %d begins a run in %s", r.ID, e.Number, e.Path)
		}
		r.waited(l)
		// It ends when that does, or by the step's own limit.
		l.Waits, l.Till = forFlow, time.Time{}
		c.Call, c.Inner, c.Open, c.First, c.Again = e.Call, e.Inner, true, e.At, nil
	case kindRan:
		if e.Inner != c.Inner {
			return fmt.Errorf("run %s: entry %d ends the run %q, and %q is waited for", r.ID, e.Number, e.Inner, c.Inner)
		}
		if e.Inner != "" {
			l.answered(c.Step, e.Number)
		}
		c.Inner, c.Open, c.First = "", false, time.Time{}
		c.Tries++
		if c.Said = e.Reason; c.Said == "" {
			c.Said = refused // it ended well, or the exit is the next entry
		}
		l.Waits = ""
		l.pause(e)
	case kindTaken:
		switch {
		case e.Size == 0: // it ends without an answer
		case c.wanted() != nil:
			c.got(e)
		default:
			l.answered(c.Step, e.Number)
		}
	case kindExit:
		if e.NotCalled {
			l.Left = true
			s.NotCalled++
		}
		l.Exit = Exit{e.Exit, e.Reason}
		l.takes(e)
		if e.Reason != "" {
			l.failed(c.Step, e.Reason)
		}
		if e.Progress != nil {
			s.Progress = e.Progress
		}
		s.Changed = s.Changed || r.Flow.changed(c.Step, e.Reason)
		l.Cur, l.Next, l.Waits = nil, e.Next, ""
		if e.Reason != "" && e.Next == "" {
			r.fell(l, e.Reason)
		}
		delete(r.fixed, e.Path)
	case kindItem:
		if err := r.endedLine(e); err != nil {
			return err
		}
	case kindPaused:
		s.Paused, s.Place = true, false
		if s.For == forPlace {
			s.For, s.Asked = "", time.Time{}
		}
	case kindResumed:
		// A wait goes on to the end it had.
		s.Paused = false
	case kindEnd:
		s.Ended, s.Reason, s.EndedAt = e.State, e.Reason, e.At
		s.Paused, s.Place, s.For, s.Until, s.Asked = false, false, "", time.Time{}, time.Time{}
	default:
		return fmt.Errorf("run %s: entry %d is of no kind: %q", r.ID, e.Number, e.Kind)
	}
	r.settle(e.At)
	return nil
}

// saidBy is the reason of a refusal by its code.
func saidBy(code string) string {
	if code == selectionChanged { // only said of a call that was never begun
		return selectionChanged
	}
	return refused
}

// pause waits for the next try, where the entry says when it is.
func (l *Line) pause(e Entry) {
	l.Cur.Due = timeOf(e.Until)
	if e.Until != nil {
		l.Waits, l.Till = forClock, l.Cur.Due
	}
}

// Row is what stands beside the log, to find the run and to show it.
func (s *State) Row() store.RunRow {
	row := store.RunRow{State: "running", Step: s.Path, Begun: s.Begun, Place: s.Place}
	if s.Progress != nil {
		row.Progress = written(s.Progress)
	}
	switch {
	case s.Ended != "":
		row.State, row.Reason, row.EndedAt = s.Ended, s.Reason, at(s.EndedAt)
	case s.Paused:
		row.State = "paused"
	case s.For != "":
		row.State, row.WaitsFor = "waiting", s.For
		if s.For == forPlace {
			row.AskedAt = at(s.Asked)
		} else {
			if until := s.first().goesOn(); !until.IsZero() {
				row.Until = at(until)
			}
		}
	}
	return row
}
