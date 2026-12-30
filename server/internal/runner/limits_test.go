package runner

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// What bounds the runner: its times, its memory, the faults of one run or one
// automation, and the end of the process.

// lines are what the process's log said while the test ran.
type lines struct {
	mu   sync.Mutex
	text strings.Builder
}

func (l *lines) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(b)
}

func (l *lines) with(part string) (all []string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, line := range strings.Split(l.text.String(), "\n") {
		if strings.Contains(line, part) {
			all = append(all, line)
		}
	}
	return all
}

func logged(t *testing.T) *lines {
	l := &lines{}
	log.SetOutput(l)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	return l
}

// The times the pod's 30 seconds and a hold's 60 are divided by.
func TestTheUsualTimes(t *testing.T) {
	if usual.keep > 20*time.Second || usual.calls != 12*time.Second || usual.end <= usual.calls || usual.end > 14*time.Second ||
		usual.one != 30*time.Second || usual.look != 5*time.Second || usual.read != 5*time.Second {
		t.Errorf("%+v", usual)
	}
	if l := New(Config{}); l.pace != usual {
		t.Errorf("a loop runs with %+v", l.pace)
	}
}

// ─── the gate ────────────────────────────────────────────────────────────────

// Two use the database at once, a third waits, and no use has more than half a
// minute.
func TestTheGate(t *testing.T) {
	g, on := NewGate(), make(chan bool)
	in := make(chan time.Duration, 3)
	for range 3 {
		go func() {
			_ = g.Do(context.Background(), func(ctx context.Context) error {
				end, _ := ctx.Deadline()
				in <- time.Until(end)
				<-on
				return nil
			})
		}()
	}
	for range 2 {
		if left := <-in; left <= 0 || left > 30*time.Second {
			t.Errorf("one use has %s", left)
		}
	}
	select {
	case <-in:
		close(on)
		t.Fatal("three at once")
	case <-time.After(50 * time.Millisecond):
	}
	close(on)
	<-in
}

// ─── the turn of what is long ────────────────────────────────────────────────

func TestTheTurn(t *testing.T) {
	long := make(chan struct{}, 1)
	turnOf := func() (context.Context, func()) { return WithTurn(context.Background(), long) }
	one, oneDone := turnOf()
	if err := errors.Join(TakeTurn(one), TakeTurn(one)); err != nil || len(long) != 1 {
		t.Fatalf("taken twice by one: %v", err)
	}

	// The time another waits for it is not its call's, and the time after is.
	two, twoDone := turnOf()
	call, cancel := Within(two, 100*time.Millisecond)
	defer cancel()
	first, _ := call.Deadline()
	took := make(chan error)
	go func() { took <- TakeTurn(call) }()
	time.Sleep(200 * time.Millisecond)
	if call.Err() != nil {
		t.Error("the call ended while it waited for its turn")
	}
	oneDone()
	if err := <-took; err != nil || call.Err() != nil {
		t.Fatalf("its turn: %v, the call %v", err, call.Err())
	}
	if end, ok := call.Deadline(); !ok || end.Sub(first) < 100*time.Millisecond {
		t.Errorf("its end went from %s to %s", first, end)
	}
	select {
	case <-call.Done():
	case <-time.After(5 * time.Second):
		t.Error("whoever has the turn has it past its call's time")
	}

	// Whoever waits is let go by its end; and one that comes back after its run
	// went on gets nothing.
	three, threeDone := turnOf()
	ends, stop := context.WithCancel(three)
	go func() { took <- TakeTurn(ends) }()
	stop()
	if err := <-took; err == nil {
		t.Error("a turn after the end of the context")
	}
	twoDone()
	threeDone()
	if err := TakeTurn(three); err == nil || len(long) != 0 {
		t.Errorf("a turn after its run went on: %v, %d taken", err, len(long))
	}
	if TakeTurn(context.Background()) != nil {
		t.Error("a context of no run has to wait")
	}
}

// long is an answer with a value n, of about so many bytes.
func long(size int) string { return `{"n":1,"x":"` + strings.Repeat("x", size) + `"}` }

