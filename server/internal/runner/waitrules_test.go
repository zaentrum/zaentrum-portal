package runner

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The rules of the waits one by one: since when a fact counts, and what a look
// reads.

const doing = "  - id: %s\n    kind: action\n    command: catalog do\n    with:\n      x: 1\n    next: %s\n"

// A wait counts facts since the last action before it began, over what stands
// between and changes nothing, another wait too.
func TestSinceWhenAWaitCounts(t *testing.T) {
	b := newLab(t)
	during := store.Fact{}
	b.svc.say = func(c Calling) Outcome {
		if strings.HasPrefix(c.Step, "a:") {
			during = readyFact(1)
			b.publish(during)
		}
		return Outcome{Kind: Answered, Answer: `{"count":2}`}
	}
	choose := "  - id: c\n    kind: choose\n    value: \"{a.count}\"\n    cases:\n      - name: some\n        is: [2]\n        next: w\n"
	tell := "  - id: t\n    kind: tell\n    title: x\n    show:\n      n: x\n    next: w\n"
	b.start(b.st, nil)
	for _, c := range []struct{ name, flow string }{
		{"own.next", fmt.Sprintf(doing, "a", "w") + waitFor("w", "n: 1", "")},
		{"own.choose", fmt.Sprintf(doing, "a", "c") + choose + waitFor("w", "n: 1", "")},
		{"own.tell", fmt.Sprintf(doing, "a", "t") + tell + waitFor("w", "n: 1", "")},
		{"own.frame", fmt.Sprintf(doing, "a", "e") + "  - id: e\n    kind: each\n    in: \"{start.list}\"\n    first: w\n    steps:\n" + indent(waitFor("w", "n: 1", ""))},
		// The action behind the wait makes the frame a beginning for what stands
		// behind the frame, not for the wait in it.
		{"own.first", fmt.Sprintf(doing, "a", "e") + forEach("e", "w", "", waitFor("w", "n: 1", "d")+
			strings.Replace(fmt.Sprintf(doing, "d", "x"), "    next: x\n", "", 1))},
		{"own.inside", "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    first: d\n    next: w\n    steps:\n" +
			indent(strings.Replace(fmt.Sprintf(doing, "d", "w"), "    next: w\n", "", 1)) + waitFor("w", "n: 1", "")},
	} {
		a := approved(t, b.st, c.name, flowText(c.flow))
		a.Input = M{"list": []any{float64(1)}}
		id := begin(t, b.st, a)
		if got := b.ends(id); got != "done" || b.mets(id) != during.Event {
			t.Errorf("%s: %s, met by %q, want %q: %s", c.name, got, b.mets(id), during.Event, b.log(id))
		}
	}

	// A wait, a choice, a wait: the second counts since the run was made, as no
	// action came before, and takes none that met the first.
	id := begin(t, b.st, approved(t, b.st, "own.waits", flowText(waitFor("a", "n: 5", "c")+
		strings.NewReplacer("{a.count}", "{a.n}", "is: [2]", "is: [5]").Replace(choose)+waitFor("w", "n: [5, 6]", ""))))
	b.awaits(id, "a")
	six, five := readyFact(6), readyFact(5)
	b.publish(six)
	b.later(time.Second)
	b.publish(five)
	b.is("the first is met", `SELECT EXISTS (SELECT 1 FROM automation_run_log WHERE run = $1 AND kind = 'met')`, id)
	if got := b.ends(id); got != "done" || b.mets(id) != five.Event+" "+six.Event {
		t.Errorf("%s, met by %q, want %q: %s", got, b.mets(id), five.Event+" "+six.Event, b.log(id))
	}
}

// waitAny is a wait for any fact of a name.
func waitAny(id, name, next string) string {
	s := fmt.Sprintf("  - id: %s\n    kind: wait\n    fact: %s\n    limit: 1h\n", id, name)
	if next != "" {
		s += "    next: " + next + "\n"
	}
	return s
}

// forEach does steps for each entry of the run's list.
func forEach(id, first, next, steps string) string {
	s := "  - id: " + id + "\n    kind: each\n    in: \"{start.list}\"\n    first: " + first + "\n"
	if next != "" {
		s += "    next: " + next + "\n"
	}
	return s + "    steps:\n" + indent(steps)
}

