package runner

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// Runs that facts start.

// byFacts is a flow that the starts of starts make, each a line of YAML, with
// one step that tells the fact's title.
func byFacts(starts ...string) string {
	return "flow: 1\ntitle: sample\n\nstarts:\n" + strings.Join(starts, "") + `
steps:
  - id: a
    kind: tell
    title: came
    show:
      title: "{start.title}"
`
}

func onFact(id, fact string, where ...string) string {
	s := fmt.Sprintf("  - id: %s\n    kind: fact\n    fact: %s\n    next: a\n", id, fact)
	if len(where) > 0 {
		s += "    where:\n      " + strings.Join(where, "\n      ") + "\n"
	}
	return s
}

const added = "catalog.title.added"

var events atomic.Int64

// fact is one as the reader writes it: about, run and body as given.
func fact(name, about, run, body string) store.Fact {
	n := events.Add(1)
	return store.Fact{Name: name, Event: fmt.Sprintf("e%d", n), Subject: about, Run: run, Body: body}
}

// publish writes facts as having happened now, by the database's clock.
func (b *lab) publish(facts ...store.Fact) {
	b.t.Helper()
	var now time.Time
	scan(b.t, b.st, &now, `SELECT clock_timestamp()`)
	for i := range facts {
		if facts[i].Occurred.IsZero() {
			facts[i].Occurred = now
		}
	}
	if _, err := b.st.AddFacts(context.Background(), facts); err != nil {
		b.t.Fatal(err)
	}
}

// dealt waits until every automation that starts by added titles stands behind
// those, or stands held.
func (b *lab) dealt() {
	b.t.Helper()
	b.is("every fact is dealt with", `SELECT NOT EXISTS (SELECT 1 FROM automation_facts f, automation_fact_places p
		WHERE f.name = $1 AND f.number > p.number AND NOT p.held)`, added)
}

// outcomes are the runs of an automation as one line: the event of each with its
// state, in the order they were begun.
func (b *lab) outcomes(name string) string {
	b.t.Helper()
	var out string
	scan(b.t, b.st, &out, `SELECT coalesce(string_agg(trim(fact_event || ' ' || state || ' ' || reason), ', ' ORDER BY number), '')
		FROM automation_runs WHERE automation = $1`, name)
	return out
}

// runsAre waits until as many runs of the automation as want names are there,
// all ended, and holds them to it.
func (b *lab) runsAre(name, want string) {
	b.t.Helper()
	n := 0
	if want != "" {
		n = strings.Count(want, ",") + 1
	}
	b.is(name+" has ended all", `SELECT count(*) >= $2 AND count(*) = count(ended_at) FROM automation_runs WHERE automation = $1`, name, n)
	if got := b.outcomes(name); got != want {
		b.t.Errorf("%s ran %q, want %q", name, got, want)
	}
}

// doneOf is what ran says where the runs of these facts are done.
func doneOf(facts []store.Fact, at ...int) string {
	out := []string{}
	for _, i := range at {
		out = append(out, facts[i].Event+" done")
	}
	return strings.Join(out, ", ")
}

func TestAFactStartsOneRun(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.a", byFacts(onFact("some", added, `kind: "film"`), onFact("any", added)))
	approved(t, b.st, "own.b", byFacts(onFact("some", added, `kind: "film"`)))
	b.start(b.st, nil)
	b.start(b.st, nil)
	f := []store.Fact{
		fact(added, "item:1", "", `{"title":"one","kind":"film"}`),
		fact(added, "item:2", "", `{"title":"two","kind":"episode"}`),
		fact("catalog.title.changed", "item:3", "", `{"title":"three","kind":"film"}`),
	}
	b.publish(f...)
	b.publish(f...)
	b.dealt()
	b.runsAre("own.a", doneOf(f, 0, 1))
	b.runsAre("own.b", doneOf(f, 0))
	var out string
	scan(t, b.st, &out, `SELECT string_agg(r.start || ' ' || r.about || ' ' || ((t.body)::json->>'title'), ', ' ORDER BY r.number)
		FROM automation_runs r JOIN automation_run_texts t ON t.run = r.id AND t.number = 1 AND t.part = 'input' WHERE automation = 'own.a'`)
	if out != "some item:1 one, any item:2 two" {
		t.Errorf("the runs are %s", out)
	}
	var entry string
	scan(t, b.st, &entry, `SELECT entry FROM automation_run_log WHERE number = 1 AND run = (SELECT id FROM automation_runs WHERE automation = 'own.b')`)
	if !strings.Contains(entry, `"fact":{"name":"catalog.title.added","eventId":"`+f[0].Event+`"`) {
		t.Errorf("the start entry is %s", entry)
	}
}

