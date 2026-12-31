package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What one round of a run writes and loads, and what a stop, a pause and the end
// of the process cut short.

// until waits for what the test can see itself.
func (b *lab) until(what string, is func() bool) {
	b.t.Helper()
	for began := time.Now(); !is(); time.Sleep(time.Millisecond) {
		if time.Since(began) > 15*time.Second {
			b.t.Fatalf("not so after 15 seconds: %s: %.3000s", what, b.log(""))
		}
	}
}

// ─── how much at once ────────────────────────────────────────────────────────

// The texts of one write never pass Long and those of one entry: where a loop
// begins its items, where many lines go on at once, and where many calls come back
// at once.
func TestOneWriteIsBounded(t *testing.T) {
	const n = 12
	b := newLab(t)
	text := strings.Repeat("x", 100<<10)
	on := make(chan bool)
	var sent, back atomic.Int64
	b.svc.before = func(_ context.Context, _ Calling, plan bool) *Outcome {
		if !plan {
			sent.Add(1)
			<-on
		}
		return nil
	}
	b.svc.say = func(Calling) Outcome { return Outcome{Kind: Answered, Answer: `{"x":"` + text + `"}`} }
	var held atomic.Bool
	b.start(b.st, func(point string) error {
		switch point {
		case "sent":
			back.Add(1)
		case "write": // of the first that came back: all the others are there with the next
			if back.Load() > 0 && held.CompareAndSwap(false, true) {
				for began := time.Now(); back.Load() < n && time.Since(began) < 10*time.Second; {
					time.Sleep(time.Millisecond)
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
		return nil
	})
	a := approved(t, b.st, "own.a", flowText("  - id: a\n    kind: each\n    in: \"{start.list}\"\n    at-once: 20\n    gives: \"{x.x}\"\n    first: s\n    steps:\n"+
		"      - id: s\n        kind: tell\n        title: sample\n        show:\n          x: \"{item}\"\n        next: w\n      - id: w\n        kind: wait\n        for: 1m\n        next: x\n"+
		"      - id: x\n        kind: action\n        command: catalog do\n        with:\n          x: \"{item}\"\n"))
	list := make([]any, n)
	for i := range list {
		list[i] = text
	}
	a.Input = M{"list": list}
	id := begin(t, b.st, a)
	b.is("all wait", `SELECT count(*) = $2 FROM automation_run_log WHERE run = $1 AND entry::jsonb->>'step' = 'w'`, id, n)
	b.later(2 * time.Minute)
	b.until("all are sent", func() bool { return sent.Load() == n })
	close(on)
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s: %.2000s", got, b.log(id))
	}
	rows, err := b.st.Pool().Query(context.Background(), `SELECT g.xmin::text, g.kind, coalesce(sum(x.size), 0)::bigint FROM automation_run_log g
		LEFT JOIN automation_run_texts x USING (run, number) WHERE run = $1 GROUP BY g.xmin::text, g.kind, g.number ORDER BY g.number`, id)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	write, before, together := "", int64(0), map[string]int{}
	for rows.Next() {
		var tx, kind string
		var size int64
		if err := rows.Scan(&tx, &kind, &size); err != nil {
			t.Fatal(err)
		}
		if tx != write {
			write, before = tx, 0
		}
		if size > 0 && before > Long {
			t.Errorf("a write has another entry of kind %s after %d KiB", kind, before>>10)
		}
		if size > 0 && before > 0 {
			together[kind]++
		}
		before += size
	}
	if together["step"] == 0 || together["answer"] == 0 {
		t.Errorf("no two texts are written together: %v", together)
	}
}

// What a line loads for one step counts together, wherever it comes from: from
// Long on it needs the turn, as for one long text. The next step begins anew.
func TestTextsCountTogether(t *testing.T) {
	b := newLab(t)
	b.svc.say = func(Calling) Outcome { return Outcome{Kind: Answered, Answer: long(150 << 10)} }
	b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction+"    next: b\n  - id: b\n    kind: action\n    command: catalog do\n")))
	if got := b.ends(id); got != "done" {
		t.Fatal(got)
	}
	var first, second int
	scan(t, b.st, &first, `SELECT min(number) FROM automation_run_log WHERE run = $1 AND kind = 'answer'`, id)
	scan(t, b.st, &second, `SELECT max(number) FROM automation_run_log WHERE run = $1 AND kind = 'answer'`, id)

	l := New(Config{Store: b.st})
	h := &holding{HeldRun: store.HeldRun{ID: id}, asked: &lane{turn: newTurn(l.long)}}
	ln := h.asked
	other := newTurn(l.long)
	if !other.try() {
		t.Fatal("nobody has the turn")
	}
	want := func(what string, err error, turn bool) {
		t.Helper()
		if errors.Is(err, errTurn) != turn || err != nil && !turn {
			t.Errorf("%s: %v, needs the turn: %v", what, err, turn)
		}
	}
	load := l.texts(h, ln)
	_, err := load(first, partAnswer)
	want("the first", err, false)
	_, err = load(second, partAnswer)
	want("two together", err, true)
	load = l.texts(h, ln)
	_, err = load(second, partAnswer)
	want("the next step's first", err, false)
	want("with what items gave", l.values(h)(nil, 150<<10, nil), true)
	h.staged = []store.RunEntry{{Number: second + 9, Texts: map[string]string{partGiven: long(150 << 10)}}}
	load = l.texts(h, ln)
	_, err = load(second+9, partGiven)
	want("one that is staged", err, false)
	_, err = load(first, partAnswer)
	want("with one of the log", err, true)
	load = l.texts(h, ln)
	_, _ = load(first, partAnswer)
	_, err = load(second+9, partGiven)
	want("the other way round", err, true)

	// Beside the run's goroutine it waits for the turn.
	other.done()
	mine := newTurn(l.long)
	load = l.textsBeside(id, mine.in(context.Background()))
	if _, err := load(first, partAnswer); err != nil || mine.mine {
		t.Errorf("one text has the turn %v, %v", mine.mine, err)
	}
	if text, err := load(second, partAnswer); err != nil || len(text) < 150<<10 || !mine.mine {
		t.Errorf("two texts have the turn %v, %v", mine.mine, err)
	}
	mine.done()
}

