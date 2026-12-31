package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/flow"
	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// An automation inside another (R.C48), against the lab's database and services.

// innerText is an automation others may run, by what it takes and its steps.
func innerText(takes, steps string, more ...string) string {
	return "flow: 1\ntitle: sample\n" + strings.Join(more, "") + "\nstarts:\n  - id: given\n    kind: flow\n" + takes + "    next: a\n  - id: by-hand\n    kind: hand\n    next: a\n\nsteps:\n" + steps
}

// runsStep is a step that runs an automation, with more of its lines.
func runsStep(id, name string, lines ...string) string {
	s := "  - id: " + id + "\n    kind: flow\n    flow: " + name + "\n"
	for _, l := range lines {
		s += "    " + l + "\n"
	}
	return s
}

// innerOf are the runs inside one, the oldest first.
func (b *lab) innerOf(id string) (all []store.AutomationRun) {
	b.t.Helper()
	rows, err := b.st.Pool().Query(context.Background(), `SELECT id FROM automation_runs WHERE outer_run = $1 ORDER BY number`, id)
	if err != nil {
		b.t.Fatal(err)
	}
	ids := []string{}
	for rows.Next() {
		var inner string
		if err := rows.Scan(&inner); err != nil {
			b.t.Fatal(err)
		}
		ids = append(ids, inner)
	}
	for _, inner := range ids {
		run, _, _, err := b.st.AutomationRun(context.Background(), inner)
		if err != nil {
			b.t.Fatal(err)
		}
		all = append(all, run)
	}
	return all
}

// exits are the exits of a run's steps, with their reasons and fields.
func (b *lab) exits(id string) string {
	b.t.Helper()
	var s string
	scan(b.t, b.st, &s, `SELECT coalesce(string_agg(concat_ws(' ', entry::json->>'path', entry::json->>'exit', entry::json->>'reason', entry::json->>'field'), ', ' ORDER BY number), '')
		FROM automation_run_log WHERE run = $1 AND kind = 'exit'`, id)
	return s
}

func pauses(t *testing.T, st *store.Store, name string) {
	t.Helper()
	exec(t, st, `INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ($1, 'admin', clock_timestamp())`, name)
}

// It gets what it takes, by itself and by default, does its own calls under its
// own approval, and the step reads which run it was and how it ended.
func TestAnInnerRunIsItsOwn(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	takes := "    takes:\n      - name: title\n        type: text\n      - name: count\n        type: int\n        default: 3\n"
	inner := approved(t, b.st, "own.inner", innerText(takes, "  - id: a\n    kind: action\n    command: catalog do\n    with:\n      x: \"{start.title}\"\n      n: \"{start.count}\"\n"))
	outer := approved(t, b.st, "own.outer", flowText(runsStep("a", "own.inner", "with:", `  title: "number {setting.n}"`, "next: b")+
		"  - id: b\n    kind: action\n    command: catalog do\n    with:\n      run: \"{a.run}\"\n      state: \"{a.state}\"\n"))
	outer.Settings = M{"n": 5}
	id := begin(t, b.st, outer)
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s:\n%s", got, b.log(""))
	}
	all := b.innerOf(id)
	if len(all) != 1 {
		t.Fatalf("%d inner runs", len(all))
	}
	in := all[0]
	if in.State != "done" || in.Automation != "own.inner" || in.Approval != inner.Approval || in.Start != "given" || in.StartedBy != "" ||
		in.OuterRun != id || in.OuterPath != "a:1" || in.OuterTry != 1 || in.Depth != 2 || in.ByFailure {
		t.Errorf("%+v", in)
	}
	held(t, b.st, id)
	r := held(t, b.st, in.ID)
	if r.Outer != id {
		t.Errorf("it is inside %q", r.Outer)
	}
	if log := b.log(in.ID); !strings.Contains(log, `given={"n":3,"x":"number 5"}`) {
		t.Errorf("it was given otherwise:\n%s", log)
	}
	var given string
	if scan(t, b.st, &given, `SELECT body FROM automation_run_texts JOIN automation_run_log USING (run, number)
		WHERE run = $1 AND entry::json->>'path' = 'b:1' AND part = 'given'`, id); given != `{"run":"`+in.ID+`","state":"done"}` {
		t.Errorf("the next step reads %s", given)
	}
	if n := b.svc.took(); fmt.Sprint(n) != "map[/a:1/1:1 /b:1/1:1]" {
		t.Errorf("done %v", n)
	}
	var knows bool
	if scan(t, b.st, &knows, `SELECT outer_knows FROM automation_runs WHERE id = $1`, in.ID); !knows {
		t.Error("the outer run is not told its end")
	}
}