// The turn is held from a long text to the entry it is written with, and by no
// call that is short though its plan was long, nor between two reads.
func TestTheTurnIsLetGo(t *testing.T) {
	b := newLab(t)
	var l running
	var bad atomic.Pointer[string]
	is := func(where string, taken int) {
		if n := len(l.long); n != taken {
			s := fmt.Sprintf("%s: %d have the turn, want %d", where, n, taken)
			bad.CompareAndSwap(nil, &s)
		}
	}
	var after atomic.Int64 // writes since something long came
	after.Store(-1)
	// A plan or a read has the turn since the last write: what was said about the
	// run is looked at meanwhile.
	var beside atomic.Bool
	b.svc.send = func(ctx context.Context, c Calling) *Outcome {
		is("a call that is sent", 0)
		if err := TakeTurn(ctx); err != nil {
			t.Error(err)
		}
		after.Store(0)
		return &Outcome{Kind: Answered, Answer: long(Long)}
	}
	reads := 0
	b.svc.reads = func(ctx context.Context, _ Calling, _ string, answered AnsweredAt) (Outcome, bool) {
		if reads++; reads > 1 {
			is("another read", 0) // the call's long answer is not read again
		}
		beside.Store(true)
		if n, err := answered("n"); string(n) != "1" || err != nil {
			t.Errorf("the call's answer has n %s, %v", n, err)
		}
		if n, err := answered("x"); n != nil || err != nil {
			t.Errorf("a long value is kept: %d, %v", len(n), err)
		}
		if err := TakeTurn(ctx); err != nil {
			t.Error(err)
		}
		return Outcome{Kind: Answered, Answer: long(Long)}, reads < 3
	}
	b.svc.long = func(ctx context.Context) string {
		beside.Store(true)
		if err := TakeTurn(ctx); err != nil {
			t.Error(err)
		}
		return long(Long)
	}
	ready := make(chan bool)
	l = b.start(b.st, func(point string) error {
		<-ready
		switch point {
		case "look":
			if !beside.Load() {
				is("before the next step", 0)
			}
			after.Store(-1)
		case "write":
			beside.Store(false)
			if after.Load() == 0 {
				is("the answer is written", 1)
			}
		}
		return nil
	})
	close(ready)
	steps := oneAction + "    until-done: true\n    next: b\n  - id: b\n    kind: choose\n    value: \"{a.n}\"\n    cases:\n      - name: x\n        is: [2]\n        next: b\n    otherwise: c\n" +
		"  - id: c\n    kind: action\n    command: catalog do\n"
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(steps)))
	if got := b.ends(id); got != "done" || reads != 3 {
		t.Errorf("%s after %d reads", got, reads)
	}
	if s := bad.Load(); s != nil {
		t.Error(*s)
	}
}

// Ten runs with long answers have one turn between them, and those that wait for
// the end of an action keep nothing long: neither the call's answer nor a read's.
func TestNothingLongIsKept(t *testing.T) {
	b := newLab(t)
	var now, most atomic.Int64
	big := func(ctx context.Context) string {
		if err := TakeTurn(ctx); err != nil {
			t.Error(err)
		}
		most.Store(max(most.Load(), now.Add(1)))
		defer now.Add(-1)
		time.Sleep(time.Millisecond)
		return long(8 << 20 >> 1)
	}
	b.svc.send = func(ctx context.Context, _ Calling) *Outcome { return &Outcome{Kind: Answered, Answer: big(ctx)} }
	var reads atomic.Int64
	b.svc.reads = func(ctx context.Context, _ Calling, _ string, answered AnsweredAt) (Outcome, bool) {
		_, _ = answered("n")
		reads.Add(1)
		return Outcome{Kind: Answered, Answer: big(ctx)}, true
	}
	heap := func() int64 {
		var m runtime.MemStats
		runtime.GC()
		runtime.GC()
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc >> 20)
	}
	l := b.start(b.st, nil)
	before := heap()
	a := approved(t, b.st, "own.a", flowText(oneAction+"    until-done: true\n", "runs:\n  at-once: 10\n"))
	for range 10 {
		begin(t, b.st, a)
	}
	b.is("all wait", `SELECT bool_and(waits_for = 'action') FROM automation_runs`)
	for began := time.Now(); reads.Load() < 20 && time.Since(began) < 30*time.Second; time.Sleep(5 * time.Millisecond) {
		b.later(time.Second)
	}
	b.later(-time.Second) // nothing is due while the memory is looked at
	for began := time.Now(); len(l.long) > 0 && time.Since(began) < 30*time.Second; time.Sleep(5 * time.Millisecond) {
	}
	if kept := heap() - before; reads.Load() < 20 || kept > 12 || most.Load() != 1 {
		t.Errorf("after %d reads %d MiB are kept, and %d read at once", reads.Load(), kept, most.Load())
	}
}

