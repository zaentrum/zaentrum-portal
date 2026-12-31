// Package runner carries an automation's flow out (sections The runner and The
// run log of the specification, R.C33).
//
// This part of it says what comes next. A run is its log (state.go): Next reads
// from it, and from the definition, the one thing to do now, and what came of
// that is entries again. Nothing here calls a service, keeps a time of its own
// or writes; so a run taken up again goes on where its log ends, and does
// nothing twice.
package runner

import (
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
)

const (
	mostAnswer   = 8 << 20   // of one answer, in bytes
	mostKept     = 256 << 20 // of a run's texts together
	mostSteps    = 100_000
	mostStraight = 1_000 // steps without a wait
	mostLimit    = 30 * 24 * time.Hour
	// A service keeps a key for 7 days: past 6 from the first time it was sent,
	// a call without an answer is never sent again.
	mostSending = 6 * 24 * time.Hour
)

// Why a run failed or was stopped, by the codes of the run log.
const (
	refused          = "refused"
	noAnswer         = "no-answer"
	commandChanged   = "command-changed"
	selectionChanged = "selection-changed"
	answerTooLarge   = "answer-too-large"
	overLimit        = "over-limit"
	endedEarly       = "ended-early"
	notApproved      = "not-approved"
	outerEnded       = "outer-ended"
	runnerStopped    = "runner-stopped"
)

// Do is what a run does next.
type Do int

const (
	Nothing  Do = iota // it ended
	Write              // write Entries, and ask again
	AskPlace           // ask for a place; at Until ask again
	Wait               // wait for Until, or, where that is zero, for the automation to go on
	Call               // prepare a new call, write it (Ready) and send it
	Again              // write Entries, then send Request again as it is
	// Follow: wait for the end of what the call began (Following, Followed),
	// until Until. One taken up after that is read once more before it is late:
	// what it waits for may have ended while nobody looked.
	Follow
	Inside // the lines of a frame go on, or a call is under way before the end
	// Await: wait for the fact the step waits for, until Until.
	Await
	// Person: wait for an admin's yes or no, until Until.
	Person
	// Script: start the step's script, with what it was given and what it got for
	// what it asked before (jobOf, Scripted).
	Script
	// Enter: begin a run of the automation Command inside the step, with With.
	Enter
	// Inner: wait for the end of that, until Until where it is set.
	Inner
	// Untold, of a test alone: a step that asks a model or answers a question.
	Untold
)

// Action is what a run does next, with what that needs.
type Action struct {
	Do      Do
	Entries []Entry // to be written together
	Until   time.Time

	// Of a call.
	Command   string
	UntilDone bool
	With      string // the inputs, as JSON
	Path      string // of the step
	Number    int
	Key       string // run, path and number: what a command that changes something is called with
	Request   string
	// Wants is what a script asks for, "" for an action's own call, and Seen the
	// plan the script goes by in its call, "" where it asked for none.
	Wants, Seen string
	// Stale: the script has sent a change since it was given Seen.
	Stale bool
	Late  time.Time // when the step's limit is over: a call ends then
	// From is the call of an older run that Request repeats, nil for none.
	From *Origin
	// Again is the inner run to run again in place of a new one.
	Again *InnerAgain
	// Begun: following it has begun.
	Begun bool
}

