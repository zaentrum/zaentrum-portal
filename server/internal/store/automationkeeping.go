package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ─── Keeping the run log ─────────────────────────────────────────────────────
//
// Once an hour one portal-api goes through what is kept of the runs (section The
// run log). Each step is a piece of at most keepRows rows in a transaction of
// its own, on the one connection that holds the pass's lock: nothing is locked
// for longer than a piece takes, and no page waits for it.
//
//   - A long text, what a step was given, a request, a plan's answer or an
//     answer, is whole until its run ended, and 7 days more where it failed;
//     then keptOfText of it stay, with its size.
//   - A run goes so many days after its end, with all that is its own: it is
//     marked, then its entries go, then it. One that goes on never does: the
//     database refuses to mark it, and to lose an entry of a run not marked.
//     One that ran to its end stays while a failed one is kept that began
//     before it and ended after it: it is what says that the trouble is over.
//     One inside another stays until that one's log has how it ended.
//   - What tells of a run or of an hour goes past its own time.
//
// A step that fails leaves the others to do theirs: the next pass tries again.

// keepingLock is the advisory lock of a pass: one at a time.
const keepingLock int64 = 0x6b656570696e67 // "keeping"

const (
	keepRows = 1000
	// keepBytes is how much of texts, by their sizes, one piece cuts: a piece
	// of rows of 8 MiB each would take minutes. One row is cut whatever its
	// size.
	keepBytes  = 64 << 20
	keptOfText = 64 << 10
)

// KeptLog is what a pass did.
type KeptLog struct {
	Cut      int // long texts cut to what stays of them
	Runs     int // runs that went
	Entries  int // of their logs
	Notices  int
	Facts    int // facts past their days
	Pieces   int
	Longest  time.Duration // of a piece
	Duration time.Duration
}

// cutText is the statement that cuts the long texts of the runs that ended: at
// most keepRows rows and about keepBytes of them. The cut is at a sign's end.
const cutText = `
	WITH piece AS (
		SELECT t.run, t.number, t.part, t.size FROM automation_run_texts t JOIN automation_runs r ON r.id = t.run
		WHERE t.size > 65536 AND NOT t.cut AND r.ended_at IS NOT NULL
			AND (r.state <> 'failed' OR r.ended_at < clock_timestamp() - interval '7 days')
		LIMIT $1
	), bounded AS (
		SELECT run, number, part FROM (SELECT run, number, part, sum(size) OVER (ORDER BY run, number, part) - size AS before FROM piece) x
		WHERE before < $2
	)
	UPDATE automation_run_texts t SET cut = true, body = CASE WHEN octet_length(t.body) <= $3 THEN t.body ELSE (
		SELECT convert_from(substring(u.b FROM 1 FOR $3 - CASE
				WHEN get_byte(u.b, $3) & 192 <> 128 THEN 0
				WHEN get_byte(u.b, $3 - 1) & 192 <> 128 THEN 1
				WHEN get_byte(u.b, $3 - 2) & 192 <> 128 THEN 2
				ELSE 3 END), 'UTF8')
		FROM (SELECT convert_to(t.body, 'UTF8') AS b OFFSET 0) u) END
	FROM bounded b WHERE t.run = b.run AND t.number = b.number AND t.part = b.part`