// ─── a call's time ───────────────────────────────────────────────────────────

// The step's limit cuts a call, and a read of a wait has 30 seconds, and no more
// than there are to the wait's end.
func TestCallsAreCut(t *testing.T) {
	b := newLab(t)
	left := func(ctx context.Context) time.Duration {
		end, _ := ctx.Deadline()
		return time.Until(end)
	}
	var sent atomic.Int64
	reads := make(chan time.Duration, 100)
	b.svc.send = func(ctx context.Context, _ Calling) *Outcome {
		sent.Store(int64(left(ctx)))
		return nil
	}
	b.svc.reads = func(ctx context.Context, _ Calling, _ string, _ AnsweredAt) (Outcome, bool) {
		reads <- left(ctx)
		return Outcome{Kind: NoAnswer}, false
	}
	b.svc.wait = func(Calling) (time.Duration, Outcome, bool) { return 70 * time.Second, Outcome{}, true }
	at := quick
	at.one = usual.one
	b.startAt(at, b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.limit", flowText(oneAction+"    limit: 3m\n")))
	if got, d := b.ends(id), time.Duration(sent.Load()); got != "done" || d < 2*time.Minute || d > 3*time.Minute {
		t.Errorf("%s: a call in a step with a limit has %s", got, d)
	}
	id = begin(t, b.st, approved(t, b.st, "own.wait", flowText(oneAction+"    until-done: true\n")))
	b.is("it waits", `SELECT waits_for = 'action' FROM automation_runs WHERE id = $1`, id)
	if d := <-reads; d <= 20*time.Second || d > 30*time.Second {
		t.Errorf("a read has %s", d)
	}
	b.later(60 * time.Second)
	if d := <-reads; d <= 0 || d > 10*time.Second {
		t.Errorf("a read 10 seconds before the end has %s", d)
	}
	if got := b.ends(id); got != "failed no-answer" {
		t.Error(got)
	}
}

// Past what a run keeps, the request isn't sent.
func TestWhatDoesNotFitIsNotSent(t *testing.T) {
	b := newLab(t)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction)))
	exec(t, b.st, `ALTER TABLE automation_run_log DISABLE TRIGGER USER`)
	exec(t, b.st, `UPDATE automation_run_log SET entry = jsonb_set(entry::jsonb, '{size}', to_jsonb($1::bigint))::text WHERE kind = 'start'`, mostKept-5)
	exec(t, b.st, `ALTER TABLE automation_run_log ENABLE TRIGGER USER`)
	b.start(b.st, nil)
	if got := b.ends(id); got != "failed answer-too-large" || b.svc.sends != 0 || len(b.svc.took()) != 0 {
		t.Errorf("%s, %d sent:\n%s", got, b.svc.sends, b.log(id))
	}
}

// ─── waiting for the end of an action ────────────────────────────────────────

