package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ─── Alerts ──────────────────────────────────────────────────────────────────
//
// The platform's five alerts (migration 021). A check reads the active ones
// and writes what starts, what ends and what is written again in one
// transaction, under an advisory lock that one portal-api holds at a time; the
// partial unique index on (kind, about) of the active ones is what keeps two
// that check at once to one alert, and the write that starts or ends one is
// the portal-api's that mails it. Each alert's mail is changed under a lock of
// its row.

// alertLock is the advisory lock a check runs under: where another
// portal-api checks now, this one leaves the check to it.
const alertLock int64 = 0x616c65727473 // "alerts"

// ErrAlertsUnread: the active alerts could not be read, so no check was made.
var ErrAlertsUnread = errors.New("the active alerts could not be read")

// Alert is one alert as the table keeps it.
type Alert struct {
	ID, Kind, About string
	Title, Text     string
	// Values filled in the title and the text; EndText is the sentence of
	// its end, and EndValues what filled that in.
	Values    json.RawMessage
	EndText   string
	EndValues json.RawMessage
	// Memo is what the rules keep from one check to the next, Mail what
	// became of its mails.
	Memo json.RawMessage
	Mail json.RawMessage
	// MailDue is when its mail has work next; MailedAt when the mail server
	// first took its start mail.
	MailDue  *time.Time
	MailedAt *time.Time
	// StartedAt and EndedAt are when it started and ended, in UTC.
	StartedAt time.Time
	EndedAt   *time.Time
	// SeenAt is when the admin who reads the list last saw it; nil for never,
	// and in every read but the list's.
	SeenAt *time.Time
}

// Changed is when the alert last changed: when it ended, else when it
// started.
func (a Alert) Changed() time.Time {
	if a.EndedAt != nil {
		return *a.EndedAt
	}
	return a.StartedAt
}

// Seen: the admin who reads the list has seen it since it last changed.
func (a Alert) Seen() bool { return a.SeenAt != nil && !a.SeenAt.Before(a.Changed()) }

const alertCols = `a.id::text, a.kind, a.about, a.title, a.text, a.vals, a.end_text, a.end_vals, a.memo, a.mail, a.mail_due, a.mailed_at, a.started_at, a.ended_at`

func scanAlert(r rowScanner, extra ...any) (Alert, error) {
	var a Alert
	dest := append([]any{&a.ID, &a.Kind, &a.About, &a.Title, &a.Text, &a.Values, &a.EndText, &a.EndValues, &a.Memo, &a.Mail,
		&a.MailDue, &a.MailedAt, &a.StartedAt, &a.EndedAt}, extra...)
	if err := r.Scan(dest...); err != nil {
		return a, err
	}
	a.StartedAt = a.StartedAt.UTC()
	for _, t := range []**time.Time{&a.EndedAt, &a.MailDue, &a.MailedAt} {
		if *t != nil {
			u := (*t).UTC()
			*t = &u
		}
	}
	return a, nil
}

func collectAlerts(rows pgx.Rows) ([]Alert, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Alert, error) { return scanAlert(r) })
}

// AlertStart is an alert a check starts, with what was decided of its mail
// then.
type AlertStart struct {
	Kind, About        string
	Title, Text        string
	Values, Memo, Mail json.RawMessage
}

// AlertEnd is an active alert a check ends, with the sentence of its end.
// NoEndMail: no end mail goes for it, which its mail says from the same
// write on ({"noEnd": true}).
type AlertEnd struct {
	ID, Kind, About string
	Text            string
	Values          json.RawMessage
	NoEndMail       bool
}

// AlertRewrite is an active alert a check writes again.
type AlertRewrite struct {
	ID, Kind, About string
	Title, Text     string
	Values, Memo    json.RawMessage
}

// AlertWrites are what a check writes, at At.
type AlertWrites struct {
	At       time.Time
	Starts   []AlertStart
	Ends     []AlertEnd
	Rewrites []AlertRewrite
}

// AlertCheck is what a check sees once it holds the lock: the active alerts,
// and whether the mail server took the start mail of an alert of kind about
// about after since — read in the check's own transaction.
type AlertCheck struct {
	Active      []Alert
	MailedSince func(kind, about string, since time.Time) (bool, error)
}