// One action brings two facts about and a wait for each stands behind it: both
// are met, whichever fact comes first and whatever waits between.
func TestTwoWaitsAreMetInEitherOrder(t *testing.T) {
	const clock = "  - id: w\n    kind: wait\n    for: 1s\n    next: v\n"
	for _, c := range []struct {
		name  string
		first string // the fact that happens first
		steps string
	}{
		{"in the order of the waits", ready, waitAny("w", ready, "v") + waitAny("v", added, "")},
		{"the second's first", added, waitAny("w", ready, "v") + waitAny("v", added, "")},
		{"a clock between", added, clock + waitAny("v", added, "")},
		{"one of them in a frame", added, forEach("w", "i", "v", waitAny("i", ready, "")) + waitAny("v", added, "")},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newLab(t)
			b.svc.say = func(Calling) Outcome {
				b.publish(fact(c.first, "", "", `{"n":1}`))
				b.later(time.Second)
				b.publish(fact(map[string]string{ready: added, added: ready}[c.first], "", "", `{"n":1}`))
				b.later(time.Second)
				return Outcome{Kind: Answered, Answer: `{"count":2}`}
			}
			a := approved(t, b.st, "own.a", flowText(fmt.Sprintf(doing, "a", "w")+c.steps))
			a.Input = M{"list": []any{float64(1)}}
			b.start(b.st, nil)
			id := begin(t, b.st, a)
			b.is("the last wait began", `SELECT EXISTS (SELECT 1 FROM automation_run_log WHERE run = $1 AND kind = 'step' AND entry::json->>'path' = 'v:1')
				OR (SELECT waits_for = 'clock' FROM automation_runs WHERE id = $1)`, id)
			if strings.HasPrefix(c.steps, clock) {
				b.later(2 * time.Second)
			}
			b.hasNothingToDo(id)
			// A wait that misses its fact is late then.
			b.later(2 * time.Hour)
			if got := b.ends(id); got != "done" {
				t.Errorf("%s: %s", got, b.log(id))
			}
		})
	}
}