func TestWhatStartsNothing(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	// From before the approval, both as a number and as a time.
	old := fact(added, "item:1", "", `{"title":"old"}`)
	b.publish(old)
	approved(t, b.st, "own.a", byFacts(onFact("any", added)))
	late := fact(added, "item:2", "", `{"title":"late"}`)
	late.Occurred = time.Now().Add(-time.Hour)
	whole := fact(added, "item:3", "", `{"title":"whole seconds"}`)
	whole.Coarse = true
	var now time.Time
	scan(t, b.st, &now, `SELECT clock_timestamp()`)
	whole.Occurred = now.Truncate(time.Second)
	b.publish(late, whole)
	l := b.start(b.st, nil)
	b.dealt()
	want := []store.Fact{whole}
	b.runsAre("own.a", doneOf(want, 0))

	// While it is paused: what comes then, and what happened then and comes after.
	const pause = `INSERT INTO automation_pauses (name, by_kind, by_name, paused_at) VALUES ('own.a', 'admin', 'first', clock_timestamp())`
	exec(t, b.st, pause)
	during := fact(added, "item:4", "", `{"title":"during"}`)
	b.publish(during)
	b.later(time.Minute)
	held := fact(added, "item:5", "", `{"title":"happened during"}`)
	scan(t, b.st, &held.Occurred, `SELECT clock_timestamp()`)
	b.later(time.Minute)
	exec(t, b.st, `DELETE FROM automation_pauses WHERE name = 'own.a'`)
	after := fact(added, "item:6", "", `{"title":"after"}`)
	b.publish(held, after)
	b.dealt()
	b.runsAre("own.a", doneOf([]store.Fact{whole, after}, 0, 1))

	// While the runner is off: what comes then, and what happened then and comes
	// after.
	l.stop()
	if _, err := EndAll(ctx, b.st, "switched-off"); err != nil {
		t.Fatal(err)
	}
	off := fact(added, "item:7", "", `{"title":"off"}`)
	b.publish(off)
	missed := fact(added, "item:7", "", `{"title":"happened while off"}`)
	scan(t, b.st, &missed.Occurred, `SELECT clock_timestamp()`)
	b.later(time.Minute)
	b.start(b.st, nil)
	b.is("the mark is taken", `SELECT NOT off FROM automation_fact_switch`)
	on := fact(added, "item:8", "", `{"title":"on"}`)
	b.publish(missed, on)
	b.dealt()
	b.runsAre("own.a", doneOf([]store.Fact{whole, after, on}, 0, 1, 2))

	// Older than the days facts are kept, as the runner comes to it.
	stale := fact(added, "item:9", "", `{"title":"stale"}`)
	exec(t, b.st, pause)
	exec(t, b.st, `DELETE FROM automation_pauses WHERE name = 'own.a'`)
	b.publish(stale)
	b.later(8 * 24 * time.Hour)
	b.dealt()
	b.runsAre("own.a", doneOf([]store.Fact{whole, after, on}, 0, 1, 2))
}