// The bounds of an alert's transaction: how long it waits for a lock, and
// how long it may stand idle — a cluster that does not answer while a check
// holds its transaction.
const (
	alertLockWait = "10s"
	alertIdle     = "60s"
)

// bound sets the bounds of the transaction tx.
func bound(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT set_config('lock_timeout', $1, true), set_config('idle_in_transaction_session_timeout', $2, true)`,
		alertLockWait, alertIdle)
	return err
}

// AlertWriteFailure is a write of a check that failed: start, end or
// rewrite, of the alert of kind about about.
type AlertWriteFailure struct {
	Op, Kind, About string
	Err             error
}

// AlertWritten is what a check wrote: the alerts it started and ended — none
// that another portal-api started or ended first — and the writes that
// failed, each on its own.
type AlertWritten struct {
	Started []Alert
	Ended   []Alert
	Failed  []AlertWriteFailure
}

// CheckAlerts makes one check: once it holds the lock it reads the active
// alerts, has decide read the status and say what changes, and writes it, in
// one transaction — so a status read before another portal-api's check
// cannot undo it. ran is false where another portal-api checks at the
// moment, which then writes in its stead. Each write is a savepoint of its
// own: one that fails is named in Failed and keeps none of the others from
// being written. ErrAlertsUnread, wrapped, where the active alerts could not
// be read; decide's error as it is, and nothing written.
func (s *Store) CheckAlerts(ctx context.Context, decide func(AlertCheck) (AlertWrites, error)) (AlertWritten, bool, error) {
	var (
		out AlertWritten
		ran bool
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		out = AlertWritten{}
		if err := bound(ctx, tx); err != nil {
			return fmt.Errorf("%w: %w", ErrAlertsUnread, err)
		}
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1)`, alertLock).Scan(&ran); err != nil {
			return fmt.Errorf("%w: %w", ErrAlertsUnread, err)
		}
		if !ran {
			return nil
		}
		rows, err := tx.Query(ctx, `SELECT `+alertCols+` FROM alerts a WHERE a.ended_at IS NULL ORDER BY a.started_at, a.id`)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrAlertsUnread, err)
		}
		active, err := collectAlerts(rows)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrAlertsUnread, err)
		}
		w, err := decide(AlertCheck{Active: active, MailedSince: func(kind, about string, since time.Time) (bool, error) {
			// A savepoint: a read that fails leaves the check's own
			// transaction as it was.
			var yes bool
			err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
				return sp.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM alerts WHERE kind = $1 AND about = $2 AND mailed_at > $3)`,
					kind, about, since.UTC()).Scan(&yes)
			})
			return yes, err
		}})
		if err != nil {
			return err
		}
		at := w.At.UTC()
		for _, st := range w.Starts {
			var started []Alert
			err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
				rows, err := sp.Query(ctx, `
					INSERT INTO alerts AS a (kind, about, title, text, vals, memo, mail, started_at, mail_due)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $8)
					ON CONFLICT (kind, about) WHERE ended_at IS NULL DO NOTHING
					RETURNING `+alertCols, st.Kind, st.About, st.Title, st.Text, jsonOr(st.Values), jsonOr(st.Memo), jsonOr(st.Mail), at)
				if err != nil {
					return err
				}
				started, err = collectAlerts(rows)
				return err
			})
			if err != nil {
				out.Failed = append(out.Failed, AlertWriteFailure{Op: "start", Kind: st.Kind, About: st.About, Err: err})
				continue
			}
			out.Started = append(out.Started, started...)
		}
		for _, e := range w.Ends {
			var ended []Alert
			err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
				rows, err := sp.Query(ctx, `
					UPDATE alerts AS a SET ended_at = $2, end_text = $3, end_vals = $4, mail_due = $2,
						mail = CASE WHEN $5 THEN a.mail || '{"noEnd": true}'::jsonb ELSE a.mail END
					WHERE a.id = $1::uuid AND a.ended_at IS NULL
					RETURNING `+alertCols, e.ID, at, e.Text, jsonOr(e.Values), e.NoEndMail)
				if err != nil {
					return err
				}
				ended, err = collectAlerts(rows)
				return err
			})
			if err != nil {
				out.Failed = append(out.Failed, AlertWriteFailure{Op: "end", Kind: e.Kind, About: e.About, Err: err})
				continue
			}
			out.Ended = append(out.Ended, ended...)
		}
		for _, rw := range w.Rewrites {
			err := pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
				_, err := sp.Exec(ctx, `
					UPDATE alerts SET title = $2, text = $3, vals = $4, memo = $5
					WHERE id = $1::uuid AND ended_at IS NULL`, rw.ID, rw.Title, rw.Text, jsonOr(rw.Values), jsonOr(rw.Memo))
				return err
			})
			if err != nil {
				out.Failed = append(out.Failed, AlertWriteFailure{Op: "rewrite", Kind: rw.Kind, About: rw.About, Err: err})
			}
		}
		return nil
	})
	if err != nil {
		return AlertWritten{}, ran, err
	}
	return out, ran, nil
}

// jsonOr is raw, or an empty object for none.
func jsonOr(raw json.RawMessage) []byte {
	if len(raw) == 0 {
		return []byte(`{}`)
	}
	return raw
}

// ─── their mail ──────────────────────────────────────────────────────────────

// AlertsMailDue are the alerts whose mail has work at now, the longest due
// first, at most limit.
func (s *Store) AlertsMailDue(ctx context.Context, now time.Time, limit int) ([]Alert, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+alertCols+` FROM alerts a
		WHERE a.mail_due IS NOT NULL AND a.mail_due <= $1 ORDER BY a.mail_due, a.id LIMIT $2`, now.UTC(), limit)
	if err != nil {
		return nil, err
	}
	return collectAlerts(rows)
}

// AlertMailWrite is what becomes of an alert's mail: Mail, when its mail has
// work next (nil: none), and, where the mail server first took its start
// mail now, when. Nothing is written where Write is false.
type AlertMailWrite struct {
	Write    bool
	Mail     json.RawMessage
	Due      *time.Time
	MailedAt *time.Time
}

// UpdateAlertMail reads the alert under a lock of its row and writes what fn
// makes of its mail. With wait false it does nothing where another
// portal-api holds the row, and answers false; with wait it waits for the
// row. ErrNotFound where there is no alert of that id.
func (s *Store) UpdateAlertMail(ctx context.Context, id string, wait bool, fn func(Alert) AlertMailWrite) (bool, error) {
	if !noticeID.MatchString(id) {
		return false, ErrNotFound
	}
	lock := `FOR UPDATE SKIP LOCKED`
	if wait {
		lock = `FOR UPDATE`
	}
	held := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if err := bound(ctx, tx); err != nil {
			return err
		}
		a, err := scanAlert(tx.QueryRow(ctx, `SELECT `+alertCols+` FROM alerts a WHERE a.id = $1::uuid `+lock, id))
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if wait {
				return ErrNotFound
			}
			// Gone, or held by another: either way not this one's now.
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM alerts WHERE id = $1::uuid)`, id).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
			return nil
		case err != nil:
			return err
		}
		held = true
		w := fn(a)
		if !w.Write {
			return nil
		}
		var due, mailed *time.Time
		if w.Due != nil {
			t := w.Due.UTC()
			due = &t
		}
		if w.MailedAt != nil {
			t := w.MailedAt.UTC()
			mailed = &t
		}
		_, err = tx.Exec(ctx, `UPDATE alerts SET mail = $2, mail_due = $3, mailed_at = coalesce(mailed_at, $4) WHERE id = $1::uuid`,
			id, jsonOr(w.Mail), due, mailed)
		return err
	})
	return held, err
}