// KeepingDue takes the pass that is due: true where none began for every, and
// then nobody else gets it for so long.
func (s *Store) KeepingDue(ctx context.Context, every time.Duration) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE automation_keeping SET at = clock_timestamp()
		WHERE at <= clock_timestamp() - make_interval(secs => $1)`, every.Seconds())
	return tag.RowsAffected() == 1, err
}

// KeepRunLog makes one pass; keptDays is how long runs are kept after their
// end. ran is false where another portal-api makes one now. What was done
// before an error stays done. losing says of an automation that stands held
// which of the facts after its place it loses.
func (s *Store) KeepRunLog(ctx context.Context, keptDays int, losing func(HeldPlace) func(StoredFact) bool) (done KeptLog, ran bool, err error) {
	began := time.Now()
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return done, false, err
	}
	defer conn.Release()
	if err := conn.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, keepingLock).Scan(&ran); err != nil || !ran {
		return done, false, err
	}
	defer unlockKeeping(conn)

	// pieces runs one statement, a piece at a time, until it finds nothing.
	pieces := func(count *int, q string, args ...any) error {
		for ctx.Err() == nil {
			n, took, err := piece(ctx, conn, q, args...)
			if err != nil {
				return err
			}
			if n == 0 {
				return nil
			}
			done.Pieces++
			done.Longest = max(done.Longest, took)
			if count != nil {
				*count += n
			}
		}
		return ctx.Err()
	}
	for _, step := range []func() error{
		func() error { return pieces(&done.Cut, cutText, keepRows, keepBytes, keptOfText) },
		func() error {
			return pieces(nil, `UPDATE automation_runs SET swept = true WHERE id IN (SELECT id FROM automation_runs r
				WHERE r.ended_at < clock_timestamp() - make_interval(days => $1) AND NOT r.swept
					AND NOT EXISTS (SELECT 1 FROM automation_runs o WHERE o.id = r.outer_run AND o.ended_at IS NULL AND NOT r.outer_knows)
					AND NOT (r.state = 'done' AND EXISTS (SELECT 1 FROM automation_runs f WHERE f.automation = r.automation
						AND f.state = 'failed' AND NOT f.swept AND f.began_at < r.began_at AND f.ended_at > r.ended_at))
				ORDER BY r.ended_at LIMIT $2 FOR UPDATE SKIP LOCKED)`, keptDays, keepRows)
		},
		func() error {
			return pieces(&done.Entries, `DELETE FROM automation_run_log WHERE (run, number) IN (
				SELECT l.run, l.number FROM automation_runs r JOIN automation_run_log l ON l.run = r.id WHERE r.swept LIMIT $1)`, keepRows)
		},
		func() error {
			return pieces(&done.Runs, `DELETE FROM automation_runs WHERE id IN (SELECT id FROM automation_runs r
				WHERE r.swept AND NOT EXISTS (SELECT 1 FROM automation_run_log l WHERE l.run = r.id) LIMIT $1)`, keepRows)
		},
		// What runs ran, where no run runs it any more.
		func() error {
			return pieces(nil, `DELETE FROM automation_run_flows WHERE sum IN (SELECT sum FROM automation_run_flows f
				WHERE NOT EXISTS (SELECT 1 FROM automation_runs r WHERE r.flow = f.sum) LIMIT $1 FOR UPDATE SKIP LOCKED)`, keepRows)
		},
		// The times of schedules that are as old, and whose run is gone.
		func() error {
			return pieces(nil, `DELETE FROM automation_times WHERE (automation, start, at) IN (SELECT automation, start, at
				FROM automation_times WHERE at < clock_timestamp() - make_interval(days => $1) AND run IS NULL LIMIT $2)`, keptDays, keepRows)
		},
		// The tests nobody carries out any more, and those whose day is over.
		func() error { _, _, err := piece(ctx, conn, endDeadTests, deadEnd); return err },
		func() error { return pieces(nil, clearTestLogs, keepRows) },
		func() error { return pieces(nil, clearTests, keepRows) },
		func() error {
			return pieces(&done.Notices, `DELETE FROM automation_notices WHERE id IN (SELECT id FROM automation_notices
				WHERE at < clock_timestamp() - interval '90 days' LIMIT $1)`, keepRows)
		},
		func() error {
			return pieces(nil, `DELETE FROM automation_told WHERE ctid IN (SELECT ctid FROM automation_told
				WHERE at <= clock_timestamp() - `+toldIn+` LIMIT $1)`, keepRows)
		},
		func() error {
			// Those that are old now go, and no other: an automation that stands
			// held is told what it loses of them, first.
			var old time.Time
			if err := conn.QueryRow(ctx, `SELECT clock_timestamp() - `+factsOld).Scan(&old); err != nil {
				return err
			}
			if err := loseFacts(ctx, conn, old, losing); err != nil {
				return err
			}
			if _, _, err := piece(ctx, conn, oldGaps); err != nil {
				return err
			}
			return pieces(&done.Facts, `DELETE FROM automation_facts WHERE number IN (SELECT number FROM automation_facts
				WHERE keep_from < $2 LIMIT $1)`, keepRows, old)
		},
	} {
		if ctx.Err() != nil {
			break
		}
		if failed := step(); failed != nil && err == nil {
			err = failed
		}
	}
	done.Duration = time.Since(began)
	return done, true, err
}

// piece runs one statement in a transaction of its own, which waits for no lock
// for long, and answers how many rows it was of and how long it took.
func piece(ctx context.Context, conn *pgxpool.Conn, q string, args ...any) (n int, took time.Duration, err error) {
	began := time.Now()
	err = pgx.BeginTxFunc(ctx, conn, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('lock_timeout', '2s', true), set_config('idle_in_transaction_session_timeout', $1, true)`,
			automationIdle); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, q, args...)
		n = int(tag.RowsAffected())
		return err
	})
	return n, time.Since(began), err
}

// unlockKeeping gives the pass's lock back; a connection that can't has ended,
// and the lock with it.
func unlockKeeping(conn *pgxpool.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, keepingLock); err != nil {
		_ = conn.Conn().Close(ctx)
	}
}
