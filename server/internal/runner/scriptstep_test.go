package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/script"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// ─── scripts of the tests ────────────────────────────────────────────────────

// program is a script of a test, by the words its step has for code.
type program func(p *play, in M) M

// play is one start of it: from its beginning, with what was answered so far, as
// the process does it.
type play struct {
	job script.Job
	n   int
}

func (p *play) ask(kind, command string, with M) M {
	a := script.Ask{Kind: kind, Command: command, With: json.RawMessage(written(with))}
	if p.n == len(p.job.Asked) {
		panic(script.Result{Ask: &a})
	}
	was := p.job.Asked[p.n]
	if p.n++; was.Kind != a.Kind || was.Command != a.Command || string(was.With) != string(a.With) {
		panic(script.Result{Reason: script.ScriptError, Details: fmt.Sprintf("ask %d: another", p.n), Line: p.n})
	}
	is, err := decode(was.Answer)
	if err != nil {
		panic(err)
	}
	return is.(M)
}

func (p *play) plan(command string, with M) M { return p.ask(script.Plan, command, with) }
func (p *play) call(command string, with M) M { return p.ask(script.Call, command, with) }

// programs run them, in place of a Host.
type programs struct {
	of     map[string]program
	before func(ctx context.Context) // each start, in its place
	mu     sync.Mutex
	starts int
	most   int  // in one place at once
	others bool // one may go on that began in an older run: it is given that one's words
}

// onePlace are the programs with the one place of one portal-api.
type onePlace struct {
	*programs
	place chan bool
}

func (s *programs) one() onePlace { return onePlace{s, make(chan bool, 1)} }

func (s onePlace) RunMade(ctx context.Context, run string, made func() (script.Job, error)) (script.Result, error) {
	select {
	case s.place <- true:
		defer func() { <-s.place }()
	case <-ctx.Done():
		return script.Result{}, ctx.Err()
	}
	job, err := made()
	if err != nil {
		return script.Result{}, err
	}
	if !s.others && !strings.Contains(string(job.Input), `"id":"`+run+`"`) {
		return script.Result{Reason: script.ScriptError, Details: "turn: of another run"}, nil
	}
	if s.before != nil {
		s.before(ctx)
	}
	if ctx.Err() != nil {
		return script.Result{}, ctx.Err()
	}
	return s.run(job), nil
}

func (s *programs) run(job script.Job) (r script.Result) {
	s.mu.Lock()
	s.starts++
	of := s.of[job.Code]
	s.mu.Unlock()
	defer func() {
		if x := recover(); x != nil {
			r = x.(script.Result)
		}
	}()
	in, err := decode(job.Input)
	if err != nil {
		panic(err)
	}
	p := &play{job: job}
	answer := of(p, in.(M))
	if p.n < len(job.Asked) {
		return script.Result{Reason: script.ScriptError, Details: fmt.Sprintf("asks: %d of %d", p.n, len(job.Asked))}
	}
	return script.Result{Answer: json.RawMessage(written(answer))}
}

// script has the rig's script run once.
func (g *rig) script() {
	g.t.Helper()
	job, err := g.run.jobOf(&g.run.State.Line)(g.load)
	if err != nil {
		g.t.Fatal(err)
	}
	g.gave(g.scripts.run(job))
}

func (g *rig) gave(is script.Result) {
	g.t.Helper()
	entries, err := g.run.ScriptedOf(&g.run.State.Line, is, g.load)
	if err != nil {
		g.t.Fatal(err)
	}
	g.write(entries...)
}

func oneScript(code string) string {
	return "  - id: a\n    kind: script\n    calls: [catalog do, catalog list]\n    code: \"" + code + "\"\n"
}

func callsOnce(p *play, _ M) M { return p.call("catalog do", M{"x": 1}) }

// scriptRig is a run whose step a is that script.
func scriptRig(t testing.TB, p program, more string) *rig {
	t.Helper()
	g := newRig(t, parsed(t, flowText(oneScript("it")+more)), M{"n": 9}, M{"n": 5})
	g.scripts = &programs{of: map[string]program{"it": p}}
	return g
}

