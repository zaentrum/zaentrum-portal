package runner

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A step that asks the admins yes or no.

// asked is a flow that asks, and says which way it went.
func asked(more ...string) string {
	s := "  - id: a\n    kind: ask\n    title: go on\n    show:\n      n: seven\n    yes: y\n    no: z\n    late: l\n"
	for _, m := range more {
		s += "    " + m + "\n"
	}
	return flowText(s +
		"  - id: y\n    kind: tell\n    title: said yes\n    show:\n      by: \"{a.by}\"\n" +
		"  - id: z\n    kind: tell\n    title: said no\n    show:\n      by: \"{a.by}\"\n" +
		"  - id: l\n    kind: tell\n    title: said nothing\n    show:\n      n: x\n")
}

// asks waits until the run has that many questions open, and waits for one.
func (b *lab) asks(id string, open int) {
	b.t.Helper()
	b.is("it asks", `SELECT waits_for = 'person' AND NOT place
		AND (SELECT count(*) FROM automation_questions q WHERE q.run = r.id AND q.answer = '') = $2
		FROM automation_runs r WHERE r.id = $1`, id, open)
}

// answer says yes or no to the question of a run at a step, "" for the one there
// is, and answers what that met as a word.
func (b *lab) answer(id, step string, yes bool, by string) string {
	b.t.Helper()
	out, several, err := b.st.Answer(context.Background(), id, step, yes, by)
	switch {
	case err != nil:
		b.t.Fatal(err)
	case len(several) > 0:
		return "several " + strings.Join(several, " ")
	case out.Said:
		return "said"
	case out.Question != nil && (out.Question.Answer == "yes" || out.Question.Answer == "no"):
		return "answered " + out.Question.Answer + " " + out.Question.By
	case out.Ended:
		return "run-ended"
	}
	return "not-asked"
}

// shows is what the notice of a step of a run shows.
func (b *lab) shows(id, path string) string {
	b.t.Helper()
	var out string
	scan(b.t, b.st, &out, `SELECT shows FROM automation_notices WHERE run = $1 AND path = $2`, id, path)
	return out
}

func TestAQuestionIsAnsweredOnce(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", asked())
	l := b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.asks(id, 1)
	var shows, step, title string
	var lasts time.Duration
	scan(t, b.st, &shows, `SELECT shows FROM automation_questions WHERE run = $1`, id)
	scan(t, b.st, &step, `SELECT step FROM automation_questions WHERE run = $1`, id)
	scan(t, b.st, &title, `SELECT title FROM automation_questions WHERE run = $1`, id)
	scan(t, b.st, &lasts, `SELECT until - since FROM automation_questions WHERE run = $1`, id)
	if shows != `[{"name":"n","value":"seven"}]` || step != "go on" || title != "sample" || lasts != 30*24*time.Hour {
		t.Errorf("the question is %q %q %q for %s", title, step, shows, lasts)
	}
	for _, c := range []struct {
		step, want string
		yes        bool
		by         string
	}{
		{"b:1", "not-asked", true, "first"},
		{"", "said", true, "first"},
		{"", "said", true, "first"},
		{"a:1", "said", true, "first"},
		{"", "answered yes first", false, "first"},
		{"", "answered yes first", true, "second"},
	} {
		if got := b.answer(id, c.step, c.yes, c.by); got != c.want {
			t.Errorf("%q %v by %s: %s, want %s", c.step, c.yes, c.by, got, c.want)
		}
	}
	l.Heed()
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s: %s", got, b.log(id))
	}
	if got := b.shows(id, "y:1"); got != `[{"name":"by","value":"first"}]` {
		t.Errorf("the yes tells %s", got)
	}
	if log := b.log(id); strings.Count(log, "answered a:1") != 1 || !strings.Contains(log, "exit a:1 0 yes y") {
		t.Errorf("the log is\n%s", log)
	}
	var entry string
	scan(t, b.st, &entry, `SELECT entry FROM automation_run_log WHERE run = $1 AND kind = 'answered'`, id)
	if !strings.Contains(entry, `"by":"first"`) {
		t.Errorf("the log's entry doesn't say who answered: %s", entry)
	}
	// After its end the same answer is as the first time, another is not.
	if got := b.answer(id, "", true, "first"); got != "said" {
		t.Errorf("the same again: %s", got)
	}
	if got := b.answer(id, "", false, "second"); got != "answered yes first" {
		t.Errorf("another: %s", got)
	}
	held(t, b.st, id)

	id = begin(t, b.st, a)
	b.asks(id, 1)
	if got := b.answer(id, "", false, "second"); got != "said" {
		t.Errorf("no: %s", got)
	}
	l.Heed()
	if got := b.ends(id); got != "done" || b.shows(id, "z:1") != `[{"name":"by","value":"second"}]` {
		t.Errorf("%s: %s", got, b.log(id))
	}
}

