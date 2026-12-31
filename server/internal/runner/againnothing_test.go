package runner

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// A call of which the plan said there is nothing to do (confirm.done) sends
// nothing and is answered null. No later run says that it may have been done.

// nothingToDo has the plan of b say so, and answers that and the rest.
func (b *lab) nothingToDo(refused ...string) {
	b.sets(func(s *services) {
		s.nothing = func(c Calling) bool { return c.Step == "b:1" }
		s.say = func(c Calling) Outcome {
			for _, step := range refused {
				if c.Step == step {
					return Outcome{Kind: Refused, Code: "not-now"}
				}
			}
			return Outcome{Kind: Answered, Answer: `{"n":1}`}
		}
	})
}

const nothingInB = `  - id: a
    kind: action
    command: catalog do
    next: b
  - id: b
    kind: action
    command: catalog do
    limit: 1m
    next: c
  - id: c
    kind: action
    command: catalog do
    next: w
  - id: w
    kind: wait
    for: 9d
    next: z
  - id: z
    kind: end
    outcome: done
`

// answeredNull holds the step b of a run to one call that was answered null.
func (b *lab) answeredNull(id, kind, key string) {
	b.t.Helper()
	var got string
	if scan(b.t, b.st, &got, `SELECT coalesce(string_agg(concat_ws(' ', l.kind, x.body), ', '), '') FROM automation_run_log l JOIN automation_run_texts x USING (run, number)
		WHERE l.run = $1 AND l.entry::json->>'path' = 'b:1' AND x.part = 'answer'`, id); got != kind+" null" {
		b.t.Errorf("b has %q, want one %s of null:\n%s", got, kind, b.log(id))
	}
	if scan(b.t, b.st, &got, `SELECT coalesce(string_agg(DISTINCT entry::json->>'key', ' '), '') FROM automation_run_log
		WHERE run = $1 AND entry::json->>'path' = 'b:1' AND entry::json->>'key' <> ''`, id); got != key {
		b.t.Errorf("b has the keys %q, want %q", got, key)
	}
}

// The step was answered: it is kept with that, whatever failed after it.
func TestAgainKeepsAStepWithNothingToDo(t *testing.T) {
	b := newLab(t)
	b.nothingToDo("c:1")
	b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(nothingInB)))
	b.comes(id, "failed refused")
	b.answeredNull(id, "answer", id+"/b:1/1")
	if p := b.planned(id, "", false); p.Path != "c:1" || len(p.Repeated) != 0 {
		t.Errorf("%+v", p)
	}
	if p := b.planned(id, "b", false); p.Path != "b:1" || len(p.Repeated) != 0 {
		t.Errorf("from b: %+v", p)
	}
	b.nothingToDo()
	one := b.again(id, "", false)
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, one)
	b.answeredNull(one, "kept", id+"/b:1/1")
	b.did("/a:1/1:1 /c:1/1:1")

	// A run again that does it anew and is stopped: what it did is told, and that
	// it did nothing in b is not.
	if _, err := b.st.StopRun(t.Context(), one, "second"); err != nil {
		t.Fatal(err)
	}
	b.is("it is stopped", `SELECT state = 'stopped' FROM automation_runs WHERE id = $1`, one)
	two := b.again(id, "b", false)
	b.is("it waits", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, two)
	if _, err := b.st.StopRun(t.Context(), two, "second"); err != nil {
		t.Fatal(err)
	}
	b.is("it is stopped", `SELECT state = 'stopped' FROM automation_runs WHERE id = $1`, two)
	told := []string{}
	for _, r := range b.planned(id, "", false).Repeated {
		told = append(told, r.Key)
	}
	if got := strings.Join(told, " "); got != one+"/c:1/1 "+two+"/c:1/1" {
		t.Errorf("told %q", got)
	}
}

// The runner gave the run up between the two entries. Nobody tells that the call
// may have been done, and it is answered null as it was to be, however long after.
func TestAgainAtACallWithNothingToDo(t *testing.T) {
	for name, after := range map[string]time.Duration{"soon": 2 * time.Minute, "past the days a call is sent again": mostSending + time.Hour} {
		t.Run(name, func(t *testing.T) {
			b := newLab(t)
			b.nothingToDo()
			id := b.cutAtB(nothingInB)
			exec(t, b.st, `UPDATE automation_runs SET faults = $2 WHERE id = $1`, id, mostFaults)
			b.later(after)
			l := b.start(b.st, nil)
			b.comes(id, "failed runner-stopped")
			l.stop()
			p := b.planned(id, "", false)
			if p.Path != "b:1" || len(p.Repeated) != 0 {
				t.Errorf("%+v", p)
			}
			if p := b.planned(id, "a", false); len(p.Repeated) != 0 {
				t.Errorf("from a: %+v", p.Repeated)
			}
			one, err := b.presses(p)
			if err != nil {
				t.Fatal(err)
			}
			b.start(b.st, nil)
			b.is("it goes on", `SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1`, one)
			b.answeredNull(one, "answer", id+"/b:1/1")
			b.did("/a:1/1:1 /c:1/1:1")
			held(t, b.st, one)
		})
	}
}

// The run itself, when a portal-api is there again after a week, has the answer,
// though its limit is over.
func TestACallWithNothingToDoAfterAWeek(t *testing.T) {
	b := newLab(t)
	b.nothingToDo()
	id := b.cutAtB(nothingInB)
	b.later(mostSending + time.Hour)
	b.start(b.st, nil)
	b.is("it goes on or ends", `SELECT waits_for = 'clock' OR ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, id)
	var ended bool
	if scan(t, b.st, &ended, `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, id); ended {
		t.Errorf("it ended:\n%s", b.log(id))
	}
	b.answeredNull(id, "answer", id+"/b:1/1")
	b.did("/a:1/1:1 /c:1/1:1")
}

// cutAtB begins a run whose portal-api goes as it is to make the call of b, which
// is in the log.
func (b *lab) cutAtB(steps string) (id string) {
	b.t.Helper()
	l := b.start(b.st, func(point string) error {
		var n int
		if point != "send" {
			return nil
		}
		if err := b.st.Pool().QueryRow(b.t.Context(), `SELECT count(*) FROM automation_run_log WHERE kind = 'call'`).Scan(&n); err != nil || n < 2 {
			return err
		}
		return errors.New("gone")
	})
	id = begin(b.t, b.st, approved(b.t, b.st, "own.a", flowText(steps)))
	b.is("the call is in the log", `SELECT EXISTS (SELECT 1 FROM automation_run_log WHERE run = $1 AND kind = 'call' AND entry::json->>'path' = 'b:1')`, id)
	l.stop()
	return id
}
