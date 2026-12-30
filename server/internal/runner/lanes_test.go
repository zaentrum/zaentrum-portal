package runner

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"math/rand/v2"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The loop with several lines in a run.

// listed is a run's input with a list of n numbers.
func listed(n int) M {
	list := make([]any, n)
	for i := range list {
		list[i] = i + 1
	}
	return M{"list": list}
}

// ─── the kill test ───────────────────────────────────────────────────────────

// goingOn is an each with three at once that goes on after a failure: a plan, a
// call without an answer, a parallel with a wait and the end of an action that
// is waited for, and two items that fail, one in a branch.
const goingOn = `  - id: a
    kind: each
    in: "{start.list}"
    at-once: 3
    on-failure: go-on
    gives: "{l.n}"
    first: both
    steps:
      - id: both
        kind: parallel
        branches:
          - name: left
            first: k
            steps:
              - id: k
                kind: choose
                value: "{item}"
                cases:
                  - name: two
                    is: [2]
                    next: no
                otherwise: l
              - id: no
                kind: action
                command: catalog do
              - id: l
                kind: action
                command: catalog do
                with:
                  x: "{item}"
                retry:
                  times: 9
                  wait: 1m
                  longest: 1m
          - name: right
            first: w
            steps:
              - id: w
                kind: wait
                for: 50h
                next: u
              - id: u
                kind: action
                command: catalog list
                until-done: true
                retry:
                  times: 9
                  wait: 1m
                  longest: 1m
        next: e
      - id: e
        kind: action
        command: catalog do
        with:
          x: "{l.n}"
    next: z
    failed: z
  - id: z
    kind: tell
    show:
      r: "{a.results}"
      why: "{a.reason}"
`