func TestAQuestionNobodyAnswersIsLate(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", asked("limit: 1h"))
	l := b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.asks(id, 1)
	l.stop()
	b.later(2 * time.Hour)
	// Past its time, and not written yet: it is no question any more.
	if got := b.answer(id, "", true, "first"); got != "not-asked" {
		t.Errorf("past its time: %s", got)
	}
	b.start(b.st, nil)
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s: %s", got, b.log(id))
	}
	if log := b.log(id); !strings.Contains(log, "exit a:1 0 late no-answer l") || strings.Contains(log, "answered") {
		t.Errorf("the log is\n%s", log)
	}
	if got := b.answer(id, "", true, "first"); got != "run-ended" {
		t.Errorf("after the end: %s", got)
	}
	held(t, b.st, id)
}

// An answer that is taken in time, while the runner is about to write that
// there was none, counts: nothing of the late is written.
func TestAnAnswerComesBeforeTheLate(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", asked("limit: 1h"))
	var due, answered atomic.Bool
	var id string
	var said string
	b.start(b.st, func(point string) error {
		if point == "write" && due.Load() && !answered.Swap(true) {
			// Back into the question's time, as far as the answer goes.
			b.later(-2 * time.Hour)
			said = b.answer(id, "", true, "first")
			b.later(2 * time.Hour)
		}
		return nil
	})
	id = begin(t, b.st, a)
	b.asks(id, 1)
	due.Store(true)
	b.later(2 * time.Hour)
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s: %s", got, b.log(id))
	}
	if log := b.log(id); said != "said" || !strings.Contains(log, "answered a:1") || strings.Contains(log, "late no-answer") {
		t.Errorf("%s:\n%s", said, log)
	}
	held(t, b.st, id)
}

// Two portal-apis on one database: each answer is written once, and the run
// goes on once.
func TestTwoLoopsWriteAnAnswerOnce(t *testing.T) {
	b := newLab(t)
	first, second := b.start(b.st, nil), b.start(b.st, nil)
	var ids []string
	for _, name := range []string{"own.a", "own.b", "own.c", "own.d", "own.e", "own.f"} {
		id := begin(t, b.st, approved(t, b.st, name, asked()))
		b.asks(id, 1)
		ids = append(ids, id)
	}
	for _, id := range ids {
		if got := b.answer(id, "", true, "first"); got != "said" {
			t.Fatal(got)
		}
		first.Heed()
		second.Heed()
	}
	for _, id := range ids {
		if got := b.ends(id); got != "done" {
			t.Errorf("%s: %s", got, b.log(id))
		}
		if log := b.log(id); strings.Count(log, "answered a:1") != 1 || strings.Count(log, "step y:1") != 1 {
			t.Errorf("the log is\n%s", log)
		}
		held(t, b.st, id)
	}
}

