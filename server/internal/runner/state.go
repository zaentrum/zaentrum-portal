package runner

import (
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
	steps    map[string]flow.M
	starts   map[string]flow.M
}

// NewFlow reads a definition that is in order.
func NewFlow(d flow.Definition, commands map[string]flow.Command) *Flow {
	f := &Flow{Def: d, Commands: commands, steps: map[string]flow.M{}, starts: map[string]flow.M{}}
	for key, into := range map[string]map[string]flow.M{"steps": f.steps, "starts": f.starts} {
		list, _ := d[key].([]any)
		for _, x := range list {
			if m, ok := x.(flow.M); ok {
				id, _ := m["id"].(string)
				into[id] = m
			}
		}
	}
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
}

// What a run waits for.
const (
	forPlace  = "place"
	forClock  = "clock"
	forAction = "action"
)

// State is what a run's log comes to. Nothing in it comes from anywhere else,
// and nothing changes it but Apply.
type State struct {
	Last  int // the last entry
	Start string
	Began time.Time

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

	Next string   // the step that begins next
	Cur  *Current // the step that goes on
	Path string   // of the step that began last
	Exit Exit     // of the step that ended last

	Visits  map[string]int    // how often each step began
	Answers map[string]int    // the entry of each step's answer
	Reasons map[string]string // why each step that didn't end well didn't

	Steps    int // in all
	Straight int // since it last waited
	Kept     int64
	Progress *Progress
}

// Exit is how a step ended. Reason is there where it was failed or late.
type Exit struct{ Name, Reason string }

// Current is the step that goes on.
type Current struct {
	Step, Path string
	Entry      int       // where it began, with what it was given
	Late       time.Time // when its limit is over

	Call int // the number written last
	// Open: that call's request may have been sent, and nobody knows whether it
	// was done. Request is its entry.
	Open    bool
	Request int
	Wait    time.Duration // for the end of what it begins
	// Lost: a try of it was sent and nobody knows its answer, whatever comes of
	// the tries after it.
	Lost bool
	// Flying: it is being sent, or whoever sent it is gone.
	Flying bool
	First  time.Time // when the request was sent first
	Sent   time.Time // and last
	before time.Time // and before that

	Tries int       // made in this step
	Due   time.Time // when the next one is

	Answered bool // and what it began is waited for
}

// NewRun is a run without an entry yet.
func NewRun(id string, f *Flow, zone *time.Location) *Run {
	return &Run{ID: id, Flow: f, Zone: zone,
		State: State{Visits: map[string]int{}, Answers: map[string]int{}, Reasons: map[string]string{}}}
}

// ask has the run wait for a place, unless it has one or waits already.
func (s *State) ask(now time.Time) {
	if !s.Place && s.For != forPlace {
		s.For, s.Until, s.Asked = forPlace, time.Time{}, now
	}
}

// wait gives the run's place back while it waits for something.
func (s *State) wait(what string, until time.Time) {
	s.Place, s.For, s.Until, s.Asked = false, what, until, time.Time{}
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
	c := s.Cur
	switch e.Kind {
	case kindPlan, kindCall, kindAgain, kindAnswer, kindFollow, kindFollowed, kindDue, kindExit:
		if c == nil {
			return fmt.Errorf("run %s: entry %d, %s, belongs to no step", r.ID, e.Number, e.Kind)
		}
	}
	s.Last = e.Number
	s.Kept += e.Size
	switch e.Kind {
	case kindStart:
		s.Start, s.Began, s.Next = e.Start, e.At, e.Next
		s.ask(e.At)
	case kindPlace:
		s.Place, s.Begun, s.For, s.Asked = true, true, "", time.Time{}
	case kindStep:
		s.Cur = &Current{Step: e.Step, Path: e.Path, Entry: e.Number, Late: timeOf(e.Late)}
		s.Path, s.Next = e.Path, ""
		s.Visits[e.Step]++
		// What it answered the last time, and why it failed then, are of the
		// time before.
		delete(s.Answers, e.Step)
		delete(s.Reasons, e.Step)
		s.Steps++
		s.Straight++
		if e.Until != nil {
			s.Straight = 0
			s.wait(forClock, timeOf(e.Until))
		}
	case kindPlan:
		c.Tries++
		s.pause(c, e)
	case kindCall:
		c.Call, c.Open, c.Flying, c.Request = e.Call, true, true, e.Number
		c.First, c.Sent, c.before = e.At, e.At, time.Time{}
		c.Wait = MostFollow
		if e.Wait != "" {
			d, err := time.ParseDuration(e.Wait)
			if err != nil {
				return fmt.Errorf("run %s: entry %d waits for %q", r.ID, e.Number, e.Wait)
			}
			c.Wait = d
		}
	case kindAgain:
		c.Flying, c.before, c.Sent = true, c.Sent, e.At
		if c.First.IsZero() {
			c.First = e.At
		}
	case kindAnswer:
		c.Flying = false
		switch e.Came {
		case cameAnswered:
			c.Open, c.Answered = false, true
			s.Answers[c.Step] = e.Number
		case cameRefused, cameTooLarge:
			c.Open, c.Lost = false, false
			c.Tries++
		case cameNothing:
			c.Lost = true
			c.Tries++
		case cameSilent, cameHeld:
			// Nothing was sent this time.
			if c.before.IsZero() {
				c.First = time.Time{}
			}
			c.Sent = c.before
			if e.Came == cameSilent {
				c.Tries++
			}
		default:
			return fmt.Errorf("run %s: entry %d says %q came back", r.ID, e.Number, e.Came)
		}
		s.pause(c, e)
	case kindFollow:
		s.Straight = 0
		s.wait(forAction, timeOf(e.Until))
	case kindFollowed: // its exit is the next entry
	case kindDue:
		s.For = ""
		s.ask(e.At)
	case kindExit:
		s.Exit = Exit{e.Exit, e.Reason}
		if e.Reason != "" {
			s.Reasons[c.Step] = e.Reason
		}
		if e.Progress != nil {
			s.Progress = e.Progress
		}
		s.Cur, s.Next = nil, e.Next
		if s.For != forPlace {
			s.For = ""
			s.ask(e.At)
		}
	case kindPaused:
		s.Paused, s.Place = true, false
		if s.For == forPlace {
			s.For, s.Asked = "", time.Time{}
		}
	case kindResumed:
		// A wait goes on to the end it had.
		s.Paused = false
		if s.For == "" {
			s.ask(e.At)
		}
	case kindEnd:
		s.Ended, s.Reason, s.EndedAt = e.State, e.Reason, e.At
		s.Paused, s.Place, s.For, s.Until, s.Asked = false, false, "", time.Time{}, time.Time{}
	default:
		return fmt.Errorf("run %s: entry %d is of no kind: %q", r.ID, e.Number, e.Kind)
	}
	return nil
}

// pause waits for the next try, where the entry says when it is.
func (s *State) pause(c *Current, e Entry) {
	c.Due = timeOf(e.Until)
	if e.Until != nil {
		s.wait(forClock, c.Due)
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
			row.Until = at(s.Until)
			if s.Cur != nil && !s.Cur.Late.IsZero() && s.Cur.Late.Before(s.Until) {
				row.Until = at(s.Cur.Late)
			}
		}
	}
	return row
}