// While other reads hang, a run that waits for the end of an action is stopped
// and paused like any other, and reads once there is room.
func TestNoRoomForARead(t *testing.T) {
	b := newLab(t)
	l := b.start(b.st, nil)
	for range mostLooks {
		l.looks <- struct{}{}
	}
	code := flowText(oneAction + "    until-done: true\n")
	stopped, goes := begin(t, b.st, approved(t, b.st, "own.stopped", code)), begin(t, b.st, approved(t, b.st, "own.goes", code))
	b.is("they wait", `SELECT bool_and(waits_for = 'action') FROM automation_runs`)
	b.later(6 * time.Second)
	exec(t, b.st, `INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ('own.goes', 'admin', now())`)
	b.is("it is paused", `SELECT state = 'paused' FROM automation_runs WHERE id = $1`, goes)
	exec(t, b.st, `DELETE FROM automation_pauses`)
	if _, err := b.st.StopRun(context.Background(), stopped, "second"); err != nil {
		t.Fatal(err)
	}
	b.is("it is stopped", `SELECT state = 'stopped' FROM automation_runs WHERE id = $1`, stopped)
	for range mostLooks {
		<-l.looks
	}
	if got := b.ends(goes); got != "done" {
		t.Error(got)
	}
}

// How long is waited is asked once, before the call; what the service would say
// after it, or that it says nothing, changes nothing.
func TestTheWaitIsAskedOnce(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	asked := 0
	b.svc.wait = func(Calling) (time.Duration, Outcome, bool) {
		if asked++; asked > 1 {
			return 0, Outcome{Kind: Held}, false
		}
		return 90 * time.Second, Outcome{}, true
	}
	b.svc.reads = func(context.Context, Calling, string, AnsweredAt) (Outcome, bool) {
		return Outcome{Kind: Answered, Answer: `{"state":"running"}`}, true
	}
	code := flowText(oneAction + "    until-done: true\n")
	id := begin(t, b.st, approved(t, b.st, "own.a", code))
	got := b.ends(id)
	var lasted time.Duration
	scan(t, b.st, &lasted, `SELECT max(at) FILTER (WHERE kind = 'followed') - max(at) FILTER (WHERE kind = 'follow') FROM automation_run_log WHERE run = $1`, id)
	// The test moves the clock on while the runner works, so how far past the
	// 90 seconds a run ends depends on how busy the machine is.
	if got != "failed no-answer" || asked != 1 || lasted < 90*time.Second || lasted > 5*time.Minute {
		t.Errorf("%s, asked %d times, waited for %s", got, asked, lasted)
	}

	// The last read is what the log gets; where it brought nothing, nothing.
	texts := func(id string) (n int) {
		scan(t, b.st, &n, `SELECT count(*) FROM automation_run_texts JOIN automation_run_log USING (run, number) WHERE run = $1 AND kind = 'followed'`, id)
		return n
	}
	if n := texts(id); n != 1 {
		t.Errorf("%d texts of the last read", n)
	}
	asked = 0
	var end atomic.Bool
	b.svc.reads = func(context.Context, Calling, string, AnsweredAt) (Outcome, bool) {
		if end.Load() {
			return Outcome{Kind: NoAnswer}, false
		}
		return Outcome{Kind: Answered, Answer: `{"state":"running"}`}, true
	}
	id = begin(t, b.st, approved(t, b.st, "own.b", code))
	b.is("it waits", `SELECT waits_for = 'action' FROM automation_runs WHERE id = $1`, id)
	b.later(20 * time.Second)
	end.Store(true)
	if got := b.ends(id); got != "failed no-answer" || texts(id) != 0 {
		t.Errorf("%s, %d texts of a last read that brought nothing", got, texts(id))
	}

	// A command that is changed ends the wait at its next read.
	asked = 0
	b.svc.reads = func(context.Context, Calling, string, AnsweredAt) (Outcome, bool) {
		return Outcome{Kind: Never, Reason: commandChanged}, false
	}
	id = begin(t, b.st, approved(t, b.st, "own.c", code))
	b.is("it ends", `SELECT state = 'failed' AND reason = 'command-changed' AND ended_at < began_at + interval '30 seconds' FROM automation_runs WHERE id = $1`, id)
}

// ─── faults ──────────────────────────────────────────────────────────────────

