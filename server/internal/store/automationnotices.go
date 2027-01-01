package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// ─── What automations tell ───────────────────────────────────────────────────
//
// The tables of migration 028. A notice is written by WriteRun alone, in the
// transaction of the step's entry, so under the run's hold: whatever happens to
// the portal-api that has the run, it is there once or not at all. Past
// toldEach told in an hour one automation's further ones are one notice with
// their number. All admins read the same ones, each marks their own.

// Told is what a step tells, as it is written with the step's entry.
type Told struct {
	Automation string // its full name
	Title      string // the automation's
	Step       string // the step's title
	Path       string // of the step, with its visit
	Shows      string // names with their values, a JSON list
}

// How many an automation tells one by one, and in how long.
const (
	toldEach = 20
	toldIn   = `interval '60 minutes'`
)

// toldLock is the first key of the advisory lock under which one automation's
// notices are counted; the second is its name's.
const toldLock int32 = 0x746f6c64 // "told"

// tell writes what a step of the run tells, at the time of its entry.
func tell(ctx context.Context, tx pgx.Tx, run string, t Told, at time.Time) error {
	// Two runs of one automation that tell at once are counted one after the
	// other.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, toldLock, t.Automation); err != nil {
		return err
	}
	var told int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM (SELECT 1 FROM automation_told
		WHERE automation = $1 AND at > $2::timestamptz - `+toldIn+` LIMIT $3) x`, t.Automation, at, toldEach).Scan(&told); err != nil {
		return err
	}
	b := &pgx.Batch{}
	b.Queue(`DELETE FROM automation_told WHERE automation = $1 AND at <= $2::timestamptz - `+toldIn, t.Automation, at)
	b.Queue(`INSERT INTO automation_told (automation, at) VALUES ($1, $2)`, t.Automation, at)
	if err := tx.SendBatch(ctx, b).Close(); err != nil {
		return err
	}
	if told < toldEach {
		_, err := tx.Exec(ctx, `INSERT INTO automation_notices (automation, title, step, shows, run, path, since, at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`, t.Automation, t.Title, t.Step, t.Shows, run, t.Path, at)
		return err
	}
	// The one of this hour that holds the further ones, or a new one: it names
	// no run and no step, as it is of many.
	tag, err := tx.Exec(ctx, `UPDATE automation_notices SET count = count + 1, at = greatest(at, $2::timestamptz), title = $3
		WHERE id = (SELECT id FROM automation_notices WHERE automation = $1 AND more AND since > $2::timestamptz - `+toldIn+`
			ORDER BY since DESC LIMIT 1)`, t.Automation, at, t.Title)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO automation_notices (automation, title, step, shows, path, since, at, more)
		VALUES ($1, $2, '', '[]', '', $3, $3, true)`, t.Automation, t.Title, at)
	return err
}

// ToldNotice is one notice as an admin reads it.
type ToldNotice struct {
	ID, Automation, Title, Step string
	Shows                       json.RawMessage
	// Run is nil where the notice is of many, or the run is gone.
	Run   *string
	At    time.Time
	Count int
	// Seen: the admin who reads has seen it with as many as it has now.
	Seen bool
}

// ToldKept is how long a notice is kept after it was last told.
const ToldKept = 90 * 24 * time.Hour

// keptNotices are the notices that are still kept, told at $2 or later, as n,
// each with what the admin $1 saw of it as s.
const keptNotices = ` FROM automation_notices n LEFT JOIN automation_notice_seen s ON s.notice = n.id AND s.sub = $1
	WHERE n.at >= $2`