// NextOf is what a line of the run does now, by its key. Entries of one line are
// written before another is asked, as they may end what that one would do.
func (r *Run) NextOf(key string, now time.Time, load Load) (Action, error) {
	s := &r.State
	l := s.line(key)
	switch {
	case s.Last == 0:
		return Action{}, fmt.Errorf("run %s has no log", r.ID)
	case s.Ended != "":
		return Action{Do: Nothing}, nil
	case s.Paused:
		return Action{Do: Wait}, nil
	case l == nil:
		return Action{}, fmt.Errorf("run %s has no line %q", r.ID, key)
	}
	if reason := r.Ending(); reason != "" && (l.Cur == nil || !l.Cur.Flying) {
		if s.flying() {
			return Action{Do: Inside}, nil
		}
		return write(End("failed", reason, "")), nil
	}
	switch {
	case l.Cur != nil:
		return r.goOn(l, now, load)
	case l.Next == "" && l.Frame == "":
		return r.finish(), nil
	case l.Next == "":
		state := "done"
		switch {
		case l.Left:
			state = stateLeft
		case l.Exit.Reason != "":
			state = "failed"
		}
		e, err := r.ends(l, state, l.Exit.Reason, load)
		return write(e), err
	case r.stops(l):
		return r.leaves(l, load)
	case !s.Place:
		return Action{Do: AskPlace}, nil
	}
	return r.begin(l, now, load)
}

// leaves ends an item or a branch before it was through.
func (r *Run) leaves(l *Line, load Load) (Action, error) {
	e, err := r.ends(l, stateLeft, "", load)
	return write(e), err
}

func write(entries ...Entry) Action { return Action{Do: Write, Entries: entries} }

// End ends a run: as done or failed, or as stopped by whoever by names.
func End(state, reason, by string) Entry {
	return Entry{Kind: kindEnd, State: state, Reason: reason, By: by}
}

// Paused and Resumed say that the run waits with its automation, and that it
// goes on with it.
func Paused() Entry  { return Entry{Kind: kindPaused} }
func Resumed() Entry { return Entry{Kind: kindResumed} }

// done is the end of a run that came to it: a campaign's only where its last
// progress is whole. A test in which something was not called has no such.
func (r *Run) done() Entry {
	if r.Flow.Def["campaign"] == true && r.State.NotCalled == 0 && !r.State.Progress.whole() {
		return End("failed", endedEarly, "")
	}
	return End("done", "", "")
}

// finish ends a run whose last exit named no step.
func (r *Run) finish() Action {
	if reason := r.State.Exit.Reason; reason != "" {
		return write(End("failed", reason, ""))
	}
	return write(r.done())
}