// Whoever ends the step another way without having read the answer writes
// nothing, and the run is gone on with from its log, the answer first.
func TestNothingPassesOverAnAnswer(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	a := approved(t, b.st, "own.a", asked())
	l := b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.asks(id, 1)
	l.stop()
	if got := b.answer(id, "", true, "first"); got != "said" {
		t.Fatal(got)
	}
	hold, ok, err := b.st.TakeUp(ctx, "other", nil)
	if err != nil || !ok {
		t.Fatalf("not taken up: %v %v", ok, err)
	}
	run, err := Open(ctx, b.st, id, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	before := b.log(id)
	if err := run.Write(ctx, b.st, hold, []Entry{End("failed", refused, "")}); !errors.Is(err, store.ErrAnswered) {
		t.Errorf("an end over an answer: %v", err)
	}
	if got := b.log(id); got != before {
		t.Errorf("something was written:\n%s", got)
	}
	if err := b.st.LetRunsGo(ctx, []store.HeldRun{hold}, false); err != nil {
		t.Fatal(err)
	}
	b.start(b.st, nil)
	if got := b.ends(id); got != "done" || !strings.Contains(b.log(id), "answered a:1") {
		t.Errorf("%s: %s", got, b.log(id))
	}
	held(t, b.st, id)
}

func TestAnAnswerAndAStopCountAsTheyCame(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	a := approved(t, b.st, "own.a", asked())
	for _, answerFirst := range []bool{true, false} {
		l := b.start(b.st, nil)
		id := begin(t, b.st, a)
		b.asks(id, 1)
		l.stop()
		var first, second string
		if answerFirst {
			first = b.answer(id, "", true, "first")
		}
		if _, err := b.st.StopRun(ctx, id, "second"); err != nil {
			t.Fatal(err)
		}
		if !answerFirst {
			second = b.answer(id, "", true, "first")
		}
		b.later(2 * time.Minute)
		l = b.start(b.st, nil)
		if got := b.ends(id); got != "stopped by-admin" {
			t.Fatalf("%s: %s", got, b.log(id))
		}
		log := b.log(id)
		switch {
		case answerFirst && (first != "said" || !strings.Contains(log, "answered a:1") || !strings.Contains(log, "exit a:1 0 yes y")):
			t.Errorf("answer first: %s\n%s", first, log)
		case !answerFirst && (second != "run-ended" || strings.Contains(log, "answered")):
			t.Errorf("stop first: %s\n%s", second, log)
		}
		if strings.Contains(log, "step y:1") {
			t.Errorf("a step began after the stop:\n%s", log)
		}
		held(t, b.st, id)
		l.stop()
	}
}

// Where the switch ends every run at once, an answer that came is in the log all
// the same.
func TestAnAnswerIsInTheLogOfARunTheSwitchEnds(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", asked())
	l := b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.asks(id, 1)
	l.stop()
	if got := b.answer(id, "", false, "first"); got != "said" {
		t.Fatal(got)
	}
	if _, err := EndAll(context.Background(), b.st, "switched-off"); err != nil {
		t.Fatal(err)
	}
	if log := b.log(id); !strings.Contains(log, "answered a:1 0 no") {
		t.Errorf("the log is\n%s", log)
	}
	held(t, b.st, id)
}

// A run whose approval is withdrawn or whose automation is removed takes its
// question with it.
func TestAQuestionGoesWithItsApproval(t *testing.T) {
	b := newLab(t)
	l := b.start(b.st, nil)
	for _, c := range []struct{ name, reason, gone string }{
		{"own.a", "withdrawn", `UPDATE automation_approvals SET withdrawn_at = clock_timestamp(), withdrawn_by = 'first' WHERE name = $1`},
		{"own.b", "removed", `UPDATE automations SET removed_at = clock_timestamp() WHERE name = $1`},
	} {
		id := begin(t, b.st, approved(t, b.st, c.name, asked()))
		b.asks(id, 1)
		exec(t, b.st, c.gone, c.name)
		if got := b.answer(id, "", true, "first"); got != "run-ended" {
			t.Errorf("%s: an answer: %s", c.reason, got)
		}
		l.Heed()
		if got := b.ends(id); got != "stopped "+c.reason {
			t.Fatalf("%s: %s", got, b.log(id))
		}
		var kept int
		if scan(t, b.st, &kept, `SELECT count(*) FROM automation_questions WHERE run = $1`, id); kept != 0 {
			t.Errorf("%s: %d questions are kept", c.reason, kept)
		}
		held(t, b.st, id)
	}
}

// A restore ends the run with its question, and what was answered and is in no
// log yet is written first.
func TestARestoreWritesTheAnswerAndEndsTheQuestion(t *testing.T) {
	b := newLab(t)
	l := b.start(b.st, nil)
	said := begin(t, b.st, approved(t, b.st, "own.a", asked()))
	open := begin(t, b.st, approved(t, b.st, "own.b", asked()))
	b.asks(said, 1)
	b.asks(open, 1)
	l.stop()
	if got := b.answer(said, "", true, "first"); got != "said" {
		t.Fatal(got)
	}
	exec(t, b.st, `UPDATE automation_home SET database_oid = '1'`)
	if _, met, err := Meet(context.Background(), b.st); err != nil || !met {
		t.Fatalf("no restore: %v %v", met, err)
	}
	for _, id := range []string{said, open} {
		if got := b.ends(id); got != "stopped restored" {
			t.Errorf("%s: %s", got, b.log(id))
		}
		held(t, b.st, id)
	}
	if log := b.log(said); !strings.Contains(log, "answered a:1 0 yes") {
		t.Errorf("the answered one's log is\n%s", log)
	}
	if log := b.log(open); strings.Contains(log, "answered") {
		t.Errorf("the open one's log is\n%s", log)
	}
	var left int
	if scan(t, b.st, &left, `SELECT count(*) FROM automation_questions WHERE answer = ''`); left != 0 {
		t.Errorf("%d questions are still open", left)
	}
}

func TestAPausedQuestionMayBeAnswered(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", asked())
	l := b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.asks(id, 1)
	exec(t, b.st, `INSERT INTO automation_pauses (name, by_kind, by_name, paused_at) VALUES ('own.a', 'admin', 'first', clock_timestamp())`)
	l.Heed()
	b.is("it pauses", `SELECT state = 'paused' FROM automation_runs WHERE id = $1`, id)
	if got := b.answer(id, "", true, "first"); got != "said" {
		t.Errorf("while paused: %s", got)
	}
	// Nor does it go on where it is taken up afresh, as after an update.
	l.stop()
	b.later(2 * time.Minute)
	var looked atomic.Bool
	l = b.start(b.st, func(point string) error {
		if point == "look" {
			looked.Store(true)
		}
		return nil
	})
	for began := time.Now(); !looked.Load(); time.Sleep(2 * time.Millisecond) {
		if time.Since(began) > 30*time.Second {
			t.Fatal("the paused run was not taken up")
		}
	}
	time.Sleep(200 * time.Millisecond) // for what it would write after its look
	if log := b.log(id); strings.Contains(log, "answered") || strings.Contains(log, "resumed") {
		t.Errorf("a paused run went on:\n%s", log)
	}
	exec(t, b.st, `DELETE FROM automation_pauses WHERE name = 'own.a'`)
	l.Heed()
	if got := b.ends(id); got != "done" || b.shows(id, "y:1") == "" {
		t.Errorf("%s: %s", got, b.log(id))
	}
	held(t, b.st, id)
}

func TestQuestionsSideBySide(t *testing.T) {
	b := newLab(t)
	ask := func(id string) string {
		return "  - id: " + id + "\n    kind: ask\n    show:\n      n: x\n"
	}
	a := approved(t, b.st, "own.a", flowText("  - id: a\n    kind: parallel\n    branches:\n      - name: one\n        first: q\n        steps:\n"+
		deeper(ask("q"))+"      - name: two\n        first: r\n        steps:\n"+deeper(ask("r"))))
	l := b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.asks(id, 2)
	if got := b.answer(id, "", true, "first"); got != "several a:1/q:1 a:1/r:1" {
		t.Errorf("without a step: %s", got)
	}
	if got := b.answer(id, "a:1/r:1", false, "first"); got != "said" {
		t.Errorf("one: %s", got)
	}
	l.Heed()
	b.asks(id, 1)
	if got := b.answer(id, "", true, "second"); got != "several a:1/q:1" {
		t.Errorf("the one left, without a step: %s", got)
	}
	if got := b.answer(id, "a:1/q:1", true, "second"); got != "said" {
		t.Errorf("the one left: %s", got)
	}
	l.Heed()
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s: %s", got, b.log(id))
	}
	held(t, b.st, id)
}

