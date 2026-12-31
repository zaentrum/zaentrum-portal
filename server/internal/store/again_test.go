package store

import (
	"context"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/zaentrum/zaentrum-portal/server/db"
)

// Whether another run took one's place, and what was made because of it, is
// found by indexes however many runs there are. AGAIN_RUNS is how many.
func TestRunsAgainAreFoundByIndexes(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	if err := st.Migrate(ctx, db.Migrations, "zaentrum-admin"); err != nil {
		t.Fatal(err)
	}
	n := 20000
	if s := os.Getenv("AGAIN_RUNS"); s != "" {
		n, _ = strconv.Atoi(s)
	}
	tx, err := st.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }() // nothing of it stays
	// Each tenth run has one inside it, that one failed, and both were run again.
	for _, q := range []string{
		`INSERT INTO automation_run_flows (sum, code, declared) VALUES ('again', '', '{}')`,
		`INSERT INTO automation_runs (id, automation, version, approval, flow, at_once, start, began_at, last_entry, state, ended_at, outer_run, outer_path, outer_try, again_of, again_outer, again_path)
			SELECT 'r' || n, 'own.a', 1, 1, 'again', 1, 'by-hand', now(), 1, CASE WHEN n % 10 = 3 THEN 'stopped' ELSE 'failed' END, now(),
				CASE WHEN n % 10 = 1 THEN 'r' || n - 1 ELSE '' END, CASE WHEN n % 10 = 1 THEN 'f:1' ELSE '' END, CASE WHEN n % 10 = 1 THEN 1 ELSE 0 END,
				CASE WHEN n % 10 IN (2, 3) THEN 'r' || n - n % 10 WHEN n % 10 = 4 THEN 'r' || n - 3 ELSE '' END,
				CASE WHEN n % 10 = 4 THEN 'r' || n - 4 ELSE '' END, CASE WHEN n % 10 = 4 THEN 'f:1' ELSE '' END
			FROM generate_series(1, ` + strconv.Itoa(n) + `) n`,
		`ANALYZE automation_runs`,
	} {
		if _, err := tx.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	read := regexp.MustCompile(`Scan .*automation_runs.*actual time=\S+ rows=(\d+)`)
	for what, q := range map[string]struct {
		text string
		args []any
	}{
		"the newer one":       {newerRun, []any{"r1011"}},
		"the one around":      {outerOf, []any{"r1011"}},
		"newer, by itself":    {newerRun, []any{"r1014"}},
		"around, by itself":   {outerOf, []any{"r1014"}},
		"what is below":       {below, []any{[]string{"r1010", "r2010"}, []string{"", "f:1"}}},
		"which was run again": {ranAgain, []any{"r1010"}},
		"the stopped ones":    {stoppedAgain, []any{"r1010"}},
	} {
		rows, err := tx.Query(ctx, `EXPLAIN (ANALYZE, COSTS off) `+q.text, append([]any{pgx.QueryExecModeExec}, q.args...)...)
		if err != nil {
			t.Fatal(what, err)
		}
		plan, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(what, err)
		}
		text := strings.Join(plan, "\n")
		for _, line := range plan {
			if m := read.FindStringSubmatch(line); m != nil && len(m[1]) > 2 || strings.Contains(line, "Seq Scan on automation_runs") {
				t.Errorf("%s goes through all runs: %s\n%s", what, line, text)
			}
		}
		t.Logf("%s, of %d runs:\n%s", what, n, text)
	}
}