// A portal-api from before migration 033, which says nothing of what it reads,
// counts no fault against a run around another, inside one or begun by a
// failure, and can't end it as one it failed on. This one does both.
func TestWhatAnOlderInstanceLeaves(t *testing.T) {
	b := newLab(t)
	plain := "  - id: a\n    kind: end\n    outcome: done\n"
	for name, c := range map[string]struct {
		code, start string
		counts      int
	}{
		"own.outer":  {flowText(runsStep("a", "own.inner")), "", 0},
		"own.inner":  {innerText("", plain), "given", 0},
		"own.failed": {byFailure(), "fell", 0},
		"own.plain":  {flowText(plain), "", 1},
	} {
		a := approved(t, b.st, name, c.code)
		if c.start != "" {
			a.Start = c.start
		}
		id := begin(t, b.st, a)
		if n, held, ends := b.olderFails(id); n != c.counts || held != (c.counts == 0) || ends != (c.counts == 1) {
			t.Errorf("%s: an older one counts %d faults, holds it still: %v, ends it: %v", name, n, held, ends)
		}
		var n int
		if err := b.st.LetRunsGo(context.Background(), []store.HeldRun{{ID: id}}, true); err != nil {
			t.Fatal(err)
		}
		if scan(t, b.st, &n, `SELECT faults FROM automation_runs WHERE id = $1`, id); n != c.counts+1 {
			t.Errorf("%s: this one counted to %d faults, want %d", name, n, c.counts+1)
		}
	}
}

