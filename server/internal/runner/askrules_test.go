package runner

import (
	"context"
	"testing"
	"time"
)

// The rules of an answer one by one: which question it is for, and what counts
// where it meets a stop, an end or a fault.

func askStep(id, yes string) string {
	return "  - id: " + id + "\n    kind: ask\n    show:\n      n: x\n    yes: " + yes + "\n"
}

// asksNow waits until the run asks at that path.
func (b *lab) asksNow(id, path string) {
	b.t.Helper()
	b.is("it asks at "+path, `SELECT EXISTS (SELECT 1 FROM automation_questions WHERE run = $1 AND path = $2 AND answer = '')`, id, path)
}

// An answer that is sent again without its step does not meet the next question,
// and none does without its step once there was more than one.
func TestAnAnswerSentAgainMeetsNoOtherQuestion(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", flowText(askStep("a", "b")+askStep("b", "c")+"  - id: c\n    kind: wait\n    for: 1h\n"))
	l := b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.asks(id, 1)
	if got := b.answer(id, "", true, "first"); got != "said" {
		t.Fatal(got)
	}
	l.Heed()
	b.asksNow(id, "b:1")
	for _, c := range []struct{ step, want string }{
		{"", "several b:1"}, {"a:1", "said"}, {"b:1", "said"}, {"", "several a:1 b:1"},
	} {
		if got := b.answer(id, c.step, true, "first"); got != c.want {
			t.Errorf("%q: %s, want %s", c.step, got, c.want)
		}
	}
	if _, err := b.st.StopRun(context.Background(), id, "first"); err != nil {
		t.Fatal(err)
	}
	if got := b.answer(id, "", true, "first"); got != "run-ended" {
		t.Errorf("after its end: %s", got)
	}

	// One nobody answered in time is one it has asked too.
	id = begin(t, b.st, approved(t, b.st, "own.b", flowText(askStep("a", "b")+"    limit: 1h\n    late: b\n"+askStep("b", "c")+
		"  - id: c\n    kind: tell\n    title: x\n    show:\n      n: x\n")))
	b.asks(id, 1)
	b.later(2 * time.Hour)
	b.asksNow(id, "b:1")
	var late bool
	if scan(t, b.st, &late, `SELECT answer = 'late' AND answered_at IS NOT NULL FROM automation_questions WHERE run = $1 AND path = 'a:1'`, id); !late {
		t.Error("the first question isn't kept as late")
	}
	if got := b.answer(id, "", true, "first"); got != "several b:1" {
		t.Errorf("behind a late one: %s", got)
	}
}

// What is written first counts: a stop that is committed while an answer waits
// for the run's row, and an answer that a stop waits for.
func TestAStopCommittedWhileAnAnswerWaits(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", asked()))
	b.asks(id, 1)
	l.stop()
	conn := b.outside()
	tx, err := conn.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO automation_run_stops (run, by_name, at) VALUES ($1, 'second', clock_timestamp())`, id); err != nil {
		t.Fatal(err)
	}
	said := make(chan string, 1)
	go func() { said <- b.answer(id, "", true, "first") }()
	b.waiting(b.outside(), 1)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if got := <-said; got != "run-ended" {
		t.Errorf("an answer after the stop: %s", got)
	}
}

// Where every run is ended at once, an answer that is being written is waited
// for and is in the log before the end, at times that never go back.
func TestTheEndOfAllWaitsForAnAnswer(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", asked()))
	b.asks(id, 1)
	l.stop()
	tx, err := b.outside().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{`SELECT 1 FROM automation_runs WHERE id = $1 FOR UPDATE`,
		`UPDATE automation_questions SET answer = 'yes', by_name = 'first', answered_at = clock_timestamp() WHERE run = $1`} {
		if _, err := tx.Exec(ctx, q, id); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() {
		_, err := EndAll(ctx, b.st, "switched-off")
		done <- err
	}()
	b.waiting(b.outside(), 1)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var kinds string
	if scan(t, b.st, &kinds, `SELECT string_agg(kind, ' ' ORDER BY number DESC) FROM (SELECT * FROM automation_run_log WHERE run = $1
		ORDER BY number DESC LIMIT 2) x`, id); kinds != "end answered" {
		t.Errorf("the log ends with %q: %s", kinds, b.log(id))
	}
	held(t, b.st, id)
}

const isInOrder = `SELECT bool_and(at >= before) FROM (SELECT at, lag(at, 1, at) OVER (ORDER BY number) AS before FROM automation_run_log WHERE run = $1) x`

// An answer that was given before the last entry of the log is written after it,
// at the time it is written.
func TestTheTimesOfALogNeverGoBack(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", asked()))
	b.asks(id, 1)
	l.stop()
	if got := b.answer(id, "", true, "first"); got != "said" {
		t.Fatal(got)
	}
	b.later(time.Hour)
	hold, ok, err := b.st.TakeUp(ctx, "other", nil)
	if err != nil || !ok {
		t.Fatalf("not taken up: %v %v", ok, err)
	}
	if err := held(t, b.st, id).Write(ctx, b.st, hold, []Entry{{Kind: kindPaused}}); err != nil {
		t.Fatal(err)
	}
	if _, err := EndAll(ctx, b.st, "switched-off"); err != nil {
		t.Fatal(err)
	}
	var order, said bool
	scan(t, b.st, &order, isInOrder, id)
	scan(t, b.st, &said, `SELECT t.body::jsonb->>'by' = 'first' AND (t.body::jsonb->>'at')::timestamptz = q.answered_at
		FROM automation_run_log e JOIN automation_run_texts t USING (run, number) JOIN automation_questions q USING (run) WHERE run = $1 AND e.kind = 'answered'`, id)
	if !order || !said {
		t.Errorf("in order %v, says when it was answered %v: %s", order, said, b.log(id))
	}
	held(t, b.st, id)
}

// A run the runner failed on again and again ends with what was answered in its
// log before the end.
func TestARunThatIsGivenUpKeepsItsAnswer(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", asked()))
	b.asks(id, 1)
	l.stop()
	if got := b.answer(id, "", true, "first"); got != "said" {
		t.Fatal(got)
	}
	hold, ok, err := b.st.TakeUp(ctx, "other", nil)
	if err != nil || !ok {
		t.Fatalf("not taken up: %v %v", ok, err)
	}
	if err := b.dealer(ctx).giveUp(&holding{HeldRun: hold}); err != nil {
		t.Fatal(err)
	}
	var out string
	scan(t, b.st, &out, `SELECT string_agg(kind, ' ' ORDER BY number) FROM automation_run_log WHERE run = $1 AND kind IN ('answered', 'exit', 'end')`, id)
	if got := b.ends(id); got != "failed runner-stopped" || out != "answered exit end" {
		t.Errorf("%s: %s", got, b.log(id))
	}
	held(t, b.st, id)
}

// A run that only asks is marked too: an older portal-api can't read its log.
func TestARunThatOnlyAsksIsMarked(t *testing.T) {
	b := newLab(t)
	for name, c := range map[string]struct {
		flow  string
		newer bool
	}{"own.asks": {asked(), true}, "own.tells": {flowText("  - id: a\n    kind: tell\n    title: x\n    show:\n      n: x\n"), false}} {
		id := begin(t, b.st, approved(t, b.st, name, c.flow))
		var newer bool
		if scan(t, b.st, &newer, `SELECT newer FROM automation_runs WHERE id = $1`, id); newer != c.newer {
			t.Errorf("%s is marked %v", name, newer)
		}
	}
}