// hasNothingToDo waits until the run ended, or its last wait has looked at every
// fact there is: a wait that is met is met by the next look.
func (b *lab) hasNothingToDo(id string) {
	b.t.Helper()
	var last, same int
	for began := time.Now(); same < 25 && time.Since(began) < 20*time.Second; time.Sleep(20 * time.Millisecond) {
		var n int
		var ended bool
		scan(b.t, b.st, &ended, `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, id)
		scan(b.t, b.st, &n, `SELECT last_entry FROM automation_runs WHERE id = $1`, id)
		if ended {
			return
		}
		if same++; n != last {
			last, same = n, 0
		}
	}
}

// An action in a frame may bring a fact about as well: a wait behind the frame
// counts since the frame began, and no fact from before it.
func TestAFrameWithAnActionIsABeginning(t *testing.T) {
	b := newLab(t)
	act := strings.Replace(fmt.Sprintf(doing, "d", "x"), "    next: x\n", "", 1)
	branches := "  - id: e\n    kind: parallel\n    next: w\n    branches:\n      - name: one\n        first: i\n        steps:\n" +
		deeper(forEach("i", "d", "", act))
	b.start(b.st, nil)
	for name, frame := range map[string]string{"own.each": forEach("e", "d", "w", act), "own.inner": branches} {
		a := approved(t, b.st, name, flowText(waitFor("a", "n: 5", "e")+frame+waitFor("w", "n: 1", "")))
		a.Input = M{"list": []any{float64(1)}}
		id := begin(t, b.st, a)
		b.awaits(id, "a")
		before, five := readyFact(1), readyFact(5)
		b.publish(before)
		b.later(time.Second)
		b.publish(five)
		b.is("the wait behind the frame began", `SELECT EXISTS (SELECT 1 FROM automation_run_log WHERE run = $1 AND kind = 'step'
			AND entry::json->>'path' = 'w:1')`, id)
		b.later(time.Second)
		after := readyFact(1)
		b.publish(after)
		if got := b.ends(id); got != "done" || b.mets(id) != five.Event+" "+after.Event {
			t.Errorf("%s: %s, met by %q, want %q, not %s of before the action: %s", name, got, b.mets(id), five.Event+" "+after.Event, before.Event, b.log(id))
		}
	}
}

// A fact meets one wait of a line, also where one of them is in a frame, and in
// a later round it is none from before the same wait began the last time.
func TestAFactThatMetAWaitInAFrameIsUsed(t *testing.T) {
	tell := "  - id: t\n    kind: tell\n    title: x\n    show:\n      n: x\n    next: a\n"
	inner := func(id, next string) string { return forEach(id, id+"i", next, waitFor(id+"i", "", "")) }
	branches := "  - id: a\n    kind: parallel\n    next: v\n    branches:\n      - name: one\n        first: p\n        steps:\n" +
		deeper(inner("p", "")) + "      - name: two\n        first: q\n        steps:\n" + deeper(waitFor("q", "", ""))
	for _, c := range []struct {
		name, steps string
		mets        int // of the first fact: one for each line side by side
		last        string
	}{
		{"a wait behind a frame", inner("a", "v") + waitFor("v", "", ""), 1, "v:1"},
		{"a wait behind frames in frames", branches + waitFor("v", "", ""), 2, "v:1"},
		{"the frame once more", inner("a", "t") + tell, 1, "a:2[1]/ai:1"},
		{"a wait once more", waitFor("a", "", "t") + tell, 1, "a:2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newLab(t)
			a := approved(t, b.st, "own.a", flowText(c.steps))
			a.Input = M{"list": []any{float64(1)}}
			b.start(b.st, nil)
			id := begin(t, b.st, a)
			b.is("it waits", `SELECT count(*) = $2 FROM automation_run_log WHERE run = $1 AND kind = 'await'`, id, c.mets)
			one, two := readyFact(1), readyFact(2)
			b.publish(one)
			b.is("the next one waits", `SELECT EXISTS (SELECT 1 FROM automation_run_log WHERE run = $1 AND kind = 'await' AND entry::json->>'path' = $2)`, id, c.last)
			b.publish(two)
			b.is("it is met", `SELECT count(*) > $2 FROM automation_run_log WHERE run = $1 AND kind = 'met'`, id, c.mets)
			b.hasNothingToDo(id)
			if got, want := b.mets(id), strings.Repeat(one.Event+" ", c.mets)+two.Event; got != want {
				t.Errorf("met by %q, want %q: %s", got, want, b.log(id))
			}
		})
	}
}

// Two facts are there before the first round ends: the second is from before the
// wait began this time only where that is so by the clock, in a frame too.
func TestAFactFromBeforeTheSameWaitBeganLast(t *testing.T) {
	tell := "  - id: t\n    kind: tell\n    title: x\n    show:\n      n: x\n    next: a\n"
	for name, c := range map[string]struct{ steps, second, third string }{
		"on the line": {waitFor("a", "n: 1", "t") + tell, "a:2", "a:3"},
		"in a frame":  {forEach("a", "i", "t", waitFor("i", "n: 1", "")) + tell, "a:2[1]/i:1", "a:3[1]/i:1"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newLab(t)
			a := approved(t, b.st, "own.a", flowText(c.steps))
			a.Input = M{"list": []any{float64(1)}}
			b.start(b.st, nil)
			waits := func(path string) {
				t.Helper()
				b.is(path+" waits", `SELECT EXISTS (SELECT 1 FROM automation_run_log WHERE kind = 'await' AND entry::json->>'path' = $1)`, path)
			}
			id := begin(t, b.st, a)
			b.is("it waits", `SELECT waits_for = 'fact' FROM automation_runs WHERE id = $1`, id)
			var began time.Time
			scan(t, b.st, &began, `SELECT clock_timestamp()`)
			b.later(time.Minute)
			one := readyFact(1)
			b.publish(one)
			waits(c.second)
			b.later(time.Minute)
			two := readyFact(1)
			b.publish(two)
			waits(c.third)
			// It is told now, and happened as the first round waited.
			old := readyFact(1)
			old.Occurred = began
			b.publish(old)
			b.hasNothingToDo(id)
			if got := b.mets(id); got != one.Event+" "+two.Event {
				t.Errorf("met by %q, want %q and %q, not %s", got, one.Event, two.Event, old.Event)
			}
		})
	}
}

// A second fact from before the action of this round is of the round before.
func TestAFactFromBeforeThisRoundsAction(t *testing.T) {
	b := newLab(t)
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(waitFor("a", "", "d")+fmt.Sprintf(doing, "d", "a"))))
	b.awaits(id, "a")
	l.stop() // both are there before it looks
	one, two := readyFact(1), readyFact(2)
	b.publish(one, two)
	b.later(2 * time.Minute)
	b.start(b.st, nil)
	b.is("the second round waits", `SELECT step = 'a:2' AND waits_for = 'fact' FROM automation_runs WHERE id = $1`, id)
	three := readyFact(3)
	b.publish(three)
	b.is("the third round waits", `SELECT step = 'a:3' AND waits_for = 'fact' FROM automation_runs WHERE id = $1`, id)
	if got := b.mets(id); got != one.Event+" "+three.Event {
		t.Errorf("met by %q, want %q and %q", got, one.Event, three.Event)
	}
}

// More facts than one read brings: the one behind them is found. A wait is late
// as soon as its time is over.
func TestAWaitBehindManyFactsAndItsEnd(t *testing.T) {
	b := newLab(t)
	l := b.start(b.st, nil)
	a := approved(t, b.st, "own.a", flowText(waitFor("a", "n: 1", "", "limit: 1h")))
	id := begin(t, b.st, a)
	b.awaits(id, "a")
	l.stop()
	facts := []store.Fact{}
	for range 1200 {
		facts = append(facts, readyFact(0))
	}
	hit := readyFact(1)
	b.publish(append(facts, hit)...)
	b.later(2 * time.Minute)
	b.start(b.st, nil)
	if got := b.ends(id); got != "done" || b.mets(id) != hit.Event {
		t.Errorf("%s, met by %q, want %q", got, b.mets(id), hit.Event)
	}
	id = begin(t, b.st, a)
	b.awaits(id, "a")
	b.later(time.Hour + time.Second)
	b.is("it is late", `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, id)
	if got := b.ends(id); got != "failed no-answer" {
		t.Errorf("%s: %s", got, b.log(id))
	}
}

// A list of where with a value that isn't there fails before it waits.
func TestAListOfWhereWithAValueThatIsNotThere(t *testing.T) {
	b := newLab(t)
	a := approved(t, b.st, "own.a", flowText(waitFor("a", "n: \"{start.list}\"", "")))
	a.Input = M{"list": []any{float64(1), nil}}
	b.start(b.st, nil)
	id := begin(t, b.st, a)
	b.is("it ends", `SELECT ended_at IS NOT NULL OR waits_for = 'fact' FROM automation_runs WHERE id = $1`, id)
	var state string
	scan(t, b.st, &state, `SELECT state || ' ' || reason FROM automation_runs WHERE id = $1`, id)
	if state != "failed value-missing" {
		t.Errorf("%s: %s", state, b.log(id))
	}
}

// What a run keeps is bounded: a fact past that fails its wait.
func TestAFactPastWhatARunKeeps(t *testing.T) {
	b := newLab(t)
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(waitFor("a", "n: 1", ""))))
	b.awaits(id, "a")
	l.stop()
	r, err := Open(context.Background(), b.st, id, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	f := store.StoredFact{Number: 1, Fact: readyFact(1)}
	for _, c := range []struct {
		left int64
		want string
	}{{int64(len(f.Body)), kindMet}, {int64(len(f.Body)) - 1, answerTooLarge}} {
		r.State.Kept = mostKept - c.left
		entries, err := r.metBy(r.State.line(""), f, nil)
		if err != nil || entries[0].Kind != c.want && entries[0].Reason != c.want {
			t.Errorf("with %d bytes left: %+v %v, want %s", c.left, entries, err, c.want)
		}
	}
}