// A fault in one automation's schedules, in a turn of the loop or in telling the
// holds ends neither the process nor what the others do.
func TestAFaultStopsNoOther(t *testing.T) {
	b, said := newLab(t), logged(t)
	cron := scheduled("30 3 * * *", "  - id: a\n    kind: wait\n    for: 1h\n")
	for _, name := range []string{"own.a", "own.b", "own.c"} {
		approved(t, b.st, name, cron)
	}
	b.setClock(time.Date(2027, 3, 1, 3, 30, 5, 0, time.UTC))
	var turns, keeps, starts atomic.Int64
	b.start(b.st, func(point string) error {
		if n := map[string]*atomic.Int64{"turn": &turns, "keep": &keeps, "start": &starts}[point]; n != nil && n.Add(1) == 1 {
			panic("a fault in " + point)
		}
		return nil
	})
	b.is("the others begin", `SELECT count(*) = 2 AND min(automation) = 'own.b' FROM automation_runs`)
	b.is("the holds are told", `SELECT coalesce(bool_and(held_at > began_at + interval '100 milliseconds'), false) FROM automation_runs`)
	if l := said.with("a fault in start"); len(l) != 1 || !strings.Contains(l[0], "own.a") {
		t.Errorf("the log names no automation: %v", l)
	}
	if turns.Load() < 2 || keeps.Load() < 2 || len(said.with("a fault in keep")) != 1 || len(said.with("a fault in turn")) != 1 {
		t.Errorf("%d turns, %d times told", turns.Load(), keeps.Load())
	}
}

// ─── taking up ───────────────────────────────────────────────────────────────

// Many runs to take up hold up nothing else: after a hundred the loop's turn
// goes on, and the next comes at once.
func TestAHundredAreTakenUp(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", flowText("  - id: a\n    kind: wait\n    for: 1h\n"))
	for range 250 {
		begin(t, b.st, a)
	}
	exec(t, b.st, `UPDATE automation_approvals SET withdrawn_at = now()`)
	var row, most atomic.Int64
	at := quick
	at.look = time.Hour
	b.startAt(at, b.st, func(point string) error {
		switch point {
		case "take up":
			most.Store(max(most.Load(), row.Add(1)))
		case "place":
			row.Store(0)
		}
		return nil
	})
	b.is("all ended", `SELECT bool_and(ended_at IS NOT NULL) FROM automation_runs`)
	if most.Load() != 100 {
		t.Errorf("%d in one turn", most.Load())
	}
}

// After the database was away for longer than a hold is good, a run whose call is
// under way here is not taken up here a second time.
func TestItsOwnCallIsNotTakenUp(t *testing.T) {
	b := newLab(t)
	there, on := make(chan bool, 2), make(chan bool)
	b.svc.say = func(Calling) Outcome {
		there <- true
		<-on
		return Outcome{Kind: Answered, Answer: "{}"}
	}
	var looks atomic.Int64
	b.start(b.st, func(point string) error {
		switch point {
		case "keep":
			return errors.New("away")
		case "take up":
			looks.Add(1)
		}
		return nil
	})
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction)))
	<-there
	b.later(2 * time.Minute)
	for n := looks.Load(); looks.Load() < n+5; time.Sleep(time.Millisecond) {
	}
	var hold int
	scan(t, b.st, &hold, `SELECT hold FROM automation_runs WHERE id = $1`, id)
	close(on)
	if got := b.ends(id); got != "done" || hold != 1 || b.svc.sends != 1 {
		t.Errorf("%s with the hold %d, sent %d times", got, hold, b.svc.sends)
	}
}

// ─── schedules ───────────────────────────────────────────────────────────────

const often = "* * * * *"

func minuteOf(minute, second int) time.Time {
	return time.Date(2027, 3, 1, 3, minute, second, 0, time.UTC)
}

func (b *lab) runs() (n int) {
	b.t.Helper()
	scan(b.t, b.st, &n, `SELECT count(*) FROM automation_runs`)
	return n
}

