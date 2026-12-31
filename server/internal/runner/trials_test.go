package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/script"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A test of a flow and the portal-api that carries it out: killed at each point,
// out of time, in a loop, at a fault. What it may call and what it takes in place
// of a call is tested with the services as portal-api calls them (package api).

// trialServices are a test's: list reads, and do changes something.
type trialServices struct {
	b *lab

	mu   sync.Mutex
	sent []string // by test and step
	// send comes in place of a call's answer.
	send func(ctx context.Context, c Calling) *Outcome
}

func (s *trialServices) going(c Calling) bool {
	going, err := s.b.st.TestGoing(context.Background(), c.Run, c.Automation)
	return err == nil && going
}

func (s *trialServices) Prepare(_ context.Context, c Calling, with string) (Prepared, Outcome, bool) {
	if !s.going(c) {
		return Prepared{}, Outcome{Kind: Held}, false
	}
	return Prepared{Request: `{"with":` + with + `}`, Unsent: c.Command != "catalog list"}, Outcome{}, true
}

func (s *trialServices) Plan(_ context.Context, c Calling, _ string) Outcome {
	if !s.going(c) {
		return Outcome{Kind: Held}
	}
	return Outcome{Kind: Answered, Answer: `{"count":2}`}
}

func (s *trialServices) Send(ctx context.Context, c Calling, _ string) Outcome {
	if !s.going(c) {
		return Outcome{Kind: Held}
	}
	s.mu.Lock()
	s.sent = append(s.sent, c.Run+" "+c.Step)
	s.mu.Unlock()
	if c.Command != "catalog list" {
		s.b.t.Errorf("a test sends %s", c.Command)
	}
	if s.send != nil {
		if o := s.send(ctx, c); o != nil {
			return *o
		}
	}
	return Outcome{Kind: Answered, Answer: `{"n":1}`}
}

func (s *trialServices) Limit(context.Context, Calling) (time.Duration, Outcome, bool) {
	s.b.t.Error("a test asks how long to wait")
	return 0, Outcome{Kind: Unasked}, false
}

func (s *trialServices) Look(context.Context, Calling, string, AnsweredAt) (Outcome, bool) {
	return Outcome{Kind: Answered, Answer: `{"state":"running"}`}, true
}

func (s *trialServices) sentOf(id string) (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, x := range s.sent {
		if strings.HasPrefix(x, id+" ") {
			n++
		}
	}
	return n
}

func (b *lab) trials(lasts time.Duration) *Trials {
	b.t.Helper()
	t := NewTrials(TrialConfig{Store: b.st, Scripts: b.scripts.one(), Gate: NewGate(), Zone: time.UTC, Lasts: lasts})
	b.t.Cleanup(t.Close)
	return t
}

// tested is a test of the code by that admin.
func (b *lab) tested(code, admin string, s Services) TestAsked {
	b.t.Helper()
	return TestAsked{Automation: "own.a", Revision: 1, Code: code, Declared: sampleDeclared, Def: parsed(b.t, code), Start: "by-hand", Input: `{"n":9,"list":["x","y"]}`,
		BySub: admin, ByName: admin, Services: s, Clean: func(_, answer string) string { return answer },
		Answers: map[string]Typed{"b": {Answer: json.RawMessage(`{"n":2}`)}}}
}

// trial is how a test stands, with its log.
func (b *lab) trial(id string) (state, log string) {
	b.t.Helper()
	scan(b.t, b.st, &state, `SELECT concat_ws(' ', state, nullif(reason, '')) FROM automation_tests WHERE id = $1`, id)
	scan(b.t, b.st, &log, `SELECT string_agg(number || ' ' || entry, E'\n' ORDER BY number) FROM automation_test_log WHERE run = $1`, id)
	return state, log
}

const trialSteps = "  - id: a\n    kind: action\n    command: catalog list\n    until-done: true\n    next: b\n" +
	"  - id: b\n    kind: action\n    command: catalog do\n    with:\n      x: \"{a.n}\"\n    next: s\n" +
	"  - id: s\n    kind: script\n    calls: [catalog list]\n    code: asks\n    next: e\n" +
	"  - id: e\n    kind: each\n    in: \"{start.list}\"\n    first: r\n    next: t\n    steps:\n      - id: r\n        kind: action\n        command: catalog list\n" +
	"  - id: t\n    kind: tell\n    show:\n      n: \"{b.n}\"\n"