// begin is the next step's entry, with what it is given. A step that needs
// nothing from outside has ended with it.
func (r *Run) begin(l *Line, now time.Time, load Load) (Action, error) {
	s := &r.State
	step, ok := r.Flow.steps[l.Next]
	if !ok {
		if r.test != nil {
			// A draft may name one in its start; of a step it is the step's problem.
			return write(End("failed", "not-declared", "")), nil
		}
		return Action{}, fmt.Errorf("run %s: the flow has no step %q", r.ID, l.Next)
	}
	id, v := l.Next, r.values(l, load)
	e := Entry{Kind: kindStep, Step: id, Path: l.Prefix + id + ":" + strconv.Itoa(l.Visits[id]+1)}
	if problem := r.test.problem(id); problem != "" {
		exit := r.failed(step, e.Path, "not-declared", "")
		exit.Problem = problem
		return write(e.bare(), exit), nil
	}
	given, after := M{}, []Entry(nil)
	var texts map[string]string // of a frame and a script, in place of given
	var details string          // of a fault
	err := func() error {
		switch step["kind"] {
		case "action":
			if limit, ok := step["limit"]; ok {
				d, err := v.duration("limit", limit, mostLimit)
				if err != nil {
					return err
				}
				e.Late = at(now.Add(d))
			}
			with, err := v.inputs(step)
			given = with
			return err
		case "flow":
			if limit, ok := step["limit"]; ok {
				d, err := v.duration("limit", limit, mostLimit)
				if err != nil {
					return err
				}
				e.Late = at(now.Add(d))
			}
			with, err := v.inputs(step)
			given = with
			return err
		case "choose":
			is, err := v.value("value", step["value"])
			if err != nil {
				return err
			}
			given["value"] = is
			name, next, err := v.choice(step, is)
			after = []Entry{{Kind: kindExit, Path: e.Path, Exit: name, Next: next}}
			return err
		case "tell":
			values, shown, err := v.shows(step)
			if err != nil {
				return err
			}
			exit, err := r.ended(step, e.Path, v)
			given, e.Told, after = values, r.tells(step, e.Path, shown), []Entry{exit}
			return err
		case "ask":
			values, ask, err := r.asks(step, e.Path, v, now)
			given, after = values, []Entry{ask}
			return err
		case "wait":
			if _, ok := step["fact"]; ok {
				limit := mostLimit
				if x, ok := step["limit"]; ok {
					d, err := v.duration("limit", x, mostLimit)
					if err != nil {
						return err
					}
					limit = d
				}
				after = []Entry{{Kind: kindAwait, Path: e.Path, Until: at(now.Add(limit))}}
				return r.waitsFor(step, v, given)
			}
			until, err := r.waitsUntil(step, v, given, now)
			if err == nil {
				e.Until = at(until)
			}
			return err
		case "each", "parallel":
			var err error
			texts, err = r.opens(step, &e, v)
			return err
		case "script":
			var text string
			var err error
			if text, details, err = v.handed(); err == nil {
				texts = map[string]string{partGiven: text}
			}
			return err
		case "end":
			state, reason := "done", ""
			if step["outcome"] == "failed" {
				state = "failed"
				reason, _ = step["reason"].(string)
			}
			switch {
			case l.Frame != "":
				end, err := r.ends(l, state, reason, load)
				after = []Entry{end}
				return err
			case state == "failed":
				after = []Entry{End(state, reason, "")}
			default:
				after = []Entry{r.done()}
			}
			return nil
		case "model", "answer":
			if r.test != nil {
				return v.shown(step, given)
			}
		}
		return fmt.Errorf("run %s: step %s is of a kind the runner has no code for: %v", r.ID, id, step["kind"])
	}()
	var f *fault
	if errors.As(err, &f) {
		exit := r.failed(step, e.Path, f.reason, f.field)
		exit.Details = clip(details)
		return write(e.bare(), exit), nil
	}
	if err != nil {
		return Action{}, err
	}
	if len(given) > 0 {
		texts = map[string]string{partGiven: written(given)}
	}
	if len(texts) > 0 {
		e.keep(texts)
		if s.Kept+e.Size > mostKept {
			return write(e.bare(), r.failed(step, e.Path, answerTooLarge, "")), nil
		}
	}
	return write(append([]Entry{e}, after...)...), nil
}

// bare is the entry of a step that fails before it does anything.
func (e Entry) bare() Entry { return Entry{Kind: e.Kind, Step: e.Step, Path: e.Path} }

// waitsUntil is when a wait is over.
func (r *Run) waitsUntil(step flow.M, v *values, given M, now time.Time) (time.Time, error) {
	if x, ok := step["for"]; ok {
		d, err := v.duration("for", x, 0)
		if err != nil {
			return now, err
		}
		given["for"], err = v.value("for", x)
		return now.Add(d), err
	}
	x, ok := step["until"]
	if !ok {
		return now, fmt.Errorf("run %s: step %v waits for what the runner has no code for", r.ID, step["id"])
	}
	is, err := v.needed("until", x)
	if err != nil {
		return now, err
	}
	hour, minute, ok := flow.TimeOfDay(is)
	if !ok {
		return now, &fault{"not-declared", "until"}
	}
	given["until"] = is
	until, _ := Schedule{minute: 1 << minute, hour: 1 << hour, day: ^uint64(0), month: ^uint64(0), weekday: ^uint64(0)}.Next(now, r.Zone)
	return until, nil
}

// changed says that a step failed as a command of it was changed, which ends the run.
// An end in a frame may name that reason too, and the frame then fails with it:
// no command was changed there.
func (f *Flow) changed(step, reason string) bool {
	return reason == commandChanged && (f.steps[step]["kind"] == "action" || f.calls(step))
}