// A stop is seen between two pages of a look, not at its end.
func TestAStopIsSeenBetweenTwoPages(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(waitFor("a", "n: 1", ""))))
	b.awaits(id, "a")
	l.stop()
	facts := []store.Fact{}
	for range 3000 {
		facts = append(facts, readyFact(0))
	}
	b.publish(facts...)
	b.later(2 * time.Minute)
	var pages atomic.Int64
	loops := make(chan *Loop, 1)
	r := b.start(b.st, func(point string) error {
		if point != "page" || pages.Add(1) > 1 {
			return nil
		}
		l := <-loops
		if _, err := b.st.StopRun(ctx, id, "first"); err != nil {
			t.Error(err)
		}
		l.Heed()
		for began := time.Now(); time.Since(began) < 20*time.Second; time.Sleep(time.Millisecond) {
			l.mu.Lock()
			said := false
			for h := range l.runs {
				said = said || h.heeds.Load()
			}
			l.mu.Unlock()
			if said {
				return nil
			}
		}
		t.Error("nobody said so to the run")
		return nil
	})
	loops <- r.Loop
	b.is("it is stopped", `SELECT state = 'stopped' FROM automation_runs WHERE id = $1`, id)
	if n := pages.Load(); n != 1 {
		t.Errorf("%d pages were read on after it was stopped", n-1)
	}
	// One that is not stopped goes on where it was, with all of them once.
	pages.Store(0)
	r.stop()
	id = begin(t, b.st, approved(t, b.st, "own.b", flowText(waitFor("a", "n: 1", ""))))
	r = b.start(b.st, nil)
	b.awaits(id, "a")
	r.stop()
	b.publish(facts[0])
	hit := readyFact(1)
	for i := range facts {
		facts[i] = readyFact(0)
	}
	b.publish(append(facts, hit)...)
	b.later(2 * time.Minute)
	var looks atomic.Int64
	r = b.start(b.st, func(point string) error {
		if point == "look" {
			looks.Add(1)
		}
		if point == "page" {
			pages.Add(1)
			l := <-loops
			l.mu.Lock()
			for h := range l.runs {
				h.heeds.Store(true)
			}
			l.mu.Unlock()
			loops <- l
		}
		return nil
	})
	loops <- r.Loop
	if got := b.ends(id); got != "done" || b.mets(id) != hit.Event {
		t.Errorf("%s, met by %q, want %q", got, b.mets(id), hit.Event)
	}
	if n := pages.Load(); n < 5 || n > 8 {
		t.Errorf("3001 facts in %d pages", n)
	}
	// All that may have been said is looked at between them, not the end alone.
	if n := looks.Load(); n < pages.Load() {
		t.Errorf("%d looks at what was said between %d pages", n, pages.Load())
	}
}