// ToldNotices are the newest of the notices told at since or later, for the
// admin sub, the newest first: at most limit of them, and none after the one
// with which their values reach most bytes. more where there are older ones
// than those, and unseen counts all that sub has not seen with as many as they
// have. counted names those and their numbers, for SeeAllNotices.
func (s *Store) ToldNotices(ctx context.Context, sub string, since time.Time, limit, most int) (all []ToldNotice, more bool, unseen int, counted string, err error) {
	err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		// The sizes are added up first: what is past the bound is not read.
		rows, err := tx.Query(ctx, `SELECT n.id::text, n.automation, n.title, n.step, n.shows, n.run, n.at, n.count, coalesce(s.count >= n.count, false)
			FROM (SELECT id, sum(octet_length(shows)) OVER (ORDER BY at DESC, id) - octet_length(shows) AS before
				FROM automation_notices WHERE at >= $2 ORDER BY at DESC, id LIMIT $3) w
			JOIN automation_notices n ON n.id = w.id
			LEFT JOIN automation_notice_seen s ON s.notice = n.id AND s.sub = $1
			WHERE w.before < $4 ORDER BY n.at DESC, n.id`, sub, since, limit, most)
		if err != nil {
			return err
		}
		all, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (n ToldNotice, err error) {
			var shows string
			err = r.Scan(&n.ID, &n.Automation, &n.Title, &n.Step, &shows, &n.Run, &n.At, &n.Count, &n.Seen)
			n.Shows, n.At = json.RawMessage(shows), n.At.UTC()
			return n, err
		})
		if err != nil {
			return err
		}
		var kept int
		if err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE `+notSeen+`),
			`+sumOfNotices+` FILTER (WHERE `+notSeen+`), ''))`+keptNotices, sub, since).Scan(&kept, &unseen, &counted); err != nil {
			return err
		}
		more = len(all) < kept
		return nil
	})
	return all, more, unseen, counted, err
}

// sumOfNotices begins the sum over some notices n, each with the number it
// has: a FILTER and the two brackets end it.
const sumOfNotices = `md5(coalesce(string_agg(n.id::text || ':' || n.count, ',' ORDER BY n.id)`

// notSeen says of a notice n that the admin has not seen it with as many as it
// has now.
const notSeen = `(s.count IS NULL OR s.count < n.count)`

// UnseenNotices counts the notices told at since or later that sub has not
// seen.
func (s *Store) UnseenNotices(ctx context.Context, sub string, since time.Time) (n int, err error) {
	err = s.pool.QueryRow(ctx, `SELECT count(*)`+keptNotices+` AND `+notSeen, sub, since).Scan(&n)
	return n, err
}

// SeeNotice marks a notice seen by sub, with the number it has now. ErrNotFound
// where there is no such notice.
func (s *Store) SeeNotice(ctx context.Context, sub, id string) error {
	if !noticeID.MatchString(id) {
		return ErrNotFound
	}
	tag, err := s.pool.Exec(ctx, `INSERT INTO automation_notice_seen (notice, sub, count, at)
		SELECT id, $2, count, clock_timestamp() FROM automation_notices WHERE id = $1::uuid
		ON CONFLICT (notice, sub) DO UPDATE SET count = greatest(automation_notice_seen.count, EXCLUDED.count), at = EXCLUDED.at`, id, sub)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// SeeAllNotices marks every notice told at since or later seen by sub, with
// until only those told until then, and answers how many sub had not seen.
// With counted, as ToldNotices gave it, it marks those alone and with the
// numbers they had: held is false, and none is marked, where another is among
// them by now, one is missing or one's number is another.
func (s *Store) SeeAllNotices(ctx context.Context, sub string, since time.Time, until *time.Time, counted string) (n int, held bool, err error) {
	// One statement: what is summed up is what is marked.
	err = s.pool.QueryRow(ctx, `
		WITH unread AS (
			SELECT n.id, n.count`+keptNotices+` AND `+notSeen+` AND ($3::timestamptz IS NULL OR n.at <= $3)),
		same AS (
			SELECT $4::text = '' OR $4::text = `+sumOfNotices+`, '')) AS held FROM unread n),
		marked AS (
			INSERT INTO automation_notice_seen (notice, sub, count, at)
			SELECT u.id, $1, u.count, clock_timestamp() FROM unread u, same WHERE same.held
			ON CONFLICT (notice, sub) DO UPDATE SET count = greatest(automation_notice_seen.count, EXCLUDED.count), at = EXCLUDED.at
			RETURNING 1)
		SELECT (SELECT count(*) FROM marked), held FROM same`, sub, since, until, counted).Scan(&n, &held)
	return n, held, err
}