// failed is a step's exit failed. Where the command was changed the run ends
// there, whichever step the exit names.
func (r *Run) failed(step flow.M, path, reason, field string) Entry {
	next, _ := step["failed"].(string)
	if id, _ := step["id"].(string); r.Flow.changed(id, reason) {
		next = ""
	}
	return Entry{Kind: kindExit, Path: path, Exit: "failed", Reason: reason, Field: field, Next: next}
}

func (r *Run) late(step flow.M, path string) Entry {
	next, _ := step["late"].(string)
	return Entry{Kind: kindExit, Path: path, Exit: "late", Reason: noAnswer, Next: next}
}

// ended is a step's exit next, with the progress its answer makes.
func (r *Run) ended(step flow.M, path string, v *values) (Entry, error) {
	next, _ := step["next"].(string)
	e := Entry{Kind: kindExit, Path: path, Exit: "next", Next: next}
	var err error
	e.Progress, err = r.progress(step, v)
	return e, err
}

// progress is what a step's progress says, nil where it has none.
func (r *Run) progress(step flow.M, v *values) (*Progress, error) {
	p, ok := step["progress"].(flow.M)
	if !ok {
		return nil, nil
	}
	out := &Progress{}
	for name, into := range map[string]*[]byte{"done": (*[]byte)(&out.Done), "of": (*[]byte)(&out.Of)} {
		is, err := v.value("progress/"+name, p[name])
		var f *fault
		if errors.As(err, &f) {
			is, err = nil, nil // what is only shown stays empty
		}
		if err != nil {
			return nil, err
		}
		if text := written(is); len(text) <= mostDetails {
			*into = []byte(text)
		}
	}
	return out, nil
}

// goOn is what the step that goes on does now.
func (r *Run) goOn(l *Line, now time.Time, load Load) (Action, error) {
	s := &r.State
	c := l.Cur
	step := r.Flow.steps[c.Step]
	if c.Frame != nil {
		return r.goOnIn(l, r.stops(l), now, load)
	}
	if step["kind"] == "flow" {
		return r.goOnFlow(l, step, now, load)
	}
	drops := r.drops(l)
	if r.test != nil && (step["kind"] == "model" || step["kind"] == "answer") {
		return Action{Do: Untold, Path: c.Path}, nil
	}
	if step["kind"] == "ask" {
		if drops {
			return r.leaves(l, load)
		}
		return Action{Do: Person, Until: l.Till, Path: c.Path}, nil
	}
	if step["kind"] == "wait" {
		switch {
		case drops:
			return r.leaves(l, load)
		case l.Waits == forFact:
			return Action{Do: Await, Until: l.Till, Path: c.Path}, nil
		case now.Before(l.Till) && r.test == nil:
			return Action{Do: Wait, Until: l.Till}, nil
		}
		e, err := r.ended(step, c.Path, r.values(l, load))
		return write(e), err
	}
	command, _ := step["command"].(string)
	want := c.wanted()
	if want != nil {
		command = want.Command
	} else if step["kind"] == "script" {
		switch {
		case drops:
			return r.leaves(l, load)
		case !s.Place:
			return Action{Do: AskPlace}, nil
		}
		return Action{Do: Script, Path: c.Path}, nil
	}
	if command == "" {
		return Action{}, fmt.Errorf("run %s: step %s can't go on", r.ID, c.Step)
	}
	late := !c.Late.IsZero() && !now.Before(c.Late)
	if c.Flying {
		// Whoever sent it is gone, and nobody knows whether it was done; but for one
		// that sends nothing, whose answer is known.
		o := Outcome{Kind: NoAnswer}
		if c.Nothing {
			o = Outcome{Kind: Answered, Answer: "null"}
		}
		entries, err := r.CameOf(l, o, now, load)
		return write(entries...), err
	}
	if drops {
		// What was not sent is not sent any more: the step ends as the last
		// refusal said, or without a word where there was none.
		if c.Said != "" {
			return write(r.failed(step, c.Path, c.Said, "")), nil
		}
		return r.leaves(l, load)
	}
	a := Action{Command: command, UntilDone: step["until-done"] == true, Path: c.Path, Number: c.Call, Late: c.Late}
	if c.Answered {
		a.Do, a.Begun = Follow, l.Waits == forAction
		switch {
		case a.Begun:
			a.Until = l.Till
		case late:
			return write(r.late(step, c.Path)), nil
		}
		return a, nil
	}
	if late {
		return write(r.late(step, c.Path)), nil
	}
	if now.Before(c.Due) {
		until := c.Due
		if !c.Late.IsZero() && c.Late.Before(until) {
			until = c.Late
		}
		return Action{Do: Wait, Until: until}, nil
	}
	if c.Open && !c.Nothing && !c.First.IsZero() && !now.Before(c.First.Add(mostSending)) {
		return write(r.failed(step, c.Path, noAnswer, "")), nil
	}
	if l.Waits == forClock {
		return write(Entry{Kind: kindDue, Path: c.Path}), nil
	}
	if !s.Place {
		return Action{Do: AskPlace, Until: c.Late}, nil
	}
	var err error
	if c.Open {
		a.Do, a.Entries = Again, []Entry{{Kind: kindAgain, Path: c.Path, Call: c.Call}}
		if a.Key, a.From = r.key(c.Path, c.Call), c.From; c.From != nil {
			a.Key = c.From.key()
		}
		a.Request, err = load(c.Request, partRequest)
		return a, err
	}
	a.Do, a.Number = Call, c.Call+1
	a.Key, a.With = r.key(c.Path, a.Number), "{}"
	if want != nil {
		if a.Wants = want.Kind; want.Seen > 0 {
			a.Stale = c.changedSince(want.Seen, r.Flow)
			if a.Seen, err = load(want.Seen, partAnswer); err != nil {
				return a, err
			}
		}
		a.With, err = load(want.Entry, partGiven)
		return a, err
	}
	if with, _ := step["with"].(M); len(with) > 0 {
		a.With, err = load(c.Entry, partGiven)
	}
	return a, err
}