// A run that another of its lines ends takes its open question with it.
func TestAQuestionGoesWithTheEndOfItsRun(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", flowText("  - id: a\n    kind: parallel\n    branches:\n      - name: one\n        first: q\n        steps:\n"+
		deeper("  - id: q\n    kind: ask\n    show:\n      n: x\n")+"      - name: two\n        first: w\n        steps:\n"+
		deeper("  - id: w\n    kind: wait\n    for: 1m\n    next: e\n  - id: e\n    kind: end\n    outcome: failed\n    reason: never\n")))
	b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.is("it asks", `SELECT EXISTS (SELECT 1 FROM automation_questions WHERE run = $1 AND answer = '')`, id)
	if got := b.ends(id); !strings.HasPrefix(got, "failed") {
		t.Fatalf("%s: %s", got, b.log(id))
	}
	var kept int
	if scan(t, b.st, &kept, `SELECT count(*) FROM automation_questions WHERE run = $1`, id); kept != 0 {
		t.Errorf("%d questions are kept", kept)
	}
	held(t, b.st, id)
}

func TestOpenQuestionsAreThoseThatMayBeAnswered(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	a := approved(t, b.st, "own.a", asked())
	short := approved(t, b.st, "own.b", asked("limit: 1h"))
	last := approved(t, b.st, "own.c", asked())
	l := b.start(b.st, nil)
	ids := []string{}
	for _, of := range []Asked{a, short, last} {
		id := begin(t, b.st, of)
		b.asks(id, 1)
		ids = append(ids, id)
	}
	open := func() string {
		all, total, err := b.st.OpenQuestions(ctx, 2)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, q := range all {
			out = append(out, q.Automation+" "+q.Run)
		}
		return strings.Join(out, ", ") + " of " + written(total)
	}
	if got, want := open(), "own.a "+ids[0]+", own.b "+ids[1]+" of 3"; got != want {
		t.Errorf("open: %s, want %s", got, want)
	}
	l.stop()
	b.later(2 * time.Hour)
	if got, want := open(), "own.a "+ids[0]+", own.c "+ids[2]+" of 2"; got != want {
		t.Errorf("one past its time: %s, want %s", got, want)
	}
	if _, err := b.st.StopRun(ctx, ids[0], "first"); err != nil {
		t.Fatal(err)
	}
	if got, want := open(), "own.c "+ids[2]+" of 1"; got != want {
		t.Errorf("one stopped: %s, want %s", got, want)
	}
}
