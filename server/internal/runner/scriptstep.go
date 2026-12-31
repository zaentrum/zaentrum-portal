package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/script"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A step that is a script (section A script step, R.C35). Its process waits for
// nothing: it answers, fails, or asks for one plan or one call, and has ended
// with that. What it asks for is written, made as an action's call is, and
// written again as it came; then the script begins anew, with what it was given
// at first and the answers in the order it asked. So a restart, a pause and
// another portal-api go on from the log, as with any step, and one that asks for
// something else this time ends there.

// What a script asks for.
const (
	wantsPlan = script.Plan
	wantsCall = script.Call
)

// Want is one thing a script asked for.
type Want struct {
	Kind    string `json:"kind"`
	Command string `json:"command"`
	Entry   int    `json:"entry"`            // with its inputs
	Seen    int    `json:"seen,omitzero"`    // of a call: the entry of the plan it goes by, 0 for none
	Answer  int    `json:"answer,omitzero"`  // the entry of what came, 0 while nothing has
	Size    int64  `json:"size,omitzero"`    // of that
	Used    bool   `json:"used,omitzero"`    // a plan a call went by
	Nothing bool   `json:"nothing,omitzero"` // a call that sends nothing
}

// wanted is what a script waits for, nil where it waits for nothing.
func (c *Current) wanted() *Want {
	if n := len(c.Wants); n > 0 && c.Wants[n-1].Answer == 0 {
		return &c.Wants[n-1]
	}
	return nil
}

// changedSince says whether the script, since the entry of the plan it was
// given, has sent a call of a command that changes something. The call that asks
// is the last it wants, and not one of them.
func (c *Current) changedSince(plan int, f *Flow) bool {
	for _, w := range c.Wants[:len(c.Wants)-1] {
		// A command the flow knows nothing of is taken to change something.
		is, known := f.Commands[w.Command]
		if w.Kind == wantsCall && w.Entry > plan && !w.Nothing && (is.Changes || !known) {
			return true
		}
	}
	return false
}

// asks takes what a script asks for next: its tries are counted anew.
func (c *Current) asks(e Entry) {
	for i := range c.Wants {
		if w := &c.Wants[i]; e.Seen > 0 && w.Answer == e.Seen {
			w.Used = true
		}
	}
	c.Wants = append(c.Wants, Want{Kind: e.Wants, Command: e.Command, Entry: e.Number, Seen: e.Seen})
	c.Open, c.Lost, c.Doubt, c.Flying, c.Tries, c.Said = false, false, false, false, 0, ""
	c.First, c.Sent, c.before, c.Due = time.Time{}, time.Time{}, time.Time{}, time.Time{}
}

// got takes the answer to it.
func (c *Current) got(e Entry) {
	w := c.wanted()
	w.Answer, w.Size = e.Number, e.Size
}

// over says which size an answer of size bytes takes past what a script is
// given, "" where it doesn't.
func (c *Current) over(size int64) string {
	if size > script.MostAnswer {
		return fmt.Sprintf("answer %d: %d of %d", len(c.Wants), size, script.MostAnswer)
	}
	together := size
	for _, w := range c.Wants {
		together += w.Size
	}
	if together > script.MostAnswers {
		return fmt.Sprintf("answers: %d of %d", together, script.MostAnswers)
	}
	return ""
}

// calls says that a step is a script that may call.
func (f *Flow) calls(id string) bool {
	calls, _ := f.steps[id]["calls"].([]any)
	return f.steps[id]["kind"] == "script" && len(calls) > 0
}

// strayCall is flow.StraysToCall, which the definition says, and what is kept.
func (f *Flow) strayCall(step, command string) bool {
	key := step + "/calls/" + command
	is, ok := f.strays[key]
	if !ok {
		is = flow.StraysToCall(f.Def, f.Commands, f.kept, step, command)
		f.strays[key] = is
	}
	return is
}