// looked waits until the loop has looked some more times.
func looked(turns *atomic.Int64) {
	for n := turns.Load(); turns.Load() < n+5; time.Sleep(time.Millisecond) {
	}
}

// An automation of which a command is declared otherwise than it was approved
// starts nothing, says so once, and starts again when it is as it was.
func TestWaitingForApprovalStartsNothing(t *testing.T) {
	b, said := newLab(t), logged(t)
	var changed atomic.Bool
	var asked, turns atomic.Int64
	b.changed = func(declared string, d flow.Definition) []string {
		asked.Add(1)
		if declared != sampleDeclared || d["title"] != "sample" {
			t.Errorf("asked about %q %v", declared, d)
		}
		if changed.Load() {
			return []string{"catalog do", "catalog list"}
		}
		return nil
	}
	changed.Store(true)
	approved(t, b.st, "own.a", scheduled("30-40 3 * * *", oneAction))
	b.setClock(minuteOf(29, 0))
	b.start(b.st, func(point string) error {
		if point == "turn" {
			turns.Add(1)
		}
		return nil
	})
	looked(&turns)
	if asked.Load() != 0 {
		t.Error("the services are read though nothing starts")
	}
	for minute := 30; minute < 33; minute++ {
		b.setClock(minuteOf(minute, 1))
		looked(&turns)
	}
	if l := said.with("waits for an approval"); b.runs() != 0 || len(l) != 1 || !strings.Contains(l[0], "own.a") || !strings.Contains(l[0], "catalog do, catalog list") {
		t.Errorf("%d runs, the log says %v", b.runs(), l)
	}
	changed.Store(false)
	b.setClock(minuteOf(33, 1))
	b.is("it starts", `SELECT count(*) = 1 FROM automation_runs`)
}

// A process that is to stop begins no run any more, and leaves the minute to the
// next.
func TestNoStartAfterTheStop(t *testing.T) {
	b := newLab(t)
	for _, name := range []string{"own.a", "own.b", "own.c"} {
		approved(t, b.st, name, scheduled(often, "  - id: a\n    kind: wait\n    for: 1h\n"))
	}
	b.setClock(minuteOf(30, 1))
	var one running
	ready := make(chan bool)
	one = b.start(b.st, func(point string) error {
		if <-ready; point == "start" {
			go one.stop()
			<-one.stopped.Done()
		}
		return nil
	})
	close(ready)
	b.is("the first begins", `SELECT count(*) > 0 FROM automation_runs`)
	one.stop()
	if n := b.runs(); n != 1 || !one.minute.IsZero() {
		t.Errorf("%d runs, and the minute %s counts as looked at", n, one.minute)
	}
	b.start(b.st, nil)
	b.is("another makes them", `SELECT count(*) = 3 FROM automation_runs`)
}

// One approved within a schedule's minute starts with the next, whether the
// minute was looked at by then or not.
func TestApprovedWithinTheMinute(t *testing.T) {
	b := newLab(t)
	var turns atomic.Int64
	at := func(point string) error {
		if point == "turn" {
			turns.Add(1)
		}
		return nil
	}
	approved(t, b.st, "own.a", scheduled(often, oneAction))
	exec(t, b.st, `UPDATE automation_approvals SET approved_at = $1`, minuteOf(30, 0))
	b.setClock(minuteOf(30, 20))
	b.start(b.st, at)
	looked(&turns)
	if n := b.runs(); n != 0 {
		t.Errorf("%d runs in the minute it was approved in", n)
	}
	b.setClock(minuteOf(31, 0))
	b.is("the next minute", `SELECT count(*) = 1 AND bool_and(ended_at IS NOT NULL) FROM automation_runs`)

	exec(t, b.st, `UPDATE automation_approvals SET approved_at = $1`, minuteOf(31, 59))
	b.setClock(minuteOf(32, 1))
	b.is("approved just before it", `SELECT count(*) = 2 FROM automation_runs`)
}