// goOnIn is what a frame does now: it begins one more, or ends where nothing in
// it goes on.
func (r *Run) goOnIn(l *Line, stops bool, now time.Time, load Load) (Action, error) {
	f := l.Cur.Frame
	if r.more(l) {
		if !r.State.Place {
			return Action{Do: AskPlace}, nil
		}
		if len(f.Later) > 0 {
			return write(r.goesBack(f.Later[0])), nil
		}
		_, inner := r.inner(r.keyOf(l), f.Begun+1)
		return r.begin(inner, now, load)
	}
	if f.Going > 0 {
		return Action{Do: Inside}, nil
	}
	if stops && f.Done+f.Failed < f.Do && !(f.Fell && r.Flow.halts(l.Cur.Step)) {
		return r.leaves(l, load) // it did not end by itself
	}
	e, err := r.closes(l, load)
	return write(e), err
}

// keyOf is the key of a line that goes on.
func (r *Run) keyOf(l *Line) string {
	key, _ := r.Flow.place(l.Cur.Path)
	return key
}

func (r *Run) key(path string, number int) string {
	return r.ID + "/" + path + "/" + strconv.Itoa(number)
}

// ReadyOf is a prepared call of a line as it is written before it is sent; key is
// "" for a command that only reads. ok is false where the run's texts would come
// to more than is kept: then the entry ends the step, and nothing may be sent.
// Where one failed beside the line meanwhile nothing may be sent either, which
// NextOf says.
func (r *Run) ReadyOf(l *Line, key, plan, request string) (e Entry, ok bool) {
	c := l.Cur
	e = Entry{Kind: kindCall, Path: c.Path, Call: c.Call + 1, Key: key}
	texts := map[string]string{partRequest: request}
	if plan != "" {
		texts[partPlan] = plan
	}
	e.keep(texts)
	if r.State.Kept+e.Size > mostKept {
		return r.failed(r.Flow.steps[c.Step], c.Path, answerTooLarge, ""), false
	}
	return e, true
}

// Came is what came of a plan or a call.
type Came int