// handed is what a script is given, a map of JSON: what started the run, the
// parameters, the run's id and when it began, in an each the item with its
// number, and what the steps before it answered, by their ids. Where that is
// past what a script takes, sizes says how long each part is, the longest first.
func (v *values) handed() (text, sizes string, err error) {
	type part struct {
		name string
		size int
	}
	var b strings.Builder
	parts, size := []part{}, len("{}")
	add := func(name, is string) {
		if !json.Valid([]byte(is)) {
			is = "null"
		}
		parts = append(parts, part{name, len(is)})
		if size += len(name) + len(`"":,`) + len(is); size > script.MostInput {
			return // it is only measured then
		}
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(`"` + name + `":` + is)
	}
	for _, x := range []struct{ name, part string }{{"start", partInput}, {"setting", partSettings}} {
		is, err := v.read(1, x.part)
		if err != nil {
			return "", "", err
		}
		add(x.name, is)
	}
	add("run", written(M{"id": v.run.ID, "began": v.run.State.Began.UTC().Format(time.RFC3339)}))
	if l, in := v.item(""); in {
		is, err := v.read(l.Entry, partItem+strconv.Itoa(l.N))
		if err != nil {
			return "", "", err
		}
		add("item", is)
		add("index", strconv.Itoa(l.N))
	}
	for _, id := range v.run.Flow.order {
		entry := 0
		if !v.around(func(l *Line) (ok bool) { entry, ok = l.Answers[id]; return ok }) {
			continue
		}
		is, err := v.read(entry, partAnswer)
		if err != nil {
			return "", "", err
		}
		add(id, is)
	}
	if size <= script.MostInput {
		return "{" + b.String() + "}", "", nil
	}
	slices.SortStableFunc(parts, func(a, b part) int { return b.size - a.size })
	named := []string{fmt.Sprintf("input: %d of %d", size, script.MostInput)}
	for _, p := range parts {
		named = append(named, fmt.Sprintf("%s: %d", p.name, p.size))
	}
	return "", strings.Join(named, ", "), &fault{overLimit, ""}
}

// jobOf is the start of the script a line stands at, made from the log's texts
// once it has its place. It reads nothing of the run's state then.
func (r *Run) jobOf(l *Line) func(load Load) (script.Job, error) {
	c, step := l.Cur, r.Flow.steps[l.Cur.Step]
	code, _ := step["code"].(string)
	entry, wants := c.Entry, slices.Clone(c.Wants)
	return func(load Load) (job script.Job, err error) {
		input, err := load(entry, partGiven)
		if err != nil {
			return job, err
		}
		job = script.Job{Code: code, Input: json.RawMessage(input), Calls: callsOf(step)}
		for _, w := range wants {
			with, err := load(w.Entry, partGiven)
			if err != nil {
				return job, err
			}
			answer, err := load(w.Answer, partAnswer)
			if err != nil {
				return job, err
			}
			job.Asked = append(job.Asked, script.Asked{Ask: script.Ask{Kind: w.Kind, Command: w.Command, With: json.RawMessage(with)},
				Answer: json.RawMessage(answer)})
		}
		return job, nil
	}
}

// ScriptAt is the start of the script whose step has that path, without what it
// is given; ok is false where no script stands there.
func (f *Flow) ScriptAt(path string) (job script.Job, ok bool) {
	id, _, _ := strings.Cut(path[strings.LastIndexByte(path, '/')+1:], ":")
	step := f.steps[id]
	code, _ := step["code"].(string)
	return script.Job{Code: code, Calls: callsOf(step)}, step["kind"] == "script"
}

// callsOf are the commands a script step may ask for.
func callsOf(step flow.M) []string {
	out := []string{}
	calls, _ := step["calls"].([]any)
	for _, x := range calls {
		if name, ok := x.(string); ok {
			out = append(out, name)
		}
	}
	return out
}

// ScriptedOf is what is written of what came of a script's start: its answer and
// the step's exit, why there is none, or what it asks for.
func (r *Run) ScriptedOf(l *Line, is script.Result, load Load) ([]Entry, error) {
	c := l.Cur
	if c == nil || r.Flow.Kind(c.Step) != "script" || c.wanted() != nil {
		return nil, fmt.Errorf("run %s: a script that wasn't started", r.ID)
	}
	step := r.Flow.steps[c.Step]
	switch {
	case is.Reason != "":
		exit := r.failed(step, c.Path, is.Reason, "")
		exit.Details, exit.Line = clip(is.Details), is.Line
		return []Entry{exit}, nil
	case is.Ask != nil:
		return r.wants(l, *is.Ask, load)
	}
	e := Entry{Kind: kindGave, Path: c.Path}
	e.keep(map[string]string{partAnswer: string(is.Answer)})
	if r.State.Kept+e.Size > mostKept {
		return []Entry{r.failed(step, c.Path, answerTooLarge, "")}, nil
	}
	exit, err := r.ended(step, c.Path, r.values(l, load))
	return []Entry{e, exit}, err
}