// olderFails has a run failed on and ended as an older runner does it, which
// says that it is a runner and no more than says of what it reads. The end is
// not kept.
func (b *lab) olderFails(id string, says ...string) (faults int, held, ends bool) {
	b.t.Helper()
	ctx := context.Background()
	tx, err := b.st.Pool().Begin(ctx)
	if err != nil {
		b.t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SET LOCAL zaentrum.runner = 'on';`+strings.Join(says, "")); err != nil {
		b.t.Fatal(err)
	}
	if err := tx.QueryRow(ctx, `UPDATE automation_runs SET held_at = NULL, held_by = '', faults = faults + 1 WHERE id = $1
		RETURNING faults, held_at IS NOT NULL`, id).Scan(&faults, &held); err != nil {
		b.t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		b.t.Fatal(err)
	}
	if tx, err = b.st.Pool().Begin(ctx); err != nil {
		b.t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SET LOCAL zaentrum.runner = 'on';`+strings.Join(says, "")); err != nil {
		b.t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO automation_run_log (run, number, at, kind, hold, entry)
		VALUES ($1, 100, clock_timestamp(), 'end', 0, $2)`, id, End("failed", runnerStopped, "").stored().Entry)
	if back := tx.Rollback(ctx); back != nil {
		b.t.Fatal(back)
	}
	return faults, held, err == nil
}

// The outer run's step says why there is none.
func TestWhyNoInnerRunBegins(t *testing.T) {
	b := newLab(t)
	b.changed = func(declared string, d flow.Definition) []string {
		if d["title"] == "changed" {
			return []string{"catalog do"}
		}
		return nil
	}
	b.start(b.st, nil)
	takes := "    takes:\n      - name: count\n        type: int\n        least: 1\n        most: 9\n"
	for name, c := range map[string]struct {
		inner, with, then, want string
	}{
		"unknown":    {"", "", "", "refused"},
		"withdrawn":  {innerText("", oneAction), "", `UPDATE automation_approvals SET withdrawn_at = now() WHERE name = $1`, "not-approved"},
		"changed":    {strings.Replace(innerText("", oneAction), "title: sample", "title: changed", 1), "", "", "not-approved"},
		"removed":    {innerText("", oneAction), "", `UPDATE automations SET removed_at = now() WHERE name = $1`, "refused"},
		"paused":     {innerText("", oneAction), "", `INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ($1, 'admin', now())`, "refused"},
		"unread":     {innerText("", oneAction), "", `UPDATE automation_versions SET code = 'flow: [' WHERE name = $1`, "refused"},
		"no-start":   {flowText(oneAction), "", "", "not-declared flow"},
		"undeclared": {innerText(takes, oneAction), "with:\n      count: 2\n      other: 1", "", "not-declared with/other"},
		"form":       {innerText(takes, oneAction), "with:\n      count: many", "", "not-declared with/count"},
		"missing":    {innerText(takes, oneAction), "", "", "value-missing with/count"},
		"range":      {innerText(takes, oneAction), "with:\n      count: 10", "", "over-limit with/count"},
	} {
		inner := "own.i-" + name
		if c.inner != "" {
			approved(t, b.st, inner, c.inner)
		}
		if c.then != "" {
			if name == "unread" {
				// A version is never changed but by who has the role for it.
				c.then = `SET LOCAL session_replication_role = replica; ` + strings.Replace(c.then, "$1", "'"+inner+"'", 1)
				exec(t, b.st, c.then)
			} else {
				exec(t, b.st, c.then, inner)
			}
		}
		lines := []string{}
		if c.with != "" {
			lines = append(lines, c.with)
		}
		id := begin(t, b.st, approved(t, b.st, "own.o-"+name, flowText(runsStep("a", inner, lines...))))
		got := b.ends(id)
		if exits := b.exits(id); exits != "a:1 failed "+c.want || got != "failed "+strings.Fields(c.want)[0] {
			t.Errorf("%s: %s, %s", name, got, exits)
		}
		if n := len(b.innerOf(id)); n != 0 {
			t.Errorf("%s: %d inner runs", name, n)
		}
		held(t, b.st, id)
	}
	if len(b.svc.took()) != 0 {
		t.Errorf("done %v", b.svc.took())
	}
}

// Each try is a run of its own, with the pause the step says between them. What
// was ended from outside is not tried again.
func TestAnInnerRunIsTriedAgain(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	n := 0
	b.svc.say = func(c Calling) Outcome {
		if c.Automation == "own.inner" {
			if n++; n < 3 {
				return Outcome{Kind: Refused, Code: "not-now"}
			}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	approved(t, b.st, "own.inner", innerText("", oneAction))
	retry := []string{"retry:", "  times: 5", "  wait: 2m"}
	id := begin(t, b.st, approved(t, b.st, "own.outer", flowText(runsStep("a", "own.inner", retry...))))
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s:\n%s", got, b.log(id))
	}
	all, says := b.innerOf(id), []string{}
	for i, in := range all {
		if in.OuterTry != i+1 {
			t.Errorf("the run %d is try %d", i, in.OuterTry)
		}
		says = append(says, in.State)
		if i > 0 {
			if pause := in.BeganAt.Sub(*all[i-1].EndedAt); pause < 2*time.Minute {
				t.Errorf("try %d began after %s", i+1, pause)
			}
		}
	}
	if got := strings.Join(says, " "); got != "failed failed done" {
		t.Errorf("%s", got)
	}
	held(t, b.st, id)

	// The last failure is the step's, and the inner run can be read after it.
	n = -100
	id = begin(t, b.st, approved(t, b.st, "own.reads", flowText(runsStep("a", "own.inner", "failed: b")+
		"  - id: b\n    kind: action\n    command: catalog do\n    with:\n      is: \"{a.run} {a.state} {a.reason}\"\n")))
	if got := b.ends(id); got != "done" || b.exits(id) != "a:1 failed refused, b:1 next" {
		t.Errorf("%s: %s", got, b.exits(id))
	}
	if log, in := b.log(id), b.innerOf(id); len(in) != 1 || !strings.Contains(log, `given={"is":"`+in[0].ID+` failed refused"}`) {
		t.Errorf("%d inner runs:\n%s", len(in), log)
	}

	// Stopped: no further try.
	waits := approved(t, b.st, "own.waits", innerText("", "  - id: a\n    kind: wait\n    for: 1d\n"))
	id = begin(t, b.st, approved(t, b.st, "own.stopped", flowText(runsStep("a", "own.waits", retry...))))
	b.is("it waits inside", `SELECT count(*) = 1 FROM automation_runs WHERE outer_run = $1 AND waits_for = 'clock'`, id)
	if _, err := b.st.StopRun(context.Background(), b.innerOf(id)[0].ID, "second"); err != nil {
		t.Fatal(err)
	}
	if got := b.ends(id); got != "failed refused" || len(b.innerOf(id)) != 1 || b.innerOf(id)[0].Reason != "by-admin" {
		t.Errorf("%s:\n%s", got, b.log(id))
	}

	// The withdrawal of the inner approval ends the inner run alone.
	id = begin(t, b.st, approved(t, b.st, "own.withdrawn", flowText(runsStep("a", "own.waits", "failed: b")+"  - id: b\n    kind: action\n    command: catalog do\n")))
	b.is("it waits inside", `SELECT count(*) = 1 FROM automation_runs WHERE outer_run = $1 AND waits_for = 'clock'`, id)
	exec(t, b.st, `UPDATE automation_approvals SET withdrawn_at = clock_timestamp() WHERE id = $1`, waits.Approval)
	if got := b.ends(id); got != "done" || b.innerOf(id)[0].Reason != "withdrawn" {
		t.Errorf("%s:\n%s", got, b.log(id))
	}
}

// chain is n automations, each with a step that runs the next, and the last one
// waits; it answers the first.
func (b *lab) chain(name string, n int) Asked {
	b.t.Helper()
	approved(b.t, b.st, fmt.Sprintf("own.%s%d", name, n), innerText("", "  - id: a\n    kind: wait\n    for: 1d\n"))
	var first Asked
	for i := n - 1; i > 0; i-- {
		first = approved(b.t, b.st, fmt.Sprintf("own.%s%d", name, i), innerText("", runsStep("a", fmt.Sprintf("own.%s%d", name, i+1))))
	}
	return first
}

// going says how the runs of a chain are, from the first on.
func (b *lab) going(name string) string {
	b.t.Helper()
	var s string
	scan(b.t, b.st, &s, `SELECT string_agg(concat_ws(' ', depth::text, state, nullif(reason, '')), ', ' ORDER BY depth) FROM automation_runs WHERE automation LIKE $1`, "own."+name+"%")
	return s
}

func TestFiveDeepAndNoDeeper(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	id := begin(t, b.st, b.chain("c", 5))
	b.is("five wait", `SELECT count(*) = 5 FROM automation_runs WHERE depth BETWEEN 1 AND 5 AND waits_for IN ('flow', 'clock')`)
	var places int
	if scan(t, b.st, &places, `SELECT count(*) FROM automation_runs WHERE place`); places != 0 {
		t.Errorf("%d of them have a place while they wait", places)
	}
	if got := b.ends(id); got != "done" || b.going("c") != "1 done, 2 done, 3 done, 4 done, 5 done" {
		t.Errorf("%s: %s", got, b.going("c"))
	}
	id = begin(t, b.st, b.chain("d", 6))
	if got := b.ends(id); got != "failed over-limit" || b.going("d") != "1 failed over-limit, 2 failed over-limit, 3 failed over-limit, 4 failed over-limit, 5 failed over-limit" {
		t.Errorf("%s: %s", got, b.going("d"))
	}
}

// What ends an outer run, or its step, ends all inside it: every run but the first
// with outer-ended, and none begins after that.
func TestAllTheWayDown(t *testing.T) {
	const down = "2 stopped outer-ended, 3 stopped outer-ended, 4 stopped outer-ended, 5 stopped outer-ended"
	for name, c := range map[string]struct{ then, want string }{
		"stopped":   {"", "1 stopped by-admin, " + down},
		"withdrawn": {`UPDATE automation_approvals SET withdrawn_at = clock_timestamp() WHERE name = 'own.c1'`, "1 stopped withdrawn, " + down},
		"removed":   {`UPDATE automations SET removed_at = clock_timestamp() WHERE name = 'own.c1'`, "1 stopped removed, " + down},
		// One in the middle: what is around it goes on, and fails.
		"middle": {`UPDATE automation_approvals SET withdrawn_at = clock_timestamp() WHERE name = 'own.c3'`,
			"1 failed refused, 2 failed refused, 3 stopped withdrawn, 4 stopped outer-ended, 5 stopped outer-ended"},
		"paused": {`INSERT INTO automation_pauses (name, by_kind, paused_at) SELECT 'own.c' || n, 'admin', now() FROM generate_series(1, 5) n`,
			"1 stopped by-admin, " + down},
	} {
		t.Run(name, func(t *testing.T) {
			b := newLab(t)
			b.start(b.st, nil)
			id := begin(t, b.st, b.chain("c", 5))
			b.is("five wait", `SELECT count(*) = 5 FROM automation_runs WHERE waits_for IN ('flow', 'clock')`)
			if c.then != "" {
				exec(t, b.st, c.then)
			}
			if name == "paused" {
				b.is("five are paused", `SELECT count(*) = 5 FROM automation_runs WHERE state = 'paused'`)
			}
			if name == "stopped" || name == "paused" {
				if going, err := b.st.StopRun(context.Background(), id, "second"); err != nil || !going {
					t.Fatal(going, err)
				}
			}
			b.is("all ended", `SELECT count(*) = 0 FROM automation_runs WHERE ended_at IS NULL`)
			if got := b.going("c"); got != c.want {
				t.Errorf("%s", got)
			}
			// Nobody's name goes down with it.
			var named int
			if scan(t, b.st, &named, `SELECT count(*) FROM automation_run_stops WHERE run <> $1 AND by_name <> ''`, id); named != 0 {
				t.Errorf("%d of them are stopped by somebody", named)
			}
			for _, run := range b.innerOf(id) {
				held(t, b.st, run.ID)
			}
			held(t, b.st, id)
		})
	}
}

// A stop goes down in the change that keeps it, whoever has the runs and whether
// anybody does.
func TestAStopGoesDownAtOnce(t *testing.T) {
	b := newLab(t)
	l := b.start(b.st, nil)
	id := begin(t, b.st, b.chain("c", 5))
	b.is("five wait", `SELECT count(*) = 5 FROM automation_runs WHERE waits_for IN ('flow', 'clock')`)
	l.stop()
	if going, err := b.st.StopRun(context.Background(), id, "second"); err != nil || !going {
		t.Fatal(going, err)
	}
	var down int
	if scan(t, b.st, &down, `SELECT count(*) FROM automation_run_stops WHERE reason = 'outer-ended' AND by_name = ''`); down != 4 {
		t.Errorf("%d of the four inside are stopped", down)
	}
	b.start(b.st, nil)
	b.is("all ended", `SELECT count(*) = 0 FROM automation_runs WHERE ended_at IS NULL`)
}

// The step's limit stops the inner run, and those inside it.
func TestAnInnerRunPastTheLimit(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	b.chain("c", 3)
	id := begin(t, b.st, approved(t, b.st, "own.outer", flowText(runsStep("a", "own.c1", "limit: 10m", "late: b")+
		"  - id: b\n    kind: action\n    command: catalog do\n    with:\n      is: \"{a.state}\"\n    next: c\n  - id: c\n    kind: wait\n    for: 1h\n")))
	b.is("it waits", `SELECT count(*) = 1 FROM automation_runs WHERE waits_for = 'clock' AND depth = 4`)
	var until, began time.Time
	scan(t, b.st, &until, `SELECT until FROM automation_runs WHERE id = $1`, id)
	scan(t, b.st, &began, `SELECT at FROM automation_run_log WHERE run = $1 AND kind = 'step'`, id)
	if d := until.Sub(began); d < 9*time.Minute || d > 10*time.Minute+time.Second {
		t.Errorf("it is waited for %s", d)
	}
	b.later(11 * time.Minute)
	// They end with the step, and not with the run around it.
	b.is("those inside ended", `SELECT count(*) = 0 FROM automation_runs WHERE ended_at IS NULL AND outer_run <> ''`)
	b.is("the outer run goes on", `SELECT waits_for = 'clock' AND step = 'c:1' FROM automation_runs WHERE id = $1`, id)
	b.later(2 * time.Hour)
	b.is("all ended", `SELECT count(*) = 0 FROM automation_runs WHERE ended_at IS NULL`)
	if got, want := b.exits(id), "a:1 late no-answer, b:1 next, c:1 next"; got != want {
		t.Errorf("%s, want %s", got, want)
	}
	if got := b.going("c"); got != "2 stopped outer-ended, 3 stopped outer-ended, 4 stopped outer-ended" {
		t.Error(got)
	}
	if log := b.log(id); !strings.Contains(log, `given={"is":"stopped"}`) {
		t.Error(log)
	}
	held(t, b.st, id)
}

// An inner run that is over in the moment the limit is: the log has one of the
// two, and the run goes on by it.
func TestTheEndAndTheLimitAtOnce(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.inner", innerText("", "  - id: a\n    kind: wait\n    for: 9m\n"))
	outer := approved(t, b.st, "own.outer", flowText(runsStep("a", "own.inner", "limit: 9m", "late: b")+"  - id: b\n    kind: action\n    command: catalog do\n"))
	b.start(b.st, nil)
	b.start(labStore(t, ""), nil)
	seen := map[string]int{}
	for range 20 {
		id := begin(t, b.st, outer)
		b.is("it waits", `SELECT count(*) = 1 FROM automation_runs WHERE outer_run = $1 AND waits_for = 'clock'`, id)
		b.later(9*time.Minute + time.Second)
		b.is("ended", `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, id)
		b.is("ended inside", `SELECT count(*) = 0 FROM automation_runs WHERE ended_at IS NULL`)
		in := b.innerOf(id)[0]
		seen[b.exits(id)+" / "+in.State]++
		held(t, b.st, id)
	}
	for what := range seen {
		if what != "a:1 next / done" && what != "a:1 late no-answer, b:1 next / stopped" {
			t.Errorf("%s", what)
		}
	}
	t.Log(seen)
}

