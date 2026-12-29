package store

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
)

// ─── What stopped ────────────────────────────────────────────────────────────
//
// What the sixth alert reads of the run log and the automations (package
// alerts, automations.go), in one picture of the tables. The index of migration
// 029 finds the failed runs.

// StoppedAutomation is one automation that has something to say.
type StoppedAutomation struct {
	// Title is the row's, Code the approved version's, whose title is read
	// from it.
	Title, Code                    string
	Removed, Approved, AdminPaused bool
	// The failed runs that no run begun after them has done since, and that
	// failed since its alert last ended.
	Failed                  int
	FirstRun, LastReason    string
	FirstBegan, FirstEnded  time.Time
	SilentRun               string
	SilentBegan             time.Time
	PausedBy, PausedByTitle string
	PausedByCode            string
	PausedAt                time.Time
	Done                    time.Time
}

// StoppedFacts is one look at what stopped.
type StoppedFacts struct {
	At time.Time // the database's time of the look
	// Home says that the database is the one the numbers are of, and Numbers
	// what they are (SameHome).
	Home    bool
	Numbers string
	All     map[string]*StoppedAutomation
}

// countOn counts the automations that are approved, there and not paused.
const countOn = `(SELECT count(DISTINCT a.name)::int FROM automations a
	JOIN automation_approvals p ON p.name = a.name AND p.withdrawn_at IS NULL
	WHERE a.removed_at IS NULL AND NOT EXISTS (SELECT 1 FROM automation_pauses z WHERE z.name = a.name))`

