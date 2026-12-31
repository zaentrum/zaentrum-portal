package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The step that runs another automation (the kind flow, R.C48). The inner run is
// a run of its own: its own log, its own approval and its own place. It is begun
// in the change that writes its id into the log of the outer one, so a process
// that dies leaves both or neither, and one try of one step has one inner run.
//
// The outer run holds no place while it waits. How the inner one ended is read
// from its row, by whoever holds the outer one, and stands in the log before
// anything else is done. What ends the outer run or its step before that stops
// the inner one in the same write, and the ones inside that.

// ByFlow is the kind of a start another automation makes.
const ByFlow = "flow"

// MostDeep is how many runs stand inside each other at most, the outermost
// counted.
const MostDeep = 5

// Around says inside which run another begins.
type Around struct {
	Run, Path string
	Try       int // which of the step's, from 1
	Depth     int // of the one that begins
	ByFailure bool
}

// goOnFlow is what a step that runs another automation does now.
func (r *Run) goOnFlow(l *Line, step flow.M, now time.Time, load Load) (Action, error) {
	c := l.Cur
	late := !c.Late.IsZero() && !now.Before(c.Late)
	switch {
	case c.Inner != "":
		// Also where one failed beside it: it is waited for as a call is.
		return Action{Do: Inner, Until: c.Late, Path: c.Path}, nil
	case r.drops(l):
		if c.Said != "" {
			return write(r.failed(step, c.Path, c.Said, "")), nil
		}
		return r.leaves(l, load)
	case late:
		return write(r.late(step, c.Path)), nil
	case now.Before(c.Due):
		until := c.Due
		if !c.Late.IsZero() && c.Late.Before(until) {
			until = c.Late
		}
		return Action{Do: Wait, Until: until}, nil
	case l.Waits == forClock:
		return write(Entry{Kind: kindDue, Path: c.Path}), nil
	case !r.State.Place:
		return Action{Do: AskPlace, Until: c.Late}, nil
	}
	name, _ := step["flow"].(string)
	a := Action{Do: Enter, Command: name, Path: c.Path, Number: c.Call + 1, With: "{}", Late: c.Late, Again: c.Again}
	var err error
	if c.Given {
		a.With, err = load(c.Entry, partGiven)
	}
	return a, err
}

// notBegun is written where the inner run was not begun, for a reason that
// another try may find gone, or for good.
func (r *Run) notBegun(l *Line, reason, field string, now time.Time) []Entry {
	return r.notDone(l, Entry{Kind: kindRan, Path: l.Cur.Path, Reason: reason, Field: field}, reason, reason == refused, now)
}

// notDone is how a try of the step ends that did not come to a good end: with a
// pause before the next, or with the step's exit.
func (r *Run) notDone(l *Line, e Entry, reason string, more bool, now time.Time) []Entry {
	c := l.Cur
	step := r.Flow.steps[c.Step]
	pause, again := tryAgain(step, c.Tries+1, false)
	switch {
	case !more || !again:
		return []Entry{e, r.failed(step, c.Path, reason, e.Field)}
	case !c.Late.IsZero() && !now.Before(c.Late):
		return []Entry{e, r.late(step, c.Path)}
	}
	e.Until = at(now.Add(pause))
	return []Entry{e}
}

// innerAnswer is what the step answers: which run it was, and how it ended.
func innerAnswer(id, state string) string {
	answer := M{"run": id}
	if state != "" {
		answer["state"] = state
	}
	return written(answer)
}