func (s *services) goingOn() {
	s.plan = func(c Calling) Outcome {
		if strings.HasSuffix(c.Step, "/no:1") || c.Step == "a:1[3]/e:1" {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		return Outcome{Kind: Answered}
	}
	first := map[string]bool{}
	s.lost = func(c Calling, _ int) bool {
		if c.Step != "a:1[1]/both:1/l:1" || first[c.Run] {
			return false
		}
		first[c.Run] = true
		return true
	}
}

// stopping is an each that stops at its first failure, with one item for each
// thing that can be under way beside it: by the item's number,
// 1 fails, 2 has a call without an answer, 3 waits for the end of an action, 4
// and 5 were refused and wait for another try, 4 with an exit for that, 6 waits
// for a time, and 7 for its plan.
const stopping = `  - id: a
    kind: each
    in: "{start.list}"
    at-once: 7
    first: c
    steps:
      - id: c
        kind: choose
        value: "{item}"
        cases:
          - name: fails
            is: [1]
            next: f
          - name: lost
            is: [2, 5]
            next: l
          - name: long
            is: [3]
            next: u
          - name: exit
            is: [4]
            next: x
          - name: waits
            is: [6]
            next: w
        otherwise: p
      - id: f
        kind: action
        command: catalog do
        retry:
          times: 0
      - id: l
        kind: action
        command: catalog do
        retry:
          times: 99
          wait: 1h
          longest: 1h
      - id: u
        kind: action
        command: catalog list
        until-done: true
        retry:
          times: 99
          wait: 1h
          longest: 1h
      - id: x
        kind: action
        command: catalog do
        retry:
          times: 99
          wait: 1h
          longest: 1h
        failed: n
      - id: n
        kind: action
        command: catalog do
      - id: w
        kind: wait
        for: 500h
      - id: p
        kind: action
        command: catalog do
    next: z
    failed: z
  - id: z
    kind: tell
    show:
      r: "{a.results}"
      why: "{a.reason}"
`

// said waits until the log of a run says so.
func (s *services) said(ctx context.Context, run, q string) {
	for ctx.Err() == nil {
		var ok bool
		if err := s.st.Pool().QueryRow(context.Background(), `SELECT coalesce((`+q+`), false) FROM automation_run_log WHERE run = $1`, run).Scan(&ok); err != nil || ok {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

const (
	oneFailed = `SELECT bool_or(kind = 'item' AND entry::jsonb->>'state' = 'failed')`
	allWait   = `SELECT count(DISTINCT entry::jsonb->>'path') FILTER (WHERE kind = 'answer' OR kind = 'step' AND entry::jsonb->>'step' IN ('w', 'p')) = 6`
)

func (s *services) stopping() {
	s.before = func(ctx context.Context, c Calling, plan bool) *Outcome {
		switch {
		case plan && c.Step == "a:1[1]/f:1":
			s.said(ctx, c.Run, allWait)
			return &Outcome{Kind: Refused, Code: "not-now"}
		case plan && c.Step == "a:1[7]/p:1":
			s.said(ctx, c.Run, oneFailed)
		}
		return nil
	}
	s.say = func(c Calling) Outcome {
		if c.Step == "a:1[4]/x:1" || c.Step == "a:1[5]/l:1" {
			return Outcome{Kind: Refused, Code: selectionChanged}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	first := map[string]bool{}
	s.lost = func(c Calling, _ int) bool {
		if c.Step != "a:1[2]/l:1" || first[c.Run] {
			return false
		}
		first[c.Run] = true
		return true
	}
	s.look = func(c Calling, _ int) (Outcome, bool) {
		var failed bool
		_ = s.st.Pool().QueryRow(context.Background(), `SELECT coalesce((`+oneFailed+`), false) FROM automation_run_log WHERE run = $1`, c.Run).Scan(&failed)
		return Outcome{Kind: Answered, Answer: `{"state":"some"}`}, !failed
	}
}

// inOrder is a run's log with its lines in the order of the letters: which of
// two lines of a run writes first is not the same each time.
func (b *lab) inOrder(id string) string {
	b.t.Helper()
	lines := strings.Split(b.log(id), "\n")
	slices.Sort(lines)
	return strings.Join(lines, "\n")
}

// Whatever happens to the portal-api that has a run with several lines, at each
// point of its work: another takes it up, each call is done once, and the log
// has the entries of the run nothing happened to, but for times and tries. With
// PORTAL_TEST_ALL each write is both the last thing done and one whose answer is
// lost, which takes twice as long.
func TestFramesEndedAnywhere(t *testing.T) {
	for _, c := range []struct {
		name, steps string
		items       int
		services    func(*services)
		answer      string // the frame's
		calls       int
	}{
		{"go on", goingOn, 4, (*services).goingOn, `{"done":2,"failed":2,"left":0,"results":[{"index":1,"state":"done","value":1},` +
			`{"index":2,"state":"failed","reason":"refused","value":null},{"index":3,"state":"failed","reason":"refused","value":1},{"index":4,"state":"done","value":1}]}`, 8},
		{"stop", stopping, 7, (*services).stopping, `{"done":2,"failed":2,"left":3,"results":[{"index":1,"state":"failed","reason":"refused","value":null},` +
			`{"index":2,"state":"done","value":null},{"index":3,"state":"done","value":null},{"index":5,"state":"failed","reason":"selection-changed","value":null}]}`, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newLab(t)
			c.services(b.svc)
			a := approved(t, b.st, "own.a", flowText(c.steps))
			a.Input = listed(c.items)
			var mu sync.Mutex
			count := map[string]int{}
			watched := []string{"placed", "prepared", "write", "written", "send", "service", "sent"}
			l := b.start(b.st, func(point string) error {
				mu.Lock()
				defer mu.Unlock()
				count[point]++
				return nil
			})
			id := begin(t, b.st, a)
			if got := b.ends(id); got != "done" {
				t.Fatalf("%s:\n%s", got, b.log(id))
			}
			l.stop()
			want, calls := b.inOrder(id), b.svc.took()
			if !strings.Contains(want, "answer="+c.answer) {
				t.Fatalf("the frame's answer is not %s in\n%s", c.answer, b.log(id))
			}
			if len(calls) != c.calls {
				t.Fatalf("done %v:\n%s", calls, b.log(id))
			}
			t.Logf("%v, the log is\n%s", count, b.log(id))
			db := newProxy(t)
			all, missed := 0, 0
			for _, point := range watched {
				for nth := range count[point] {
					modes := []string{"killed", "lost"}
					if point == "service" || point == "sent" || point == "send" || point == "prepared" {
						modes = modes[:1] // not a write
					} else if os.Getenv("PORTAL_TEST_ALL") == "" {
						modes = modes[nth%2:][:1] // each write has one of the two
					}
					if nth%3 == 0 {
						modes = append(modes, "stands still", "away")
					}
					for _, mode := range modes {
						if all++; !b.endedAt(db, a, mode, point, nth, want, fmt.Sprint(calls)) {
							missed++
						}
						if t.Failed() {
							return
						}
					}
				}
			}
			t.Logf("%d of %d came to their point", all-missed, all)
			if missed > all/5 {
				t.Errorf("%d of %d never came to their point", missed, all)
			}
		})
	}
}

// endedAt has something happen to a portal-api as it comes to a point the nth
// time, and is false where it never came there.
func (b *lab) endedAt(db *proxy, a Asked, mode, point string, nth int, want, calls string) bool {
	t, what := b.t, fmt.Sprintf("%s at %s %d", mode, point, nth)
	t.Helper()
	b.svc.reset()
	through := b.st
	if mode == "away" {
		through = db.store
	}
	var mu sync.Mutex
	var dead atomic.Bool
	seen, there, release := 0, make(chan struct{}), make(chan struct{})
	one := b.start(through, func(at string) error {
		if dead.Load() {
			<-release
			return nil
		}
		mu.Lock()
		hit := at == point && seen == nth
		if at == point {
			seen++
		}
		if hit && (mode == "killed" || mode == "stands still") {
			dead.Store(true)
		}
		mu.Unlock()
		if !hit {
			return nil
		}
		if mode == "away" {
			db.set(false)
		}
		close(there)
		switch mode {
		case "lost":
			return errors.New("the connection broke")
		case "killed", "stands still":
			<-release
		}
		return nil
	})
	free := sync.OnceFunc(func() { close(release) })
	t.Cleanup(free) // before the loop is stopped
	id := begin(t, b.st, a)
	check := func() {
		t.Helper()
		if is := b.inOrder(id); is != want {
			lines, wanted := strings.Split(is, "\n"), strings.Split(want, "\n")
			not := func(in []string) func(string) bool { return func(s string) bool { return slices.Contains(in, s) } }
			t.Errorf("%s: the log is\n%s\nmore than there should be\n%s\nmissing\n%s", what, b.log(id),
				strings.Join(slices.DeleteFunc(slices.Clone(lines), not(wanted)), "\n"), strings.Join(slices.DeleteFunc(slices.Clone(wanted), not(lines)), "\n"))
		}
		if is := fmt.Sprint(b.svc.took()); is != calls {
			t.Errorf("%s: done %s, want %s", what, is, calls)
		}
	}
	var over time.Time
	for began := time.Now(); ; {
		select {
		case <-there:
		case <-time.After(2 * time.Millisecond):
			b.nudge(id)
			var ended bool
			switch scan(t, b.st, &ended, `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, id); {
			case time.Since(began) > 30*time.Second:
				t.Fatalf("%s: never came there: %s", what, b.log(id))
			case ended && over.IsZero():
				over = time.Now()
			case ended && time.Since(over) > 200*time.Millisecond:
				free()
				one.stop()
				check()
				return false
			}
			continue
		}
		break
	}
	var two running
	switch mode {
	case "killed", "stands still":
		b.later(2 * time.Minute)
		two = b.start(b.st, nil)
	case "lost":
		b.later(61 * time.Second)
	case "away":
		b.later(3 * time.Minute)
		db.set(true)
	}
	got := b.ends(id)
	if mode == "stands still" {
		var before, after int
		scan(t, b.st, &before, `SELECT last_entry FROM automation_runs WHERE id = $1`, id)
		dead.Store(false)
		free()
		one.stop()
		if scan(t, b.st, &after, `SELECT count(*) FROM automation_run_log WHERE run = $1`, id); after != before {
			t.Errorf("%s: %d entries, then %d", what, before, after)
		}
	}
	if got != "done" {
		t.Errorf("%s: %s", what, got)
	}
	check()
	held(t, b.st, id)
	free()
	one.stop()
	if two.stop != nil {
		two.stop()
	}
	return true
}

// ─── how many at once ────────────────────────────────────────────────────────

// counted counts what is under way, in all and by run.
type counted struct {
	mu        sync.Mutex
	now, most map[string]int
}

func (n *counted) add(run string, by int) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.now == nil {
		n.now, n.most = map[string]int{}, map[string]int{}
	}
	for _, of := range []string{"", run} {
		n.now[of] += by
		n.most[of] = max(n.most[of], n.now[of])
	}
}

func (n *counted) is(of string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.now[of]
}

// eachCalls is an each with one call for each item.
func eachCalls(more string) string {
	return "  - id: a\n    kind: each\n    in: \"{start.list}\"\n" + more + "    first: x\n    steps:\n      - id: x\n        kind: action\n        command: catalog do\n        with:\n          x: \"{item}\"\n"
}

// A run has 20 calls under way at most, whatever its frames say, and a
// portal-api 40, a call with its plan as one. All of them are used.
func TestNeverMoreCalls(t *testing.T) {
	b := newLab(t)
	// Every call hangs until as many are under way as there may be.
	var n counted
	on := make(chan bool)
	b.svc.before = func(_ context.Context, c Calling, plan bool) *Outcome {
		n.add(c.Run, 1)
		defer n.add(c.Run, -1)
		if plan {
			time.Sleep(time.Millisecond)
		} else {
			<-on
		}
		return nil
	}
	reaches := func(of string, most int) {
		t.Helper()
		for began := time.Now(); n.is(of) < most; time.Sleep(time.Millisecond) {
			if time.Since(began) > 30*time.Second {
				t.Fatalf("%d under way, never %d", n.is(of), most)
			}
		}
		time.Sleep(100 * time.Millisecond) // for one more to begin
	}
	inner := "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    at-once: 10\n    first: b\n    steps:\n      - id: b\n        kind: each\n        in: \"{start.list}\"\n        at-once: 10\n" +
		"        first: x\n        steps:\n          - id: x\n            kind: action\n            command: catalog do\n            with:\n              x: \"{item}\"\n"
	a := approved(t, b.st, "own.a", flowText(inner, "runs:\n  at-once: 4\n"))
	a.Input = listed(10)
	ids := []string{}
	b.start(b.st, nil)
	ids = append(ids, begin(t, b.st, a))
	reaches(ids[0], mostCalls)
	for range 3 {
		ids = append(ids, begin(t, b.st, a))
	}
	reaches("", mostAllCalls)
	close(on)
	for _, id := range ids {
		if got := b.ends(id); got != "done" {
			t.Fatalf("%s:\n%s", got, b.log(id))
		}
	}
	for key, n := range b.svc.took() {
		if n != 4 {
			t.Errorf("%s done %d times by 4 runs", key, n)
		}
	}
	if n := len(b.svc.took()); n != 100 {
		t.Errorf("%d calls", n)
	}
	for of, n := range n.most {
		if most := map[bool]int{true: mostAllCalls, false: mostCalls}[of == ""]; n > most {
			t.Errorf("%q had %d calls under way, at most %d", of, n, most)
		}
	}
}

// Whoever waits longest gets the next call there may be, but for one whose run
// has all of its own.
func TestCallsInOrder(t *testing.T) {
	s := &slots{of: map[*holding]int{}}
	runs := []*holding{}
	for range 4 {
		runs = append(runs, &holding{mail: mail{there: make(chan struct{}, 1)}})
	}
	for i := range mostAllCalls {
		if !s.try(runs[i%2]) {
			t.Fatalf("no call %d", i)
		}
	}
	if s.try(runs[2]) {
		t.Fatal("one more than there are")
	}
	mine := s.wait(runs[0], "a")
	s.wait(runs[2], "b")
	dropped := s.wait(runs[3], "c")
	last := s.wait(runs[2], "d")
	s.drop(dropped)
	got := func(h *holding) (keys string) {
		for _, c := range h.mail.take() {
			keys += c.key
		}
		return keys
	}
	s.give(runs[1])
	if a, b := got(runs[0]), got(runs[2]); a != "" || b != "b" {
		t.Errorf("run 0 got %q, run 2 %q", a, b)
	}
	s.give(runs[0])
	if a, b := got(runs[0]), got(runs[2]); a != "a" || b != "" || mine.key != "a" {
		t.Errorf("run 0 got %q, run 2 %q", a, b)
	}
	s.drop(last)
	s.give(runs[1])
	if b := got(runs[2]) + got(runs[3]); b != "" || s.all != mostAllCalls-1 {
		t.Errorf("one that waits no more got %q, %d are taken", b, s.all)
	}
}

// A line that waits for a call to be over when another fails begins none: it is
// left. So is one whose limit passed meanwhile, by its exit.
func TestWaitingForACallToBeOver(t *testing.T) {
	b := newLab(t)
	on := make(chan bool)
	var sent atomic.Int64
	b.svc.before = func(_ context.Context, c Calling, plan bool) *Outcome {
		if !plan && !strings.HasSuffix(c.Step, "/l:1") {
			sent.Add(1)
			<-on
		}
		if plan && c.Step == "a:1/q:1" {
			return &Outcome{Kind: Refused, Code: "not-now"}
		}
		return nil
	}
	// 20 calls in one branch; the other's call with a limit waits behind them.
	code := "  - id: a\n    kind: parallel\n    branches:\n      - name: many\n        first: e\n        steps:\n          - id: e\n            kind: each\n            in: \"{start.list}\"\n            at-once: 20\n" +
		"            first: x\n            steps:\n              - id: x\n                kind: action\n                command: catalog do\n" +
		"      - name: one\n        first: w\n        steps:\n          - id: w\n            kind: wait\n            for: 1m\n            next: l\n          - id: l\n            kind: action\n            command: catalog do\n            limit: 5m\n            late: q\n" +
		"          - id: q\n            kind: end\n"
	a := approved(t, b.st, "own.a", flowText(code))
	a.Input = listed(21)
	b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.is("20 are sent", `SELECT count(*) = 20 FROM automation_run_log WHERE run = $1 AND kind = 'call'`, id)
	b.later(2 * time.Minute)
	b.is("the other's step began", `SELECT count(*) = 1 FROM automation_run_log WHERE run = $1 AND entry::jsonb->>'step' = 'l'`, id)
	b.later(6 * time.Minute)
	b.is("it is late", `SELECT count(*) = 1 FROM automation_run_log WHERE run = $1 AND entry::jsonb->>'exit' = 'late'`, id)
	close(on)
	if got := b.ends(id); got != "done" || sent.Load() != 21 {
		t.Errorf("%s, %d sent:\n%s", got, sent.Load(), b.log(id))
	}

	// A third branch fails by itself, while the second waits for a call.
	on = make(chan bool)
	b.svc.before = func(_ context.Context, _ Calling, plan bool) *Outcome {
		if !plan {
			<-on
		}
		return nil
	}
	code = strings.Replace(code, "            limit: 5m\n            late: q\n", "", 1) +
		"      - name: bad\n        first: v\n        steps:\n          - id: v\n            kind: wait\n            for: 3m\n            next: f\n          - id: f\n            kind: wait\n            for: \"{start.none}\"\n"
	a = approved(t, b.st, "own.b", flowText(code))
	a.Input = listed(20)
	id = begin(t, b.st, a)
	b.is("20 are sent", `SELECT count(*) = 20 FROM automation_run_log WHERE run = $1 AND kind = 'call'`, id)
	b.later(2 * time.Minute)
	b.is("the other's step began", `SELECT count(*) = 1 FROM automation_run_log WHERE run = $1 AND entry::jsonb->>'step' = 'l'`, id)
	b.later(2 * time.Minute)
	b.is("the third failed, and the second is left at once", `SELECT count(*) FILTER (WHERE entry::jsonb->>'state' = 'failed') = 1 AND count(*) FILTER (WHERE entry::jsonb->>'state' = 'left') = 1
		FROM automation_run_log WHERE run = $1`, id)
	close(on)
	if got := b.ends(id); !strings.HasPrefix(got, "failed ") {
		t.Errorf("%s:\n%s", got, b.log(id))
	}
	if log := b.log(id); strings.Contains(log, "call a:1/l:1") || !strings.Contains(log, `"done":20,"failed":0,"left":0`) || !strings.Contains(log, `answer={"done":1,"failed":1,"left":1}`) {
		t.Errorf("the log is\n%s", log)
	}
}

// A run of which nothing is under way, and whose one line waits for calls of
// other runs to be over, goes on as one of them is.
func TestARunThatOnlyWaitsForACall(t *testing.T) {
	b := newLab(t)
	on := make(chan bool)
	free := sync.OnceFunc(func() { close(on) })
	b.svc.before = func(_ context.Context, _ Calling, plan bool) *Outcome {
		if !plan {
			<-on
		}
		return nil
	}
	b.start(b.st, nil)
	t.Cleanup(free) // before the runner is stopped, which waits for them
	many := approved(t, b.st, "own.a", flowText(eachCalls("    at-once: 20\n"), "runs:\n  at-once: 2\n"))
	many.Input = listed(mostCalls)
	ids := []string{begin(t, b.st, many), begin(t, b.st, many)}
	b.is("no further call may be", `SELECT count(*) = $1 FROM automation_run_log WHERE kind = 'call'`, mostAllCalls)
	id := begin(t, b.st, approved(t, b.st, "own.b", flowText("  - id: a\n    kind: action\n    command: catalog do\n")))
	b.is("the third's step began", `SELECT count(*) = 1 FROM automation_run_log WHERE run = $1 AND kind = 'step'`, id)
	time.Sleep(50 * time.Millisecond)
	free()
	for _, id := range append(ids, id) {
		if got := b.ends(id); got != "done" {
			t.Errorf("%s:\n%s", got, b.log(id))
		}
	}
}

// ─── a place ─────────────────────────────────────────────────────────────────

// A run gives its place back when all of its lines wait, says what goes on first
// and until when, and asks for one again while a read of another line hangs.
func TestOnePlaceForAllLines(t *testing.T) {
	b := newLab(t)
	on := make(chan bool)
	var hangs atomic.Bool
	b.svc.reads = func(ctx context.Context, _ Calling, _ string, _ AnsweredAt) (Outcome, bool) {
		hangs.Store(true)
		<-on
		return Outcome{Kind: Answered, Answer: "{}"}, false
	}
	code := "  - id: a\n    kind: parallel\n    branches:\n" +
		"      - name: long\n        first: u\n        steps:\n          - id: u\n            kind: action\n            command: catalog do\n            until-done: true\n" +
		"      - name: soon\n        first: w\n        steps:\n          - id: w\n            kind: wait\n            for: 3m\n            next: x\n          - id: x\n            kind: action\n            command: catalog do\n" +
		"            next: v\n          - id: v\n            kind: wait\n            for: 1h\n" +
		"      - name: later\n        first: y\n        steps:\n          - id: y\n            kind: wait\n            for: 2h\n"
	a := approved(t, b.st, "own.a", flowText(code))
	// The other places are taken by runs that hang in a call.
	stuck := make(chan bool)
	b.svc.before = func(_ context.Context, c Calling, plan bool) *Outcome {
		if c.Automation == "own.stuck" {
			<-stuck
		}
		return nil
	}
	l := b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.is("all wait, for the first of them", `SELECT waits_for = 'clock' AND NOT place AND until < clock_timestamp() + interval '4 minutes' FROM automation_runs WHERE id = $1`, id)
	other := approved(t, b.st, "own.stuck", flowText(oneAction, "runs:\n  at-once: 20\n"))
	stucks := []string{}
	for range store.Places {
		stucks = append(stucks, begin(t, b.st, other))
	}
	b.is("no place is free", `SELECT count(*) = 10 FROM automation_runs WHERE place`)
	b.later(6 * time.Second)
	for began := time.Now(); !hangs.Load(); time.Sleep(time.Millisecond) {
		if time.Since(began) > 30*time.Second {
			t.Fatal("no read")
		}
	}
	b.later(3 * time.Minute)
	b.is("it asks for a place", `SELECT waits_for = 'place' AND NOT place FROM automation_runs WHERE id = $1`, id)
	b.is("and has none", `SELECT count(*) = 10 FROM automation_runs WHERE place`)
	close(stuck)
	b.is("it has one, and its step's call is over while the read hangs", `SELECT count(*) = 2 FROM automation_run_log WHERE run = $1 AND kind = 'answer'`, id)
	b.is("it gave it back", `SELECT waits_for <> 'place' AND NOT place FROM automation_runs WHERE id = $1`, id)
	close(on)
	for _, id := range append(stucks, id) {
		if got := b.ends(id); got != "done" {
			t.Errorf("%s:\n%s", got, b.log(id))
		}
	}
	l.stop()
}

// ─── a pause and the ends from outside ───────────────────────────────────────

// Whatever stops a run: nothing in it begins any more, every call under way is
// waited for and written, and then comes its pause or its end.
func TestStoppedWithCallsUnderWay(t *testing.T) {
	for _, c := range []struct {
		name string
		stop func(b *lab, l running, id string)
		// then is the last entry, on what has it go on.
		then string
		on   func(b *lab)
	}{
		{"paused", func(b *lab, _ running, _ string) {
			exec(b.t, b.st, `INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ('own.a', 'admin', now())`)
		}, "paused", func(b *lab) { exec(b.t, b.st, `DELETE FROM automation_pauses`) }},
		{"stopped", func(b *lab, _ running, id string) {
			if _, err := b.st.StopRun(context.Background(), id, "second"); err != nil {
				b.t.Fatal(err)
			}
		}, "end", nil},
		{"withdrawn", func(b *lab, _ running, _ string) {
			exec(b.t, b.st, `UPDATE automation_approvals SET withdrawn_at = now()`)
		}, "end", nil},
		{"the process", func(b *lab, l running, _ string) { go l.stop() }, "item", func(b *lab) { b.start(b.st, nil) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newLab(t)
			on := make(chan bool)
			var sent atomic.Int64
			b.svc.before = func(_ context.Context, _ Calling, plan bool) *Outcome {
				if !plan {
					sent.Add(1)
					<-on
				}
				return nil
			}
			slow := quick
			slow.calls, slow.end = 20*time.Second, 25*time.Second
			l := b.startAt(slow, b.st, nil)
			a := approved(t, b.st, "own.a", flowText(eachCalls("    at-once: 3\n")))
			a.Input = listed(9)
			id := begin(t, b.st, a)
			for began := time.Now(); sent.Load() < 3; time.Sleep(time.Millisecond) {
				if time.Since(began) > 30*time.Second {
					t.Fatalf("%d sent: %s", sent.Load(), b.log(id))
				}
			}
			c.stop(b, l, id)
			time.Sleep(100 * time.Millisecond) // some ten looks
			var last string
			if scan(t, b.st, &last, `SELECT kind FROM automation_run_log WHERE run = $1 ORDER BY number DESC LIMIT 1`, id); last != "call" {
				t.Errorf("with calls under way the log has %s", last)
			}
			close(on)
			b.is("the three are written", `SELECT count(*) FILTER (WHERE kind = 'answer') = 3 AND count(*) FILTER (WHERE kind = 'item') = 3 AND count(*) FILTER (WHERE kind = 'call') = 3
				AND (array_agg(kind ORDER BY number DESC))[1] = $2 FROM automation_run_log WHERE run = $1`, id, c.then)
			if c.on == nil {
				held(t, b.st, id)
				return
			}
			if c.name == "the process" {
				l.stop()
			}
			time.Sleep(50 * time.Millisecond)
			if sent.Load() != 3 {
				t.Errorf("%d sent", sent.Load())
			}
			c.on(b)
			if got := b.ends(id); got != "done" || len(b.svc.took()) != 9 || sent.Load() != 9 {
				t.Errorf("%s, %d sent, done %v:\n%s", got, sent.Load(), b.svc.took(), b.log(id))
			}
		})
	}
}

// A line that is held back holds up no other.
func TestHeldHoldsUpNoOther(t *testing.T) {
	b := newLab(t)
	var free atomic.Bool
	var asked atomic.Int64
	b.svc.before = func(_ context.Context, c Calling, plan bool) *Outcome {
		if c.Step == "a:1[1]/x:1" && !free.Load() {
			asked.Add(1)
			return &Outcome{Kind: Held}
		}
		return nil
	}
	b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(eachCalls("    at-once: 2\n")))
	a.Input = listed(8)
	began := time.Now()
	id := begin(t, b.st, a)
	b.is("the others are done", `SELECT count(*) = 7 FROM automation_run_log WHERE run = $1 AND kind = 'item'`, id)
	if n, most := asked.Load(), 2+int64(time.Since(began)/quick.read); n > most {
		t.Errorf("what is held back was asked for %d times, at most %d", n, most)
	}
	free.Store(true)
	b.later(6 * time.Second)
	if got := b.ends(id); got != "done" || len(b.svc.took()) != 8 {
		t.Errorf("%s, done %v:\n%s", got, b.svc.took(), b.log(id))
	}
}

// A changed command ends the run from inside, after what is under way beside it;
// one whose plan comes after that is not called.
func TestACommandChangedBesideOthers(t *testing.T) {
	b := newLab(t)
	on, sent := make(chan bool), make(chan bool, 9)
	free := sync.OnceFunc(func() { close(on) })
	var prepared atomic.Int64
	b.svc.before = func(ctx context.Context, c Calling, plan bool) *Outcome {
		if c.Step == "a:1[4]/x:1" && plan {
			b.svc.said(ctx, c.Run, `SELECT bool_or(kind = 'exit')`)
			return nil
		}
		if c.Step == "a:1[2]/x:1" && plan {
			// Once the two beside it are under way.
			for range 2 {
				select {
				case <-sent:
				case <-time.After(20 * time.Second):
				}
			}
			return &Outcome{Kind: Never, Reason: commandChanged}
		}
		if !plan {
			sent <- true
			<-on
		}
		return nil
	}
	b.start(b.st, func(point string) error {
		if point == "prepared" {
			prepared.Add(1)
		}
		return nil
	})
	t.Cleanup(free)
	a := approved(t, b.st, "own.a", flowText(eachCalls("    at-once: 4\n    on-failure: go-on\n")))
	a.Input = listed(9)
	id := begin(t, b.st, a)
	b.is("two are under way", `SELECT count(*) FILTER (WHERE kind = 'call') >= 2 AND count(*) FILTER (WHERE kind = 'exit') = 1 FROM automation_run_log WHERE run = $1`, id)
	b.until("the fourth's plan came", func() bool { return prepared.Load() == 4 })
	time.Sleep(50 * time.Millisecond)
	free()
	if got := b.ends(id); got != "failed command-changed" || len(b.svc.took()) != 2 {
		t.Errorf("%s, done %v:\n%s", got, b.svc.took(), b.log(id))
	}
}

// That end waits for no plan: it changes nothing, and ends with the run.
func TestACommandChangedBesideAPlan(t *testing.T) {
	b := newLab(t)
	hangs, over := make(chan bool), make(chan bool)
	b.svc.before = func(ctx context.Context, c Calling, plan bool) *Outcome {
		if c.Step == "a:1[1]/x:1" {
			close(hangs)
			select {
			case <-ctx.Done():
			case <-time.After(50 * time.Second):
				t.Error("the plan went on")
			}
			close(over)
			return nil
		}
		<-hangs
		return &Outcome{Kind: Never, Reason: commandChanged}
	}
	b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(eachCalls("    at-once: 2\n    on-failure: go-on\n")))
	a.Input = listed(3)
	id := begin(t, b.st, a)
	if got := b.ends(id); got != "failed command-changed" || len(b.svc.took()) != 0 {
		t.Errorf("%s, done %v:\n%s", got, b.svc.took(), b.log(id))
	}
	<-over
}

// A run that is worked on, and asks for a place itself, is told when there may be
// one, and one that asks for none is not.
func TestARunAtWorkIsToldOfAPlace(t *testing.T) {
	b := newLab(t)
	l := New(Config{Store: b.st})
	for _, asks := range []bool{true, false} {
		h := &holding{busy: true, mail: mail{there: make(chan struct{}, 1)}}
		h.asks.Store(asks)
		l.runs = map[*holding]bool{h: true}
		if err := l.places(); err != nil {
			t.Fatal(err)
		}
		if told := len(h.mail.there) == 1; told != asks {
			t.Errorf("one that asks (%v) is told: %v", asks, told)
		}
	}
}

// ─── long texts ──────────────────────────────────────────────────────────────

// What is staged and long takes the turn as what the database has.
func TestAStagedTextTakesTheTurn(t *testing.T) {
	l := New(Config{})
	h := &holding{staged: []store.RunEntry{{Number: 7, Texts: map[string]string{partGiven: long(Long)}}, {Number: 8, Texts: map[string]string{partGiven: "{}"}}}}
	mine, other := &lane{turn: newTurn(l.long)}, newTurn(l.long)
	if !other.try() {
		t.Fatal("nobody has the turn")
	}
	load := l.texts(h, mine)
	if _, err := load(7, partGiven); !errors.Is(err, errTurn) {
		t.Errorf("while another has the turn: %v", err)
	}
	load = l.texts(h, mine) // the next step's
	if text, err := load(8, partGiven); err != nil || text != "{}" {
		t.Errorf("a short one is %q: %v", text, err)
	}
	other.done()
	if text, err := load(7, partGiven); err != nil || len(text) <= Long || !mine.turn.mine {
		t.Errorf("once it is free: %d bytes, %v", len(text), err)
	}
}

// The turn for what is long is the line's: one line in the process works with
// something long, whatever it is, and none waits for another for ever.
func TestTheTurnIsTheLines(t *testing.T) {
	b := newLab(t)
	var now, most atomic.Int64
	big := func(ctx context.Context) string {
		if err := TakeTurn(ctx); err != nil {
			t.Error(err)
		}
		most.Store(max(most.Load(), now.Add(1)))
		defer now.Add(-1)
		time.Sleep(time.Millisecond)
		return long(Long)
	}
	// A plan has the turn before the services' own lock: one that is given
	// something long has it already.
	b.svc.before = func(ctx context.Context, _ Calling, plan bool) *Outcome {
		if plan {
			big(ctx)
		}
		return nil
	}
	b.svc.long = func(context.Context) string { return long(Long) }
	b.svc.send = func(ctx context.Context, c Calling) *Outcome {
		return &Outcome{Kind: Answered, Answer: big(ctx)}
	}
	// Each item's second call is given what the first answered: long again.
	code := "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    at-once: 20\n    gives: \"{y.x}\"\n    first: x\n    steps:\n      - id: x\n        kind: action\n        command: catalog do\n        next: y\n" +
		"      - id: y\n        kind: action\n        command: catalog do\n        with:\n          x: \"{x.x}\"\n    next: z\n  - id: z\n    kind: choose\n    value: \"{a.done}\"\n    cases:\n      - name: all\n        is: [22]\n        next: a2\n" +
		"  - id: a2\n    kind: end\n    outcome: failed\n    reason: ended-early\n"
	l := b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(code, "runs:\n  at-once: 3\n"))
	a.Input = listed(22)
	ids := []string{}
	for range 3 {
		ids = append(ids, begin(t, b.st, a))
	}
	for _, id := range ids {
		if got := b.ends(id); got != "failed ended-early" {
			t.Errorf("%s:\n%.2000s", got, b.log(id))
		}
		held(t, b.st, id)
	}
	if most.Load() != 1 {
		t.Errorf("%d had something long at once", most.Load())
	}
	l.stop()
	if len(l.long) != 0 || l.slots.all != 0 || len(l.slots.of) != 0 || len(l.slots.waits) != 0 {
		t.Errorf("at the end %d turns and %d calls are taken, %d wait", len(l.long), l.slots.all, len(l.slots.waits))
	}
}

// The database is gone while a line has the turn for what is long and another
// waits for it in its call: the work on the run ends all the same, no run waits
// for that turn, and each call is done once. The line has the turn before the
// work ends, or gets it while that waits for the calls.
func TestTheWorkEndsWithATurnHeld(t *testing.T) {
	for _, late := range []bool{false, true} {
		t.Run(fmt.Sprint("late ", late), func(t *testing.T) {
			b := newLab(t)
			db := newProxy(t)
			has, next, got, cut := make(chan bool), make(chan bool), make(chan bool), make(chan bool)
			var first, second, third sync.Once
			var both sync.WaitGroup
			both.Add(2)
			var armed atomic.Bool
			b.svc.before = func(ctx context.Context, c Calling, plan bool) *Outcome {
				if plan {
					return nil
				}
				turn := func() {
					if err := TakeTurn(ctx); err != nil {
						t.Errorf("%s has no turn: %v", c.Step, err)
					}
				}
				switch c.Step {
				case "a:1[1]/x:1":
					first.Do(func() {
						if both.Done(); late {
							<-cut
							time.Sleep(100 * time.Millisecond) // the work is over, and waits
						}
						turn()
						close(has)
						<-next
						time.Sleep(20 * time.Millisecond)
						if !late {
							armed.Store(true)
						}
					})
					turn()
				case "a:1[2]/x:1":
					second.Do(func() {
						both.Done()
						<-has
						close(next)
						turn()
						close(got)
					})
					turn()
				default:
					third.Do(func() {
						if both.Wait(); late {
							armed.Store(true)
						} else {
							<-got // and is under way when the work ends
						}
					})
				}
				return nil
			}
			b.svc.say = func(c Calling) Outcome {
				if c.Step == "a:1[3]/x:1" {
					return Outcome{Kind: Answered, Answer: "{}"}
				}
				return Outcome{Kind: Answered, Answer: long(Long)}
			}
			l := b.start(db.store, func(point string) error {
				if point == "write" && armed.CompareAndSwap(true, false) {
					db.set(false)
					close(cut)
				}
				return nil
			})
			a := approved(t, b.st, "own.a", flowText(eachCalls("    at-once: 3\n"), "runs:\n  at-once: 2\n"))
			a.Input = listed(3)
			id := begin(t, b.st, a)
			<-cut
			select {
			case <-got:
			case <-time.After(10 * time.Second):
				t.Fatalf("the second line never gets the turn: %.2000s", b.log(id))
			}
			db.set(true)
			other := begin(t, b.st, a)
			b.later(3 * time.Minute)
			for _, id := range []string{other, id} {
				if got := b.ends(id); got != "done" {
					t.Errorf("%s: %.2000s", got, b.log(id))
				}
				held(t, b.st, id)
			}
			if is := fmt.Sprint(b.svc.took()); is != "map[/a:1[1]/x:1/1:2 /a:1[2]/x:1/1:2 /a:1[3]/x:1/1:2]" {
				t.Errorf("two runs did %s", is)
			}
			l.stop()
			if len(l.long) != 0 || l.slots.all != 0 || len(l.slots.of) != 0 || len(l.slots.waits) != 0 {
				t.Errorf("at the end %d turns and %d calls are taken, %d wait", len(l.long), l.slots.all, len(l.slots.waits))
			}
		})
	}
}

// Two calls come back at once, and with the first the work ends: the second is
// not waited for a second time.
func TestTwoComeBackAsTheWorkEnds(t *testing.T) {
	b := newLab(t)
	var armed atomic.Bool
	var ended atomic.Int64
	var both sync.WaitGroup
	both.Add(2)
	busy, first := make(chan bool), map[string]*sync.Once{"a:1[1]/x:1": {}, "a:1[2]/x:1": {}, "a:1[3]/x:1": {}}
	b.svc.before = func(ctx context.Context, c Calling, plan bool) *Outcome {
		if plan {
			return nil
		}
		first[c.Step].Do(func() {
			if c.Step == "a:1[3]/x:1" {
				both.Wait()
				armed.Store(true)
				return
			}
			both.Done()
			<-busy
		})
		return nil
	}
	l := b.start(b.st, func(point string) error {
		switch point {
		case "write": // of the third's answer: until both others came back
			if armed.CompareAndSwap(true, false) {
				close(busy)
				for began := time.Now(); ended.Load() < 2 && time.Since(began) < 10*time.Second; {
					time.Sleep(time.Millisecond)
				}
				time.Sleep(50 * time.Millisecond)
			}
		case "sent":
			select {
			case <-busy:
				if ended.Add(1) <= 2 {
					return errors.New("the connection broke")
				}
			default:
			}
		}
		return nil
	})
	a := approved(t, b.st, "own.a", flowText(eachCalls("    at-once: 3\n")))
	a.Input = listed(3)
	id := begin(t, b.st, a)
	<-busy
	if got := b.ends(id); got != "done" {
		t.Errorf("%s: %s", got, b.log(id))
	}
	held(t, b.st, id)
	if is := fmt.Sprint(b.svc.took()); is != "map[/a:1[1]/x:1/1:1 /a:1[2]/x:1/1:1 /a:1[3]/x:1/1:1]" {
		t.Errorf("done %s", is)
	}
	l.stop()
}

// besideALoop is a loop with three items at once, and a branch beside it.
const besideALoop = "  - id: a\n    kind: parallel\n    branches:\n      - name: one\n        first: b\n        steps:\n          - id: b\n            kind: each\n            in: \"{start.list}\"\n            at-once: 3\n" +
	"            first: x\n            steps:\n              - id: x\n                kind: action\n                command: catalog do\n                with:\n                  x: \"{item}\"\n" +
	"      - name: two\n        first: f\n        steps:\n          - id: f\n            kind: action\n            command: catalog do\n"

// A loop is to begin its fourth item, which is long, and gets the turn for it
// when it begins nothing any more: one of its items failed meanwhile, or a branch
// beside it. It holds the turn from none of its calls then.
func TestATurnForNothing(t *testing.T) {
	for name, beside := range map[string]bool{"an item failed": false, "a branch beside it failed": true} {
		t.Run(name, func(t *testing.T) {
			b := newLab(t)
			has, waits, second, fails, over, got := make(chan bool), make(chan bool), make(chan bool), make(chan bool), make(chan bool), make(chan bool)
			failed := &Outcome{Kind: Refused, Code: "not-now"}
			b.svc.before = func(ctx context.Context, c Calling, plan bool) *Outcome {
				if plan {
					return nil
				}
				on := func(there chan bool) {
					select {
					case <-there:
					case <-ctx.Done():
					}
				}
				turn := func() {
					if err := TakeTurn(ctx); err != nil {
						t.Errorf("%s has no turn: %v", c.Step, err)
					}
				}
				switch c.Step {
				case "a:1/b:1[1]/x:1":
					turn()
					close(has)
					if on(over); !beside {
						return failed
					}
				case "a:1/b:1[2]/x:1":
					on(waits)
					close(second)
					turn()
					close(got)
				case "a:1/b:1[3]/x:1":
					on(has)
				case "a:1/f:1":
					if beside {
						on(fails)
						return failed
					}
				}
				return nil
			}
			l := b.start(b.st, nil)
			a := approved(t, b.st, "own.a", flowText(besideALoop))
			a.Input = M{"list": []any{1, 2, 3, strings.Repeat("x", Long+1)}}
			id := begin(t, b.st, a)
			b.is("the third is over", `SELECT count(*) = 1 FROM automation_run_log WHERE run = $1 AND kind = 'item' AND entry::jsonb->>'path' LIKE '%b:1[3]'`, id)
			time.Sleep(100 * time.Millisecond) // the loop waits for the turn
			close(waits)
			select {
			case <-second:
			case <-time.After(30 * time.Second):
				t.Fatalf("the second item makes no call: %.2000s", b.log(id))
			}
			time.Sleep(20 * time.Millisecond) // and behind it the second item's call
			if beside {
				close(fails)
				b.is("the branch beside it failed", `SELECT count(*) = 1 FROM automation_run_log WHERE run = $1 AND entry::jsonb->>'state' = 'failed'`, id)
			}
			close(over)
			select {
			case <-got:
			case <-time.After(10 * time.Second):
				t.Fatalf("the second item never gets the turn: %.2000s", b.log(id))
			}
			if got := b.ends(id); got != "failed refused" {
				t.Errorf("%s: %.2000s", got, b.log(id))
			}
			l.stop()
			if n := len(b.svc.took()); n != 3 || len(l.long) != 0 {
				t.Errorf("done %v, and %d turns are taken", b.svc.took(), len(l.long))
			}
		})
	}
}

// Random flows with frames at a loop, and every other time the one above, their
// lists, items and answers long or short, with failures and lost answers between
// them, and the work on one ended now and then by an error: each run comes to its
// end, or can be stopped, and nothing is held after it.
func TestRandomFramesAtTheLoop(t *testing.T) {
	b := newLab(t)
	big := strings.Repeat("x", Long+1)
	of := func(c Calling, plan bool) uint32 {
		h := fnv.New32a()
		fmt.Fprint(h, c.Automation, c.Step, c.Call, plan)
		return h.Sum32() >> 4
	}
	b.svc.before = func(ctx context.Context, c Calling, plan bool) *Outcome {
		n := of(c, plan)
		if n%3 == 0 {
			if err := TakeTurn(ctx); err != nil {
				return &Outcome{Kind: NoAnswer}
			}
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(time.Duration(n%7) * time.Millisecond)
		switch n / 21 % 12 {
		case 0:
			return &Outcome{Kind: Refused, Code: "not-now"}
		case 1:
			return &Outcome{Kind: NoAnswer}
		}
		return nil
	}
	answers := map[bool]string{true: written(M{"n": big, "list": []any{1, big}}), false: `{"n":1,"list":[1,2]}`}
	b.svc.say = func(c Calling) Outcome { return Outcome{Kind: Answered, Answer: answers[of(c, false)%3 == 0]} }
	var points atomic.Uint32
	l := b.start(b.st, func(point string) error {
		if slices.Contains([]string{"prepared", "write", "written", "send", "sent"}, point) && points.Add(1)*2654435761>>16%60 == 0 {
			return errors.New("the connection broke")
		}
		return nil
	})
	going := map[string]uint64{}
	for seed := range uint64(160) {
		r := rand.New(rand.NewPCG(seed, 2929))
		code, list := flow.Write(randomFrames(r)), []any{1, big, []any{1, big}, "x", 5}[:2+r.IntN(4)]
		if seed%2 == 0 {
			code, list = flowText(strings.Replace(besideALoop, "at-once: 3", "at-once: 6", 1)), []any{}
			for range 16 {
				list = append(list, []any{big, "x"}[r.IntN(2)])
			}
		}
		a := approved(t, b.st, fmt.Sprintf("own.r%d", seed), code)
		a.Input = M{"n": 1, "list": list, "none": []any{}}
		going[begin(t, b.st, a)] = seed
	}
	ends, stopped := map[string]int{}, map[string]bool{}
	for last := time.Now(); len(going) > 0; time.Sleep(5 * time.Millisecond) {
		// The clock goes on to what the first of them waits for once all wait.
		exec(t, b.st, `UPDATE public.shifted SET by = by + coalesce((SELECT CASE WHEN bool_and(waits_for IN ('clock', 'action'))
			THEN greatest('0', least(min(until) FILTER (WHERE waits_for = 'clock') - clock_timestamp(), CASE WHEN bool_or(waits_for = 'action') THEN interval '5 seconds' END)) END
			FROM automation_runs WHERE ended_at IS NULL), '100 milliseconds')`)
		for id, seed := range going {
			run, _, _, err := b.st.AutomationRun(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			switch {
			case run.EndedAt != nil:
				held(t, b.st, id)
				ends[run.State]++
				delete(going, id)
				last = time.Now()
			case time.Since(last) > 40*time.Second:
				t.Fatalf("%d runs don't end, among them flow %d: %+v: %.3000s", len(going), seed, run, b.log(id))
			case !stopped[id]:
				var many bool
				if scan(t, b.st, &many, `SELECT count(*) > 150 FROM automation_run_log WHERE run = $1`, id); many {
					if _, err := b.st.StopRun(context.Background(), id, "second"); err != nil {
						t.Fatal(err)
					}
					stopped[id] = true
				}
			}
		}
	}
	l.stop()
	t.Logf("the runs ended %v", ends)
	if len(l.long) != 0 || l.slots.all != 0 || len(l.slots.of) != 0 || len(l.slots.waits) != 0 {
		t.Errorf("at the end %d turns and %d calls are taken, %d wait", len(l.long), l.slots.all, len(l.slots.waits))
	}
	if ends["done"] < 5 || ends["failed"] < 5 {
		t.Error("too few came to an end by themselves")
	}
}

// ─── two portal-apis ─────────────────────────────────────────────────────────

// Two on one database, with 24 runs of several lines: never more than 10 places,
// each call done once, and each of the two uses two connections at most.
func TestTwoWithFrames(t *testing.T) {
	b := newLab(t)
	b.svc.goingOn()
	a := approved(t, b.st, "own.a", flowText(goingOn, "runs:\n  at-once: 20\n"))
	a.Input = listed(6)
	ids := []string{}
	for range 24 {
		ids = append(ids, begin(t, b.st, a))
	}
	var connections atomic.Int64
	loops := []running{}
	for range 2 {
		st := labStore(t, "")
		loops = append(loops, b.start(st, func(string) error {
			for {
				n, was := int64(st.Pool().Stat().AcquiredConns()), connections.Load()
				if n <= was || connections.CompareAndSwap(was, n) {
					return nil
				}
			}
		}))
	}
	most := 0
	for began := time.Now(); ; time.Sleep(time.Millisecond) {
		var places, left int
		if err := b.st.Pool().QueryRow(context.Background(), `SELECT count(*) FILTER (WHERE place), count(*) FILTER (WHERE ended_at IS NULL) FROM automation_runs`).Scan(&places, &left); err != nil {
			t.Fatal(err)
		}
		if most = max(most, places); places > store.Places {
			t.Fatalf("%d places", places)
		}
		if left == 0 {
			break
		}
		if time.Since(began) > 60*time.Second {
			t.Fatalf("%d runs have not ended", left)
		}
		b.later(time.Minute)
	}
	for _, l := range loops {
		l.stop()
	}
	for _, id := range ids {
		if s := held(t, b.st, id).State; s.Ended != "done" {
			t.Errorf("%s %s:\n%s", s.Ended, s.Reason, b.log(id))
		}
	}
	for key, n := range b.svc.took() {
		if n != len(ids) {
			t.Errorf("%s: done %d times for %d runs", key, n, len(ids))
		}
	}
	t.Logf("%d places at most, %d connections of one portal-api", most, connections.Load())
	if connections.Load() > 2 {
		t.Errorf("%d connections at once", connections.Load())
	}
}