func TestCircleSubjectAndLimit(t *testing.T) {
	b := newLab(t)
	// own.a waits, so that its run about a title goes on.
	waiting := byFacts(onFact("any", added)) + "  - id: w\n    kind: wait\n    for: 1h\n"
	approved(t, b.st, "own.a", strings.Replace(waiting, "      title: \"{start.title}\"\n", "      title: \"{start.title}\"\n    next: w\n", 1))
	approved(t, b.st, "own.b", byFacts(onFact("any", added)))
	b.start(b.st, nil)
	first, second := fact(added, "item:1", "", `{"title":"x"}`), fact(added, "item:1", "", `{"title":"x"}`)
	b.publish(first)
	b.runsAre("own.b", doneOf([]store.Fact{first}, 0))
	b.publish(second)
	b.dealt()
	b.runsAre("own.b", doneOf([]store.Fact{first, second}, 0, 1))
	var n int
	if scan(t, b.st, &n, `SELECT count(*) FROM automation_runs WHERE automation = 'own.a'`); n != 1 {
		t.Errorf("own.a has %d runs about one title that goes on", n)
	}

	// A fact a run of own.b asked for starts nothing of own.b.
	var run string
	scan(t, b.st, &run, `SELECT id FROM automation_runs WHERE automation = 'own.b' LIMIT 1`)
	circle := fact(added, "item:2", run, `{"title":"x"}`)
	b.publish(circle)
	b.dealt()
	b.runsAre("own.b", doneOf([]store.Fact{first, second}, 0, 1))
	if scan(t, b.st, &n, `SELECT count(*) FROM automation_runs WHERE automation = 'own.a' AND fact_event = $1`, circle.Event); n != 1 {
		t.Errorf("own.a is not started by what a run of own.b asked for: %d", n)
	}

	// A title 20 times a day, what is about neither 100 times.
	for _, c := range []struct {
		about string
		most  int
	}{{"item:9", mostOfTitle}, {"", mostOfNeither}} {
		var before int
		scan(t, b.st, &before, `SELECT count(*) FROM automation_runs WHERE automation = 'own.b'`)
		var facts []store.Fact
		for range c.most + 3 {
			facts = append(facts, fact(added, c.about, "", `{"title":"x"}`))
		}
		// A title's facts come one after another: while a run about it goes on,
		// another starts none.
		const ended = `SELECT NOT EXISTS (SELECT 1 FROM automation_runs WHERE automation = 'own.b' AND ended_at IS NULL)`
		if c.about == "" {
			b.publish(facts...)
		} else {
			for _, f := range facts {
				b.publish(f)
				b.dealt()
				b.is("its run ended", ended)
			}
		}
		b.dealt()
		b.is("all ended", ended)
		var done, failed int
		scan(t, b.st, &done, `SELECT count(*) FROM automation_runs WHERE automation = 'own.b' AND about = $1 AND state = 'done'`, c.about)
		scan(t, b.st, &failed, `SELECT count(*) FROM automation_runs WHERE automation = 'own.b' AND about = $1 AND reason = 'over-limit'`, c.about)
		if done != c.most || failed != 1 {
			t.Errorf("about %q: %d done and %d over the limit, want %d and 1", c.about, done, failed, c.most)
		}
		// A day later it starts again.
		b.later(25 * time.Hour)
		again := fact(added, c.about, "", `{"title":"x"}`)
		b.publish(again)
		b.dealt()
		b.is("it starts again", `SELECT EXISTS (SELECT 1 FROM automation_runs WHERE automation = 'own.b' AND fact_event = $1 AND state = 'done')`,
			again.Event)
	}
}

func TestNoRoomAndPoison(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", byFacts(onFact("any", added)))
	exec(t, b.st, `INSERT INTO automation_run_flows (sum, code, declared) VALUES ('full', '', '')`)
	full := func() {
		exec(t, b.st, `INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, waits_for)
			SELECT 'full' || n, 'own.a', 1, $1, 'full', 0, 'any', clock_timestamp(), 1, 'waiting', 'place' FROM generate_series(1, $2) n`,
			a.Approval, mostNotBegun)
	}
	full()
	b.start(b.st, nil)
	first := fact(added, "item:1", "", `{"title":"x"}`)
	b.publish(first)
	b.is("it stands held", `SELECT held FROM automation_fact_places WHERE name = 'own.a'`)
	exec(t, b.st, `DELETE FROM automation_runs WHERE id LIKE 'full%'`)
	b.runsAre("own.a", doneOf([]store.Fact{first}, 0))

	// Held so long that facts grew too old: one failed run says so.
	full()
	two := []store.Fact{fact(added, "item:2", "", `{"title":"x"}`), fact(added, "item:3", "", `{"title":"x"}`)}
	b.publish(two...)
	b.is("it stands held", `SELECT held FROM automation_fact_places WHERE name = 'own.a'`)
	b.later(8 * 24 * time.Hour)
	var out string
	b.is("the lost ones are said", `SELECT count(*) = 2 FROM automation_runs WHERE automation = 'own.a' AND id NOT LIKE 'full%'`)
	exec(t, b.st, `DELETE FROM automation_runs WHERE id LIKE 'full%'`)
	b.dealt()
	scan(t, b.st, &out, `SELECT string_agg(state || ' ' || reason, ', ' ORDER BY number) FROM automation_runs WHERE automation = 'own.a'`)
	if out != "done , failed over-limit" {
		t.Errorf("the runs are %q", out)
	}
}

func TestAPoisonousFact(t *testing.T) {
	b := newLab(t)
	approved(t, b.st, "own.a", byFacts(onFact("any", added)))
	f := []store.Fact{fact(added, "item:1", "", `{"title":"a"}`), fact(added, "item:2", "", `{"title":"b"}`),
		fact(added, "item:3", "", `{"title":"c"}`)}
	b.publish(f...)
	var calls atomic.Int64
	b.start(b.st, func(point string) error {
		if point != "fact" {
			return nil
		}
		// The second fact, until it is given up: a look may come too soon after
		// another to count.
		var given bool
		if calls.Add(1) >= 2 {
			scan(t, b.st, &given, `SELECT EXISTS (SELECT 1 FROM automation_runs WHERE state = 'failed')`)
			if !given {
				return errors.New("no")
			}
		}
		return nil
	})
	b.dealt()
	b.runsAre("own.a", f[0].Event+" done, "+f[1].Event+" failed runner-stopped, "+f[2].Event+" done")
}