// Two ask for one line's turn, and one gets it: both have it. Where the line went
// on without them, neither waits.
func TestTwoAskForOneTurn(t *testing.T) {
	long := make(chan struct{}, 1)
	for _, over := range []bool{false, true} {
		other, mine := newTurn(long), newTurn(long)
		if !other.try() {
			t.Fatal("nobody has the turn")
		}
		ctx, cancel := context.WithTimeout(mine.in(context.Background()), 10*time.Second)
		took := make(chan error, 2)
		for range 2 {
			go func() { took <- TakeTurn(ctx) }()
		}
		time.Sleep(20 * time.Millisecond) // both wait
		if over {
			mine.done()
		} else {
			other.done()
		}
		for range 2 {
			if err := <-took; over && !errors.Is(err, errTurnOver) || !over && err != nil {
				t.Errorf("over %v: %v", over, err)
			}
		}
		cancel()
		mine.done()
		other.done()
		if len(long) != 0 {
			t.Fatalf("over %v: the turn is kept", over)
		}
	}
}

// ─── what is cut short ───────────────────────────────────────────────────────

type stop struct {
	name string
	stop func(b *lab, l running, id string)
	last string // the log's last entry then
	on   func(b *lab)
}

var stops = []stop{
	{"paused", func(b *lab, _ running, _ string) {
		exec(b.t, b.st, `INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ('own.a', 'admin', now())`)
	}, "paused", func(b *lab) { exec(b.t, b.st, `DELETE FROM automation_pauses`) }},
	{"stopped", func(b *lab, _ running, id string) {
		if _, err := b.st.StopRun(context.Background(), id, "second"); err != nil {
			b.t.Fatal(err)
		}
	}, "end", nil},
	{"the process", func(b *lab, l running, _ string) { go l.stop() }, "", func(b *lab) { b.start(b.st, nil) }},
}

func (b *lab) last(id string) (kind string) {
	b.t.Helper()
	scan(b.t, b.st, &kind, `SELECT kind FROM automation_run_log WHERE run = $1 ORDER BY number DESC LIMIT 1`, id)
	return kind
}