// AlertMailedSince answers whether the mail server took the start mail of
// another alert of kind about about after since.
func (s *Store) AlertMailedSince(ctx context.Context, kind, about, except string, since time.Time) (bool, error) {
	var yes bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM alerts
		WHERE kind = $1 AND about = $2 AND id::text <> $3 AND mailed_at > $4)`, kind, about, except, since.UTC()).Scan(&yes)
	return yes, err
}

// ─── what an admin reads ─────────────────────────────────────────────────────

// Alerts are an admin's list: every active alert, newest first, then the
// newest limit that ended at since or later, each with when sub last saw it;
// more where more ended since than the list holds.
func (s *Store) Alerts(ctx context.Context, sub string, since time.Time, limit int) ([]Alert, bool, error) {
	scan := func(r pgx.CollectableRow) (Alert, error) {
		var seen *time.Time
		a, err := scanAlert(r, &seen)
		if seen != nil {
			t := seen.UTC()
			a.SeenAt = &t
		}
		return a, err
	}
	rows, err := s.pool.Query(ctx, `SELECT `+alertCols+`, s.seen_at FROM alerts a
		LEFT JOIN alert_seen s ON s.alert_id = a.id AND s.sub = $1
		WHERE a.ended_at IS NULL ORDER BY a.started_at DESC, a.id`, sub)
	if err != nil {
		return nil, false, err
	}
	out, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return nil, false, err
	}
	rows, err = s.pool.Query(ctx, `SELECT `+alertCols+`, s.seen_at FROM alerts a
		LEFT JOIN alert_seen s ON s.alert_id = a.id AND s.sub = $1
		WHERE a.ended_at >= $2 ORDER BY a.ended_at DESC, a.id LIMIT $3`, sub, since.UTC(), limit+1)
	if err != nil {
		return nil, false, err
	}
	ended, err := pgx.CollectRows(rows, scan)
	if err != nil {
		return nil, false, err
	}
	more := len(ended) > limit
	if more {
		ended = ended[:limit]
	}
	return append(out, ended...), more, nil
}

// UnseenAlerts counts what the bell shows sub and sub has not seen since it
// last changed: the active alerts, and those that ended at since or later; of
// kind alone where one is named.
func (s *Store) UnseenAlerts(ctx context.Context, sub string, since time.Time, kind string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM alerts a
		LEFT JOIN alert_seen s ON s.alert_id = a.id AND s.sub = $1
		WHERE (a.ended_at IS NULL OR a.ended_at >= $2) AND ($3 = '' OR a.kind = $3)
		  AND (s.seen_at IS NULL OR s.seen_at < coalesce(a.ended_at, a.started_at))`, sub, since.UTC(), kind).Scan(&n)
	return n, err
}