// innerEnded is what is written as the inner run has ended, or is gone, which
// says nothing of how it did. One that failed is tried again as the step says,
// with a run of its own; one that was ended from outside is not.
func (r *Run) innerEnded(l *Line, end store.RunEnd, now time.Time, load Load) ([]Entry, error) {
	c := l.Cur
	e := Entry{Kind: kindRan, Path: c.Path, Call: c.Call, Inner: c.Inner, State: end.State, Reason: end.Reason}
	e.keep(map[string]string{partAnswer: innerAnswer(c.Inner, end.State)})
	switch end.State {
	case "done":
		v := r.values(l, load)
		v.own, v.ownText = c.Step, e.Texts[partAnswer]
		exit, err := r.ended(r.Flow.steps[c.Step], c.Path, v)
		return []Entry{e, exit}, err
	case "failed":
		reason := end.Reason
		if reason == "" {
			reason = refused
		}
		return r.notDone(l, e, reason, true, now), nil
	}
	return r.notDone(l, e, refused, false, now), nil
}

// innerLate ends a step whose limit is over: the inner run is stopped with that.
func (r *Run) innerLate(l *Line) []Entry {
	c := l.Cur
	e := Entry{Kind: kindRan, Path: c.Path, Call: c.Call, Inner: c.Inner, State: "stopped", Reason: outerEnded, Stops: true}
	e.keep(map[string]string{partAnswer: innerAnswer(c.Inner, e.State)})
	return []Entry{e, r.late(r.Flow.steps[c.Step], c.Path)}
}

// runsOthers says that the flow has a step that runs another automation.
func (f *Flow) runsOthers() bool {
	for _, step := range f.steps {
		if step["kind"] == "flow" {
			return true
		}
	}
	return false
}

// ─── beside the run ──────────────────────────────────────────────────────────

// enter reads what the commands declare now beside the run's goroutine, as that
// may wait for a service, and begins the inner run then.
func (l *Loop) enter(h *holding, key string, ln *lane, a Action) {
	on := ln.turn.in(h.light)
	l.beside(h, key, ln, on, func() (func() error, error) {
		ctx, cancel := context.WithTimeout(on, readingNow)
		defer cancel()
		changed := l.Changed(ctx)
		var again *innerAgain
		var no *fault
		if a.Again != nil {
			var err error
			if again, err = l.planInner(on, h.ID, a, changed); err != nil && !errors.As(err, &no) {
				return nil, sorted(err)
			}
		}
		if err := l.point("enter"); err != nil {
			return nil, sorted(err)
		}
		return func() error { return l.entered(h, key, ln, a, changed, again, no) }, nil
	})
}