// AutomationsOn are how many automations are approved and go on.
func (s *Store) AutomationsOn(ctx context.Context) (on int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT `+countOn).Scan(&on)
	return on, err
}

// silentFor is how long a run that should go on may be written by nobody.
const silentFor = `interval '3 minutes'`

// Stopped reads what stopped: of every automation that has a failed run of the
// last kept, a run nobody writes, a pause by another, or one of the names in
// active. A failure counts where it ended after an admin last resumed the
// automation and after its standing approval, and after its alert last ended.
func (s *Store) Stopped(ctx context.Context, active []string, kept time.Duration) (out StoppedFacts, err error) {
	err = s.automationTx(ctx, onePicture, func(tx pgx.Tx) error {
		out = StoppedFacts{All: map[string]*StoppedAutomation{}}
		of := func(name string) *StoppedAutomation {
			a := out.All[name]
			if a == nil {
				a = &StoppedAutomation{}
				out.All[name] = a
			}
			return a
		}
		for _, name := range active {
			of(name)
		}
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp(), `+atHome+`, `+written).Scan(&out.At, &out.Home, &out.Numbers); err != nil {
			return err
		}
		var name, run, reason string
		var count int
		var began, ended time.Time
		// The margin: a failure written while the alert's end was decided is
		// not lost.
		rows, err := tx.Query(ctx, `
			SELECT f.automation, count(*)::int, (array_agg(f.id ORDER BY f.ended_at, f.number))[1],
				(array_agg(f.began_at ORDER BY f.ended_at, f.number))[1], min(f.ended_at),
				(array_agg(f.reason ORDER BY f.ended_at DESC, f.number DESC))[1]
			FROM automation_runs f
			LEFT JOIN automations a ON a.name = f.automation
			LEFT JOIN (SELECT name, max(approved_at) AS at FROM automation_approvals WHERE withdrawn_at IS NULL GROUP BY name) p
				ON p.name = f.automation
			LEFT JOIN (SELECT about, max((end_vals->>'through')::timestamptz) - interval '10 seconds' AS through
				FROM alerts WHERE kind = 'automation-stopped' AND ended_at IS NOT NULL GROUP BY about) e ON e.about = f.automation
			WHERE f.state = 'failed' AND NOT f.swept AND f.ended_at >= clock_timestamp() - make_interval(secs => $1)
				AND (e.through IS NULL OR f.ended_at > e.through)
				AND (a.resumed_last_at IS NULL OR f.ended_at > a.resumed_last_at)
				AND (p.at IS NULL OR f.ended_at > p.at)
				AND NOT EXISTS (SELECT 1 FROM automation_runs d WHERE d.automation = f.automation AND d.state = 'done' AND d.began_at > f.began_at)
			GROUP BY f.automation`, kept.Seconds())
		if err != nil {
			return err
		}
		if _, err := pgx.ForEachRow(rows, []any{&name, &count, &run, &began, &ended, &reason}, func() error {
			a := of(name)
			a.Failed, a.FirstRun, a.FirstBegan, a.FirstEnded, a.LastReason = count, run, began, ended, reason
			return nil
		}); err != nil {
			return err
		}
		// A run that has begun is held and told every 20 seconds, though it
		// waits or is paused; greatest passes over what is not there.
		rows, err = tx.Query(ctx, `SELECT DISTINCT ON (automation) automation, id, began_at FROM automation_runs
			WHERE ended_at IS NULL AND begun AND greatest(held_at, let_go, began_at) < clock_timestamp() - `+silentFor+`
			ORDER BY automation, number`)
		if err != nil {
			return err
		}
		if _, err := pgx.ForEachRow(rows, []any{&name, &run, &began}, func() error {
			a := of(name)
			a.SilentRun, a.SilentBegan = run, began
			return nil
		}); err != nil {
			return err
		}
		var kind, by string
		var at time.Time
		rows, err = tx.Query(ctx, `SELECT name, by_kind, by_name, paused_at FROM automation_pauses
			WHERE by_kind IN ('admin', 'automation') ORDER BY paused_at, by_name`)
		if err != nil {
			return err
		}
		admins := map[string]bool{}
		if _, err := pgx.ForEachRow(rows, []any{&name, &kind, &by, &at}, func() error {
			if kind == "admin" {
				admins[name] = true
			} else if a := of(name); a.PausedBy == "" {
				a.PausedBy, a.PausedAt = by, at
			}
			return nil
		}); err != nil {
			return err
		}
		names := slices.Sorted(maps.Keys(out.All))
		var others []string
		for _, n := range names {
			out.All[n].AdminPaused = admins[n]
			if by := out.All[n].PausedBy; by != "" {
				others = append(others, by)
			}
		}
		// What each is, and the code its title is read from.
		type row struct {
			title, code       string
			removed, approved bool
		}
		rows, err = tx.Query(ctx, `SELECT a.name, a.title, a.removed_at IS NOT NULL, p.number IS NOT NULL, coalesce(v.code, '')
			FROM automations a
			LEFT JOIN LATERAL (SELECT number FROM automation_approvals p WHERE p.name = a.name AND p.withdrawn_at IS NULL
				ORDER BY p.id DESC LIMIT 1) p ON true
			LEFT JOIN automation_versions v ON v.name = a.name AND v.number = coalesce(p.number, a.last_number)
			WHERE a.name = ANY($1)`, append(slices.Clone(names), others...))
		if err != nil {
			return err
		}
		found := map[string]row{}
		var r row
		if _, err := pgx.ForEachRow(rows, []any{&name, &r.title, &r.removed, &r.approved, &r.code}, func() error {
			found[name] = r
			return nil
		}); err != nil {
			return err
		}
		for _, n := range names {
			a := out.All[n]
			is, there := found[n]
			a.Title, a.Code, a.Removed, a.Approved = is.title, is.code, !there || is.removed, is.approved
			if a.PausedBy != "" {
				a.PausedByTitle, a.PausedByCode = found[a.PausedBy].title, found[a.PausedBy].code
			}
		}
		rows, err = tx.Query(ctx, `SELECT automation, max(began_at) FROM automation_runs WHERE state = 'done' AND automation = ANY($1)
			GROUP BY automation`, names)
		if err != nil {
			return err
		}
		_, err = pgx.ForEachRow(rows, []any{&name, &at}, func() error {
			out.All[name].Done = at
			return nil
		})
		return err
	})
	return out, err
}
