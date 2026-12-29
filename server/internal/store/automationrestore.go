package store

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
)

// ─── After a restore ─────────────────────────────────────────────────────────
//
// The numbers of migration 029 say whether the database is the one portal-api
// wrote to last. Where it is not, it was put back from a set: nothing old goes
// on. MeetRestore sees to that in one transaction; until it has, no run is
// begun, taken up, given a place or written to (each asks automation_at_home in
// its own transaction).

// ErrRestored is a run asked for in a database that was restored and that the
// restore was not dealt with yet.
var ErrRestored = errors.New("the database was restored, and the restore is not dealt with yet")

// homeLock is the advisory lock a restore is dealt with under: two portal-apis
// at once do it once.
const homeLock int64 = 0x7a61656e686f6d65 // "zaenhome"

// atHome is the question every transaction that begins or writes a run asks.
const atHome = `automation_at_home()`

// numbers writes what the database is now.
const numbers = `INSERT INTO automation_home (database_oid, table_oid, system_id)
	SELECT (SELECT oid::text FROM pg_database WHERE datname = current_database()), 'automation_home'::regclass::oid::text, automation_server()
	ON CONFLICT (one) DO UPDATE SET database_oid = EXCLUDED.database_oid, table_oid = EXCLUDED.table_oid, system_id = EXCLUDED.system_id`

// Restored is what a look at the numbers came to.
type Restored struct {
	// Home are the numbers as they are written now: they change with a
	// restore, whoever met it, and with nothing else.
	Home   string
	Runs   []HeldRun // those a restore that was met ended
	Paused int       // the automations it paused
}

// written are the numbers as one text, "" where none are.
const written = `coalesce((SELECT database_oid || ' ' || table_oid || ' ' || system_id FROM automation_home), '')`

// AtHome says whether the database is the one the numbers are of.
func (t *AutomationTx) AtHome() (home bool, err error) {
	err = t.tx.QueryRow(t.ctx, `SELECT `+atHome).Scan(&home)
	return home, err
}

// MeetRestore looks at the numbers. Where they are the database's, or were
// never written in one that has neither an approval nor a run, met is false.
// Else it was a restore: every run that has not ended is stopped, restored, with
// entry as the end of its log; every automation has the restore's pause beside
// those it had; and the numbers are written anew; all in one transaction.
func (s *Store) MeetRestore(ctx context.Context, entry string) (out Restored, met bool, err error) {
	var home bool
	if err := s.pool.QueryRow(ctx, `SELECT `+atHome+`, `+written).Scan(&home, &out.Home); err != nil || home {
		return out, false, err
	}
	err = s.automationTx(ctx, aChange, func(tx pgx.Tx) error {
		out, met = Restored{}, false
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, homeLock); err != nil {
			return err
		}
		var before, used bool
		if err := tx.QueryRow(ctx, `SELECT `+atHome+`, EXISTS (SELECT 1 FROM automation_home),
			EXISTS (SELECT 1 FROM automation_approvals) OR EXISTS (SELECT 1 FROM automation_runs)`).Scan(&home, &before, &used); err != nil {
			return err
		}
		if home {
			// Another dealt with it.
			return tx.QueryRow(ctx, `SELECT `+written).Scan(&out.Home)
		}
		if before || used {
			met = true
			// The automations are held in the order of their names, as
			// every change of several takes them.
			if _, err := tx.Exec(ctx, `SELECT 1 FROM automations ORDER BY name FOR UPDATE`); err != nil {
				return err
			}
			runs, err := endRuns(ctx, tx, "restored", entry)
			if err != nil {
				return err
			}
			out.Runs = runs
			tag, err := tx.Exec(ctx, `INSERT INTO automation_pauses (name, by_kind, by_name, who, paused_at)
				SELECT name, 'restore', '', '', clock_timestamp() FROM automations ON CONFLICT DO NOTHING`)
			if err != nil {
				return err
			}
			out.Paused = int(tag.RowsAffected())
		}
		if _, err := tx.Exec(ctx, numbers); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT `+written).Scan(&out.Home)
	})
	if err != nil {
		return Restored{}, false, err
	}
	return out, met, nil
}

// RestorePaused are the names of the automations a restore's pause stands on,
// by name.
func (t *AutomationTx) RestorePaused() ([]string, error) {
	rows, err := t.tx.Query(t.ctx, `SELECT DISTINCT name FROM automation_pauses WHERE by_kind = 'restore' ORDER BY name`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ResumeRestored lifts the restore's pause on the automations of those names,
// and no other pause.
func (t *AutomationTx) ResumeRestored(names []string) error {
	_, err := t.tx.Exec(t.ctx, `DELETE FROM automation_pauses WHERE by_kind = 'restore' AND name = ANY($1)`, names)
	return err
}