// One run at a time reads a page of facts: while one does, the others wait for
// their turn, a run that waits for none goes on, and the process can stop.
func TestOneRunAtATimeReadsAPage(t *testing.T) {
	b := newLab(t)
	ids := []string{}
	for n := range 5 {
		ids = append(ids, begin(t, b.st, approved(t, b.st, fmt.Sprintf("own.w%d", n), flowText(waitFor("a", "n: 1", "")))))
	}
	l := b.start(b.st, nil)
	for _, id := range ids {
		b.awaits(id, "a")
	}
	l.stop()
	b.publish(readyFact(0), readyFact(1))
	b.later(2 * time.Minute)
	var reading atomic.Int64
	held := make(chan struct{})
	l = b.start(b.st, func(point string) error {
		if point == "reads" {
			reading.Add(1)
			<-held
		}
		return nil
	})
	b.is("all are taken up", `SELECT count(*) = 5 FROM automation_runs WHERE held_by = $1`, l.by)
	quick := begin(t, b.st, approved(t, b.st, "own.quick", flowText("  - id: a\n    kind: tell\n    title: x\n    show:\n      n: x\n")))
	l.Wake()
	if got := b.ends(quick); got != "done" {
		t.Errorf("a run that waits for no fact: %s", got)
	}
	if n := reading.Load(); n != 1 {
		t.Errorf("%d runs read a page at once", n)
	}
	time.AfterFunc(50*time.Millisecond, func() { close(held) })
	l.stop()
	if n := reading.Load(); n != 1 {
		t.Errorf("%d pages were read though the process stops", n)
	}
	b.later(2 * time.Minute)
	b.start(b.st, nil)
	for _, id := range ids {
		if got := b.ends(id); got != "done" {
			t.Errorf("%s: %s", id, got)
		}
	}
}