// wants is what a script asks for as it is written. What stays with another
// service, or is a person's, goes into no call: the script holds all of it.
func (r *Run) wants(l *Line, ask script.Ask, load Load) ([]Entry, error) {
	c := l.Cur
	step := r.Flow.steps[c.Step]
	if r.Flow.strayCall(c.Step, ask.Command) {
		exit := r.failed(step, c.Path, "not-declared", "calls")
		exit.Details = clip("command: " + ask.Command)
		return []Entry{exit}, nil
	}
	e := Entry{Kind: kindWants, Path: c.Path, Wants: ask.Kind, Command: ask.Command}
	e.keep(map[string]string{partGiven: string(ask.With)})
	if r.State.Kept+e.Size > mostKept {
		return []Entry{r.failed(step, c.Path, answerTooLarge, "")}, nil
	}
	if ask.Kind == wantsPlan {
		return []Entry{e}, nil
	}
	// The last plan of this command with these inputs that no call went by.
	for _, w := range slices.Backward(c.Wants) {
		if w.Kind != wantsPlan || w.Used || w.Command != ask.Command {
			continue
		}
		with, err := load(w.Entry, partGiven)
		if err != nil {
			return nil, err
		}
		if with == e.Texts[partGiven] {
			e.Seen = w.Answer
			break
		}
	}
	return []Entry{e}, nil
}

// script starts the script of a line beside the run's goroutine. It waits for its
// place there, and a stop, a pause and the end of the process end it.
func (l *Loop) script(h *holding, key string, ln *lane) {
	// Whoever has the place reads what it is given: nobody waits for that with a
	// turn of his own.
	l.short(ln)
	job, on := h.run.jobOf(h.run.State.line(key)), h.light
	l.beside(h, key, ln, on, func() (func() error, error) {
		is, err := l.Scripts.RunMade(on, h.ID, func() (script.Job, error) { return job(l.textsBeside(h.ID, on)) })
		if at := l.point("scripted"); at != nil {
			return nil, sorted(at)
		}
		if err != nil {
			return nil, err
		}
		return func() error { return l.scripted(h, key, ln, is) }, nil
	})
}

// scripted writes what came of it. Where nothing may begin any more that is
// dropped, and the line asked again what it does.
func (l *Loop) scripted(h *holding, key string, ln *lane, is script.Result) error {
	li := h.run.State.line(key)
	if h.run.stops(li) || h.run.Ending() != "" {
		return nil
	}
	entries, err := h.run.ScriptedOf(li, is, l.texts(h, ln))
	if errors.Is(err, errTurn) {
		l.waitTurn(h, key, ln, func() error { return l.scripted(h, key, ln, is) })
		return nil
	}
	if err != nil {
		return err
	}
	now := l.now()
	if err := l.stage(h, now, entries...); err != nil {
		return err
	}
	return l.ends(h, key, ln, now)
}

// noScripts is where no Scripts are given.
type noScripts struct{}

func (noScripts) RunMade(context.Context, string, func() (script.Job, error)) (script.Result, error) {
	return script.Result{Reason: script.ScriptError, Details: "scripts: none", Broken: true, None: true}, nil
}

// ─── a script of a run that is there ─────────────────────────────────────────

// Past is what a script was given in a run, what it asked for and got, and what
// came of it, by the texts of the log.
type Past struct {
	Given  TextAt
	Asked  []PastAsk // those that were answered
	Answer *TextAt   // nil where it gave none
	// Reason, Details and Line are of a step that failed.
	Reason, Details string
	Line            int
}

// PastAsk is one of what it asked for.
type PastAsk struct {
	Kind, Command string
	With, Answer  TextAt
}

// PastOf reads that from the entries of the one time a script's step began. ok is
// false where it began without what it was given.
func PastOf(entries []store.RunEntry) (p Past, ok bool, err error) {
	var open *PastAsk
	for _, x := range entries {
		e, err := shownOf(x)
		if err != nil {
			return p, false, err
		}
		switch e.Kind {
		case kindStep:
			p.Given, ok = TextAt{e.Number, partGiven}, e.Size > 0
		case kindWants:
			open = &PastAsk{Kind: e.Wants, Command: e.Command, With: TextAt{e.Number, partGiven}}
		case kindPlan, kindAnswer:
			if open != nil && e.Came == cameAnswered {
				open.Answer = TextAt{e.Number, partAnswer}
				p.Asked, open = append(p.Asked, *open), nil
			}
		case kindGave:
			p.Answer = &TextAt{e.Number, partAnswer}
		case kindExit:
			p.Reason, p.Details, p.Line = e.Reason, e.Details, e.Line
		}
	}
	return p, ok, nil
}