// A plan, a read and the wait for the turn change nothing: a stop, a pause and the
// end of the process end them at once, and the work on the run with them. Nothing
// of it is in the log, or an error.
func TestWhatChangesNothingIsCut(t *testing.T) {
	for _, what := range []string{"plan", "read", "turn", "script"} {
		for _, c := range stops {
			t.Run(what+", "+c.name, func(t *testing.T) {
				b, said := newLab(t), logged(t)
				var first, calm atomic.Bool
				hangs := make(chan bool, 1)
				hang := func(ctx context.Context) {
					hangs <- true
					<-ctx.Done()
				}
				b.svc.before = func(ctx context.Context, _ Calling, plan bool) *Outcome {
					if what == "plan" && plan && first.CompareAndSwap(false, true) {
						hang(ctx)
						return &Outcome{Kind: NoAnswer}
					}
					return nil
				}
				b.scripts.of["calls once"] = callsOnce
				b.scripts.before = func(ctx context.Context) {
					if what == "script" && first.CompareAndSwap(false, true) {
						hang(ctx)
					}
				}
				b.svc.reads = func(ctx context.Context, _ Calling, _ string, _ AnsweredAt) (Outcome, bool) {
					if what == "read" && first.CompareAndSwap(false, true) {
						hang(ctx)
						return Outcome{Kind: NoAnswer}, false
					}
					return Outcome{Kind: Answered, Answer: "{}"}, false
				}
				pace := quick
				pace.calls, pace.one, pace.end = 3*time.Second, time.Minute, 20*time.Second
				var l running
				ready := make(chan bool)
				l = b.startAt(pace, b.st, func(point string) error {
					if <-ready; point == "let go" {
						calm.Store(l.calls.Err() == nil)
					}
					return nil
				})
				close(ready)
				code, input := oneAction, M{}
				switch what {
				case "read":
					code += "    until-done: true\n"
				case "script":
					code = oneScript("calls once")
				case "turn":
					code += "    with:\n      x: \"{start.x}\"\n"
					input = M{"x": strings.Repeat("x", Long+1)}
					l.long <- struct{}{}
				}
				a := approved(t, b.st, "own.a", flowText(code))
				a.Input = input
				id := begin(t, b.st, a)
				switch what {
				case "read":
					b.is("it waits for its end", `SELECT waits_for = 'action' FROM automation_runs WHERE id = $1`, id)
					b.later(6 * time.Second)
					<-hangs
				case "plan", "script":
					<-hangs
				case "turn":
					b.until("it waits for the turn", func() bool { return b.waited.Load() > 0 })
				}
				before := b.log(id)
				c.stop(b, l, id)
				if c.last == "" {
					l.stop()
					if !calm.Load() {
						t.Error("the process waited until its calls had to end")
					}
				} else {
					b.is("it is written", `SELECT (array_agg(kind ORDER BY number DESC))[1] = $2 FROM automation_run_log WHERE run = $1`, id, c.last)
					b.until("nobody works on it", func() bool {
						l.mu.Lock()
						defer l.mu.Unlock()
						for h := range l.runs {
							if h.busy {
								return false
							}
						}
						return true
					})
				}
				if is := b.log(id); !strings.HasPrefix(is, before) || strings.Count(is, "\n") > strings.Count(before, "\n")+1 {
					t.Errorf("the log was\n%.2000s\nand is\n%.2000s", before, is)
				}
				if l := said.with("is taken up again"); len(l) > 0 {
					t.Errorf("the process says %v", l)
				}
				if what == "turn" {
					<-l.long
				}
				if c.on == nil {
					held(t, b.st, id)
					return
				}
				c.on(b)
				if got := b.ends(id); got != "done" || fmt.Sprint(b.svc.took()) != "map[/a:1/1:1]" {
					t.Errorf("%s, done %v: %.2000s", got, b.svc.took(), b.log(id))
				}
			})
		}
	}
}