// A run that is stopped while others read their pages reads none as its turn
// comes. One that nothing was said about reads, though it is told to look.
func TestAStopIsSeenBeforeAPage(t *testing.T) {
	b := newLab(t)
	ids := []string{}
	for n := range 3 {
		ids = append(ids, begin(t, b.st, approved(t, b.st, fmt.Sprintf("own.w%d", n), flowText(waitFor("a", "n: 1", "")))))
	}
	l := b.start(b.st, nil)
	for _, id := range ids {
		b.awaits(id, "a")
	}
	l.stop()
	b.publish(readyFact(0))
	b.later(2 * time.Minute)
	var reads atomic.Int64
	held := make(chan struct{})
	l = b.start(b.st, func(point string) error {
		if point == "reads" && reads.Add(1) == 1 {
			<-held
		}
		return nil
	})
	b.is("all are taken up", `SELECT count(*) = 3 FROM automation_runs WHERE held_by = $1`, l.by)
	for began := time.Now(); reads.Load() == 0 && time.Since(began) < 20*time.Second; time.Sleep(time.Millisecond) {
	}
	for _, id := range ids {
		if _, err := b.st.StopRun(context.Background(), id, "first"); err != nil {
			t.Fatal(err)
		}
	}
	heeded := func() (n int) {
		l.mu.Lock()
		defer l.mu.Unlock()
		for h := range l.runs {
			if h.heeds.Load() {
				n++
			}
		}
		return n
	}
	l.Heed()
	for began := time.Now(); heeded() < 3 && time.Since(began) < 20*time.Second; time.Sleep(time.Millisecond) {
	}
	close(held)
	b.is("all are stopped", `SELECT count(*) = 3 FROM automation_runs WHERE state = 'stopped'`)
	if n := reads.Load(); n != 1 {
		t.Errorf("%d pages were read by runs that were stopped", n-1)
	}
	l.stop()

	id := begin(t, b.st, approved(t, b.st, "own.on", flowText(waitFor("a", "n: 1", ""))))
	r, err := Open(context.Background(), b.st, id, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	h := &holding{run: r}
	scan(t, b.st, &h.Hold, `SELECT hold FROM automation_runs WHERE id = $1`, id)
	h.ID = id
	h.heeds.Store(true)
	read := false
	if on, err := b.dealer(context.Background()).page(h, func(context.Context) error { read = true; return nil }); err != nil || !on || !read {
		t.Errorf("a run that goes on and is told to look: read %v, %v, %v", read, on, err)
	}
}

// What the lines of a run wait for is read in one statement, however many they
// are, and a page of facts reads what it brings, not all that are kept.
func TestALookReadsNoMoreThanItNeeds(t *testing.T) {
	b := newLab(t)
	ctx := context.Background()
	const lines = 15
	code := "  - id: a\n    kind: parallel\n    branches:\n"
	for n := range lines {
		code += fmt.Sprintf("      - name: b%[1]d\n        first: w%[1]d\n        steps:\n", n) + deeper(waitFor(fmt.Sprintf("w%d", n), fmt.Sprintf("n: %d", n+1), ""))
	}
	l := b.start(b.st, nil)
	id := begin(t, b.st, approved(t, b.st, "own.a", flowText(code)))
	b.is("all wait", `SELECT count(*) = $2 FROM automation_run_log WHERE run = $1 AND kind = 'step' AND entry::json->>'path' LIKE '%w%'`, id, lines)
	b.awaits(id, "")
	l.stop()

	d := b.dealer(ctx)
	r, err := Open(ctx, b.st, id, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	h := &holding{HeldRun: store.HeldRun{ID: id}, run: r}
	begins := []lookAt{}
	for _, line := range r.State.Lines {
		if line.Cur.Step != "" && strings.HasPrefix(line.Cur.Step, "w") {
			begins = append(begins, lookAt{line: line, lane: &lane{}})
		}
	}
	if len(begins) != lines {
		t.Fatalf("%d lines wait", len(begins))
	}
	before := b.st.Pool().Stat().AcquireCount()
	if err := d.waitsOf(h, begins); err != nil {
		t.Fatal(err)
	}
	if n := b.st.Pool().Stat().AcquireCount() - before; n != 1 {
		t.Errorf("what %d lines wait for is read in %d statements", lines, n)
	}

	const facts = 20_000
	exec(t, b.st, `INSERT INTO automation_facts (number, name, event, occurred_at, came_at, body, keep_from)
		SELECT nextval('automation_fact_numbers'), $1, 'many' || n, clock_timestamp(), clock_timestamp(), '{"n":0}', clock_timestamp()
		FROM generate_series(1, $2::int) n`, ready, facts)
	exec(t, b.st, `ANALYZE automation_facts`)
	// The database's own count of the rows it read, over the one connection of a
	// store, so that each is told of before the next is asked for.
	one, err := store.New(ctx, labDSN(t, "")+"&pool_max_conns=1", "", "")
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	walked := func() (n int64) {
		exec(t, one, `SELECT pg_stat_force_next_flush()`)
		scan(t, one, &n, `SELECT sum(coalesce(idx_tup_fetch, 0) + seq_tup_read) + (SELECT sum(idx_tup_read) FROM pg_stat_user_indexes
			WHERE relname = 'automation_facts') FROM pg_stat_user_tables WHERE relname = 'automation_facts'`)
		return n
	}
	was := walked()
	if got, _, err := one.WaitedFacts(ctx, []string{ready}, 0, nil, rigTime); err != nil || len(got) != 500 {
		t.Fatalf("%d facts: %v", len(got), err)
	}
	if n := walked() - was; n < 500 || n > facts/4 {
		t.Errorf("a page of 500 facts read %d rows of %d", n, facts)
	}
}