// entered begins the inner run, or writes why there is none. Where nothing may
// begin any more the line is asked again what it does.
func (l *Loop) entered(h *holding, key string, ln *lane, a Action, changed func(string, flow.Definition) []string, again *innerAgain, no *fault) error {
	// Its entry is written by itself: what was staged goes before it.
	if _, err := l.flush(h); err != nil {
		return err
	}
	r := h.run
	li := r.State.line(key)
	if li == nil || r.State.Ended != "" || r.stops(li) || r.Ending() != "" {
		return nil
	}
	if err := l.point("write"); err != nil {
		return err
	}
	var asked Asked
	var id string
	begins := func(tx *store.AutomationTx) (err error) {
		if again != nil {
			// The copy is made first: nobody waits for it.
			if id, err = again.Write(tx, "", &Around{Run: r.ID, Path: a.Path, Try: a.Number, Depth: again.depth, ByFailure: again.byFailure}); err == nil {
				err = again.May(tx)
			}
			asked.Version = again.Version
			var not *NoAgain
			switch {
			case errors.As(err, &not) && not.Code == notApproved:
				return &fault{notApproved, ""}
			case errors.As(err, &not) && not.Code == overLimit:
				return &fault{overLimit, ""}
			case errors.As(err, &not), errors.Is(err, store.ErrRunAgain), errors.Is(err, store.ErrTextGone):
				return &fault{refused, ""}
			}
		} else {
			asked, err = l.inner(tx, a, changed)
		}
		if err != nil {
			return err
		}
		outer, err := tx.HoldOuter(h.HeldRun)
		if err != nil {
			return err
		}
		if outer.Word.Over != "" || outer.Word.Paused {
			return errNotNow // which is looked at next
		}
		if outer.Last != r.State.Last {
			return own(fmt.Errorf("run %s: its log ends at %d and not at %d", r.ID, outer.Last, r.State.Last))
		}
		round, err := tx.GoesRound(r.Automation, a.Command)
		if err != nil {
			return err
		}
		waiting, err := tx.RunsNotBegun(a.Command)
		if err != nil {
			return err
		}
		if round || outer.Depth >= MostDeep || again == nil && waiting >= mostNotBegun {
			return &fault{overLimit, ""}
		}
		if again == nil {
			asked.Inside = &Around{Run: r.ID, Path: a.Path, Try: a.Number, Depth: outer.Depth + 1, ByFailure: outer.Failed}
			if id, _, err = beginWhere(tx, asked, waiting); err != nil {
				return err
			}
		}
		now := outer.At
		if now.Before(r.State.At) {
			now = r.State.At
		}
		stored, row, err := r.add([]Entry{{Kind: kindRuns, Path: a.Path, Call: a.Number, Inner: id, Automation: a.Command, Version: asked.Version}}, now)
		if err != nil {
			return own(err)
		}
		return tx.WriteOuter(h.HeldRun, stored, row)
	}
	if again != nil {
		select {
		case l.copies <- struct{}{}:
			defer func() { <-l.copies }()
		case <-l.last.Done():
			return away{l.last.Err()}
		}
	}
	if no == nil {
		err := l.db(func(ctx context.Context) error {
			asked, id = Asked{}, ""
			return l.Store.ChangeAutomations(ctx, begins)
		})
		switch {
		case errors.As(err, &no), errors.Is(err, errNotNow):
			id = "" // nothing of it is written
		case err != nil:
			return err
		}
	}
	switch {
	case no != nil:
		now := l.now()
		if err := l.stage(h, now, r.notBegun(li, no.reason, no.field, now)...); err != nil {
			return err
		}
		return l.ends(h, key, ln, now)
	case id == "":
		return nil
	}
	if err := sorted(l.point("written")); err != nil {
		return err
	}
	if again != nil {
		again.Began(id, "")
	} else {
		Began(asked, id, false)
	}
	l.Wake()
	return nil
}

// errNotNow ends a change of which nothing is to be written.
var errNotNow = errors.New("the run around it may not go on now")

// inner is the run that a step's automation is to have, by the approval that
// stands now, or a fault that says why it has none. The automation's row is
// locked from here on: a pause, a withdrawal and a new approval are before the
// run or find it.
func (l *Loop) inner(tx *store.AutomationTx, a Action, changed func(string, flow.Definition) []string) (asked Asked, err error) {
	row, err := tx.Get(a.Command)
	if errors.Is(err, store.ErrNotFound) || err == nil && row.RemovedAt != nil {
		return asked, &fault{refused, ""}
	}
	if err != nil {
		return asked, err
	}
	approval, p, err := tx.StandingApproval(a.Command)
	if err != nil {
		return asked, err
	}
	if approval == 0 {
		return asked, &fault{notApproved, ""}
	}
	version, err := tx.Version(a.Command, p.Number)
	if err != nil {
		return asked, err
	}
	d, _, err := flow.Parse(version.Code)
	if err != nil {
		log.Printf("automations: %s, version %d, can't be read, and is run by no other: %v", a.Command, p.Number, err)
		return asked, &fault{refused, ""}
	}
	if len(changed(p.Declared, d)) > 0 {
		return asked, &fault{notApproved, ""}
	}
	if pauses, err := tx.Pauses(a.Command); err != nil {
		return asked, err
	} else if len(pauses) > 0 {
		return asked, &fault{refused, ""}
	}
	starts := Starts(d, ByFlow)
	if len(starts) == 0 {
		return asked, &fault{"not-declared", "flow"}
	}
	var given map[string]json.RawMessage
	if err := json.Unmarshal([]byte(a.With), &given); err != nil {
		return asked, own(err)
	}
	input, err := Taken(starts[0], given)
	var wrong *TakeFault
	if errors.As(err, &wrong) {
		reason := map[string]string{TakeMissing: "value-missing", TakeRange: overLimit}[wrong.Why]
		if reason == "" {
			reason = "not-declared"
		}
		return asked, &fault{reason, "with/" + wrong.Input}
	}
	if err != nil {
		return asked, err
	}
	start, _ := starts[0]["id"].(string)
	return Asked{Automation: a.Command, Approval: approval, Version: p.Number, Code: version.Code, Declared: p.Declared, Def: d,
		Start: start, Input: input, Settings: l.Settings(d, row.Parameters)}, nil
}