// The answer of a call that was sent waits for the turn to be written: whatever
// stops the run, it is written first.
func TestAnAnswerIsNotCut(t *testing.T) {
	for _, c := range stops {
		t.Run(c.name, func(t *testing.T) {
			b := newLab(t)
			var l running
			var taken atomic.Bool
			b.svc.say = func(c Calling) Outcome {
				if c.Step == "c:1" {
					l.long <- struct{}{}
					taken.Store(true)
				}
				return Outcome{Kind: Answered, Answer: long(Long)}
			}
			b.svc.send = func(ctx context.Context, c Calling) *Outcome {
				if c.Step == "a:1" {
					if err := TakeTurn(ctx); err != nil {
						t.Error(err)
					}
				}
				return nil
			}
			pace := quick
			pace.calls, pace.end = 20*time.Second, 25*time.Second
			var came atomic.Int64
			ready := make(chan bool)
			l = b.startAt(pace, b.st, func(point string) error {
				if <-ready; point == "sent" {
					came.Add(1)
				}
				return nil
			})
			close(ready)
			// c's progress needs what a answered.
			id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction+"    next: c\n  - id: c\n    kind: action\n    command: catalog do\n    progress:\n      done: \"{a.n}\"\n      of: 2\n")))
			b.until("the second call came back", func() bool { return came.Load() == 2 })
			waited := b.waited.Load()
			b.until("it waits", func() bool { return b.waited.Load() > waited || !taken.Load() })
			c.stop(b, l, id)
			time.Sleep(100 * time.Millisecond) // some ten looks
			if last := b.last(id); last != "call" {
				t.Errorf("before the answer is written the log has %s", last)
			}
			<-l.long
			if c.last == "" {
				l.stop()
			} else {
				b.is("it is written", `SELECT (array_agg(kind ORDER BY number DESC))[1] = $2 FROM automation_run_log WHERE run = $1`, id, c.last)
			}
			var answers int
			if scan(t, b.st, &answers, `SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'answer'`, id); answers != 2 {
				t.Errorf("%d answers are written: %.2000s", answers, b.log(id))
			}
			if c.on != nil {
				c.on(b)
				if got := b.ends(id); got != "done" {
					t.Error(got)
				}
			}
			if is := fmt.Sprint(b.svc.took()); is != "map[/a:1/1:1 /c:1/1:1]" || b.svc.sends != 2 {
				t.Errorf("done %s, %d sent", is, b.svc.sends)
			}
		})
	}
}

// half is a run with a call under way, which ends with on, and a plan beside it,
// which hangs with its context where obeys is set, and else until plan.
type half struct {
	*lab
	l        running
	id       string
	on, plan chan bool
	cut      chan bool // the plan's context ended
	prepared atomic.Int64
}

func halfway(t *testing.T, obeys bool) *half {
	h := &half{lab: newLab(t), on: make(chan bool), plan: make(chan bool), cut: make(chan bool, 1)}
	var first atomic.Bool
	there := make(chan bool, 9)
	h.svc.before = func(ctx context.Context, c Calling, plan bool) *Outcome {
		switch {
		case c.Step == "a:1[1]/x:1" && !plan:
			there <- true
			<-h.on
		case c.Step == "a:1[2]/x:1" && plan && first.CompareAndSwap(false, true):
			there <- true
			if !obeys {
				<-h.plan
				return nil
			}
			<-ctx.Done()
			h.cut <- true
			return &Outcome{Kind: NoAnswer}
		}
		return nil
	}
	pace := quick
	pace.calls, pace.end = 20*time.Second, 25*time.Second
	h.l = h.startAt(pace, h.st, func(point string) error {
		if point == "prepared" {
			h.prepared.Add(1)
		}
		return nil
	})
	t.Cleanup(h.free) // before the loop is stopped
	a := approved(t, h.st, "own.a", flowText(eachCalls("    at-once: 2\n")))
	a.Input = listed(2)
	h.id = begin(t, h.st, a)
	<-there
	<-there
	return h
}

func (h *half) free() {
	for _, c := range []chan bool{h.on, h.plan} {
		select {
		case <-c:
		default:
			close(c)
		}
	}
}

func (h *half) calls() (n int) {
	h.t.Helper()
	scan(h.t, h.st, &n, `SELECT count(*) FROM automation_run_log WHERE run = $1 AND kind = 'call'`, h.id)
	return n
}

