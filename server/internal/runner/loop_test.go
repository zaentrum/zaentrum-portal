package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The loop against a database whose clock the test moves, and against services
// that keep their keys as the specification says.

// lab is that database, with those services.
type lab struct {
	t   *testing.T
	st  *store.Store
	svc *services
	// scripts are what the script steps run.
	scripts *programs
	// changed are the commands declared otherwise than an approval kept them.
	changed func(declared string, d flow.Definition) []string
	waited  atomic.Int64 // how often a run's goroutine waited
	list    []any        // the setting list of a run no test begins itself
	more    atomic.Int64 // one more setting, none where it is 0
}

// labDSN names the test's database, through address where one is given. The
// clock of the schema public goes before the server's own.
func labDSN(t *testing.T, address string) string {
	u, err := url.Parse(os.Getenv("PORTAL_TEST_DATABASE_URL"))
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + strings.TrimPrefix(u.Path, "/") + "_runner"
	if address != "" {
		u.Host = address
	}
	q := u.Query()
	q.Set("search_path", "public,pg_catalog")
	// No test takes the database's power away, and a commit costs less so.
	q.Set("synchronous_commit", "off")
	u.RawQuery = q.Encode()
	return u.String()
}

func labStore(t *testing.T, address string) *store.Store {
	t.Helper()
	st, err := store.New(context.Background(), labDSN(t, address), "", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	return st
}

func newLab(t *testing.T) *lab {
	t.Helper()
	exec(t, runnerStore(t), `CREATE TABLE public.shifted (by interval NOT NULL); INSERT INTO public.shifted VALUES ('0');
		CREATE FUNCTION public.clock_timestamp() RETURNS timestamptz LANGUAGE sql VOLATILE AS
			$$ SELECT pg_catalog.clock_timestamp() + (SELECT by FROM public.shifted) $$`)
	b := &lab{t: t, st: labStore(t, ""), scripts: &programs{of: map[string]program{}}}
	b.svc = &services{t: t, st: b.st, kept: map[string]Outcome{}, requests: map[string]string{}, done: map[string]int{}, looks: map[string]int{}}
	return b
}

// waits holds each wait of a run's goroutine to what it promises: a line of which
// nothing is under way has neither the turn nor a call.
func (b *lab) waits(h *holding) {
	b.waited.Add(1)
	for key, ln := range h.lanes {
		ln.turn.mu.Lock()
		if !ln.job && (ln.turn.mine || ln.slot) {
			b.t.Errorf("run %s waits, and its line %q has the turn %v, a call %v", h.ID, key, ln.turn.mine, ln.slot)
		}
		ln.turn.mu.Unlock()
	}
}

func (b *lab) later(d time.Duration) {
	b.t.Helper()
	exec(b.t, b.st, `UPDATE public.shifted SET by = by + $1::interval`, fmt.Sprintf("%d microseconds", d.Microseconds()))
}

// setClock sets the database's clock.
func (b *lab) setClock(at time.Time) {
	b.t.Helper()
	exec(b.t, b.st, `UPDATE public.shifted SET by = $1 - pg_catalog.clock_timestamp()`, at)
}

// services are the services: they check that the run is held, keep each key with
// its answer, and count what they did.
type services struct {
	t  *testing.T
	st *store.Store

	mu       sync.Mutex
	kept     map[string]Outcome
	requests map[string]string
	done     map[string]int // by key, without the run
	looks    map[string]int // by run and step
	plans    int
	sends    int
	// Each says what comes of a call where it is set; number is the call's.
	plan func(c Calling) Outcome
	say  func(c Calling) Outcome
	// nothing: its plan says that there is nothing to do.
	nothing func(c Calling) bool
	// lost: it is done, and its answer doesn't arrive.
	lost func(c Calling, sends int) bool
	look func(c Calling, n int) (Outcome, bool)
	wait func(c Calling) (time.Duration, Outcome, bool)
	// In place of all that, with the context a call and a read have.
	send  func(ctx context.Context, c Calling) *Outcome
	reads func(ctx context.Context, c Calling, with string, answered AnsweredAt) (Outcome, bool)
	long  func(ctx context.Context) string // the plan
	// before comes before a plan and a call, several at once, and says what comes
	// of it where that is not nil.
	before func(ctx context.Context, c Calling, plan bool) *Outcome
}

// ofLoop are the services as one loop reaches them.
type ofLoop struct {
	*services
	at func(string) error
}

func keyOf(c Calling) string { return fmt.Sprintf("%s/%s/%d", c.Run, c.Step, c.Call) }

// caller is the run that calls, which may repeat a call of an older one.
func caller(c Calling) string {
	if c.Again != "" {
		return c.Again
	}
	return c.Run
}

// check is the check before a pass is signed.
func (s *services) check(c Calling) bool {
	calls := caller(c)
	words, _, err := s.st.RunWords(context.Background(), []store.HeldRun{{ID: calls, Hold: c.Hold}})
	if err != nil {
		return false
	}
	w, held := words[calls]
	return held && w.Over == "" && !w.Paused
}

func (s ofLoop) Prepare(ctx context.Context, c Calling, with string) (Prepared, Outcome, bool) {
	if !s.check(c) {
		return Prepared{}, Outcome{Kind: Held}, false
	}
	if s.before != nil {
		if o := s.before(ctx, c, true); o != nil {
			return Prepared{}, *o, false
		}
	}
	if c.Script {
		return Prepared{Request: `{"with":` + with + `,"seen":"` + strings.ReplaceAll(c.Seen, `"`, "") + `"}`, Key: keyOf(c)}, Outcome{}, true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.plans++
	if s.plan != nil {
		if o := s.plan(c); o.Kind != Answered {
			return Prepared{}, o, false
		}
	}
	p := Prepared{Request: `{"with":` + with + `}`, Key: keyOf(c), Plan: `{"count":2}`}
	if s.nothing != nil && s.nothing(c) {
		p.Request, p.Nothing = `{"done":true}`, true
	}
	if s.long != nil {
		p.Plan = s.long(ctx)
	}
	return p, Outcome{}, true
}

func (s ofLoop) Plan(ctx context.Context, c Calling, with string) Outcome {
	// It is the plan of an ordinary call, by itself.
	c.Script = false
	p, o, ok := s.Prepare(ctx, c, with)
	if ok {
		o = Outcome{Kind: Answered, Answer: p.Plan}
	}
	return o
}

func (s ofLoop) Send(ctx context.Context, c Calling, request string) Outcome {
	if !s.check(c) {
		return Outcome{Kind: Held}
	}
	if s.at("service") != nil {
		return Outcome{Kind: NoAnswer}
	}
	if request == `{"done":true}` {
		return Outcome{Kind: Answered, Answer: "null"}
	}
	if s.before != nil {
		if o := s.before(ctx, c, false); o != nil {
			return *o
		}
	}
	if s.send != nil {
		if o := s.send(ctx, c); o != nil {
			return *o
		}
	}
	key := keyOf(c)
	var kept, approval bool
	if err := s.st.Pool().QueryRow(context.Background(), `SELECT EXISTS (SELECT 1 FROM automation_run_log
		WHERE run = $1 AND coalesce(entry::json->>'was', kind) = 'call' AND entry::json->>'key' = $2), approval = $3 FROM automation_runs WHERE id = $1`,
		caller(c), key, c.Approval).Scan(&kept, &approval); err != nil || !kept || !approval {
		s.t.Errorf("%s is sent: in the log %v, with the run's approval %v: %v", key, kept, approval, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sends++
	if was, ok := s.requests[key]; ok && was != request {
		s.t.Errorf("%s was sent as %s and is sent as %s", key, was, request)
	}
	s.requests[key] = request
	o, ok := s.kept[key]
	if !ok {
		o = Outcome{Kind: Answered, Answer: `{"n":1}`}
		if s.say != nil {
			s.mu.Unlock()
			o = s.say(c)
			s.mu.Lock()
		}
		if o.Kind == Answered || o.Kind == Refused {
			s.kept[key] = o
		}
		if o.Kind == Answered {
			s.done[strings.TrimPrefix(key, c.Run)]++
		}
	}
	if ctx.Err() != nil || s.lost != nil && s.lost(c, s.sends) {
		return Outcome{Kind: NoAnswer}
	}
	return o
}

func (s ofLoop) Limit(_ context.Context, c Calling) (time.Duration, Outcome, bool) {
	if !s.check(c) {
		return 0, Outcome{Kind: Held}, false
	}
	if s.wait != nil {
		return s.wait(c)
	}
	return 10 * time.Minute, Outcome{}, true
}

func (s ofLoop) Look(ctx context.Context, c Calling, with string, answered AnsweredAt) (Outcome, bool) {
	if !s.check(c) {
		return Outcome{Kind: Held}, false
	}
	if s.reads != nil {
		return s.reads(ctx, c, with, answered)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.looks[c.Run+c.Step]++
	if s.look != nil {
		return s.look(c, s.looks[c.Run+c.Step])
	}
	return Outcome{Kind: Answered, Answer: `{"state":"done"}`}, false
}

// running is a loop that runs. whole is how often it looked at everything, from
// the beginning to the end.
type running struct {
	*Loop
	stop  func()
	whole *atomic.Int64
}

// looked waits until the loop has looked at everything twice more: the first look
// may have begun before this. What it does of what stands now by itself, as a
// start by a failure, is done then or never.
func (b *lab) looked(l running) {
	b.t.Helper()
	for was, began := l.whole.Load(), time.Now(); l.whole.Load() < was+2; time.Sleep(time.Millisecond) {
		if time.Since(began) > 30*time.Second {
			b.t.Fatalf("the loop looked at everything %d times in 30 seconds", l.whole.Load()-was)
		}
	}
}

var quick = pace{look: 10 * time.Millisecond, keep: 10 * time.Millisecond, read: 5 * time.Second, one: 300 * time.Millisecond, calls: 300 * time.Millisecond, end: 5 * time.Second}

// start runs a loop as one more portal-api does; st is its way to the database.
func (b *lab) start(st *store.Store, at func(string) error) running {
	b.t.Helper()
	return b.startAt(quick, st, at)
}

func (b *lab) startAt(pace pace, st *store.Store, at func(string) error) running {
	b.t.Helper()
	if at == nil {
		at = func(string) error { return nil }
	}
	l := New(Config{Store: st, Services: ofLoop{b.svc, at}, Scripts: b.scripts.one(), Gate: NewGate(), Zone: time.UTC,
		Settings: func(flow.Definition, string) map[string]any { return b.settings() },
		Changed: func(context.Context) func(string, flow.Definition) []string {
			return func(declared string, d flow.Definition) []string {
				if b.changed == nil {
					return nil
				}
				return b.changed(declared, d)
			}
		}})
	whole, all := &atomic.Int64{}, false
	l.pace, l.waits = pace, b.waits
	l.at = func(point string) error {
		// The loop's own goroutine alone comes to these two, and to the first only
		// where it looks at everything.
		switch {
		case point == "take up":
			all = true
		case point == "turn" && all:
			all = false
			whole.Add(1)
		}
		return at(point)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.Run(ctx)
	}()
	stop := sync.OnceFunc(func() {
		cancel()
		<-done
	})
	b.t.Cleanup(stop)
	return running{l, stop, whole}
}

// is waits until the database says so.
func (b *lab) is(what, q string, args ...any) {
	b.t.Helper()
	for began := time.Now(); ; time.Sleep(2 * time.Millisecond) {
		var ok bool
		if scan(b.t, b.st, &ok, q, args...); ok {
			return
		}
		if time.Since(began) > 30*time.Second {
			b.t.Fatalf("not so after 30 seconds: %s: %s", what, b.log(""))
		}
	}
}

// ends moves the clock on wherever the run waits for a time, and waits for its
// end.
func (b *lab) ends(id string) string {
	b.t.Helper()
	for began := time.Now(); ; time.Sleep(2 * time.Millisecond) {
		run, _, _, err := b.st.AutomationRun(context.Background(), id)
		if err != nil {
			b.t.Fatal(err)
		}
		switch {
		case run.EndedAt != nil:
			return strings.TrimSpace(run.State + " " + run.Reason)
		case time.Since(began) > 30*time.Second:
			b.t.Fatalf("no end after 30 seconds: %+v: %s", run, b.log(id))
		case run.WaitsFor == forClock:
			exec(b.t, b.st, `UPDATE public.shifted SET by = by + greatest('0', $1 - clock_timestamp())`, *run.Until)
		case run.WaitsFor == forAction:
			b.later(5 * time.Second)
		case run.WaitsFor == forFlow:
			b.nudge(id)
		}
		// Whoever held it may be gone, and told its hold last just before.
		b.later(100 * time.Millisecond)
	}
}

// began is what a script is given that differs from run to run.
var began = regexp.MustCompile(`"run":\{"began":"[^"]*","id":"[^"]*"\}`)

// inside is the run a step that runs an automation answers with.
var inside = regexp.MustCompile(`"run":"[0-9a-f]{32}"`)

// log is the log of a run, or of all: the entries that are there however often
// it was taken up, without their times.
func (b *lab) log(id string) string {
	b.t.Helper()
	ctx := context.Background()
	out := []string{}
	rows, err := b.st.Pool().Query(ctx, `SELECT run, number, kind, entry, at FROM automation_run_log WHERE $1 IN ('', run) ORDER BY run, number`, id)
	if err != nil {
		b.t.Fatal(err)
	}
	type line struct {
		run string
		x   store.RunEntry
	}
	lines := []line{}
	for rows.Next() {
		var l line
		if err := rows.Scan(&l.run, &l.x.Number, &l.x.Kind, &l.x.Entry, &l.x.At); err != nil {
			b.t.Fatal(err)
		}
		lines = append(lines, l)
	}
	for _, l := range lines {
		e, err := entryOf(l.x)
		if err != nil {
			b.t.Fatal(err)
		}
		switch e.Kind {
		case kindPlace, kindAgain, kindDue:
			continue
		case kindAnswer, kindPlan:
			if e.Came != cameAnswered && e.Came != cameRefused {
				continue
			}
		}
		s := fmt.Sprintf("%s %s %s %d %s %s %s %s %s %s", e.Kind, e.Path, strings.TrimPrefix(e.Key, l.run), e.Call, e.Came, e.Code, e.Exit, e.Reason, e.Next, e.State)
		for _, part := range []string{partGiven, partPlan, partRequest, partAnswer} {
			if text, err := b.st.RunText(ctx, l.run, l.x.Number, part); err == nil {
				s += " " + part + "=" + inside.ReplaceAllString(began.ReplaceAllString(text, `"run":{}`), `"run":""`)
			}
		}
		out = append(out, strings.Join(strings.Fields(s), " "))
	}
	return strings.Join(out, "\n")
}

// ─── the kill test ───────────────────────────────────────────────────────────

// everything is a flow with a plan, a call, a refusal, no answer, a wait, a
// choice, a loop back, and the end of an action that is waited for.
const everything = `  - id: a
    kind: action
    command: catalog do
    with:
      x: "{setting.n}"
    retry:
      times: 9
      wait: 1m
      longest: 1m
    next: w
  - id: w
    kind: wait
    for: 2m
    next: c
  - id: c
    kind: choose
    value: "{a.n}"
    cases:
      - name: again
        is: [1]
        next: a
    otherwise: t
  - id: t
    kind: tell
    title: counted
    show:
      n: "{a.n}"
    next: u
  - id: u
    kind: action
    command: catalog list
    until-done: true
`

func (s *services) everything() {
	s.say = func(c Calling) Outcome {
		switch {
		case c.Step == "a:1" && c.Call == 1:
			// The one refusal a try after a lost answer goes on from.
			return Outcome{Kind: Refused, Code: selectionChanged}
		case c.Step == "a:2":
			return Outcome{Kind: Answered, Answer: `{"n":2}`}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	first := map[string]bool{}
	s.lost = func(c Calling, _ int) bool {
		// The first answer of the second call doesn't arrive.
		if c.Step != "a:1" || c.Call != 2 || first[c.Run] {
			return false
		}
		first[c.Run] = true
		return true
	}
	s.look = func(c Calling, n int) (Outcome, bool) {
		if n < 3 {
			return Outcome{Kind: Answered, Answer: `{"state":"running"}`}, true
		}
		return Outcome{Kind: Answered, Answer: `{"state":"done"}`}, false
	}
}

// Whatever happens to the portal-api that has the run, at each point of its
// work: another takes the run up, each call is done once, and the log is that of
// the run nothing happened to, but for times and tries.
func TestEndedAnywhere(t *testing.T) {
	b := newLab(t)
	b.svc.everything()
	b.endedAnywhere(everything, 3)
}

// endedAnywhere holds that for a flow whose run ends done, tells once, and makes
// so many calls.
func (b *lab) endedAnywhere(steps string, n int) {
	t := b.t
	a := approved(t, b.st, "own.a", flowText(steps))
	a.Settings = M{"n": 5}
	watched := []string{"placed", "prepared", "enter", "write", "written", "send", "service", "sent", "scripted"}

	points := []string{}
	var mu sync.Mutex
	l := b.start(b.st, func(point string) error {
		mu.Lock()
		defer mu.Unlock()
		if slices.Contains(watched, point) {
			points = append(points, point)
		}
		return nil
	})
	id := begin(t, b.st, a)
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s:\n%s", got, b.log(id))
	}
	l.stop()
	want, calls := b.log(id), b.svc.took()
	t.Logf("%d points, the log is\n%s", len(points), want)
	if len(calls) != n {
		t.Fatalf("done %v", calls)
	}
	// The run tells once, whatever happens to it, and it counts once.
	toldOnce := func(what, id string) {
		t.Helper()
		var told string
		scan(t, b.st, &told, `SELECT coalesce(string_agg(format('%s %s %s', step, shows, count), '; '), '') || ' / ' ||
			(SELECT count(*) FROM automation_told)::text FROM automation_notices WHERE run = $1`, id)
		if told != `counted [{"name":"n","value":2}] 1 / 1` {
			t.Errorf("%s: it told %s", what, told)
		}
		exec(t, b.st, `DELETE FROM automation_notices; DELETE FROM automation_told`)
	}
	toldOnce("nothing happened", id)
	db := newProxy(t)

	all, missed := 0, 0
	scenario := func(mode, point string, nth int) {
		t.Helper()
		b.svc.reset()
		through := b.st
		if mode == "away" {
			through = db.store
		}
		seen, there, release := 0, make(chan struct{}), make(chan struct{})
		var dead atomic.Bool
		id := ""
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
			switch mode {
			case "lost":
				close(there)
				return errors.New("the connection broke")
			case "away":
				db.set(false)
				close(there)
				return nil
			}
			close(there)
			<-release
			return nil
		})
		free := sync.OnceFunc(func() { close(release) })
		t.Cleanup(free) // before the loop is stopped
		id = begin(t, b.st, a)
		// Until then the clock goes on wherever the run waits.
		var over time.Time
		for came, began := false, time.Now(); !came; {
			select {
			case <-there:
				came = true
			case <-time.After(2 * time.Millisecond):
				b.nudge(id)
				var ended bool
				switch scan(t, b.st, &ended, `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, id); {
				case time.Since(began) > 30*time.Second:
					t.Fatalf("%s at %s %d: never came there: %s", mode, point, nth, b.log(id))
				case ended && over.IsZero():
					over = time.Now()
				case ended && time.Since(over) > 200*time.Millisecond:
					// How often a slow machine has it try again or take its own
					// run up again is not the same each time.
					missed++
					free()
					one.stop()
					if is, done := b.log(id), b.svc.took(); is != want || fmt.Sprint(done) != fmt.Sprint(calls) {
						t.Errorf("%s at %s %d never came there: done %v:\n%s", mode, point, nth, done, is)
					}
					toldOnce("not come to", id)
					return
				}
			}
		}
		var two running
		switch mode {
		case "killed", "stands still":
			b.later(2 * time.Minute)
			two = b.start(b.st, nil)
		case "lost":
			// A place given to a run nobody here knows of is free in a minute.
			b.later(61 * time.Second)
		case "away":
			b.later(3 * time.Minute)
			db.set(true)
		}
		got := b.ends(id)
		if mode == "stands still" {
			// It wakes up, and goes on where it stood.
			var before, after int
			scan(t, b.st, &before, `SELECT last_entry FROM automation_runs WHERE id = $1`, id)
			dead.Store(false)
			free()
			one.stop()
			if scan(t, b.st, &after, `SELECT count(*) FROM automation_run_log WHERE run = $1`, id); after != before {
				t.Errorf("%s at %s %d: %d entries, then %d", mode, point, nth, before, after)
			}
		}
		if is := b.log(id); got != "done" || is != want {
			t.Errorf("%s at %s %d: %s:\n%s", mode, point, nth, got, is)
		}
		if is := b.svc.took(); fmt.Sprint(is) != fmt.Sprint(calls) {
			t.Errorf("%s at %s %d: done %v, want %v", mode, point, nth, is, calls)
		}
		toldOnce(fmt.Sprintf("%s at %s %d", mode, point, nth), id)
		held(t, b.st, id)
		free()
		one.stop()
		if two.stop != nil {
			two.stop()
		}
	}
	count := map[string]int{}
	for _, point := range points {
		nth := count[point]
		count[point]++
		for _, mode := range []string{"killed", "stands still", "lost", "away"} {
			if mode == "lost" && (point == "service" || point == "sent" || point == "send" || point == "prepared" || point == "enter" || point == "scripted") {
				continue // not a write
			}
			scenario(mode, point, nth)
			if all++; t.Failed() {
				return
			}
		}
	}
	t.Logf("%d of %d came to their point", all-missed, all)
	if missed > all/5 {
		t.Errorf("%d of %d never came to their point", missed, all)
	}
}

// What is refused after a call that may have been done is not called again: the
// answer was there and got lost, by the network or with the portal-api.
func TestRefusedAfterALostAnswer(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	b.svc.say = func(Calling) Outcome { return Outcome{Kind: Answered, Answer: "{}"} }
	b.svc.lost = func(c Calling, sends int) bool {
		if sends == 1 {
			// Such a refusal is said before the key is looked at.
			b.svc.kept[keyOf(c)] = Outcome{Kind: Refused, Code: "busy", Details: "too many"}
			return true
		}
		return false
	}
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction+"    retry:\n      times: 5\n")))
	if got := b.ends(id); got != "failed no-answer" || b.svc.sends != 2 || len(b.svc.took()) != 1 {
		t.Errorf("%s, %d sent, done %v:\n%s", got, b.svc.sends, b.svc.took(), b.log(id))
	}
}

// A hold is told again while its run waits: nobody else takes it up.
func TestHoldsAreTold(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText("  - id: a\n    kind: wait\n    for: 1h\n")))
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, id)
	for range 5 {
		b.later(50 * time.Second)
		b.is("it is told", `SELECT held_at > clock_timestamp() - interval '40 seconds' FROM automation_runs WHERE id = $1`, id)
	}
	var hold int
	if scan(t, b.st, &hold, `SELECT hold FROM automation_runs WHERE id = $1`, id); hold != 1 {
		t.Errorf("it has the hold %d", hold)
	}
}

// A place whose answer was lost: whoever asked lets its runs go, so that the one
// that has it is taken up at once.
func TestAPlaceIsLost(t *testing.T) {
	b := newLab(t)
	lost := false
	b.start(b.st, func(point string) error {
		if point != "placed" || lost {
			return nil
		}
		var places int
		if err := b.st.Pool().QueryRow(context.Background(), `SELECT count(*) FROM automation_run_log WHERE kind = 'place'`).Scan(&places); err != nil || places < 2 {
			return err
		}
		lost = true
		return errors.New("the connection broke")
	})
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText("  - id: a\n    kind: wait\n    for: 30s\n    next: b\n  - id: b\n    kind: action\n    command: catalog do\n")))
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, id)
	b.later(30 * time.Second)
	b.is("done, though the clock stands", `SELECT state = 'done' FROM automation_runs WHERE id = $1`, id)
	var hold int
	if scan(t, b.st, &hold, `SELECT hold FROM automation_runs WHERE id = $1`, id); hold != 2 {
		t.Errorf("it has the hold %d", hold)
	}
}

// A database that is away is no fault of the runner's, however often.
func TestAwayIsNoFault(t *testing.T) {
	b := newLab(t)
	var n atomic.Int64
	b.start(b.st, func(point string) error {
		if point == "prepared" && n.Add(1) <= 5 {
			return errors.New("the connection broke")
		}
		return nil
	})
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction)))
	if got := b.ends(id); got != "done" || n.Load() != 6 {
		t.Errorf("%s after %d", got, n.Load())
	}
}

// took are the calls that were done, each with how often.
func (s *services) took() map[string]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]int{}
	for k, n := range s.done {
		out[k] = n
	}
	return out
}

func (s *services) reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.done)
	s.plans, s.sends = 0, 0
}

// nudge moves the clock on where the run waits for a time, or one inside it.
func (b *lab) nudge(id string) {
	b.t.Helper()
	exec(b.t, b.st, `WITH RECURSIVE below AS (
			SELECT $1::text AS id UNION SELECT r.id FROM below b JOIN automation_runs r ON r.outer_run = b.id WHERE r.outer_run <> ''
		)
		UPDATE public.shifted SET by = by + coalesce((SELECT min(CASE waits_for WHEN 'clock' THEN greatest('0', until - clock_timestamp())
		WHEN 'action' THEN interval '5 seconds' END) FROM automation_runs JOIN below USING (id) WHERE waits_for <> '' AND ended_at IS NULL), '0')`, id)
}

// proxy is the way to the database, which can be cut.
type proxy struct {
	store *store.Store
	mu    sync.Mutex
	up    bool
	conns map[net.Conn]bool
}

func newProxy(t *testing.T) *proxy {
	t.Helper()
	u, err := url.Parse(labDSN(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{up: true, conns: map[net.Conn]bool{}}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			in, err := listener.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", u.Host)
			p.mu.Lock()
			if err != nil || !p.up {
				p.mu.Unlock()
				in.Close()
				if err == nil {
					out.Close()
				}
				continue
			}
			p.conns[in], p.conns[out] = true, true
			p.mu.Unlock()
			for _, way := range [][2]net.Conn{{in, out}, {out, in}} {
				go func() {
					_, _ = io.Copy(way[0], way[1])
					way[0].Close()
					way[1].Close()
				}()
			}
		}
	}()
	p.store = labStore(t, listener.Addr().String())
	return p
}

func (p *proxy) set(up bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.up = up; !up {
		for c := range p.conns {
			c.Close()
		}
		clear(p.conns)
	}
}

// ─── two portal-apis ─────────────────────────────────────────────────────────

// Two on one database, with 40 runs: never more than 10 places, never more of
// one automation than it allows, every call done once, and each of the two uses
// two connections at most.
func TestTwoAtOnce(t *testing.T) {
	b := newLab(t)
	b.svc.everything()
	ids := []string{}
	for name, n := range map[string]int{"own.one": 1, "own.four": 4, "own.many": 20} {
		a := approved(t, b.st, name, flowText(everything, fmt.Sprintf("runs:\n  at-once: %d\n", n)))
		a.Settings = M{"n": 5}
		for range map[string]int{"own.one": 3, "own.four": 12, "own.many": 25}[name] {
			ids = append(ids, begin(t, b.st, a))
		}
	}
	var most, connections atomic.Int64
	loops, stores := []running{}, []*store.Store{labStore(t, ""), labStore(t, "")}
	for _, st := range stores {
		loops = append(loops, b.start(st, func(string) error {
			for {
				n, was := int64(st.Pool().Stat().AcquiredConns()), connections.Load()
				if n <= was || connections.CompareAndSwap(was, n) {
					return nil
				}
			}
		}))
	}
	for began := time.Now(); ; {
		var places, left int64
		var past bool
		if err := b.st.Pool().QueryRow(context.Background(), `SELECT coalesce(sum(n), 0), coalesce(bool_or(b > at_once), false), coalesce(sum(o), 0) FROM (
			SELECT count(*) FILTER (WHERE place) AS n, count(*) FILTER (WHERE begun AND ended_at IS NULL) AS b, count(*) FILTER (WHERE ended_at IS NULL) AS o, at_once
			FROM automation_runs GROUP BY automation, at_once) x`).Scan(&places, &past, &left); err != nil {
			t.Fatal(err)
		}
		if places > store.Places || past {
			t.Fatalf("%d places, past at-once: %v", places, past)
		}
		most.Store(max(most.Load(), places))
		if left == 0 {
			break
		}
		if time.Since(began) > 60*time.Second {
			t.Fatalf("%d runs have not ended", left)
		}
		b.later(time.Second)
		time.Sleep(time.Millisecond)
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
	t.Logf("%d places at most, %d connections of one portal-api", most.Load(), connections.Load())
	if connections.Load() > 2 {
		t.Errorf("%d connections at once", connections.Load())
	}
}

// ─── schedules ───────────────────────────────────────────────────────────────

func scheduled(cron, steps string) string {
	return "flow: 1\ntitle: sample\n\nstarts:\n  - id: nightly\n    kind: schedule\n    cron: \"" + cron + "\"\n    next: a\n\nsteps:\n" + steps
}

func TestSchedulesStart(t *testing.T) {
	b := newLab(t)
	day := func(d, hour, minute, second int) time.Time {
		return time.Date(2027, 3, d, hour, minute, second, 0, time.UTC)
	}
	runs := func() (n int) {
		scan(t, b.st, &n, `SELECT count(*) FROM automation_runs`)
		return n
	}
	none := func(what string, want int) {
		t.Helper()
		var at time.Time
		if scan(t, b.st, &at, `SELECT clock_timestamp()`); at.IsZero() {
			t.Fatal("no time")
		}
		time.Sleep(150 * time.Millisecond) // some fifteen looks
		if n := runs(); n != want {
			t.Errorf("%s: %d runs, want %d", what, n, want)
		}
	}
	approved(t, b.st, "own.a", scheduled("30 3 * * *", "  - id: a\n    kind: wait\n    for: 2d\n"))
	b.setClock(day(1, 3, 29, 0))
	one, two := b.start(b.st, nil), b.start(b.st, nil)
	none("a minute before", 0)
	b.setClock(day(1, 3, 30, 20))
	b.is("a run", `SELECT count(*) = 1 FROM automation_runs`)
	none("the same minute, by two", 1)
	b.setClock(day(2, 3, 30, 5))
	none("while the last one goes on", 1)
	b.setClock(day(3, 3, 45, 0))
	b.is("the end", `SELECT count(*) = 1 FROM automation_runs WHERE state = 'done'`)
	b.setClock(day(4, 3, 30, 5))
	b.is("the next", `SELECT count(*) = 2 FROM automation_runs`)
	one.stop()
	two.stop()

	// None ran at its time: the next regular one counts, unless its minute lasts.
	exec(t, b.st, `INSERT INTO automation_run_stops (run, by_name, at) SELECT id, 'x', now() FROM automation_runs`)
	b.setClock(day(10, 3, 31, 0))
	one = b.start(b.st, nil)
	b.is("ended", `SELECT bool_and(ended_at IS NOT NULL) FROM automation_runs`)
	none("a minute late", 2)
	one.stop()
	b.setClock(day(11, 3, 30, 50))
	one = b.start(b.st, nil)
	b.is("within the minute", `SELECT count(*) = 3 FROM automation_runs`)
	exec(t, b.st, `INSERT INTO automation_run_stops (run, by_name, at) SELECT id, 'x', now() FROM automation_runs ON CONFLICT DO NOTHING`)
	b.is("ended", `SELECT bool_and(ended_at IS NOT NULL) FROM automation_runs`)
	// It ended within its minute: whoever looks at that minute now makes none.
	two = b.start(b.st, nil)
	none("the same minute, after its run ended", 3)
	two.stop()

	for i, c := range [][2]string{
		{`INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ('own.a', 'admin', now())`, `DELETE FROM automation_pauses`},
		{`UPDATE automation_approvals SET withdrawn_at = now()`, `UPDATE automation_approvals SET withdrawn_at = NULL`},
		{`UPDATE automations SET removed_at = now()`, `UPDATE automations SET removed_at = NULL`},
	} {
		exec(t, b.st, c[0])
		b.setClock(day(12+i, 3, 30, 1))
		none(c[0], 3)
		b.setClock(day(12+i, 4, 0, 0))
		none("after it", 3)
		exec(t, b.st, c[1])
	}
	b.setClock(day(20, 3, 30, 1))
	b.is("again", `SELECT count(*) = 4 FROM automation_runs`)
	var times int
	if scan(t, b.st, &times, `SELECT count(*) FROM automation_times t JOIN automation_runs r ON r.id = t.run`); times != 4 {
		t.Errorf("%d times made a run", times)
	}
}

// ─── ending and pausing ──────────────────────────────────────────────────────

func TestEndedFromOutside(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	waits := "  - id: a\n    kind: wait\n    for: 1d\n"
	over := map[string]string{
		"by-admin":  `INSERT INTO automation_run_stops (run, by_name, at) SELECT id, 'second', now() FROM automation_runs WHERE automation = $1 AND ended_at IS NULL`,
		"withdrawn": `UPDATE automation_approvals SET withdrawn_at = now() WHERE name = $1`,
		"removed":   `UPDATE automations SET removed_at = now() WHERE name = $1`,
	}
	for reason, q := range over {
		// While it waits, while it is paused, and before it began.
		for _, when := range []string{"waits", "paused", "place"} {
			name := "own." + reason + "-" + when
			a := approved(t, b.st, name, flowText(waits))
			id := begin(t, b.st, a)
			b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, id)
			switch when {
			case "paused":
				exec(t, b.st, `INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ($1, 'admin', now())`, name)
				b.is("it is paused", `SELECT state = 'paused' FROM automation_runs WHERE id = $1`, id)
			case "place":
				id = begin(t, b.st, a) // at-once is one
			}
			exec(t, b.st, q, name)
			b.is(name, `SELECT state = 'stopped' AND reason = $2 FROM automation_runs WHERE id = $1`, id, reason)
			held(t, b.st, id)
		}
	}
}

// A call under way is waited for, and its answer is written before the run ends.
func TestStoppedInACall(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	there, on := make(chan bool), make(chan bool)
	b.svc.say = func(Calling) Outcome {
		there <- true
		<-on
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(oneAction+"    next: b\n  - id: b\n    kind: action\n    command: catalog do\n")))
	<-there
	if _, err := b.st.StopRun(context.Background(), id, "second"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	if s := held(t, b.st, id).State; s.Ended != "" {
		t.Fatal("it ended while its call was under way")
	}
	on <- true
	if got := b.ends(id); got != "stopped by-admin" {
		t.Error(got)
	}
	s := held(t, b.st, id).State
	if s.Answers["a"] == 0 || s.Visits["b"] != 0 || len(b.svc.took()) != 1 {
		t.Errorf("%+v:\n%s", s, b.log(id))
	}
}

// A wait's end stays the time it was; nothing begins while it is paused, and one
// that is over goes on at once after.
func TestPausedAndResumed(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText("  - id: a\n    kind: wait\n    for: 1h\n    next: b\n  - id: b\n    kind: action\n    command: catalog do\n")))
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, id)
	exec(t, b.st, `INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ('own.a', 'admin', now())`)
	b.is("it is paused", `SELECT state = 'paused' AND NOT place FROM automation_runs WHERE id = $1`, id)
	b.later(2 * time.Hour)
	time.Sleep(100 * time.Millisecond)
	if n := len(b.svc.took()); n != 0 {
		t.Fatalf("%d calls while it is paused", n)
	}
	exec(t, b.st, `DELETE FROM automation_pauses`)
	b.is("done", `SELECT state = 'done' FROM automation_runs WHERE id = $1`, id)
}

// ─── the end of the process ──────────────────────────────────────────────────

func TestTheProcessStops(t *testing.T) {
	b := newLab(t)
	one := b.start(b.st, nil)
	there, on := make(chan bool, 1), make(chan bool, 1)
	b.svc.say = func(c Calling) Outcome {
		if c.Step == "a:1" {
			there <- true
			<-on
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	steps := oneAction + "    next: b\n  - id: b\n    kind: action\n    command: catalog do\n"
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(steps)))
	other := begin(t, b.st, approved(t, b.st, "own.b", flowText("  - id: a\n    kind: wait\n    for: 1h\n")))
	<-there
	b.is("the other waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, other)
	stopped := make(chan bool)
	go func() {
		one.stop()
		close(stopped)
	}()
	time.Sleep(50 * time.Millisecond)
	on <- true
	<-stopped
	// Its answer is there, nothing new began, and both are free.
	s := held(t, b.st, id).State
	if s.Answers["a"] == 0 || s.Visits["b"] != 0 || s.Ended != "" {
		t.Errorf("%+v:\n%s", s, b.log(id))
	}
	var free int
	if scan(t, b.st, &free, `SELECT count(*) FROM automation_runs WHERE held_at IS NULL`); free != 2 {
		t.Errorf("%d of 2 are let go", free)
	}
	// Another goes on at once: the clock doesn't move.
	two := b.start(b.st, nil)
	b.is("done", `SELECT state = 'done' FROM automation_runs WHERE id = $1`, id)

	// A call that doesn't end is cut, and made again by the next.
	id = begin(t, b.st, approved(t, b.st, "own.c", flowText(oneAction)))
	<-there
	go func() {
		time.Sleep(2 * quick.calls)
		on <- true
	}()
	two.stop()
	if s := held(t, b.st, id).State; s.Cur == nil || !s.Cur.Open || s.Cur.Flying || s.Cur.Tries != 1 {
		t.Errorf("%+v:\n%s", s.Cur, b.log(id))
	}
	b.start(b.st, nil)
	if got := b.ends(id); got != "done" {
		t.Error(got)
	}
}

// ─── faults of the runner's own ──────────────────────────────────────────────

func TestFaults(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	n := 0
	b.svc.plan = func(c Calling) Outcome {
		n++
		if c.Automation == "own.always" || n <= 2 {
			panic("a fault")
		}
		return Outcome{Kind: Answered}
	}
	id := begin(t, b.st, approved(t, b.st, "own.twice", flowText(oneAction)))
	if got := b.ends(id); got != "done" || n != 3 {
		t.Errorf("after two faults: %s, %d tries", got, n)
	}
	n = 0
	id = begin(t, b.st, approved(t, b.st, "own.always", flowText(oneAction)))
	if got := b.ends(id); got != "failed runner-stopped" || n != 3 {
		t.Errorf("always a fault: %s, %d tries", got, n)
	}
	held(t, b.st, id)

	// One whose code can't be read ends too, and the others go on.
	a := approved(t, b.st, "own.unread", flowText("  - id: a\n    kind: wait\n    for: 1h\n"))
	id = begin(t, b.st, a)
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, id)
	exec(t, b.st, `UPDATE automation_run_flows SET code = 'flow: [' WHERE sum = (SELECT flow FROM automation_runs WHERE id = $1)`, id)
	exec(t, b.st, `UPDATE automation_runs SET hold = hold + 1, held_at = NULL WHERE id = $1`, id)
	b.is("it ends", `SELECT state = 'failed' AND reason = 'runner-stopped' FROM automation_runs WHERE id = $1`, id)
}

// ─── waiting for the end of an action ────────────────────────────────────────

func TestFollowed(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	code := flowText(oneAction + "    until-done: true\n    next: b\n  - id: b\n    kind: action\n    command: catalog list\n    with:\n      job: \"{a.n}\"\n")
	run := func(name string) (string, *Run, string) {
		t.Helper()
		b.svc.reset()
		id := begin(t, b.st, approved(t, b.st, "own."+name, code))
		got := b.ends(id)
		return got, held(t, b.st, id), b.log(id)
	}
	running := Outcome{Kind: Answered, Answer: `{"state":"running"}`}

	// It reads until it is done; a read without an answer is made again; the
	// next step reads the call's own answer.
	b.svc.look = func(_ Calling, n int) (Outcome, bool) {
		if n < 4 {
			return running, true
		}
		if n < 6 {
			return Outcome{Kind: NoAnswer}, false
		}
		return Outcome{Kind: Answered, Answer: `{"state":"done"}`}, false
	}
	got, r, log := run("done")
	if got != "done" || !strings.Contains(log, `followed a:1 0 answered answer={"state":"done"}`) || !strings.Contains(log, `given={"job":1}`) {
		t.Errorf("%s:\n%s", got, log)
	}
	if n := b.svc.looks[r.ID+"a:1"]; n != 6 {
		t.Errorf("read %d times", n)
	}

	b.svc.look = func(Calling, int) (Outcome, bool) {
		return Outcome{Kind: Refused, Answer: `{"state":"failed"}`}, false
	}
	if got, _, log = run("failed"); got != "failed refused" || !strings.Contains(log, `answer={"state":"failed"}`) {
		t.Errorf("%s:\n%s", got, log)
	}

	// Time over: late, with what was read last, and not before its time.
	b.svc.look = func(Calling, int) (Outcome, bool) { return running, true }
	got, r, _ = run("late")
	if got != "failed no-answer" || r.State.Exit.Name != "late" {
		t.Errorf("%s %+v", got, r.State.Exit)
	}
	var lasted time.Duration
	scan(t, b.st, &lasted, `SELECT max(at) FILTER (WHERE kind = 'followed') - max(at) FILTER (WHERE kind = 'follow') FROM automation_run_log WHERE run = $1`, r.ID)
	if lasted < 10*time.Minute || lasted > 11*time.Minute {
		t.Errorf("waited for %s", lasted)
	}
	var last string
	scan(t, b.st, &last, `SELECT body FROM automation_run_texts JOIN automation_run_log USING (run, number) WHERE run = $1 AND kind = 'followed'`, r.ID)
	if last != running.Answer {
		t.Errorf("read last: %s", last)
	}

	// A command without a wait takes no until-done: it is not called.
	b.svc.wait = func(Calling) (time.Duration, Outcome, bool) {
		return 0, Outcome{Kind: Never, Reason: "not-declared"}, false
	}
	got, _, _ = run("none")
	if got != "failed not-declared" || len(b.svc.took()) != 0 || b.svc.sends != 0 {
		t.Errorf("%s, done %v", got, b.svc.took())
	}
}