const (
	NoAnswer Came = iota // nobody knows whether it was done
	Answered
	Refused  // nothing was done this time
	TooLarge // an answer past what is kept
	Silent   // nothing was sent: the service's declaration couldn't be read
	Held     // nothing was sent: the run may not go on now
	Never    // nothing was sent, and nothing ever is: Reason says why
	// Unasked, of a test alone: nothing was sent, as it may change something, or
	// as nothing says that the service would refuse that.
	Unasked
)

// Outcome is what came of a plan, where Plan is set, or of a call.
type Outcome struct {
	Kind    Came
	Plan    bool
	Sent    time.Time // of a plan: when it was asked for
	Answer  string    // JSON
	Page    *Paged    // of a call of a command with pages: what Answer counts
	Code    string    // the service's, of a refusal
	Details string    // its own sentence
	Reason  string    // of Never
	Field   string    // and what it is about
}

// CameOf is what is written of an outcome: what came back, and the step's exit
// where that ends it. For a plan that came there is nothing to write: ReadyOf
// takes it along, but where a script asked for it. What a script asked for ends
// its step where it didn't come: the script goes on from an answer alone.
func (r *Run) CameOf(l *Line, o Outcome, now time.Time, load Load) ([]Entry, error) {
	s := &r.State
	c := l.Cur
	if c == nil || c.Answered || !o.Plan && !c.Flying {
		return nil, fmt.Errorf("run %s: something came back that wasn't asked for", r.ID)
	}
	step := r.Flow.steps[c.Step]
	e := Entry{Kind: kindAnswer, Path: c.Path, Call: c.Call, Code: clip(o.Code), Details: clip(o.Details)}
	sent := c.Sent
	if o.Plan {
		if sent = clock(o.Sent); sent.IsZero() {
			sent = clock(now)
		}
		e.Kind, e.Call, e.Sent = kindPlan, 0, &sent
	}
	switch o.Kind {
	case Answered:
		e.Came, e.Page = cameAnswered, o.Page
		e.keep(map[string]string{partAnswer: o.Answer})
		if e.Size > mostAnswer || s.Kept+e.Size > mostKept {
			o.Kind = TooLarge
			break
		}
		if c.wanted() != nil {
			if over := c.over(e.Size); over != "" {
				exit := r.failed(step, c.Path, overLimit, "")
				exit.Details = over
				return []Entry{e, exit}, nil
			}
			return []Entry{e}, nil
		}
		if step["until-done"] == true {
			return []Entry{e}, nil
		}
		v := r.values(l, load)
		v.own, v.ownText = c.Step, e.Texts[partAnswer]
		exit, err := r.ended(step, c.Path, v)
		return []Entry{e, exit}, err
	case Held:
		if o.Plan {
			return nil, nil
		}
		e.Came = cameHeld
		return []Entry{e}, nil
	case Never:
		if c.Lost && o.Reason == refused {
			o.Reason = noAnswer // as of a refusal: the try before may have been done
		}
		exit := r.failed(step, c.Path, o.Reason, o.Field)
		if o.Plan {
			// Its sentence stands with the exit: there is no entry of a plan.
			exit.Code, exit.Details = e.Code, e.Details
			return []Entry{exit}, nil
		}
		e.Came = cameHeld
		return []Entry{e, exit}, nil
	}
	if o.Kind == TooLarge {
		// It was done, so it is never tried again.
		e.Texts, e.Size, e.Came = nil, 0, cameTooLarge
		return []Entry{e, r.failed(step, c.Path, answerTooLarge, "")}, nil
	}

	// The next try, if there is one.
	reason, open, over := noAnswer, c.Open, false
	switch o.Kind {
	case Refused:
		reason, open, e.Came = refused, false, cameRefused
		switch reason = saidBy(o.Code); {
		case reason == selectionChanged:
		case c.Lost:
			// It says nothing of the try before, which may have been done.
			reason, over = noAnswer, true
		}
	case Silent:
		e.Came = cameSilent
		sent = clock(now)
	default:
		e.Came = cameNothing
	}
	late := !c.Late.IsZero() && !now.Before(c.Late)
	pause, more := tryAgain(step, c.Tries+1, reason == noAnswer)
	more = more && !over && r.test == nil // a test asks once
	due := sent.Add(pause)
	first := c.First
	if o.Kind == Silent && c.before.IsZero() {
		first = time.Time{} // the request was never sent
	}
	switch {
	case late && (more || reason == noAnswer):
		return []Entry{e, r.late(step, c.Path)}, nil
	case !more, open && !first.IsZero() && !due.Before(first.Add(mostSending)):
		return []Entry{e, r.failed(step, c.Path, reason, "")}, nil
	}
	e.Until = at(due)
	return []Entry{e}, nil
}