func (g *rig) lastEntry(t testing.TB, back int) Entry {
	t.Helper()
	e, err := entryOf(g.log[len(g.log)-1-back])
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// ─── a script's log ──────────────────────────────────────────────────────────

// A script is given what the steps before it answered, and goes on from what its
// own asks brought: each call has a number of its own, a plan that of the call to
// come, and the call goes by the plan the script saw.
func TestRC35AScriptAsks(t *testing.T) {
	var in M
	p := func(p *play, is M) M {
		in = is
		x := p.plan("catalog do", M{"x": 1})
		first := p.call("catalog do", M{"x": 1})
		again := p.call("catalog do", M{"x": 1}) // the plan was good for one
		p.plan("catalog do", M{"x": 2})
		other := p.call("catalog do", M{"x": 3}) // and for these inputs
		return M{"seen": x["count"], "sum": []any{first["n"], again["n"], other["n"]}}
	}
	g := newRig(t, parsed(t, flowText(oneAction+"    next: s\n  - id: s\n    kind: script\n    calls: [catalog do]\n    code: it\n    next: z\n"+
		"  - id: z\n    kind: action\n    command: catalog do\n    with:\n      x: \"{s.sum}\"\n")), M{"n": 9}, M{"n": json.Number("1.50")})
	g.scripts = &programs{of: map[string]program{"it": p}}
	g.call(Outcome{Kind: Answered, Answer: `{"n":12345678901234567890,"t":"<é>"}`})
	got := []string{}
	for i := 1; ; i++ {
		a := g.on()
		if a.Path != "s:1" {
			if a.With != `{"x":[2,3,5]}` {
				t.Errorf("the next step is given %s", a.With)
			}
			break
		}
		got = append(got, fmt.Sprintf("%s %s %d %s %s", a.Wants, a.With, a.Number, a.Key, a.Seen))
		if a.Command != "catalog do" || a.UntilDone || !a.Late.IsZero() {
			t.Errorf("%+v", a)
		}
		if g.run = g.again(); a.Wants == wantsPlan {
			g.came(Outcome{Kind: Answered, Plan: true, Answer: fmt.Sprintf(`{"count":%d}`, i)})
			continue
		}
		e, _ := g.run.Ready(a.Key, "", "the request")
		g.write(e)
		g.came(Outcome{Kind: Answered, Answer: fmt.Sprintf(`{"n":%d}`, i)})
	}
	want := []string{
		`plan {"x":1} 1 r1/s:1/1 `, `call {"x":1} 1 r1/s:1/1 {"count":1}`, `call {"x":1} 2 r1/s:1/2 `,
		`plan {"x":2} 3 r1/s:1/3 `, `call {"x":3} 3 r1/s:1/3 `,
	}
	if !slices.Equal(got, want) {
		t.Errorf("asked\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if is, want := written(in), `{"a":{"n":12345678901234567890,"t":"<é>"},"run":{"began":"2026-03-01T09:00:00Z","id":"r1"},"setting":{"n":1.50},"start":{"n":9}}`; is != want {
		t.Errorf("given %s, want %s", is, want)
	}
	// The step's own row, and one for each it asked for, the newest first.
	rows, err := Rows(g.log, g.run.Flow, store.RunRow{State: "running"}, func(at TextAt) bool { _, err := g.load(at.Entry, at.Part); return err == nil })
	if err != nil {
		t.Fatal(err)
	}
	shown := []string{}
	for _, r := range rows {
		if r.Path == "s:1" {
			shown = append(shown, fmt.Sprintf("%s %s %s %d %v %v%v%v", r.Kind, r.Command, r.State, r.Number, r.Asked, r.Given != nil, r.Request != nil, r.Answer != nil))
		}
	}
	if want := []string{
		"action catalog do done 3 true truetruetrue", "plan catalog do done 3 true truefalsetrue", "action catalog do done 2 true truetruetrue",
		"action catalog do done 1 true truetruetrue", "plan catalog do done 1 true truefalsetrue", "script  done 0 false truefalsetrue",
	}; !slices.Equal(shown, want) {
		t.Errorf("the rows are\n%s\nwant\n%s", strings.Join(shown, "\n"), strings.Join(want, "\n"))
	}
}

// In a frame it is given the item, and what the steps around it answered; in a
// loop what it answered itself the last time.
func TestRC35WhatAScriptIsGiven(t *testing.T) {
	given := []string{}
	scripts := &programs{of: map[string]program{"it": func(_ *play, in M) M {
		given = append(given, written(in))
		return M{"n": len(given)}
	}}}
	g := newRig(t, parsed(t, flowText("  - id: a\n    kind: script\n    code: it\n    next: b\n  - id: b\n    kind: choose\n    value: \"{a.n}\"\n    cases:\n"+
		"      - name: more\n        most: 1\n        next: a\n    otherwise: e\n  - id: e\n    kind: each\n    in: \"{start.list}\"\n    first: s\n    steps:\n"+
		"      - id: s\n        kind: script\n        code: it\n        next: t\n      - id: t\n        kind: script\n        code: it\n")), M{"list": []any{"x", "y"}}, nil)
	g.scripts = scripts
	for g.run.State.Ended == "" {
		switch a := g.on(); a.Do {
		case Inside:
			for _, key := range g.run.State.keys()[1:] {
				a, err := g.run.NextOf(key, g.now, g.load)
				if err != nil {
					t.Fatal(err)
				}
				entries := a.Entries
				if l := g.run.State.line(key); a.Do == Script {
					job, err := g.run.jobOf(l)(g.load)
					if err != nil {
						t.Fatal(err)
					}
					if entries, err = g.run.ScriptedOf(l, scripts.run(job), g.load); err != nil {
						t.Fatal(err)
					}
				}
				g.write(entries...)
			}
		case Nothing:
		default:
			t.Fatalf("%+v", a)
		}
	}
	const run = `"run":{"began":"2026-03-01T09:00:00Z","id":"r1"},"setting":{},"start":{"list":["x","y"]}`
	want := []string{
		`{` + run + `}`, `{"a":{"n":1},` + run + `}`,
		`{"a":{"n":2},"index":1,"item":"x",` + run + `}`, `{"a":{"n":2},"index":1,"item":"x",` + strings.Replace(run, `"setting"`, `"s":{"n":3},"setting"`, 1) + `}`,
		`{"a":{"n":2},"index":2,"item":"y",` + run + `}`, `{"a":{"n":2},"index":2,"item":"y",` + strings.Replace(run, `"setting"`, `"s":{"n":5},"setting"`, 1) + `}`,
	}
	if g.run.State.Ended != "done" || !slices.Equal(given, want) {
		t.Errorf("%s, given\n%s\nwant\n%s", g.run.State.Ended, strings.Join(given, "\n"), strings.Join(want, "\n"))
	}
}

// ─── how it ends ─────────────────────────────────────────────────────────────

// What a script asks for and doesn't get ends its step with that reason; no
// answer is asked for again after 1 and after 5 minutes, as in an action.
func TestRC35WhatFollowsAnAsk(t *testing.T) {
	ok, no, none := Outcome{Kind: Answered, Answer: `{"n":1}`}, Outcome{Kind: Refused, Code: "not-now", Details: "theirs"}, Outcome{Kind: NoAnswer}
	plan := func(o Outcome) Outcome { o.Plan = true; return o }
	for _, c := range []struct {
		name  string
		tries []Outcome
		after time.Duration
		ends  string
	}{
		{"answered", []Outcome{ok}, 0, "done"},
		{"refused", []Outcome{no}, 0, "failed refused"},
		{"the titles changed", []Outcome{{Kind: Refused, Code: selectionChanged}}, 0, "failed selection-changed"},
		{"no answer, then one", []Outcome{none, ok}, time.Minute, "done"},
		{"no answer", []Outcome{none, none, none}, 6 * time.Minute, "failed no-answer"},
		{"no answer, then refused", []Outcome{none, no}, time.Minute, "failed no-answer"},
		{"changed", []Outcome{{Kind: Never, Reason: commandChanged}}, 0, "failed command-changed"},
		{"too large", []Outcome{{Kind: TooLarge}}, 0, "failed answer-too-large"},
		{"past a script's", []Outcome{{Kind: Answered, Answer: `{"x":"` + strings.Repeat("x", script.MostAnswer) + `"}`}}, 0, "failed over-limit"},
		{"the declaration unread", []Outcome{plan(Outcome{Kind: Silent}), ok}, time.Minute, "done"},
		{"it may not go on now", []Outcome{{Kind: Held}, ok}, 0, "done"},
	} {
		for _, kind := range []string{wantsCall, wantsPlan} {
			t.Run(c.name+", "+kind, func(t *testing.T) {
				g := scriptRig(t, func(p *play, _ M) M { return p.ask(kind, "catalog do", M{}) }, "")
				began := g.now
				for _, o := range c.tries {
					if kind == wantsPlan {
						o.Plan = true
					}
					a := g.call(o)
					if a.Key != "r1/a:1/1" || a.Number != 1 {
						t.Errorf("%+v", a)
					}
				}
				if got := g.now.Sub(began); got != c.after {
					t.Errorf("over after %s, want %s", got, c.after)
				}
				want := c.ends
				if c.name == "no answer, then refused" && kind == wantsPlan {
					want = "failed refused" // a plan changes nothing, whether it was made or not
				}
				if got := g.ends(); got != want {
					t.Errorf("%s, want %s: %s", got, want, g.lines())
				}
			})
		}
	}
	// Whichever step its failed names, a changed command ends the run, and all
	// else goes there.
	for reason, want := range map[string]string{commandChanged: "failed command-changed", "not-declared": "done"} {
		g := scriptRig(t, callsOnce, "    failed: b\n  - id: b\n    kind: end\n    outcome: done\n")
		g.call(Outcome{Kind: Never, Plan: true, Reason: reason, Details: "plan: not asked"})
		if got := g.ends(); got != want {
			t.Errorf("%s: %s, want %s", reason, got, want)
		}
	}
}

// Why a script gave nothing stands with its exit, and where in its code.
func TestRC35WhyAScriptFailed(t *testing.T) {
	for _, reason := range []string{script.ScriptError, script.OverLimit, script.NotDeclared, script.ValueMissing} {
		g := scriptRig(t, callsOnce, "")
		g.write(Entry{Kind: kindPlace})
		g.write(g.next().Entries...)
		g.gave(script.Result{Reason: reason, Details: "x: 1", Line: 7})
		if e := g.lastEntry(t, 0); e.Kind != kindExit || e.Reason != reason || e.Details != "x: 1" || e.Line != 7 || g.ends() != "failed "+reason {
			t.Errorf("%s: %+v", reason, e)
		}
	}
	// A start from the beginning that ends at a limit the one before didn't come
	// to is over the limit: it says nothing of the script having changed.
	n := 0
	g := scriptRig(t, func(p *play, _ M) M {
		p.call("catalog do", M{"x": 1})
		n++
		panic(script.Result{Reason: script.OverLimit, Details: "memory: 64 MiB"})
	}, "")
	g.call(Outcome{Kind: Answered, Answer: "{}"})
	if got := g.ends(); got != "failed over-limit" || n != 1 || len(g.run.State.Reasons) != 1 {
		t.Errorf("%s after %d: %s", got, n, g.lines())
	}
	// One that asks for something else is one that changed.
	g = scriptRig(t, func(p *play, _ M) M {
		n++
		return p.call("catalog do", M{"x": n})
	}, "")
	g.call(Outcome{Kind: Answered, Answer: "{}"})
	if got := g.ends(); got != "failed script-error" {
		t.Errorf("%s: %s", got, g.lines())
	}
	// And so is one that asks for less.
	g = scriptRig(t, func(p *play, _ M) M {
		if len(p.job.Asked) == 0 {
			p.call("catalog do", M{"x": 1})
		}
		return M{}
	}, "")
	g.call(Outcome{Kind: Answered, Answer: "{}"})
	if got := g.ends(); got != "failed script-error" {
		t.Errorf("%s: %s", got, g.lines())
	}
}

// Each ask is tried by itself: what became of the tries of the one before counts
// for nothing, neither how many they were, nor that nobody knows of one of them,
// nor when it was sent first.
func TestRC35EachAskIsTriedAnew(t *testing.T) {
	ok, no, none := Outcome{Kind: Answered, Answer: "{}"}, Outcome{Kind: Refused, Code: "no"}, Outcome{Kind: NoAnswer}
	two := func(t *testing.T) *rig {
		return scriptRig(t, func(p *play, _ M) M {
			p.call("catalog do", M{"x": 1})
			return p.call("catalog do", M{"x": 2})
		}, "")
	}
	t.Run("a refusal", func(t *testing.T) {
		g := two(t)
		for _, o := range []Outcome{none, ok, no} {
			g.call(o)
		}
		if got := g.ends(); got != "failed refused" {
			t.Errorf("%s: %s", got, g.lines())
		}
	})
	t.Run("the tries", func(t *testing.T) {
		g := two(t)
		for _, o := range []Outcome{none, none, ok} {
			g.call(o)
		}
		began := g.now
		for range 3 {
			if a := g.call(none); a.Number != 2 {
				t.Fatalf("%+v: %s", a, g.lines())
			}
		}
		if got := g.ends(); got != "failed no-answer" || g.now.Sub(began) != 6*time.Minute {
			t.Errorf("%s after %s: %s", got, g.now.Sub(began), g.lines())
		}
	})
	t.Run("the six days", func(t *testing.T) {
		g := two(t)
		g.call(none)
		g.now = g.now.Add(4 * 24 * time.Hour)
		g.call(ok)
		first := g.now
		g.call(none)
		g.now = first.Add(mostSending - time.Second)
		if a := g.on(); a.Do != Again || a.Number != 2 {
			t.Fatalf("%+v: %s", a, g.lines())
		}
		g.now = first.Add(mostSending)
		if got := g.ends(); got != "failed no-answer" {
			t.Errorf("%s: %s", got, g.lines())
		}
	})
}

// A plan holds for a script as long as for any other step: for as long as a pause
// takes while its call was not sent, and once that was sent, while it may be sent
// again. What was held is sent as it was written.
func TestRC35APlanHoldsAsLongAsAnyStepsDoes(t *testing.T) {
	steps := map[string]func(*testing.T) *rig{
		"action": func(t *testing.T) *rig { return newRig(t, parsed(t, flowText(oneAction)), nil, nil) },
		"script": func(t *testing.T) *rig {
			g := scriptRig(t, func(p *play, _ M) M {
				p.plan("catalog do", M{"x": 1})
				return p.call("catalog do", M{"x": 1})
			}, "")
			g.call(Outcome{Kind: Answered, Plan: true, Answer: `{"count":7}`})
			return g
		},
	}
	for name, start := range steps {
		for _, c := range []struct {
			came Outcome
			ends string
		}{{Outcome{Kind: Held}, ""}, {Outcome{Kind: NoAnswer}, "failed no-answer"}} {
			g := start(t)
			g.call(c.came)
			request := g.texts[fmt.Sprint(g.run.State.Cur.Request, "/", partRequest)]
			g.write(Paused())
			g.now = g.now.Add(10 * 24 * time.Hour)
			g.run = g.again()
			g.write(Resumed())
			a := g.on()
			if c.ends != "" {
				if got := g.ends(); got != c.ends {
					t.Errorf("%s, sent before the pause: %s, want %s", name, got, c.ends)
				}
				continue
			}
			if a.Do != Again || a.Request != request || request == "" {
				t.Errorf("%s, held by the pause: %+v, not %s again", name, a, request)
			}
		}
	}
	// And one that is asked for after the pause goes by the plan the script saw.
	g := steps["script"](t)
	g.write(Paused())
	g.now = g.now.Add(10 * 24 * time.Hour)
	g.run = g.again()
	g.write(Resumed())
	if a := g.on(); a.Do != Call || a.Wants != wantsCall || a.Seen != `{"count":7}` {
		t.Errorf("asked for after the pause: %+v", a)
	}
}

// A script begins with a place among the 10, also where a pause took it.
func TestRC35AScriptNeedsAPlace(t *testing.T) {
	g := scriptRig(t, callsOnce, "")
	a := g.next()
	for ; a.Do == Write || a.Do == AskPlace; a = g.next() {
		if a.Do == AskPlace {
			a.Entries = []Entry{{Kind: kindPlace}}
		}
		g.write(a.Entries...)
	}
	if a.Do != Script {
		t.Fatalf("%+v", a)
	}
	g.write(Paused())
	g.write(Resumed())
	if a := g.next(); a.Do != AskPlace {
		t.Fatalf("after a pause: %+v", a)
	}
	g.write(Entry{Kind: kindPlace})
	if a := g.next(); a.Do != Script {
		t.Errorf("with its place: %+v", a)
	}
}

// waitsForPlace is a script that waits for its place.
type waitsForPlace struct{ waits func() }

func (s waitsForPlace) RunMade(context.Context, string, func() (script.Job, error)) (script.Result, error) {
	s.waits()
	return script.Result{Answer: json.RawMessage("{}")}, nil
}

// Whoever waits for the scripts' place has not the turn at what is long.
func TestRC35WhoWaitsForItsPlaceHasNoTurn(t *testing.T) {
	g := scriptRig(t, callsOnce, "")
	g.write(Entry{Kind: kindPlace})
	g.write(g.next().Entries...)
	var l *Loop
	taken := -1
	l = New(Config{Scripts: waitsForPlace{func() { taken = len(l.long) }}})
	h := &holding{run: g.run, light: context.Background(), mail: mail{there: make(chan struct{}, 1)}, lanes: map[string]*lane{}}
	ln := l.lane(h, "")
	if !ln.turn.try() || len(l.long) != 1 {
		t.Fatal("nobody has the turn")
	}
	l.script(h, "", ln)
	<-h.mail.there
	if taken != 0 {
		t.Errorf("%d have the turn while the script waits", taken)
	}
}

// ─── its limits ──────────────────────────────────────────────────────────────

func TestRC35WhatAScriptTakes(t *testing.T) {
	// What it is given: 256 KiB, and past that the sizes say what is long.
	text := func(n int) string { return strings.Repeat("x", n) }
	size := len(`{"start":{"n":""},"setting":{},"run":{"id":"r1","began":"2026-03-01T09:00:00Z"}}`)
	for n, want := range map[int]string{script.MostInput - size - 4: "done", script.MostInput - size + 9: "failed over-limit"} {
		g := newRig(t, parsed(t, flowText("  - id: a\n    kind: script\n    code: it\n")), M{"n": text(n)}, nil)
		g.scripts = &programs{of: map[string]program{"it": func(*play, M) M { return M{} }}}
		if got := g.ends(); got != want {
			t.Errorf("%d bytes: %s, want %s", n, got, want)
		} else if e := g.lastEntry(t, 1); want != "done" && !strings.HasPrefix(e.Details, fmt.Sprintf("input: %d of %d, start: %d, run: ", n+size+1, script.MostInput, n+8)) {
			t.Errorf("the sizes are %q", e.Details)
		}
	}
	// What its asks answer together: 1 MiB.
	big := `{"x":"` + text(script.MostAnswer-8) + `"}`
	g := scriptRig(t, func(p *play, _ M) M {
		for i := range 5 {
			p.call("catalog do", M{"x": i})
		}
		return M{}
	}, "")
	for range 5 {
		g.call(Outcome{Kind: Answered, Answer: big})
	}
	if got, e := g.ends(), g.lastEntry(t, 1); got != "failed over-limit" || e.Details != fmt.Sprintf("answers: %d of %d", 5*script.MostAnswer, script.MostAnswers) {
		t.Errorf("%s, %q: %s", got, e.Details, g.lines())
	}
	// What is kept: the last bytes.
	for left, fits := range map[int64]bool{7: true, 6: false} { // {"x":1}
		for _, is := range []script.Result{{Answer: json.RawMessage(`{"x":1}`)}, {Ask: &script.Ask{Kind: wantsCall, Command: "catalog do", With: json.RawMessage(`{"x":1}`)}}} {
			g := scriptRig(t, callsOnce, "")
			g.write(Entry{Kind: kindPlace})
			g.write(g.next().Entries...)
			g.run.State.Kept = mostKept - left
			entries, err := g.run.ScriptedOf(&g.run.State.Line, is, g.load)
			if err != nil || (entries[0].Reason == "") != fits || !fits && entries[0].Reason != answerTooLarge {
				t.Errorf("%d bytes are left: %+v, %v", left, entries, err)
			}
		}
	}
}

// Each ask counts as a step: the one past the number ends the run, and nothing
// is called for it.
func TestRC35AsksAreSteps(t *testing.T) {
	for _, c := range []struct{ steps, straight, calls int }{{mostSteps - 3, 0, 2}, {0, mostStraight - 3, 2}} {
		g := scriptRig(t, func(p *play, _ M) M {
			for range 9 {
				p.call("catalog do", M{})
			}
			return M{}
		}, "")
		g.run.State.Steps, g.run.State.Straight = c.steps, c.straight
		calls := 0
		for a := g.lightly(t); a.Do == Call; a = g.lightly(t) {
			calls++
			e, _ := g.run.Ready(a.Key, "", "{}")
			g.add(t, e)
			entries, err := g.run.Came(Outcome{Kind: Answered, Answer: "{}"}, g.now, g.load)
			if err != nil {
				t.Fatal(err)
			}
			g.add(t, entries...)
		}
		if s := g.run.State; calls != c.calls || s.Ended+" "+s.Reason != "failed over-limit" {
			t.Errorf("%+v: %d calls, %s %s", c, calls, s.Ended, s.Reason)
		}
	}
}

// add is write, and lightly on, without the state held to the log's, as a test
// sets a part of that itself.
func (g *rig) add(t *testing.T, entries ...Entry) {
	t.Helper()
	stored, _, err := g.run.add(entries, g.now)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range stored {
		for part, text := range x.Texts {
			g.texts[fmt.Sprint(x.Number, "/", part)] = text
		}
		g.log = append(g.log, x)
	}
}

func (g *rig) lightly(t *testing.T) Action {
	t.Helper()
	for {
		a := g.next()
		entries := a.Entries
		switch a.Do {
		case AskPlace:
			entries = []Entry{{Kind: kindPlace}}
		case Script:
			job, err := g.run.jobOf(&g.run.State.Line)(g.load)
			if err == nil {
				entries, err = g.run.ScriptedOf(&g.run.State.Line, g.scripts.run(job), g.load)
			}
			if err != nil {
				t.Fatal(err)
			}
		default:
			if a.Do != Write {
				return a
			}
		}
		g.add(t, entries...)
	}
}

// ─── what stays with its service ─────────────────────────────────────────────

// A script holds all it was given and all its asks answered: where one of that
// stays with its service, it calls no other.
func TestRC35WhatAScriptMayPassOn(t *testing.T) {
	for _, c := range []struct {
		before, calls, asks, ends string
	}{
		{"catalog list", "catalog do", "catalog do", ""},
		{"example items", "catalog do", "catalog do", ""},
		{"example mute", "catalog do", "catalog do", "not-declared"},
		{"example people", "catalog do", "catalog do", "not-declared"},
		{"example mute", "example items", "example items", ""},
		{"catalog list", "example mute, catalog do", "catalog do", "not-declared"},
		{"catalog list", "example mute, catalog do", "example mute", ""},
		{"catalog unknown", "example items", "example items", "not-declared"},
	} {
		for _, kind := range []string{wantsPlan, wantsCall} {
			g := newRig(t, parsed(t, flowText("  - id: a\n    kind: action\n    command: "+c.before+"\n    next: s\n  - id: s\n    kind: script\n    calls: ["+c.calls+"]\n    code: it\n")), nil, nil)
			g.scripts = &programs{of: map[string]program{"it": func(p *play, _ M) M { return p.ask(kind, c.asks, M{"x": 1}) }}}
			g.call(Outcome{Kind: Answered, Answer: "{}"})
			if a := g.on(); (a.Do == Call) != (c.ends == "") {
				t.Errorf("%+v, %s: %+v", c, kind, a)
			} else if c.ends != "" {
				if e := g.lastEntry(t, 1); e.Reason != c.ends || e.Field != "calls" || e.Details != "command: "+c.asks || g.count(kindWants) != 0 {
					t.Errorf("%+v, %s: %+v", c, kind, e)
				}
			}
		}
	}
	// Who answered an ask goes to nobody.
	g := newRig(t, parsed(t, flowText("  - id: a\n    kind: ask\n    show:\n      x: y\n    yes: s\n  - id: s\n    kind: script\n    calls: [catalog do]\n    code: it\n")), nil, nil)
	if !g.run.Flow.strayCall("s", "catalog do") || !flow.SaysWho(g.run.Flow.Def, nil) {
		t.Error("a script passes on who answered")
	}
}

// A portal-api from before scripts doesn't take a run that has one; a fact counts
// for a wait behind a script that calls, as behind an action, and behind one that
// doesn't as behind a choice; and a command of its calls that was changed ends the
// run, whatever stands under failed.
func TestRC35WhatAScriptIsToTheRest(t *testing.T) {
	f := NewFlow(parsed(t, flowText("  - id: a\n    kind: script\n    calls: [catalog do]\n    code: x\n    next: b\n"+
		"  - id: b\n    kind: script\n    code: x\n    next: c\n  - id: c\n    kind: end\n    outcome: done\n")), nil)
	if !f.newer() || NewFlow(parsed(t, flowText("  - id: c\n    kind: end\n    outcome: done\n")), nil).newer() {
		t.Error("an older portal-api takes the run")
	}
	if !f.acts("a") || f.acts("b") {
		t.Errorf("one that calls acts: %t, one that doesn't: %t", f.acts("a"), f.acts("b"))
	}
	if !f.changed("a", commandChanged) || f.changed("b", commandChanged) || f.changed("a", "refused") {
		t.Error("a changed command ends the run where a script calls one, and only then")
	}
}

// ─── a model ─────────────────────────────────────────────────────────────────

// 300 scripts that ask at random for what their answers say, with ends of every
// kind, pauses and a new portal-api between any two entries: each call is made
// once, with the number, the inputs and the plan the script had, and its answer
// is what the script computes from what the services said, all at once.
func TestRC35RandomScriptsAgainstAModel(t *testing.T) {
	ended, restarts, asks := map[string]int{}, 0, 0
	for seed := range 300 {
		r := rand.New(rand.NewPCG(uint64(seed), 20261231))
		kinds, shape := make([]int, 12), r.IntN(1000)
		for i := range kinds {
			kinds[i] = r.IntN(4)
		}
		// it is the script: what it asks for next depends on all that was answered.
		it := func(ask func(kind, command string, with M) M) M {
			sum := shape
			for i := range len(kinds) {
				if sum%11 == 0 {
					break
				}
				kind, with := wantsCall, M{"x": sum % 3}
				if kinds[i] == 0 {
					kind = wantsPlan
				}
				got, _ := number(ask(kind, []string{"catalog do", "catalog list"}[sum%2], with)["n"])
				n, _ := got.Int64()
				sum += int(n) + i
			}
			return M{"sum": sum}
		}
		g := scriptRig(t, func(p *play, _ M) M { return it(p.ask) }, "    next: z\n  - id: z\n    kind: wait\n    for: \"{start.gone}\"\n")
		answers, sent := []Outcome{}, []string{} // of each ask in turn, as the services said
		// lost is of the ask that is open: how many of its tries nobody knows of;
		// before, of each that was answered.
		lost, before := 0, []int{}
		said := func(o Outcome, as string) {
			if o.Kind == NoAnswer {
				lost++
				return
			}
			answers, sent, before, lost = append(answers, o), append(sent, as), append(before, lost), 0
		}
		requests := map[string]string{}
		answer := func(plan bool) Outcome {
			o := Outcome{Plan: plan, Kind: []Came{Answered, Answered, Answered, Answered, Answered, Answered, Answered, NoAnswer, NoAnswer, Refused}[r.IntN(10)]}
			if o.Kind == Refused && r.IntN(3) > 0 {
				o.Kind = Answered
			}
			o.Answer = fmt.Sprintf(`{"n":%d}`, r.IntN(50))
			return o
		}
		for g.run.State.Ended == "" {
			if r.IntN(3) == 0 {
				g.run = g.again()
				restarts++
			}
			g.now = g.now.Add(time.Duration(r.IntN(2000)) * time.Millisecond)
			if r.IntN(20) == 0 && !g.run.State.Paused && (g.run.State.Cur == nil || !g.run.State.Cur.Flying) {
				g.write(Paused())
			}
			switch a := g.next(); a.Do {
			case Write:
				g.write(a.Entries...)
			case AskPlace:
				g.write(Entry{Kind: kindPlace})
			case Wait:
				if g.run.State.Paused {
					g.write(Resumed())
				} else {
					g.now = a.Until
				}
			case Script:
				if r.IntN(4) > 0 { // else it was cut, and nothing of it is there
					g.script()
				}
			case Call, Again:
				if a.Wants == wantsPlan {
					o := answer(true)
					g.came(o)
					said(o, fmt.Sprintf("plan %s %s %d", a.Command, a.With, a.Number))
					continue
				}
				request := a.Request
				if a.Do == Call {
					request = fmt.Sprintf("call %s %s %d %s", a.Command, a.With, a.Number, a.Seen)
					e, _ := g.run.Ready(a.Key, "", request)
					g.write(e)
				} else {
					g.write(a.Entries...)
				}
				if was, there := requests[a.Key]; there && was != request {
					t.Fatalf("seed %d: %s was sent as %s and is sent as %s", seed, a.Key, was, request)
				}
				requests[a.Key] = request
				if r.IntN(8) == 0 {
					g.run = g.again() // whoever sent it is gone
					lost++
					continue
				}
				o := answer(false)
				g.came(o)
				said(o, request)
			default:
				t.Fatalf("seed %d: %+v", seed, a)
			}
		}
		// The model: the script by itself, against those answers in their order.
		n, calls, reason := 0, 1, ""
		plans := map[string][]string{} // by command and inputs, those no call went by
		want := []string{}
		var sum M
		func() {
			defer func() {
				if x := recover(); x != nil {
					reason = x.(string)
				}
			}()
			sum = it(func(kind, command string, with M) M {
				if n == len(answers) {
					if lost != 3 {
						t.Fatalf("seed %d: over after %d tries: %s", seed, lost, g.lines())
					}
					panic(noAnswer)
				}
				o, of := answers[n], command+written(with)
				line := fmt.Sprintf("%s %s %s %d", kind, command, written(with), calls)
				if n++; kind == wantsCall {
					seen := ""
					if all := plans[of]; len(all) > 0 {
						seen, plans[of] = all[len(all)-1], all[:len(all)-1]
					}
					line += " " + seen
					calls++
				}
				if want = append(want, line); o.Kind == Refused {
					if kind == wantsCall && before[n-1] > 0 {
						panic(noAnswer) // nobody knows what became of the try before
					}
					panic("refused")
				}
				if kind == wantsPlan {
					plans[of] = append(plans[of], o.Answer)
				}
				is, _ := decode([]byte(o.Answer))
				return is.(M)
			})
		}()
		asks += len(want)
		if !slices.Equal(sent, want) {
			t.Fatalf("seed %d: asked\n%s\nwant\n%s\nof %s", seed, strings.Join(sent, "\n"), strings.Join(want, "\n"), g.lines())
		}
		is := g.run.State.Reasons["a"]
		if is != reason {
			t.Fatalf("seed %d: it ended by %q, want %q: %s", seed, is, reason, g.lines())
		}
		if reason == "" {
			if gave, err := g.load(g.run.State.Answers["a"], partAnswer); err != nil || gave != written(sum) {
				t.Fatalf("seed %d: it gave %s, want %s, %v", seed, gave, written(sum), err)
			}
		}
		ended[reason]++
	}
	t.Logf("%d asks, %d restarts, ended %v", asks, restarts, ended)
	if ended[""] < 50 || ended["refused"] < 20 || ended[noAnswer] < 5 || asks < 600 {
		t.Errorf("too few came there: %d asks, %v", asks, ended)
	}
}

// ─── at the loop ─────────────────────────────────────────────────────────────

const scripted = `  - id: a
    kind: script
    calls: [catalog do]
    code: counts
    next: t
  - id: t
    kind: tell
    title: counted
    show:
      n: "{a.n}"
    next: u
  - id: u
    kind: action
    command: catalog do
`

func counts(p *play, _ M) M {
	p.plan("catalog do", M{"x": 1})
	n := p.call("catalog do", M{"x": 1})["n"]
	m := p.call("catalog do", M{"y": n})["n"]
	return M{"n": m}
}

// Whatever happens to the portal-api that has a run whose script goes on, another
// takes it up, and each call is done once.
func TestRC35EndedAnywhereInAScript(t *testing.T) {
	b := newLab(t)
	b.scripts.of["counts"] = counts
	b.svc.say = func(c Calling) Outcome { return Outcome{Kind: Answered, Answer: fmt.Sprintf(`{"n":%d}`, c.Call)} }
	first := map[string]bool{}
	b.svc.lost = func(c Calling, _ int) bool {
		// The first answer of the script's second call doesn't arrive.
		if c.Step != "a:1" || c.Call != 2 || first[c.Run] {
			return false
		}
		first[c.Run] = true
		return true
	}
	b.endedAnywhere(scripted, 3)
}

// Two portal-apis with 24 such runs: every call is done once, and in each of
// them one script runs at a time.
func TestRC35TwoRunScripts(t *testing.T) {
	b := newLab(t)
	b.scripts.of["counts"] = counts
	b.svc.say = func(c Calling) Outcome { return Outcome{Kind: Answered, Answer: fmt.Sprintf(`{"n":%d}`, c.Call)} }
	a := approved(t, b.st, "own.a", flowText(scripted, "runs:\n  at-once: 20\n"))
	a.Settings = M{"n": 5}
	ids := []string{}
	for range 24 {
		ids = append(ids, begin(t, b.st, a))
	}
	one, two := b.start(labStore(t, ""), nil), b.start(labStore(t, ""), nil)
	want := ""
	for _, id := range ids {
		if got := b.ends(id); got != "done" {
			t.Fatalf("%s: %s", got, b.log(id))
		}
		if is := b.log(id); want == "" {
			want = is
		} else if is != want {
			t.Errorf("one log is\n%s\nanother\n%s", want, is)
		}
	}
	one.stop()
	two.stop()
	for key, n := range b.svc.took() {
		if n != len(ids) {
			t.Errorf("%s: done %d times for %d runs", key, n, len(ids))
		}
	}
	if len(b.svc.took()) != 3 {
		t.Errorf("done %v", b.svc.took())
	}
}

// One fails beside a line whose script runs: what comes of that is dropped, and
// it asks for nothing any more.
func TestRC35AScriptBesideAFailure(t *testing.T) {
	b := newLab(t)
	b.scripts.of["calls once"] = callsOnce
	failed := make(chan bool)
	b.scripts.before = func(context.Context) { <-failed }
	b.svc.before = func(_ context.Context, c Calling, _ bool) *Outcome {
		if strings.HasSuffix(c.Step, "x:1") {
			return &Outcome{Kind: Refused, Code: "no"}
		}
		return nil
	}
	b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText("  - id: a\n    kind: parallel\n    branches:\n      - name: one\n        first: s\n        steps:\n"+
		"          - id: s\n            kind: script\n            calls: [catalog do]\n            code: calls once\n      - name: two\n        first: x\n        steps:\n"+
		"          - id: x\n            kind: action\n            command: catalog do\n")))
	b.is("the other failed", `SELECT count(*) = 1 FROM automation_run_log WHERE run = $1 AND kind = 'exit'`, id)
	close(failed)
	if got := b.ends(id); got != "failed refused" || len(b.svc.took()) != 0 || strings.Contains(b.log(id), kindWants) {
		t.Errorf("%s, done %v: %s", got, b.svc.took(), b.log(id))
	}
}
