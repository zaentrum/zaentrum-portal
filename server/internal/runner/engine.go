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
)

// Action is what a run does next, with what that needs.
type Action struct {
	Do      Do
	Entries []Entry
	Until   time.Time

	// Of a call.
	Command   string
	UntilDone bool
	With      string // the inputs, as JSON
	Path      string // of the step
	Number    int
	Key       string // run, path and number: what a command that changes something is called with
	Request   string
	Late      time.Time // when the step's limit is over: a call ends then
	// Begun: following it has begun.
	Begun bool
}

// Next is what the run does now.
func (r *Run) Next(now time.Time, load Load) (Action, error) {
	s := &r.State
	switch {
	case s.Last == 0:
		return Action{}, fmt.Errorf("run %s has no log", r.ID)
	case s.Ended != "":
		return Action{Do: Nothing}, nil
	case s.Paused:
		return Action{Do: Wait}, nil
	case s.Cur != nil:
		return r.goOn(now, load)
	case s.Next == "":
		return r.finish(), nil
	case s.Steps >= mostSteps || s.Straight >= mostStraight:
		return write(End("failed", overLimit, "")), nil
	case !s.Place:
		return Action{Do: AskPlace}, nil
	}
	return r.begin(now, load)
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
// progress is whole.
func (r *Run) done() Entry {
	if r.Flow.Def["campaign"] == true && !r.State.Progress.whole() {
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
func (r *Run) begin(now time.Time, load Load) (Action, error) {
	s := &r.State
	step, ok := r.Flow.steps[s.Next]
	if !ok {
		return Action{}, fmt.Errorf("run %s: the flow has no step %q", r.ID, s.Next)
	}
	id, v := s.Next, r.values(load)
	e := Entry{Kind: kindStep, Step: id, Path: id + ":" + strconv.Itoa(s.Visits[id]+1)}
	given, after := M{}, []Entry(nil)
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
		case "wait":
			until, err := r.waitsUntil(step, v, given, now)
			if err == nil {
				e.Until = at(until)
			}
			return err
		case "end":
			if step["outcome"] == "failed" {
				reason, _ := step["reason"].(string)
				after = []Entry{End("failed", reason, "")}
			} else {
				after = []Entry{r.done()}
			}
			return nil
		}
		return fmt.Errorf("run %s: step %s is of a kind the runner has no code for: %v", r.ID, id, step["kind"])
	}()
	var f *fault
	if errors.As(err, &f) {
		e.Late, e.Until, e.Told = nil, nil, nil
		return write(e, r.failed(step, e.Path, f.reason, f.field)), nil
	}
	if err != nil {
		return Action{}, err
	}
	if len(given) > 0 {
		e.keep(map[string]string{partGiven: written(given)})
		if s.Kept+e.Size > mostKept {
			e.Texts, e.Size, e.Late, e.Until, e.Told = nil, 0, nil, nil, nil
			return write(e, r.failed(step, e.Path, answerTooLarge, "")), nil
		}
	}
	return write(append([]Entry{e}, after...)...), nil
}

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

// failed is a step's exit failed. Where the command was changed the run ends
// there, whichever step the exit names.
func (r *Run) failed(step flow.M, path, reason, field string) Entry {
	next, _ := step["failed"].(string)
	if reason == commandChanged {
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
	p, ok := step["progress"].(flow.M)
	if !ok {
		return e, nil
	}
	e.Progress = &Progress{}
	for name, into := range map[string]*[]byte{"done": (*[]byte)(&e.Progress.Done), "of": (*[]byte)(&e.Progress.Of)} {
		is, err := v.value("progress/"+name, p[name])
		var f *fault
		if errors.As(err, &f) {
			is, err = nil, nil // what is only shown stays empty
		}
		if err != nil {
			return e, err
		}
		if text := written(is); len(text) <= mostDetails {
			*into = []byte(text)
		}
	}
	return e, nil
}

// goOn is what the step that goes on does now.
func (r *Run) goOn(now time.Time, load Load) (Action, error) {
	s := &r.State
	c := s.Cur
	step := r.Flow.steps[c.Step]
	if step["kind"] == "wait" {
		if now.Before(s.Until) {
			return Action{Do: Wait, Until: s.Until}, nil
		}
		e, err := r.ended(step, c.Path, r.values(load))
		return write(e), err
	}
	command, _ := step["command"].(string)
	if command == "" {
		return Action{}, fmt.Errorf("run %s: step %s can't go on", r.ID, c.Step)
	}
	late := !c.Late.IsZero() && !now.Before(c.Late)
	if c.Flying {
		// Whoever sent it is gone, and nobody knows whether it was done.
		entries, err := r.Came(Outcome{Kind: NoAnswer}, now, load)
		return write(entries...), err
	}
	a := Action{Command: command, UntilDone: step["until-done"] == true, Path: c.Path, Number: c.Call, Late: c.Late}
	if c.Answered {
		a.Do, a.Until, a.Begun = Follow, s.Until, s.For == forAction
		if late && !a.Begun {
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
	if c.Open && !c.First.IsZero() && !now.Before(c.First.Add(mostSending)) {
		return write(r.failed(step, c.Path, noAnswer, "")), nil
	}
	if !s.Place {
		if s.For == forClock {
			return write(Entry{Kind: kindDue, Path: c.Path}), nil
		}
		return Action{Do: AskPlace, Until: c.Late}, nil
	}
	var err error
	if c.Open {
		a.Do, a.Entries = Again, []Entry{{Kind: kindAgain, Path: c.Path, Call: c.Call}}
		a.Key = r.key(c.Path, c.Call)
		a.Request, err = load(c.Request, partRequest)
		return a, err
	}
	a.Do, a.Number = Call, c.Call+1
	a.Key, a.With = r.key(c.Path, a.Number), "{}"
	if with, _ := step["with"].(M); len(with) > 0 {
		a.With, err = load(c.Entry, partGiven)
	}
	return a, err
}

func (r *Run) key(path string, number int) string {
	return r.ID + "/" + path + "/" + strconv.Itoa(number)
}

// Ready is a prepared call as it is written before it is sent; key is "" for a
// command that only reads. ok is false where the run's texts would come to more
// than is kept: then the entry ends the step, and nothing may be sent.
func (r *Run) Ready(key, plan, request string) (e Entry, ok bool) {
	c := r.State.Cur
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

// Came is what is written of an outcome: what came back, and the step's exit
// where that ends it. For a plan that came there is nothing to write: Ready
// takes it along.
func (r *Run) Came(o Outcome, now time.Time, load Load) ([]Entry, error) {
	s := &r.State
	c := s.Cur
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
		if step["until-done"] == true {
			return []Entry{e}, nil
		}
		v := r.values(load)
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
		switch {
		case o.Code == selectionChanged: // only said of a call that was never begun
			reason = selectionChanged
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
	more = more && !over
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

// Following begins the wait for the end of what the call began, for as long as
// the command's wait says; the step's own limit goes before that.
func (r *Run) Following(limit time.Duration, now time.Time) Entry {
	c := r.State.Cur
	until := now.Add(limit)
	if !c.Late.IsZero() {
		until = c.Late
	}
	return Entry{Kind: kindFollow, Path: c.Path, Call: c.Call, Until: at(until)}
}

// Followed ends that wait: Answered where it came to its end, Refused where the
// command's wait calls it failed, NoAnswer where the time was over, TooLarge, and
// Never. Any other outcome ends nothing and is an error.
// Answer is the last one that was read, "" where there was none.
func (r *Run) Followed(o Outcome, load Load) ([]Entry, error) {
	s := &r.State
	c := s.Cur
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
		exit, err := r.ended(step, c.Path, r.values(load))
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