// tryAgain is the pause before the next try after so many, and false where
// there is none. Without retry a refusal has none, and no answer one after 1 and
// one after 5 minutes.
func tryAgain(step flow.M, tries int, unanswered bool) (time.Duration, bool) {
	retry, ok := step["retry"].(flow.M)
	if !ok {
		if !unanswered || tries > 2 {
			return 0, false
		}
		return []time.Duration{time.Minute, 5 * time.Minute}[tries-1], true
	}
	times, _ := retry["times"].(float64)
	if tries > int(times) {
		return 0, false
	}
	wait, ok := flow.Duration(retry["wait"])
	if !ok {
		wait = time.Minute
	}
	longest, ok := flow.Duration(retry["longest"])
	if !ok {
		longest = time.Hour
	}
	for range tries - 1 {
		if wait = min(wait, longest); wait < longest {
			wait *= 2
		}
	}
	return min(wait, longest), true
}

// FollowingOf begins the wait for the end of what the call began, for as long as
// the command's wait says; the step's own limit goes before that.
func (r *Run) FollowingOf(l *Line, limit time.Duration, now time.Time) Entry {
	c := l.Cur
	until := now.Add(limit)
	if !c.Late.IsZero() {
		until = c.Late
	}
	return Entry{Kind: kindFollow, Path: c.Path, Call: c.Call, Until: at(until)}
}

// FollowedOf ends that wait: Answered where it came to its end, Refused where the
// command's wait calls it failed, NoAnswer where the time was over, TooLarge, and
// Never. Any other outcome ends nothing and is an error.
// Answer is the last one that was read, "" where there was none.
func (r *Run) FollowedOf(l *Line, o Outcome, load Load) ([]Entry, error) {
	s := &r.State
	c := l.Cur
	if c == nil || !c.Answered {
		return nil, fmt.Errorf("run %s: nothing is waited for", r.ID)
	}
	step := r.Flow.steps[c.Step]
	e := Entry{Kind: kindFollowed, Path: c.Path, Code: clip(o.Code), Details: clip(o.Details)}
	if o.Answer != "" {
		e.keep(map[string]string{partAnswer: o.Answer})
		if e.Size > mostAnswer || s.Kept+e.Size > mostKept {
			e.Texts, e.Size, o.Kind = nil, 0, TooLarge
		}
	}
	switch o.Kind {
	case Answered:
		e.Came = cameAnswered
		exit, err := r.ended(step, c.Path, r.values(l, load))
		return []Entry{e, exit}, err
	case Refused:
		e.Came = cameRefused
		return []Entry{e, r.failed(step, c.Path, refused, "")}, nil
	case TooLarge:
		e.Came = cameTooLarge
		return []Entry{e, r.failed(step, c.Path, answerTooLarge, "")}, nil
	case Never:
		e.Came = cameHeld
		return []Entry{e, r.failed(step, c.Path, o.Reason, o.Field)}, nil
	case NoAnswer:
		e.Came = cameNothing
		return []Entry{e, r.late(step, c.Path)}, nil
	}
	return nil, fmt.Errorf("run %s: an outcome that ends no wait: %d", r.ID, o.Kind)
}