// The outer run waits as long as the inner automation is paused, and goes on with
// it.
func TestAnInnerRunIsPaused(t *testing.T) {
	b := newLab(t)
	l := b.start(b.st, nil)
	approved(t, b.st, "own.inner", innerText("", "  - id: a\n    kind: wait\n    for: 1h\n"))
	id := begin(t, b.st, approved(t, b.st, "own.outer", flowText(runsStep("a", "own.inner"))))
	b.is("it waits", `SELECT count(*) = 1 FROM automation_runs WHERE outer_run = $1 AND waits_for = 'clock'`, id)
	// Another run waits longer: its end says that the time of the inner one is over
	// for the loop too.
	mark := begin(t, b.st, approved(t, b.st, "own.mark", flowText("  - id: a\n    kind: wait\n    for: 2h\n")))
	b.is("the other waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, mark)
	pauses(t, b.st, "own.inner")
	b.is("it is paused", `SELECT count(*) = 1 FROM automation_runs WHERE outer_run = $1 AND state = 'paused'`, id)
	b.later(3 * time.Hour)
	b.is("the other ended", `SELECT state = 'done' FROM automation_runs WHERE id = $1`, mark)
	b.looked(l)
	var state string
	if scan(t, b.st, &state, `SELECT state || ' ' || waits_for FROM automation_runs WHERE id = $1`, id); state != "waiting flow" {
		t.Errorf("the outer run is %s", state)
	}
	var now map[string]store.InnerNow
	if err := b.st.ReadAutomations(context.Background(), func(tx *store.AutomationTx) (err error) {
		now, err = tx.InnerNow([]string{b.innerOf(id)[0].ID})
		return err
	}); err != nil || len(now) != 1 || now[b.innerOf(id)[0].ID].State != "paused" {
		t.Errorf("%+v %v", now, err)
	}
	exec(t, b.st, `DELETE FROM automation_pauses`)
	if got := b.ends(id); got != "done" {
		t.Error(got)
	}
	// By the logs neither went on before the pause was over.
	var after bool
	if scan(t, b.st, &after, `SELECT min(l.at) FILTER (WHERE l.kind = 'resumed') <= min(l.at) FILTER (WHERE l.kind IN ('due', 'exit', 'ran'))
		FROM automation_run_log l JOIN automation_runs r ON r.id = l.run WHERE $1 IN (r.id, r.outer_run)`, id); !after {
		t.Errorf("one of them went on in the pause:\n%s", b.log(""))
	}
}

// A pause of the outer automation that comes as the inner run is about to begin is
// before it: none begins until the outer one goes on.
func TestNoInnerRunBeginsInAPause(t *testing.T) {
	b := newLab(t)
	var once sync.Once
	b.start(b.st, func(point string) (err error) {
		if point == "enter" {
			once.Do(func() {
				_, err = b.st.Pool().Exec(context.Background(), `INSERT INTO automation_pauses (name, by_kind, paused_at) VALUES ('own.outer', 'admin', clock_timestamp())`)
			})
		}
		return err
	})
	approved(t, b.st, "own.inner", innerText("", oneAction))
	id := begin(t, b.st, approved(t, b.st, "own.outer", flowText(runsStep("a", "own.inner"))))
	b.is("it is paused", `SELECT state = 'paused' FROM automation_runs WHERE id = $1`, id)
	if n := len(b.innerOf(id)); n != 0 {
		t.Errorf("%d inner runs begin in the pause:\n%s", n, b.log(""))
	}
	exec(t, b.st, `DELETE FROM automation_pauses`)
	if got := b.ends(id); got != "done" || len(b.innerOf(id)) != 1 {
		t.Errorf("%s:\n%s", got, b.log(""))
	}
}

// The limit ends an inner run that still waits for its turn behind another: it
// never begins, while the run around it goes on.
func TestTheLimitEndsAnInnerRunThatHasNotBegun(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	inner := approved(t, b.st, "own.inner", innerText("", "  - id: a\n    kind: wait\n    for: 1d\n"))
	first := begin(t, b.st, inner)
	b.is("the first has the turn", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, first)
	id := begin(t, b.st, approved(t, b.st, "own.outer", flowText(runsStep("a", "own.inner", "limit: 10m", "late: b")+"  - id: b\n    kind: wait\n    for: 1h\n")))
	b.is("it waits for its turn", `SELECT count(*) = 1 FROM automation_runs WHERE outer_run = $1 AND NOT begun`, id)
	b.later(11 * time.Minute)
	b.is("the step is late", `SELECT step = 'b:1' AND waits_for = 'clock' FROM automation_runs WHERE id = $1`, id)
	b.is("it is over", `SELECT ended_at IS NOT NULL FROM automation_runs WHERE outer_run = $1`, id)
	var says string
	if scan(t, b.st, &says, `SELECT concat_ws(' ', state, reason, begun) FROM automation_runs WHERE outer_run = $1`, id); says != "stopped outer-ended f" {
		t.Error(says)
	}
	scan(t, b.st, &says, `SELECT string_agg(CASE WHEN ended_at IS NULL THEN 'goes on' ELSE state END, ', ') FROM automation_runs WHERE id IN ($1, $2)`, id, first)
	if says != "goes on, goes on" {
		t.Errorf("the others: %s", says)
	}
}

// A run that is given up, as its code can't be read any more, takes the one inside
// it along.
func TestARunThatIsGivenUpEndsTheOneInside(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	b.chain("c", 3)
	id := begin(t, b.st, approved(t, b.st, "own.outer", flowText(runsStep("a", "own.c1"))))
	b.is("it waits inside", `SELECT count(*) = 1 FROM automation_runs WHERE depth = 4 AND waits_for = 'clock'`)
	exec(t, b.st, `UPDATE automation_run_flows SET code = 'flow: [' WHERE sum = (SELECT flow FROM automation_runs WHERE id = $1)`, id)
	exec(t, b.st, `UPDATE automation_runs SET hold = hold + 1, held_at = NULL WHERE id = $1`, id)
	b.is("it is given up", `SELECT state = 'failed' AND reason = 'runner-stopped' FROM automation_runs WHERE id = $1`, id)
	b.is("all ended", `SELECT count(*) = 0 FROM automation_runs WHERE ended_at IS NULL`)
	if got := b.going("c"); got != "2 stopped outer-ended, 3 stopped outer-ended, 4 stopped outer-ended" {
		t.Error(got)
	}
}

// What is kept of an inner run stays, however old, until the outer log says how
// it ended; then it goes as any other.
func TestAnInnerRunIsKeptUntilItsEndIsTold(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	approved(t, b.st, "own.inner", innerText("", "  - id: a\n    kind: wait\n    for: 1h\n"))
	id := begin(t, b.st, approved(t, b.st, "own.outer", flowText(runsStep("a", "own.inner"))))
	b.is("it waits inside", `SELECT count(*) = 1 FROM automation_runs WHERE outer_run = $1 AND waits_for = 'clock'`, id)
	pauses(t, b.st, "own.outer")
	b.is("the outer one is paused", `SELECT state = 'paused' FROM automation_runs WHERE id = $1`, id)
	b.later(2 * time.Hour)
	b.is("it ended inside", `SELECT state = 'done' AND NOT outer_knows FROM automation_runs WHERE outer_run = $1`, id)
	inside := b.innerOf(id)[0].ID
	b.endedAgo(inside, 100*day)
	b.keep(90)
	if is := b.there(inside); is != "1/1/1" {
		t.Errorf("before its end is told there is %s of it", is)
	}
	exec(t, b.st, `DELETE FROM automation_pauses`)
	if got := b.ends(id); got != "done" || b.exits(id) != "a:1 next" {
		t.Errorf("%s: %s", got, b.exits(id))
	}
	b.keep(90)
	if is := b.there(inside); is != "0/0/0" {
		t.Errorf("after that there is %s of it", is)
	}
}

// Where as many runs of the inner automation wait as may, none is added, and the
// step says why.
func TestNoRoomForAnInnerRun(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	b.full(approved(t, b.st, "own.inner", innerText("", oneAction)))
	outer := approved(t, b.st, "own.outer", flowText(runsStep("a", "own.inner")))
	id := begin(t, b.st, outer)
	if got := b.ends(id); got != "failed over-limit" || b.exits(id) != "a:1 failed over-limit" || len(b.innerOf(id)) != 0 {
		t.Errorf("%s, %d inner runs", got, len(b.innerOf(id)))
	}
	b.room()
	id = begin(t, b.st, outer)
	if got := b.ends(id); got != "done" || len(b.innerOf(id)) != 1 {
		t.Errorf("with room: %s, %d inner runs", got, len(b.innerOf(id)))
	}
}

// Ten outer runs, all the places there are, each with a run inside: none holds
// its place while it waits. Of the inner automation as many go on at once as it
// says.
func TestTenAroundTen(t *testing.T) {
	for _, atOnce := range []int{1, 3, 20} {
		t.Run(fmt.Sprint(atOnce), func(t *testing.T) { tenAroundTen(t, atOnce) })
	}
}

func tenAroundTen(t *testing.T, atOnce int) {
	b := newLab(t)
	var most, now int
	b.svc.say = func(c Calling) Outcome {
		if c.Automation == "own.inner" {
			b.svc.mu.Lock()
			now++
			most = max(most, now)
			b.svc.mu.Unlock()
			time.Sleep(5 * time.Millisecond)
			b.svc.mu.Lock()
			now--
			b.svc.mu.Unlock()
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	approved(t, b.st, "own.inner", innerText("", oneAction, fmt.Sprintf("runs:\n  at-once: %d\n", atOnce)))
	outer := approved(t, b.st, "own.outer", flowText(runsStep("a", "own.inner", "next: b")+"  - id: b\n    kind: action\n    command: catalog do\n", "runs:\n  at-once: 20\n"))
	ids := []string{}
	for range 2 * store.Places {
		ids = append(ids, begin(t, b.st, outer))
	}
	b.start(b.st, nil)
	b.start(labStore(t, ""), nil)
	for began := time.Now(); ; time.Sleep(2 * time.Millisecond) {
		var places, going, left int
		if err := b.st.Pool().QueryRow(context.Background(), `SELECT count(*) FILTER (WHERE place), count(*) FILTER (WHERE begun AND ended_at IS NULL AND automation = 'own.inner'),
				count(*) FILTER (WHERE ended_at IS NULL) FROM automation_runs`).Scan(&places, &going, &left); err != nil {
			t.Fatal(err)
		}
		if places > store.Places || going > atOnce {
			t.Fatalf("%d places, %d of the inner one", places, going)
		}
		if left == 0 {
			break
		}
		if time.Since(began) > 30*time.Second {
			t.Fatalf("at-once %d: %d runs have not ended", atOnce, left)
		}
	}
	for _, id := range ids {
		if s := held(t, b.st, id).State; s.Ended != "done" || len(b.innerOf(id)) != 1 {
			t.Errorf("%s %s:\n%s", s.Ended, s.Reason, b.log(id))
		}
	}
	if n := b.svc.took(); fmt.Sprint(n) != "map[/a:1/1:20 /b:1/1:20]" {
		t.Errorf("done %v", n)
	}
	t.Logf("at-once %d: %d calls of the inner one at most", atOnce, most)
}

// Two automations that would wait for each other's turn, as each came to run the
// other: the check says so of the second, and where the first came later still no
// circle of runs is closed.
func TestNoCircleOfRuns(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	b.start(labStore(t, ""), nil)
	approved(t, b.st, "own.one", innerText("", runsStep("a", "own.two")))
	two := approved(t, b.st, "own.two", innerText("", runsStep("a", "own.one")))
	for range 5 {
		id := begin(t, b.st, two)
		if got := b.ends(id); got != "failed over-limit" || len(b.innerOf(id)) != 1 {
			t.Errorf("%s:\n%s", got, b.log(""))
		}
	}
	itself := approved(t, b.st, "own.itself", innerText("", runsStep("a", "own.itself")))
	id := begin(t, b.st, itself)
	if got := b.ends(id); got != "failed over-limit" || len(b.innerOf(id)) != 0 {
		t.Errorf("%s:\n%s", got, b.log(id))
	}
	// Both begin at once, in two portal-apis.
	one := Asked{Automation: "own.one", Version: 1, Declared: sampleDeclared, Start: "by-hand", By: "first"}
	if err := b.st.ReadAutomations(context.Background(), func(tx *store.AutomationTx) error {
		id, _, err := tx.StandingApproval("own.one")
		if err != nil {
			return err
		}
		v, err := tx.Version("own.one", 1)
		one.Approval, one.Code, one.Def = id, v.Code, parsed(t, v.Code)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		x, y := begin(t, b.st, one), begin(t, b.st, two)
		if gx, gy := b.ends(x), b.ends(y); !strings.Contains(gx+gy, "over-limit") {
			t.Errorf("%s, %s", gx, gy)
		}
	}
}

// In a frame each item has a run inside it, and one that fails takes nothing from
// the others but what the frame says.
func TestInnerRunsInAFrame(t *testing.T) {
	b := newLab(t)
	b.start(b.st, nil)
	b.svc.say = func(c Calling) Outcome {
		var given struct{ With M }
		var text string
		scan(t, b.st, &text, `SELECT body FROM automation_run_texts WHERE run = $1 AND part = 'request'`, c.Run)
		if err := json.Unmarshal([]byte(text), &given); err != nil {
			t.Error(err)
		}
		if given.With["i"] == "2" {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	approved(t, b.st, "own.inner", innerText("    takes:\n      - name: i\n        type: text\n", "  - id: a\n    kind: action\n    command: catalog do\n    with:\n      i: \"{start.i}\"\n", "runs:\n  at-once: 5\n"))
	outer := approved(t, b.st, "own.outer", flowText("  - id: a\n    kind: each\n    in: \"{setting.list}\"\n    at-once: 3\n    on-failure: go-on\n    first: x\n    steps:\n"+
		indented(runsStep("x", "own.inner", "with:", `  i: "{item}"`), "    ")+"    failed: z\n"+
		"  - id: z\n    kind: tell\n    show:\n      r: \"{a.done} {a.failed}\"\n"))
	outer.Settings = M{"list": []any{"1", "2", "3", "4", "5"}}
	id := begin(t, b.st, outer)
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s:\n%s", got, b.log(id))
	}
	if log := b.log(id); !strings.Contains(log, `"4 1"`) && !strings.Contains(log, `4 1`) {
		t.Error(log)
	}
	says := map[string]int{}
	for _, in := range b.innerOf(id) {
		says[in.State]++
	}
	if fmt.Sprint(says) != "map[done:4 failed:1]" {
		t.Error(says)
	}
	held(t, b.st, id)
}

// Whatever happens to the portal-api that has the outer or the inner run, at each
// point of its work: there is one inner run, every call is done once, and the
// outer log is that of the run nothing happened to.
func TestInnerEndedAnywhere(t *testing.T) {
	b := newLab(t)
	b.svc.lost = func(c Calling, sends int) bool { return c.Automation == "own.inner" && c.Call == 1 && sends%3 == 1 }
	approved(t, b.st, "own.inner", innerText("    takes:\n      - name: x\n        type: int\n",
		"  - id: a\n    kind: action\n    command: catalog do\n    with:\n      x: \"{start.x}\"\n    next: w\n  - id: w\n    kind: wait\n    for: 2m\n"))
	b.endedAnywhere(runsStep("a", "own.inner", "with:", `  x: "{setting.n}"`, "next: t")+
		"  - id: t\n    kind: tell\n    title: counted\n    show:\n      n: 2\n    next: u\n  - id: u\n    kind: action\n    command: catalog list\n    with:\n      is: \"{a.state}\"\n", 2)
	var outer, twice int
	scan(t, b.st, &outer, `SELECT count(*) FROM automation_runs WHERE outer_run = ''`)
	scan(t, b.st, &twice, `SELECT count(*) FROM (SELECT 1 FROM automation_runs WHERE outer_run <> '' GROUP BY outer_run HAVING count(*) <> 1) x`)
	if twice != 0 {
		t.Errorf("%d of %d outer runs have not one inner run", twice, outer)
	}
}