// A plan that comes while a stopped or paused run waits for its call is dropped:
// its call is not written, nor sent.
func TestAPlanAfterTheStop(t *testing.T) {
	for _, c := range stops[:2] {
		t.Run(c.name, func(t *testing.T) {
			h := halfway(t, false)
			c.stop(h.lab, h.l, h.id)
			waited := h.waited.Load()
			h.until("it looked at that", func() bool { return h.waited.Load() > waited+3 })
			close(h.plan)
			h.until("the plan came", func() bool { return h.prepared.Load() == 2 })
			waited = h.waited.Load()
			h.until("it was taken", func() bool { return h.waited.Load() > waited+1 })
			if n := h.calls(); n != 1 {
				t.Errorf("%d calls are written", n)
			}
			close(h.on)
			h.is("it is written", `SELECT (array_agg(kind ORDER BY number DESC))[1] = $2 FROM automation_run_log WHERE run = $1`, h.id, c.last)
			if n := h.calls(); n != 1 || h.svc.sends != 1 {
				t.Errorf("%d calls are written, %d sent", n, h.svc.sends)
			}
			if c.on == nil {
				return
			}
			c.on(h.lab)
			if got := h.ends(h.id); got != "done" || fmt.Sprint(h.svc.took()) != "map[/a:1[1]/x:1/1:1 /a:1[2]/x:1/1:1]" {
				t.Errorf("%s, done %v", got, h.svc.took())
			}
		})
	}
}

// A pause that is over before the run's call is: the plan it cut is asked again,
// while that call is still under way.
func TestAPauseThatIsOverBeforeTheCall(t *testing.T) {
	h := halfway(t, true)
	stops[0].stop(h.lab, h.l, h.id)
	<-h.cut
	stops[0].on(h.lab)
	h.is("the other is called", `SELECT count(*) = 2 FROM automation_run_log WHERE run = $1 AND kind = 'call'`, h.id)
	close(h.on)
	if got := h.ends(h.id); got != "done" || strings.Contains(h.log(h.id), "paused") || h.svc.sends != 2 {
		t.Errorf("%s, %d sent: %s", got, h.svc.sends, h.log(h.id))
	}
}

// At the end of the process a run waits for its call, and does nothing else: what
// its cut plan had is given back (waits looks), and it doesn't turn round.
func TestTheProcessEndsWithACallUnderWay(t *testing.T) {
	h := halfway(t, true)
	go h.l.stop()
	<-h.cut
	time.Sleep(50 * time.Millisecond)
	waited := h.waited.Load()
	time.Sleep(100 * time.Millisecond)
	if n := h.waited.Load() - waited; n > 3 {
		t.Errorf("it waited %d times for one call", n)
	}
	close(h.on)
	h.l.stop()
	if last := h.last(h.id); last != "item" || h.calls() != 1 {
		t.Errorf("the last entry is %s, %d calls", last, h.calls())
	}
	if h.l.slots.all != 0 || len(h.l.slots.waits) != 0 {
		t.Errorf("%d calls are taken, %d wait", h.l.slots.all, len(h.l.slots.waits))
	}
}

// ─── the end of the work ─────────────────────────────────────────────────────

// Every call the run was given is given back with the end of its work: one that
// came with the mail, and one that comes while the others are given back.
func TestTheEndGivesEveryCallBack(t *testing.T) {
	for name, slotted := range map[string]int{"in the mail": 0, "while it ends": mostCalls} {
		l := New(Config{})
		h := &holding{mail: mail{there: make(chan struct{}, 1)}, lanes: map[string]*lane{}, run: &Run{}}
		if slotted == 0 {
			ln := l.lane(h, "waits")
			ln.want = l.slots.wait(h, "waits") // it has it at once
		}
		for i := range slotted {
			if ln := l.lane(h, fmt.Sprint("has ", i)); l.slots.try(h) {
				ln.slot = true
			}
		}
		for i := range slotted {
			key := fmt.Sprint("waits ", i)
			l.lane(h, key).want = l.slots.wait(h, key)
		}
		if l.slots.all != max(slotted, 1) {
			t.Fatalf("%s: %d calls are taken", name, l.slots.all)
		}
		l.leave(h)
		if l.slots.all != 0 || len(l.slots.of) != 0 || len(l.slots.waits) != 0 {
			t.Errorf("%s: %d calls are lost, %d wait", name, l.slots.all, len(l.slots.waits))
		}
	}
}