// What happens to an automation between the look at the schedules and its start
// counts; a minute that could not be looked at whole is looked at again, and one
// that was is not.
func TestWhatAStartMinds(t *testing.T) {
	b := newLab(t)
	var turns atomic.Int64
	var then atomic.Pointer[func() error]
	code := "flow: 1\ntitle: sample\n\nstarts:\n  - id: one\n    kind: schedule\n    cron: \"9 3 * * *\"\n    next: a\n  - id: two\n    kind: schedule\n    cron: \"" +
		often + "\"\n    next: a\n\nsteps:\n" + oneAction
	approved(t, b.st, "own.a", code)
	b.setClock(minuteOf(9, 1))
	b.start(b.st, func(point string) error {
		switch point {
		case "turn":
			turns.Add(1)
		case "start":
			if fn := then.Swap(nil); fn != nil {
				return (*fn)()
			}
		}
		return nil
	})
	b.is("each of its schedules counts", `SELECT count(*) = 2 AND count(DISTINCT start) = 2 FROM automation_runs`)
	do := func(q string) func() error {
		return func() error {
			_, err := b.st.Pool().Exec(context.Background(), q)
			return err
		}
	}
	times := func() (n int) {
		scan(t, b.st, &n, `SELECT count(*) FROM automation_times`)
		return n
	}
	minute := 10
	next := func(fn func() error) {
		t.Helper()
		b.is("the last ended", `SELECT bool_and(ended_at IS NOT NULL) FROM automation_runs`)
		minute++
		then.Store(&fn)
		b.setClock(minuteOf(minute, 1))
		b.is("the clock", `SELECT clock_timestamp() < $1`, minuteOf(minute, 59))
	}
	taken := func(what string) {
		t.Helper()
		for began := time.Now(); then.Load() != nil; time.Sleep(time.Millisecond) {
			if time.Since(began) > 30*time.Second {
				t.Fatalf("%s: nothing was to start", what)
			}
		}
		looked(&turns)
	}

	for _, c := range [][2]string{
		{`INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ('own.a', 'admin', now())`, `DELETE FROM automation_pauses`},
		{`UPDATE automations SET removed_at = now()`, `UPDATE automations SET removed_at = NULL`},
	} {
		had, took := b.runs(), times()
		next(do(c[0]))
		taken(c[0])
		// Its time is not taken, and the minute is over all the same: once it may
		// again, nothing starts within it.
		exec(t, b.st, c[1])
		looked(&turns)
		if b.runs() != had || times() != took {
			t.Errorf("%s: %d runs more, %d times", c[0], b.runs()-had, times()-took)
		}
	}

	// Another approval stands by then. Its own time counts: one of before the
	// minute starts within it, and one of just now with the next.
	another := func(approved string) func() error {
		return do(`WITH old AS (UPDATE automation_approvals SET withdrawn_at = now() WHERE withdrawn_at IS NULL RETURNING *)
			INSERT INTO automation_approvals (name, number, declared, declared_hash, approved_by, approved_at, carried)
			SELECT name, number, declared, declared_hash, approved_by, ` + approved + `, carried FROM old`)
	}
	const newest = `SELECT count(*) = $1 AND bool_or(r.approval = (SELECT max(id) FROM automation_approvals)) FROM automation_runs r`
	next(another("approved_at"))
	b.is("the new approval's run", newest, 3)
	next(another("clock_timestamp()"))
	taken("approved just now")
	if n := b.runs(); n != 3 {
		t.Errorf("%d runs in the minute of the approval", n)
	}
	next(func() error { return nil })
	b.is("the run of the one approved last", newest, 4)

	// The database was away.
	next(func() error { return errors.New("the connection broke") })
	b.is("again within the minute", `SELECT count(*) = 5 FROM automation_runs`)
}

// ─── the end of the process ──────────────────────────────────────────────────