// innerEnd is how an inner run stands that has ended, or is gone.
type innerEnd struct {
	run string
	store.RunEnd
}

// inners reads how the runs inside this one ended, for the lines that wait for
// them, where one did or where this is the first look at the run.
func (l *Loop) inners(h *holding, word store.RunWord) error {
	if !word.InnerEnded && !h.fresh {
		return nil
	}
	s := &h.run.State
	ids := []string{}
	for _, key := range s.keys() {
		if li := s.line(key); li != nil && li.Cur != nil && li.Cur.Inner != "" {
			ids = append(ids, li.Cur.Inner)
		}
	}
	if len(ids) == 0 {
		h.fresh = false
		return nil
	}
	var ends map[string]store.RunEnd
	if err := l.db(func(ctx context.Context) (err error) {
		ends, err = l.Store.RunEnds(ctx, ids)
		return err
	}); err != nil {
		return err
	}
	h.fresh = false
	for _, key := range s.keys() {
		li := s.line(key)
		if li == nil || li.Cur == nil || li.Cur.Inner == "" {
			continue
		}
		if end, there := ends[li.Cur.Inner]; !there || end.State != "" {
			l.lane(h, key).inner = &innerEnd{li.Cur.Inner, end}
		}
	}
	return nil
}

// insideOf is what a line that waits for an inner run does now: it goes on where
// that has ended, is late, or waits.
func (l *Loop) insideOf(h *holding, key string, ln *lane, a Action, now time.Time) error {
	r := h.run
	li := r.State.line(key)
	var entries []Entry
	switch {
	case ln.inner != nil && ln.inner.run == li.Cur.Inner:
		var err error
		entries, err = r.innerEnded(li, ln.inner.RunEnd, now, l.texts(h, ln))
		if errors.Is(err, errTurn) {
			l.waitTurn(h, key, ln, nil)
			return nil
		}
		if err != nil {
			return err
		}
		ln.inner = nil
	case !a.Until.IsZero() && !now.Before(a.Until):
		entries = r.innerLate(li)
	default:
		h.until(a.Until)
		return nil
	}
	if err := l.stage(h, now, entries...); err != nil {
		return err
	}
	return l.ends(h, key, ln, now)
}

// told has whoever waits for what just ended here look at once: the run around
// this one, and the automations that start by failures. Where another process
// has the outer run, it finds the end at its next look.
func (l *Loop) told(h *holding) {
	if h.run == nil {
		return
	}
	if h.run.State.Ended == "failed" {
		l.Came()
	}
	if h.run.Outer == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for o := range l.runs {
		if o.ID != h.run.Outer {
			continue
		}
		// The loop alone hands a run on that waits: it may be giving it a place now.
		if o.nudged = true; !o.busy {
			l.Wake()
			continue
		}
		o.heeds.Store(true)
		o.mail.poke()
	}
}

// nudged has the runs worked on inside which another ended while they waited.
func (l *Loop) nudged() {
	l.begin(func(h *holding) bool {
		was := h.nudged
		h.nudged = false
		return was
	})
}