// Whatever a portal-api was doing for a test as it died, the test is over a
// minute later, the admin begins another at once, and the dead one, should it
// live after all, calls and writes nothing more.
func TestATestIsKilledAtEachPoint(t *testing.T) {
	b := newLab(t)
	b.scripts.of["asks"] = func(p *play, _ M) M { return p.call("catalog list", M{"x": 1}) }
	svc := &trialServices{b: b}
	asked := b.tested(flowText(trialSteps), "first", svc)

	points := []string{}
	whole := b.trials(0)
	whole.at = func(point string) { points = append(points, point) }
	id, err := whole.Begin(context.Background(), asked)
	if err != nil {
		t.Fatal(err)
	}
	whole.work.Wait()
	if state, log := b.trial(id); state != "done" {
		t.Fatalf("it is %s: %s", state, log)
	}
	calls := svc.sentOf(id)
	for _, point := range []string{"write", "written", "send", "sent"} {
		if !slices.Contains(points, point) {
			t.Fatalf("nothing comes to %s: %v", point, points)
		}
	}
	if calls != 4 {
		t.Fatalf("a whole test makes %d calls", calls)
	}

	for n, point := range points {
		dies, lives, seen := make(chan bool), make(chan bool), 0
		dead := b.trials(0)
		live := sync.OnceFunc(func() { close(lives) })
		t.Cleanup(live) // before dead is closed, which waits for it
		dead.at = func(string) {
			if seen++; seen == n+1 {
				dies <- true
				<-lives
			}
		}
		id, err := dead.Begin(context.Background(), asked)
		if err != nil {
			t.Fatal(err)
		}
		<-dies
		name := fmt.Sprintf("dead at %s, %d of %d", point, n+1, len(points))
		sent := svc.sentOf(id)
		was, _ := b.trial(id)
		b.later(59 * time.Second)
		other := b.trials(0)
		var goes *store.TestGoesOnError
		if was == "running" {
			if _, err := other.Begin(context.Background(), asked); !errors.As(err, &goes) || goes.ID != id {
				t.Errorf("%s: another begins within its minute: %v", name, err)
			}
		}
		b.later(2 * time.Second)
		next, err := other.Begin(context.Background(), asked)
		if err != nil {
			t.Fatalf("%s: no other begins: %v", name, err)
		}
		want := "failed runner-stopped"
		if was != "running" {
			want = was
		}
		state, log := b.trial(id)
		var ends int
		scan(t, b.st, &ends, `SELECT count(*) FROM automation_test_log WHERE run = $1 AND kind = 'end'`, id)
		if state != want || ends != 1 {
			t.Errorf("%s: it is %s: %s", name, state, log)
		}
		live()
		dead.work.Wait()
		if now, after := b.trial(id); now != state || after != log {
			t.Errorf("%s: it lives on: %s, %s", name, now, after)
		}
		if svc.sentOf(id) != sent {
			t.Errorf("%s: it calls %d times more", name, svc.sentOf(id)-sent)
		}
		other.work.Wait()
		if state, log := b.trial(next); state != "done" || svc.sentOf(next) != calls {
			t.Errorf("%s: the next is %s after %d calls: %s", name, state, svc.sentOf(next), log)
		}
	}
	var left int
	if scan(t, b.st, &left, `SELECT (SELECT count(*) FROM automation_tests WHERE ended_at IS NULL) + (SELECT count(*) FROM automation_runs)`); left != 0 {
		t.Errorf("%d tests go on or are runs", left)
	}
}

// What goes on for too long ends by itself: the time of a test, and the steps of a
// loop, as its waits are no waits.
func TestATestEndsByItself(t *testing.T) {
	b := newLab(t)
	svc := &trialServices{b: b}
	svc.send = func(ctx context.Context, _ Calling) *Outcome {
		<-ctx.Done()
		return &Outcome{Kind: NoAnswer}
	}
	short := b.trials(200 * time.Millisecond)
	id, err := short.Begin(context.Background(), b.tested(flowText(trialSteps), "first", svc))
	if err != nil {
		t.Fatal(err)
	}
	short.work.Wait()
	if state, log := b.trial(id); state != "failed over-limit" {
		t.Errorf("out of time it is %s: %s", state, log)
	}

	trials := b.trials(0)
	round := "  - id: a\n    kind: wait\n    for: 1h\n    next: c\n  - id: c\n    kind: choose\n    value: \"{start.n}\"\n    cases:\n      - name: again\n        is: [9]\n        next: a\n"
	if id, err = trials.Begin(context.Background(), b.tested(flowText(round), "first", svc)); err != nil {
		t.Fatal(err)
	}
	trials.work.Wait()
	var began int
	scan(t, b.st, &began, `SELECT count(*) FROM automation_test_log WHERE run = $1 AND kind = 'step'`, id)
	if state, _ := b.trial(id); state != "failed over-limit" || began != mostStraight {
		t.Errorf("round and round it is %s after %d steps", state, began)
	}
}

