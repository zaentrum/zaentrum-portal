package runner

import (
	"context"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// What runs with many items cost. It is measured and said, and only where
// PORTAL_MEASURE is set: the numbers are a machine's.
func TestMeasureFrames(t *testing.T) {
	if os.Getenv("PORTAL_MEASURE") == "" {
		t.Skip("PORTAL_MEASURE is not set")
	}
	const choice = "  - id: a\n    kind: each\n    in: \"{start.list}\"\n    at-once: 20\n    gives: \"{x.n}\"\n    first: c\n    steps:\n" +
		"      - id: c\n        kind: choose\n        value: \"{item}\"\n        cases:\n          - name: none\n            is: [0]\n            next: e\n        otherwise: x\n" +
		"      - id: e\n        kind: end\n" +
		"      - id: x\n        kind: action\n        command: catalog do\n        with:\n          x: \"{item}\"\n"
	// watch answers the most memory the process had of the system while fn ran,
	// in MiB.
	watch := func(fn func()) int64 {
		runtime.GC()
		var most atomic.Int64
		done, seen := make(chan struct{}), make(chan struct{})
		go func() {
			defer close(seen)
			for {
				var m runtime.MemStats
				runtime.ReadMemStats(&m)
				most.Store(max(most.Load(), int64(m.Sys-m.HeapReleased)>>20))
				select {
				case <-done:
					return
				case <-time.After(5 * time.Millisecond):
				}
			}
		}()
		fn()
		close(done)
		<-seen
		return most.Load()
	}
	ended := func(t *testing.T, b *lab, ids ...string) {
		t.Helper()
		for _, id := range ids {
			for {
				run, _, _, err := b.st.AutomationRun(context.Background(), id)
				if err != nil {
					t.Fatal(err)
				}
				if run.EndedAt != nil {
					if run.State != "done" {
						t.Errorf("%s %s", run.State, run.Reason)
					}
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
		}
	}

	t.Run("10,000 items", func(t *testing.T) {
		b := newLab(t)
		a := approved(t, b.st, "own.a", flowText(choice))
		a.Input = listed(mostItems)
		at := usual
		id := ""
		began := time.Now()
		most := watch(func() {
			l := b.startAt(at, b.st, nil)
			id = begin(t, b.st, a)
			l.Wake()
			ended(t, b, id)
			l.stop()
		})
		took := time.Since(began)
		var entries, log, texts, tables int64
		scan(t, b.st, &entries, `SELECT count(*) FROM automation_run_log`)
		scan(t, b.st, &log, `SELECT sum(length(entry)) >> 10 FROM automation_run_log`)
		scan(t, b.st, &texts, `SELECT sum(size)::bigint >> 10 FROM automation_run_texts`)
		scan(t, b.st, &tables, `SELECT (pg_total_relation_size('automation_run_log') + pg_total_relation_size('automation_run_texts')) >> 20`)
		t.Logf("%s, %d entries of %d KiB, texts of %d KiB, %d MiB in the database, the process had %d MiB", took, entries, log, texts, tables, most)

		// Near its end: the log up to the last items.
		exec(t, b.st, `ALTER TABLE automation_run_log DISABLE TRIGGER USER`)
		exec(t, b.st, `ALTER TABLE automation_run_texts DISABLE TRIGGER USER`)
		exec(t, b.st, `DELETE FROM automation_run_texts WHERE number > $1`, entries-100)
		exec(t, b.st, `DELETE FROM automation_run_log WHERE number > $1`, entries-100)
		runtime.GC()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		began = time.Now()
		r, err := Open(context.Background(), b.st, id, time.UTC)
		took = time.Since(began)
		if err != nil {
			t.Fatal(err)
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		t.Logf("taken up at entry %d, with %d items over, in %s; %d KiB kept", r.State.Last, r.State.Cur.Frame.Done, took, (int64(after.HeapAlloc)-int64(before.HeapAlloc))>>10)
		runtime.KeepAlive(r)
	})
	for _, c := range []struct {
		name             string
		runs, size, most int
	}{{"ten runs of 20 calls that answer 250 KiB", 10, 250 << 10, 10}, {"one run of 20 calls that answer 8 MiB", 1, mostAnswer - 100, 1}} {
		t.Run(c.name, func(t *testing.T) {
			b := newLab(t)
			// The answer is made as a service's would be read: once for each call.
			b.svc.send = func(ctx context.Context, _ Calling) *Outcome {
				time.Sleep(20 * time.Millisecond)
				if c.size > Long {
					if err := TakeTurn(ctx); err != nil {
						t.Error(err)
					}
				}
				return &Outcome{Kind: Answered, Answer: `{"n":1,"x":"` + strings.Repeat("x", c.size-20) + `"}`}
			}
			a := approved(t, b.st, "own.a", flowText(choice, "runs:\n  at-once: 10\n"))
			a.Input = listed(20)
			began := time.Now()
			most := watch(func() {
				l := b.startAt(usual, b.st, nil)
				ids := []string{}
				for range c.runs {
					ids = append(ids, begin(t, b.st, a))
				}
				l.Wake()
				ended(t, b, ids...)
				l.stop()
			})
			t.Logf("%s, the process had %d MiB", time.Since(began), most)
			if most >= 110 {
				t.Errorf("%d MiB, want less than 110", most)
			}
		})
	}
}
