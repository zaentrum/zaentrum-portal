package runner

import (
	"encoding/json"
	"slices"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A test of a flow (section Testing a flow of the specification) as its log has
// it: the steps go on as in a run, by the same code. What changes something is
// not called, no automation is started, nobody is told or asked, no model is
// asked and no time is waited for. Such a step has the answer that was typed for
// it, else the one it had in the run the test goes by, and without either its
// path ends there.

// Where the answer of what was not called is from.
const (
	TakenTyped = "typed"
	TakenRun   = "run"
)

// RowNotCalled is the state of a step at which a path of a test ended, as
// nothing was called there and there is no answer.
const RowNotCalled = "not-called"

// trial is what a test's run has that no other has.
type trial struct {
	// problems are the codes of the steps with a problem, by their ids: each fails
	// without being begun, and no other step for it.
	problems map[string]string
}

func (t *trial) problem(step string) string {
	if t == nil {
		return ""
	}
	return t.problems[step]
}

// InPlace is what stands in place of an answer that was not asked for: how the
// step ends with it, next, yes, no, failed or late, and Reason of failed. From is
// "" where there is none.
type InPlace struct {
	From, Answer, Exit, Reason string
	// Cut: the run had one, and only its beginning is kept.
	Cut bool
}

// takenOf is what is written of a step, or of what a script asked for, that was
// not called: before, then the answer and what follows from it, or the end of its
// path.
func (r *Run) takenOf(l *Line, is InPlace, before []Entry, load Load) ([]Entry, error) {
	c := l.Cur
	step := r.Flow.steps[c.Step]
	if is.From == "" {
		return append(before, Entry{Kind: kindExit, Path: c.Path, Exit: RowNotCalled, NotCalled: true, Cut: is.Cut}), nil
	}
	e := Entry{Kind: kindTaken, Path: c.Path, Taken: is.From}
	if is.Answer != "" {
		e.keep(map[string]string{partAnswer: is.Answer})
		together := r.State.Kept + e.Size
		for _, b := range before {
			together += b.Size
		}
		if e.Size > mostAnswer || together > mostKept {
			return append(before, r.failed(step, c.Path, answerTooLarge, "")), nil
		}
	}
	out := append(before, e)
	switch is.Exit {
	case "failed":
		return append(out, r.failed(step, c.Path, is.Reason, "")), nil
	case "late":
		return append(out, r.late(step, c.Path)), nil
	case "yes", "no":
		next, _ := step[is.Exit].(string)
		return append(out, Entry{Kind: kindExit, Path: c.Path, Exit: is.Exit, Next: next}), nil
	}
	if c.wanted() != nil {
		if over := c.over(e.Size); over != "" {
			exit := r.failed(step, c.Path, overLimit, "")
			exit.Details = over
			return append(out, exit), nil
		}
		return out, nil
	}
	v := r.values(l, load)
	v.own, v.ownText = c.Step, e.Texts[partAnswer]
	exit, err := r.ended(step, c.Path, v)
	return append(out, exit), err
}

// shown is what a step would be given of a kind the runner has no code for: a
// model's question, or an answer to a decision point.
func (v *values) shown(step flow.M, given M) error {
	for _, name := range []string{"question", "adapter", "outcome", "reason"} {
		x, ok := step[name]
		if !ok {
			continue
		}
		is, err := v.needed(name, x)
		if err != nil {
			return err
		}
		given[name] = is
	}
	return nil
}

// ─── the run a test goes by ──────────────────────────────────────────────────

// pastExits are the reasons of an exit failed that say what a service did. Any
// other is of that run's own step, and the test finds its own.
var pastExits = []string{refused, noAnswer, selectionChanged, answerTooLarge}

// pastStep is how a step ended in a run, without its text, which stands at At
// where there is one.
type pastStep struct {
	InPlace
	At *TextAt
}

// pastOf reads that from the entries of the one time the step began. ok is false
// where it didn't come to an end that says anything.
func pastOf(kind string, entries []store.RunEntry) (p pastStep, ok bool, err error) {
	// inner: another automation ended there. Of one that never began, or whose run
	// is gone, a reason says nothing of that automation.
	inner := false
	for _, x := range entries {
		e, err := shownOf(x)
		if err != nil {
			return p, false, err
		}
		switch e.Kind {
		case kindAnswer:
			if e.Came == cameAnswered {
				p.At = &TextAt{e.Number, partAnswer}
			}
		case kindMet, kindAnswered:
			p.At = &TextAt{e.Number, partAnswer}
		case kindRan:
			p.At, inner = nil, e.Inner != "" && e.State != ""
			if e.Inner != "" {
				p.At = &TextAt{e.Number, partAnswer}
			}
		case kindKept:
			if e.Over == nil {
				return p, false, nil
			}
			inner = e.Inner != "" && e.State != ""
			if p.Exit, p.Reason = e.Exit, e.Reason; e.Size > 0 {
				p.At = &TextAt{e.Number, partAnswer}
			}
		case kindExit:
			p.Exit, p.Reason = e.Exit, e.Reason
		}
	}
	p.From = TakenRun
	switch p.Exit {
	case "failed":
		// What another automation ended with is its own word.
		if ok = inner && p.Reason != commandChanged; kind != "flow" {
			ok, p.At = slices.Contains(pastExits, p.Reason), nil
		}
	case "late":
		ok, p.At = true, nil
	case "next", "yes", "no":
		ok = p.At != nil
	}
	return p, ok, nil
}

// sameStep says that two flows call the same thing with a step of one id.
func sameStep(a, b flow.M) bool {
	return a != nil && b != nil && a["kind"] == b["kind"] && a["command"] == b["command"] && a["flow"] == b["flow"] && a["fact"] == b["fact"]
}

// metWith says that a fact's body meets what the step waits for, which it was
// given.
func metWith(given, body string) (bool, error) {
	w, err := waitOf(given)
	if err != nil {
		return false, err
	}
	var is any
	if err := decodeInto(body, &is); err != nil {
		return false, nil // no fact has such a body
	}
	return meets(is, w.Where), nil
}

// FactMeets says that a body is one the start of a flow begins with.
func FactMeets(start flow.M, body string) bool {
	where, _ := start["where"].(flow.M)
	var is any
	return json.Valid([]byte(body)) && decodeInto(body, &is) == nil && meets(is, where)
}