// While a call goes on for long, the process says that it still has the test: no
// other ends it, and it goes on behind the call.
func TestALongCallKeepsItsTest(t *testing.T) {
	b := newLab(t)
	svc := &trialServices{b: b}
	trials := b.trials(0)
	beats := make(chan bool)
	over := make(chan bool)
	trials.beats = time.Millisecond
	trials.beaten = func() {
		select {
		case beats <- true:
		case <-over:
		}
	}
	svc.send = func(context.Context, Calling) *Outcome {
		defer close(over)
		for range 3 {
			b.later(50 * time.Second)
			for range 2 { // the second began after that
				select {
				case <-beats:
				case <-time.After(20 * time.Second):
					t.Error("nothing says that the test goes on")
					return nil
				}
			}
			if err := b.st.EndDeadTests(context.Background()); err != nil {
				t.Error(err)
			}
		}
		return nil
	}
	code := flowText("  - id: a\n    kind: action\n    command: catalog list\n    next: t\n  - id: t\n    kind: tell\n    show:\n      n: \"{a.n}\"\n")
	id, err := trials.Begin(context.Background(), b.tested(code, "first", svc))
	if err != nil {
		t.Fatal(err)
	}
	trials.work.Wait()
	if state, log := b.trial(id); state != "done" {
		t.Errorf("behind a call of 150 seconds it is %s: %s", state, log)
	}
}

// A campaign ended early where its progress is not whole, but not where something
// of it was not called.
func TestATestOfACampaign(t *testing.T) {
	b := newLab(t)
	first := "  - id: b\n    kind: action\n    command: catalog do\n    progress:\n      done: \"{b.done}\"\n      of: \"{b.of}\"\n"
	last := "    next: c\n  - id: c\n    kind: action\n    command: catalog do\n"
	for name, c := range map[string]struct{ steps, answer, want string }{
		"whole":                   {first, `{"done":5,"of":5}`, "done"},
		"not whole":               {first, `{"done":1,"of":5}`, "failed ended-early"},
		"one that was not called": {first + last, `{"done":1,"of":5}`, "done"},
	} {
		trials := b.trials(0)
		asked := b.tested(strings.Replace(flowText(c.steps, "campaign: true\n"), "next: a\n", "next: b\n", 1), "first", &trialServices{b: b})
		asked.Answers = map[string]Typed{"b": {Answer: json.RawMessage(c.answer)}}
		id, err := trials.Begin(context.Background(), asked)
		if err != nil {
			t.Fatal(err)
		}
		trials.work.Wait()
		if state, log := b.trial(id); state != c.want {
			t.Errorf("%s: it is %s, want %s: %s", name, state, c.want, log)
		}
	}
}

// An answer in place of a call is held to the size a call's is held to, and one
// a script is given to that of a script's.
func TestWhatIsTakenHasTheSizeOfAnAnswer(t *testing.T) {
	b := newLab(t)
	b.scripts.of["asks"] = func(p *play, _ M) M {
		for range 2 {
			p.call("catalog do", M{})
		}
		return M{}
	}
	call := "  - id: a\n    kind: action\n    command: catalog do\n"
	asks := "  - id: a\n    kind: script\n    calls: [catalog do]\n    code: asks\n"
	long := func(size int) Typed {
		return Typed{Answer: json.RawMessage(`{"x":"` + strings.Repeat("x", size-8) + `"}`)}
	}
	for name, c := range map[string]struct {
		steps string
		typed Typed
		want  string
	}{
		"one as large as may be": {call, long(mostAnswer), "done"},
		"one that is larger":     {call, long(mostAnswer + 1), "failed answer-too-large"},
		"a script's":             {asks, Typed{Calls: []Typed{long(script.MostAnswer), long(20)}}, "done"},
		"a larger one":           {asks, Typed{Calls: []Typed{long(20), long(script.MostAnswer + 1)}}, "failed over-limit"},
	} {
		trials := b.trials(0)
		asked := b.tested(flowText(c.steps), "first", &trialServices{b: b})
		asked.Answers = map[string]Typed{"a": c.typed}
		id, err := trials.Begin(context.Background(), asked)
		if err != nil {
			t.Fatal(err)
		}
		trials.work.Wait()
		if state, log := b.trial(id); state != c.want {
			t.Errorf("%s: it is %s, want %s: %s", name, state, c.want, log)
		}
	}
}