// Once the process is to stop, a call that was prepared is neither written nor
// sent.
func TestNothingAfterTheStop(t *testing.T) {
	b := newLab(t)
	var one running
	ready := make(chan bool)
	one = b.start(b.st, func(point string) error {
		if <-ready; point == "prepared" {
			go one.stop()
			<-one.stopped.Done()
		}
		return nil
	})
	close(ready)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction)))
	b.is("it is let go", `SELECT held_at IS NULL AND begun FROM automation_runs WHERE id = $1`, id)
	one.stop()
	var calls int
	if scan(t, b.st, &calls, `SELECT count(*) FROM automation_run_log WHERE kind = 'call'`); calls != 0 || b.svc.sends != 0 {
		t.Errorf("%d calls written, %d sent", calls, b.svc.sends)
	}
	b.start(b.st, nil)
	if got := b.ends(id); got != "done" || b.svc.sends != 1 {
		t.Errorf("%s, %d sent", got, b.svc.sends)
	}
}

// ─── the log lines ───────────────────────────────────────────────────────────

func TestAnEndNamesItsRun(t *testing.T) {
	b, said := newLab(t), logged(t)
	one := b.start(b.st, nil)
	a := approved(t, b.st, "own.unread", flowText("  - id: a\n    kind: wait\n    for: 1h\n"))
	id := begin(t, b.st, a)
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, id)
	exec(t, b.st, `UPDATE automation_run_flows SET code = 'flow: ['`)
	exec(t, b.st, `UPDATE automation_runs SET hold = hold + 1, held_at = NULL`)
	b.is("it ends", `SELECT reason = 'runner-stopped' FROM automation_runs WHERE id = $1`, id)
	one.stop()
	if l := said.with("run " + id + " of own.unread ended: failed, runner-stopped"); len(l) != 1 {
		t.Errorf("given up: %v", said.with(id))
	}

	a = approved(t, b.st, "own.many", flowText(oneAction))
	for want, n := range map[int]int{20: 25, 3: 3} {
		*said = lines{}
		for range n {
			id = begin(t, b.st, a)
		}
		if ended, err := EndAll(context.Background(), b.st, "switched-off"); ended != int64(n) || err != nil {
			t.Fatalf("%d ended, %v", ended, err)
		}
		if l := said.with("of own.many ended: stopped, switched-off"); len(l) != want {
			t.Errorf("%d lines for %d runs", len(l), n)
		}
		if l := said.with(fmt.Sprintf("%d runs ended", n)); (len(l) == 1) != (n > want) {
			t.Errorf("the number of %d: %v", n, l)
		}
	}
}

// ─── the locks ───────────────────────────────────────────────────────────────

// Each transaction ends by itself where the one that began it says no more: the
// database keeps no lock of a portal-api without power.
func TestATransactionEndsWithoutUs(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	exec(t, b.st, `CREATE TABLE seen (kind text, idle text)`)
	exec(t, b.st, `CREATE FUNCTION see() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
		INSERT INTO seen VALUES (NEW.kind, current_setting('idle_in_transaction_session_timeout')); RETURN NEW; END $$`)
	exec(t, b.st, `CREATE TRIGGER see BEFORE INSERT ON automation_run_log FOR EACH ROW EXECUTE FUNCTION see()`)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction))) // ChangeAutomations
	run, _ := place(t, b.st, "one")                                       // TakePlace
	if err := held(t, b.st, id).Write(ctx, b.st, run, []Entry{Paused()}); err != nil {
		t.Fatal(err)
	}
	var idle string
	if scan(t, b.st, &idle, `SELECT string_agg(kind || ' ' || idle, ', ' ORDER BY kind) FROM seen`); idle != "paused 10s, place 10s, start 10s" {
		t.Errorf("a change: %s", idle)
	}
	// A look: the clock says how long it may stand.
	exec(t, b.st, `CREATE OR REPLACE FUNCTION public.clock_timestamp() RETURNS timestamptz LANGUAGE sql VOLATILE AS
		$$ SELECT 'epoch'::timestamptz + current_setting('idle_in_transaction_session_timeout')::interval $$`)
	if err := b.st.ReadAutomations(ctx, func(tx *store.AutomationTx) error {
		at, err := tx.Now()
		if at.Unix() != 10 {
			t.Errorf("a look may stand for %d seconds", at.Unix())
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