// SeeAlert marks the alert seen by sub at at. ErrNotFound where there is no
// alert of that id.
func (s *Store) SeeAlert(ctx context.Context, sub, id string, at time.Time) error {
	if !noticeID.MatchString(id) {
		return ErrNotFound
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO alert_seen (alert_id, sub, seen_at) SELECT id, $2, $3 FROM alerts WHERE id = $1::uuid
		ON CONFLICT (alert_id, sub) DO UPDATE SET seen_at = greatest(alert_seen.seen_at, EXCLUDED.seen_at)`, id, sub, at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// SeeAllAlerts marks every alert kept seen by sub at at, and answers how many
// sub had not seen since they last changed.
func (s *Store) SeeAllAlerts(ctx context.Context, sub string, at time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		WITH marked AS (
			INSERT INTO alert_seen (alert_id, sub, seen_at)
			SELECT a.id, $1, $2 FROM alerts a
			LEFT JOIN alert_seen s ON s.alert_id = a.id AND s.sub = $1
			WHERE s.seen_at IS NULL OR s.seen_at < coalesce(a.ended_at, a.started_at)
			ON CONFLICT (alert_id, sub) DO UPDATE SET seen_at = greatest(alert_seen.seen_at, EXCLUDED.seen_at)
			RETURNING 1)
		SELECT count(*) FROM marked`, sub, at.UTC()).Scan(&n)
	return n, err
}

// SweepAlerts deletes every alert that ended before cutoff, and answers how
// many.
func (s *Store) SweepAlerts(ctx context.Context, cutoff time.Time) (int, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM alerts WHERE ended_at < $1`, cutoff.UTC())
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}