// So is one that comes for a line that waits for none any more.
func TestACallForALineThatWaitsNoMore(t *testing.T) {
	l := New(Config{})
	h := &holding{mail: mail{there: make(chan struct{}, 1)}, lanes: map[string]*lane{}, run: &Run{}}
	ln := l.lane(h, "")
	ln.want = l.slots.wait(h, "") // it has it at once, and the mail has not been read
	l.noCall(ln)
	c, ok := h.mail.next()
	if err := l.takes(h, c); !ok || err != nil {
		t.Fatalf("nothing came: %v", err)
	}
	if l.slots.all != 0 || ln.slot {
		t.Errorf("%d calls are lost, the line has one: %v", l.slots.all, ln.slot)
	}
}

// What comes back with a run's end is dropped, and is no fault of the run.
func TestWhatComesWithTheEnd(t *testing.T) {
	b, said := newLab(t), logged(t)
	var plans, prepared atomic.Int64
	var once sync.Once
	third, second := make(chan bool), make(chan bool)
	b.svc.before = func(_ context.Context, c Calling, _ bool) *Outcome {
		plans.Add(1)
		switch c.Step {
		case "a:1[1]/x:1":
			<-third
			return &Outcome{Kind: Never, Reason: commandChanged}
		case "a:1[2]/x:1":
			<-second
		}
		return &Outcome{Kind: Refused, Code: "not-now"}
	}
	b.start(b.st, func(point string) error {
		switch point {
		case "prepared":
			prepared.Add(1)
		case "write": // of the third's refusal: until both others are in the mail
			if prepared.Load() > 0 {
				once.Do(func() {
					for _, next := range []chan bool{third, second} {
						n := prepared.Load()
						close(next)
						for began := time.Now(); prepared.Load() == n && time.Since(began) < 10*time.Second; {
							time.Sleep(time.Millisecond)
						}
						time.Sleep(20 * time.Millisecond)
					}
				})
			}
		}
		return nil
	})
	a := approved(t, b.st, "own.a", flowText(eachCalls("    at-once: 3\n    on-failure: go-on\n")))
	a.Input = listed(3)
	id := begin(t, b.st, a)
	if got := b.ends(id); got != "failed command-changed" || plans.Load() != 3 || len(said.with("is taken up again")) > 0 {
		t.Errorf("%s after %d plans: %v\n%s", got, plans.Load(), said.with("is taken up again"), b.log(id))
	}
}

// ─── the log ─────────────────────────────────────────────────────────────────

// Where the log is not as the run knows it, nothing is written, and nothing sent.
func TestALogThatWentOnElsewhere(t *testing.T) {
	b := newLab(t)
	b.svc.before = func(_ context.Context, _ Calling, plan bool) *Outcome {
		if plan {
			_, _ = b.st.Pool().Exec(context.Background(), `UPDATE automation_runs SET last_entry = last_entry + 1`)
		}
		return nil
	}
	b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction)))
	b.is("the work ended, or its call is written", `SELECT faults > 0 OR ended_at IS NOT NULL OR EXISTS (SELECT 1 FROM automation_run_log WHERE run = id AND kind = 'call') FROM automation_runs WHERE id = $1`, id)
	var calls int
	if scan(t, b.st, &calls, `SELECT count(*) FROM automation_run_log WHERE kind = 'call'`); calls != 0 || b.svc.sends != 0 {
		t.Errorf("%d calls written, %d sent", calls, b.svc.sends)
	}
}

// The database's clock is set back while a run works: its log's times don't go
// back.
func TestTheLogsTimesGoOn(t *testing.T) {
	b := newLab(t)
	b.svc.before = func(_ context.Context, _ Calling, plan bool) *Outcome {
		if plan {
			_, _ = b.st.Pool().Exec(context.Background(), `UPDATE public.shifted SET by = by - interval '1 minute'`)
		}
		return nil
	}
	b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(eachCalls("")))
	a.Input = listed(2)
	id := begin(t, b.st, a)
	if got := b.ends(id); got != "done" {
		t.Fatal(got)
	}
	var back int
	if scan(t, b.st, &back, `SELECT count(*) FROM (SELECT at < lag(at) OVER (ORDER BY number) AS back FROM automation_run_log WHERE run = $1) x WHERE back`, id); back != 0 {
		t.Errorf("%d entries are before the one before them", back)
	}
}
