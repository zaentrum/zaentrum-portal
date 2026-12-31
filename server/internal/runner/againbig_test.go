package runner

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zaentrum/zaentrum-portal/server/internal/store"
)

// A run again takes the older one's texts in the database: none comes here, and
// while they are copied no other run waits. AGAIN_BIG is how many answers of 8
// MiB there are, 31 for as many as a run keeps.
func TestAgainWithLongTexts(t *testing.T) {
	n := 4
	if s := os.Getenv("AGAIN_BIG"); s != "" {
		n, _ = strconv.Atoi(s)
	}
	b := newLab(t)
	bytes := make([]byte, mostAnswer/4*3-64) // which no database makes shorter by much
	if _, err := rand.Read(bytes); err != nil {
		t.Fatal(err)
	}
	long := `{"n":"` + base64.StdEncoding.EncodeToString(bytes) + `"}`
	b.svc.say = func(c Calling) Outcome {
		switch {
		case c.Step == "last:1":
			return Outcome{Kind: Refused, Code: "not-now"}
		case c.Automation == "own.big":
			return Outcome{Kind: Answered, Answer: long}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	var steps strings.Builder
	step := "a"
	for i := range n {
		next := fmt.Sprintf("a%d", i+1)
		if i == n-1 {
			next = "last"
		}
		fmt.Fprintf(&steps, "  - id: %s\n    kind: action\n    command: catalog do\n    next: %s\n", step, next)
		step = next
	}
	steps.WriteString("  - id: last\n    kind: action\n    command: catalog do\n")
	l := b.start(b.st, nil)
	big := approved(t, b.st, "own.big", flowText(steps.String(), "runs:\n  at-once: 5\n"))
	small := approved(t, b.st, "own.small", flowText(oneAction))
	big.Settings, small.Settings = b.settings(), b.settings()
	id := begin(t, b.st, big)
	b.comes(id, "failed refused")
	l.stop()
	b.sets(func(s *services) { s.kept, s.requests = map[string]Outcome{}, map[string]string{} })

	var before, after runtime.MemStats
	var told, wrote time.Duration
	runtime.ReadMemStats(&before)
	began := time.Now()
	p := b.planned(id, "", false)
	told = time.Since(began)
	var next string
	if err := b.st.ChangeAutomations(context.Background(), func(tx *store.AutomationTx) (err error) {
		began = time.Now()
		if next, err = p.Write(tx, "second", nil); err != nil {
			return err
		}
		wrote = time.Since(began)
		runtime.ReadMemStats(&after)
		// It has all the locks now that it had during the copy. Runs of the same
		// automation and of another begin and end beside it, one is stopped, and the
		// automation is paused and goes on.
		b.svc.say = func(Calling) Outcome { return Outcome{Kind: Answered, Answer: `{"n":1}`} }
		l = b.start(b.st, nil)
		for _, a := range []Asked{big, small} {
			b.comes(begin(t, b.st, a), "done")
		}
		pauses(t, b.st, "own.big")
		stopped := func() string {
			exec(t, b.st, `DELETE FROM automation_pauses`)
			one := begin(t, b.st, small)
			if _, err := b.st.StopRun(context.Background(), one, "second"); err != nil {
				t.Fatal(err)
			}
			return one
		}()
		b.is("one is stopped", `SELECT ended_at IS NOT NULL FROM automation_runs WHERE id = $1`, stopped)
		return p.May(tx)
	}); err != nil {
		t.Fatal(err)
	}
	b.comes(next, "done")
	var size int64
	scan(t, b.st, &size, `SELECT sum(octet_length(body)) FROM automation_run_texts WHERE run = $1 AND part = 'answer' AND number < (SELECT min(number) FROM automation_run_log WHERE run = $1 AND kind = 'from')`, next)
	if size != int64(n*len(long)) {
		t.Errorf("%d bytes are kept, want %d", size, n*len(long))
	}
	took := after.TotalAlloc - before.TotalAlloc
	t.Logf("%d MiB kept: found in %s, written in %s, %d KiB of memory", size>>20, told.Round(time.Millisecond), wrote.Round(time.Millisecond), took>>10)
	if took > mostAnswer/2 {
		t.Errorf("%d bytes of memory were taken for it", took)
	}
}

// Inner runs that go on are copied one at a time: the other runs have the
// database meanwhile.
func TestAgainInsideLeavesTheDatabase(t *testing.T) {
	b := newLab(t)
	var good atomic.Bool
	b.svc.say = func(c Calling) Outcome {
		if !good.Load() && c.Automation == "own.inner" && c.Step == "b:1" {
			return Outcome{Kind: Refused, Code: "not-now"}
		}
		return Outcome{Kind: Answered, Answer: `{"n":1}`}
	}
	l := b.start(b.st, nil)
	approved(t, b.st, "own.inner", innerText("", innerSteps, "runs:\n  at-once: 5\n"))
	outer := approved(t, b.st, "own.outer", flowText(runsStep("a", "own.inner"), "runs:\n  at-once: 5\n"))
	small := approved(t, b.st, "own.small", flowText(oneAction))
	outer.Settings, small.Settings = b.settings(), b.settings()
	failed := []string{}
	for range 3 {
		id := begin(t, b.st, outer)
		b.comes(id, "failed refused")
		failed = append(failed, id)
	}
	good.Store(true)
	l.stop()
	again := []string{}
	for _, id := range failed {
		again = append(again, b.again(id, "", false))
	}

	// Whoever copies waits for these rows, as long as this has them.
	ctx := context.Background()
	tx, err := b.st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM automation_runs WHERE outer_run <> '' FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	l = b.start(b.st, nil)
	const copies = `SELECT count(*) = 1 FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%FOR SHARE%'`
	b.is("one copy waits", copies)
	b.is("all three are at the step", `SELECT count(*) = 3 FROM automation_runs r WHERE id = ANY($1) AND EXISTS (SELECT 1 FROM automation_run_log WHERE run = r.id AND kind = 'place')`, again)
	b.comes(begin(t, b.st, small), "done")
	b.looked(l)
	var one bool
	if scan(t, b.st, &one, copies); !one {
		t.Error("more than one copies")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range again {
		b.comes(id, "done")
	}
}
