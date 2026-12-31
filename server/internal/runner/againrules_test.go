package runner

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// What a run again is held to beside what it tells: its limits, the texts it
// takes, and what the older one was.

// failsAt has the calls of a step refused until good is set.
func (b *lab) failsAt(step string, answer string) (good *atomic.Bool) {
	good = &atomic.Bool{}
	b.svc.say = func(c Calling) Outcome {
		if !good.Load() && strings.HasSuffix(c.Step, step) {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		return Outcome{Kind: Answered, Answer: answer}
	}
	return good
}

// failed begins one run of those steps, which fails.
func (b *lab) failed(steps string) (a Asked, id string) {
	b.t.Helper()
	a = approved(b.t, b.st, "own.a", flowText(steps))
	a.Settings = b.settings()
	id = begin(b.t, b.st, a)
	b.comes(id, "failed refused")
	return a, id
}

// A text that keeping has cut is no answer to go on with, nor one that is gone.
func TestNoRunAgainWithACutText(t *testing.T) {
	b := newLab(t)
	b.failsAt("b:1", `{"n":1}`)
	b.start(b.st, nil)
	_, id := b.failed(threeActions)
	p := b.planned(id, "", false)
	for what, q := range map[string]string{
		"cut":  `UPDATE automation_run_texts SET cut = true WHERE run = $1 AND part = 'answer'`,
		"gone": `DELETE FROM automation_run_texts WHERE run = $1 AND part = 'answer'`,
	} {
		exec(t, b.st, q, id)
		if _, err := b.plans(id, "", false); b.refuses("log-gone", err).Code == "" {
			t.Error(what)
		}
		if _, err := b.presses(p); err == nil {
			t.Errorf("%s: it goes on as the look said", what)
		}
		// From the start nothing of it is needed.
		b.planned(id, "a", false)
	}
}

// The texts it takes are no more than a run keeps.
func TestNoRunAgainWithMoreThanARunKeeps(t *testing.T) {
	b := newLab(t)
	good := b.failsAt("c:1", `{"n":1}`)
	b.start(b.st, nil)
	_, id := b.failed(threeActions)
	const sizes = `UPDATE automation_run_texts SET size = $2 WHERE run = $1 AND part = 'answer'`
	exec(t, b.st, sizes, id, mostKept/2)
	_, err := b.plans(id, "", false)
	b.refuses(overLimit, err)
	b.planned(id, "b", false) // with one of the two
	exec(t, b.st, sizes, id, 7)
	good.Store(true)
	b.comes(b.again(id, "", false), "done")
}

// It waits among the others for its place, and where as many wait as may, none
// is added.
func TestNoRoomForARunAgain(t *testing.T) {
	b := newLab(t)
	good := b.failsAt("b:1", `{"n":1}`)
	b.start(b.st, nil)
	a, id := b.failed(threeActions)
	good.Store(true)
	p := b.planned(id, "", false)
	b.full(a)
	_, err := b.presses(p)
	b.refuses(overLimit, err)
	var n int
	if scan(t, b.st, &n, `SELECT count(*) FROM automation_runs WHERE again_of <> ''`); n != 0 {
		t.Errorf("%d are run again", n)
	}
	exec(t, b.st, `DELETE FROM automation_runs WHERE id = 'full1'`)
	next, err := b.presses(p)
	if err != nil {
		t.Fatal(err)
	}
	b.room()
	b.comes(next, "done")
}

// What the look told names the approval it goes on by: where the same version is
// approved anew meanwhile, it is another look.
func TestTheLookNamesTheApproval(t *testing.T) {
	b := newLab(t)
	b.failsAt("b:1", `{"n":1}`)
	b.start(b.st, nil)
	a, id := b.failed(threeActions)
	own, now := b.planned(id, "", false), b.planned(id, "", true)
	exec(t, b.st, `INSERT INTO automation_approvals (name, number, declared, declared_hash, approved_by, approved_at)
		SELECT name, number, declared, declared_hash, approved_by, clock_timestamp() FROM automation_approvals WHERE id = $1`, a.Approval)
	if p := b.planned(id, "", true); p.Version != now.Version || p.Approval == now.Approval || p.Told == now.Told {
		t.Errorf("version %d, approval %d and %d, told %v", p.Version, now.Approval, p.Approval, p.Told == now.Told)
	}
	if p := b.planned(id, "", false); p.Told != own.Told {
		t.Error("by its own version it is another look")
	}
}

// A run that a failure began fails: it starts none, and neither does its run
// again.
func TestARunAgainOfOneAFailureBegan(t *testing.T) {
	b := newLab(t)
	b.fails("own.fails", "own.some")
	l := b.start(b.st, nil)
	fails := approved(t, b.st, "own.fails", flowText(oneAction))
	approved(t, b.st, "own.some", byFailure("own.fails"))
	approved(t, b.st, "own.next", byFailure("own.some"))
	b.ends(begin(t, b.st, fails))
	b.settled("own.some", 1)
	var id string
	scan(t, b.st, &id, `SELECT id FROM automation_runs WHERE automation = 'own.some'`)
	next := b.again(id, "", false)
	b.comes(next, "failed refused")
	b.looked(l)
	if n, limited := b.begunBy("own.next"); n+limited != 0 {
		t.Errorf("it starts %d runs", n+limited)
	}
	b.is("it says so", `SELECT by_failure FROM automation_runs WHERE id = $1`, next)
}

// The limit of a step that goes on is counted from then: nothing of the older
// one's stays, however long ago that was.
func TestTheLimitOfARunAgain(t *testing.T) {
	b := newLab(t)
	b.list = []any{1}
	b.svc.lost = func(c Calling, _ int) bool { return c.Again == "" }
	l := b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText("  - id: a\n    kind: each\n    in: \"{setting.list}\"\n    first: x\n    steps:\n      - id: x\n        kind: action\n        command: catalog do\n        limit: 2h\n"))
	a.Settings = b.settings()
	id := begin(t, b.st, a)
	b.comes(id, "failed no-answer")
	b.later(2 * day)
	l.stop()
	next := b.again(id, "", false)
	var from string
	scan(t, b.st, &from, `SELECT entry FROM automation_run_log WHERE run = $1 AND kind = 'from'`, next)
	if strings.Contains(from, `"late"`) || strings.Count(from, `"limit":7200000000000`) != 1 {
		t.Errorf("it stands at %s", from)
	}
	b.start(b.st, nil)
	b.comes(next, "done")
	b.did("/a:1[1]/x:1/1:1")
}

// What a failed item added to the results is taken off as it goes on: together
// they are no more than they are.
func TestTheResultsOfARunAgain(t *testing.T) {
	b := newLab(t)
	b.list = []any{1}
	good := b.failsAt("y:1", `{"n":"`+strings.Repeat("n", mostAnswer*2/3)+`"}`)
	b.start(b.st, nil)
	_, id := b.failed("  - id: a\n    kind: each\n    in: \"{setting.list}\"\n    first: x\n    gives: \"{x.n}\"\n    steps:\n      - id: x\n        kind: action\n        command: catalog do\n        next: y\n      - id: y\n        kind: action\n        command: catalog do\n")
	good.Store(true)
	began := time.Now()
	b.comes(b.again(id, "", false), "done")
	t.Logf("in %s", time.Since(began).Round(time.Millisecond))
}
