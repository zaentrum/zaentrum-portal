package runner

import (
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

// asks is what the step ask does as it begins: what it shows, as a tell of the
// same names, and the entry that puts the question, open until its limit or 30
// days.
func (r *Run) asks(step flow.M, path string, v *values, now time.Time) (given M, ask Entry, err error) {
	given, shown, err := v.shows(step)
	if err != nil {
		return nil, Entry{}, err
	}
	limit := mostLimit
	if x, ok := step["limit"]; ok {
		if limit, err = v.duration("limit", x, mostLimit); err != nil {
			return nil, Entry{}, err
		}
	}
	until := now.Add(limit)
	return given, Entry{Kind: kindAsk, Path: path, Until: at(until), Ask: r.question(step, path, shown, until)}, nil
}

// person is what a line that waits for a person does now: late, or it waits.
func (l *Loop) person(h *holding, key string, ln *lane, a Action, now time.Time) error {
	if now.Before(a.Until) {
		h.until(a.Until)
		return nil
	}
	r := h.run
	e := r.late(r.Flow.steps[r.State.line(key).Cur.Step], a.Path)
	e.IsLate = true
	if err := l.stage(h, now, e); err != nil {
		return err
	}
	return l.ends(h, key, ln, now)
}

// askedPaths are the paths of the steps that wait for a person, none of a run
// that has ended, and never nil.
func (s *State) askedPaths() []string {
	out := []string{}
	for _, key := range s.keys() {
		if l := s.line(key); s.Ended == "" && l != nil && l.Cur != nil && l.Waits == forPerson {
			out = append(out, l.Cur.Path)
		}
	}
	return out
}

// asksPeople says that the flow has a step that asks.
func (f *Flow) asksPeople() bool {
	for _, step := range f.steps {
		if step["kind"] == "ask" {
			return true
		}
	}
	return false
}