// A test asks a service once, whatever the step says of trying again.
func TestATestAsksOnce(t *testing.T) {
	b := newLab(t)
	svc := &trialServices{b: b, send: func(context.Context, Calling) *Outcome { return &Outcome{Kind: NoAnswer} }}
	trials := b.trials(0)
	id, err := trials.Begin(context.Background(), b.tested(flowText("  - id: a\n    kind: action\n    command: catalog list\n    retry:\n      times: 3\n      wait: 1s\n"), "first", svc))
	if err != nil {
		t.Fatal(err)
	}
	trials.work.Wait()
	if state, log := b.trial(id); state != "failed no-answer" || svc.sentOf(id) != 1 {
		t.Errorf("it is %s after %d calls: %s", state, svc.sentOf(id), log)
	}
}

// What the past run's values hold of who answered a question goes into no
// service's command in a test either, also where the flow that is tested doesn't
// ask; nor does who a question of the test is answered by.
func TestATestKeepsWhoAnsweredFromTheServices(t *testing.T) {
	b := newLab(t)
	const asks = "  - id: q\n    kind: ask\n    title: one asked\n    show:\n      n: \"1\"\n    yes: a\n    no: a\n"
	reads := func(x string) string {
		return "  - id: a\n    kind: action\n    command: catalog list\n    with:\n      x: \"" + x + "\"\n"
	}
	was := flowText(reads("{start.n}"))
	for name, c := range map[string]struct {
		steps, first string
		kept         flow.Kept
		calls        int
	}{
		"what it began with":         {reads("{start.n}"), "a", flow.Kept{flow.KeptStart: {Person: true}}, 0},
		"a run that began with none": {reads("{start.n}"), "a", nil, 1},
		"who answers in the test":    {asks + reads("{q.by}"), "q", nil, 0},
	} {
		svc := &trialServices{b: b}
		code := strings.Replace(flowText(c.steps), "next: a\n", "next: "+c.first+"\n", 1)
		asked := b.tested(code, "first", svc)
		asked.Past = &PastRun{ID: "0a", Declared: sampleDeclared, Def: parsed(t, was), Kept: c.kept}
		asked.ByName, asked.Answers = "a-person", map[string]Typed{"q": {Exit: "yes"}}
		trials := b.trials(0)
		id, err := trials.Begin(context.Background(), asked)
		if err != nil {
			t.Fatal(err)
		}
		trials.work.Wait()
		state, log := b.trial(id)
		if n := svc.sentOf(id); n != c.calls || strings.HasPrefix(state, "failed ") != (c.calls == 0) {
			t.Errorf("%s: it is %s after %d calls: %s", name, state, n, log)
		}
		var n int
		if scan(t, b.st, &n, `SELECT count(*) FROM automation_test_texts WHERE run = $1 AND part = 'request' AND body LIKE '%a-person%'`, id); n != 0 {
			t.Errorf("%s: a request says who answered: %s", name, log)
		}
	}
}

// A fault in one test ends that one, and says nothing of what the values were.
func TestAFaultEndsATestAlone(t *testing.T) {
	b := newLab(t)
	svc := &trialServices{b: b}
	trials := b.trials(0)
	asked := b.tested(flowText(trialSteps), "first", svc)
	b.scripts.of["asks"] = func(p *play, _ M) M { return p.call("catalog list", M{"x": 1}) }
	svc.send = func(_ context.Context, c Calling) *Outcome {
		if c.Step == "a:1" {
			panic(errors.New("typed-value"))
		}
		return nil
	}
	id, err := trials.Begin(context.Background(), asked)
	if err != nil {
		t.Fatal(err)
	}
	trials.work.Wait()
	if state, log := b.trial(id); state != "failed runner-stopped" || strings.Contains(log, "typed-value") {
		t.Errorf("at a fault it is %s: %s", state, log)
	}
	svc.send = nil
	if id, err = trials.Begin(context.Background(), asked); err != nil {
		t.Fatal(err)
	}
	trials.work.Wait()
	if state, log := b.trial(id); state != "done" {
		t.Errorf("the next is %s: %s", state, log)
	}
	trials.Close()
	if _, err := trials.Begin(context.Background(), asked); !errors.Is(err, ErrNoTrials) {
		t.Errorf("a process that stops begins one: %v", err)
	}
}
