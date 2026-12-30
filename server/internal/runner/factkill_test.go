package runner

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// The kill test with facts: whatever happens to the portal-api between any two
// writes, one fact begins one run, its wait is met once, and the log is that of
// the run nothing happened to.

const factsFlow = `flow: 1
title: sample

starts:
  - id: go
    kind: fact
    fact: catalog.title.added
    next: a

steps:
  - id: a
    kind: action
    command: catalog do
    with:
      x: "{start.n}"
    next: w
  - id: w
    kind: wait
    fact: catalog.title.ready
    where:
      n: "{start.n}"
    late: lt
    next: t
  - id: t
    kind: tell
    title: ready
    show:
      n: "{w.n}"
  - id: lt
    kind: end
    outcome: failed
    reason: never
`

func TestFactsEndedAnywhere(t *testing.T) {
	endedAnywhere(t, factsFlow, func(b *lab, _, waits string, title int) bool {
		if waits != forFact {
			return false
		}
		b.publish(store.Fact{Name: "catalog.title.ready", Event: fmt.Sprintf("other%d", title), Body: `{"n":0}`},
			store.Fact{Name: "catalog.title.ready", Event: fmt.Sprintf("ready%d", title), Body: `{"n":7}`})
		return true
	})
}

// endedAnywhere carries a run of the flow, begun by an added title, through
// once for each step the portal-api can end, stand still or lose its database
// at. act does what the world does for a run that waits, and says whether it
// did: once for each thing a run waits for.
func endedAnywhere(t *testing.T, flow string, act func(b *lab, id, waits string, title int) bool) {
	t.Helper()
	b := newLab(t)
	b.svc.say = func(Calling) Outcome { return Outcome{Kind: Answered, Answer: `{}`} }
	approved(t, b.st, "own.a", flow)
	watched := []string{"deal", "fact", "dealt", "placed", "prepared", "write", "written", "send", "service", "sent"}
	ctx := context.Background()
	nth := 0

	// one publishes a title, has loops carry its run through, and answers the
	// run's log and what was done.
	var mu sync.Mutex
	carry := func(loop running, id *string, acted map[string]bool, title int) {
		t.Helper()
		if *id == "" {
			err := b.st.Pool().QueryRow(ctx, `SELECT id FROM automation_runs WHERE about = $1`, fmt.Sprintf("item:%d", title)).Scan(id)
			if err != nil {
				*id = ""
				return
			}
		}
		b.nudge(*id)
		var waits string
		scan(t, b.st, &waits, `SELECT waits_for FROM automation_runs WHERE id = $1`, *id)
		if !acted[waits] && act(b, *id, waits, title) {
			acted[waits] = true
		}
	}
	publish := func(title int) {
		t.Helper()
		b.publish(store.Fact{Name: added, Event: fmt.Sprintf("added%d", title), Subject: fmt.Sprintf("item:%d", title), Body: `{"n":7}`})
	}
	oneRun := func(what string, title int) {
		t.Helper()
		var n int
		if scan(t, b.st, &n, `SELECT count(*) FROM automation_runs WHERE about = $1`, fmt.Sprintf("item:%d", title)); n != 1 {
			t.Errorf("%s: %d runs", what, n)
		}
	}
	// done runs until the run of a title has ended.
	done := func(what string, loop running, title int, id *string, acted map[string]bool) {
		t.Helper()
		for began := time.Now(); ; time.Sleep(2 * time.Millisecond) {
			carry(loop, id, acted, title)
			if *id != "" {
				var ended bool
				if scan(t, b.st, &ended, `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, *id); ended {
					return
				}
			}
			if time.Since(began) > 45*time.Second {
				t.Fatalf("%s: no end: %s", what, b.log(*id))
			}
			b.later(100 * time.Millisecond)
		}
	}

	points := []string{}
	l := b.start(b.st, func(point string) error {
		mu.Lock()
		defer mu.Unlock()
		if slices.Contains(watched, point) {
			points = append(points, point)
		}
		return nil
	})
	title := 1
	publish(title)
	id := ""
	done("nothing happened", l, title, &id, map[string]bool{})
	l.stop()
	// When an admin answered differs from run to run.
	when := regexp.MustCompile(`"at":"[^"]*"`)
	alike := func(id string) string { return when.ReplaceAllString(b.log(id), `"at":""`) }
	want := alike(id)
	if got := b.ends(id); got != "done" {
		t.Fatalf("%s:\n%s", got, want)
	}
	t.Logf("%d points, the log is\n%s", len(points), want)
	db := newProxy(t)

	count := map[string]int{}
	all, missed := 0, 0
	for _, point := range points {
		nth = count[point]
		count[point]++
		if count[point] > 3 {
			continue // the dealer's points come again and again
		}
		for _, mode := range []string{"killed", "stands still", "lost", "away"} {
			if mode == "lost" && (point == "service" || point == "sent" || point == "send" || point == "prepared" || point == "deal" || point == "fact") {
				continue // not a write
			}
			title++
			all++
			what := fmt.Sprintf("%s at %s %d", mode, point, nth)
			through := b.st
			if mode == "away" {
				through = db.store
			}
			seen, there, release := 0, make(chan struct{}), make(chan struct{})
			var dead atomic.Bool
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
			t.Cleanup(free)
			publish(title)
			id, acted := "", map[string]bool{}
			came := false
			for began := time.Now(); !came; {
				select {
				case <-there:
					came = true
				case <-time.After(2 * time.Millisecond):
					carry(one, &id, acted, title)
					if time.Since(began) > 10*time.Second {
						came, missed = true, missed+1
					}
				}
			}
			var two running
			switch mode {
			case "killed", "stands still":
				b.later(2 * time.Minute)
				two = b.start(b.st, nil)
			case "lost":
				b.later(61 * time.Second)
			case "away":
				b.later(3 * time.Minute)
				db.set(true)
			}
			done(what, one, title, &id, acted)
			dead.Store(false)
			free()
			one.stop()
			if two.stop != nil {
				two.stop()
			}
			if got := alike(id); got != want {
				t.Errorf("%s:\n%s\nwant\n%s", what, got, want)
			}
			oneRun(what, title)
			held(t, b.st, id)
			if t.Failed() {
				return
			}
		}
	}
	t.Logf("%d of %d came to their point", all-missed, all)
	if missed > all/5 {
		t.Errorf("%d of %d never came to their point", missed, all)
	}
}
