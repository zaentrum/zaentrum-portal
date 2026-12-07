package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5"
)

// The public halves of the keys portal-api signs passes with (19.C5,
// migration 022): which one is in use, and which were replaced, and when.

// passKeysKept is how long a replaced key is kept at all; the set holds it
// for less (pass.Kept), and asks with its own bound.
const passKeysKept = 7 * 24 * time.Hour

// RecordPassKey records kid, whose public half is jwk, as the key in use at
// at, and marks every other key in use replaced at at, in one transaction
// that waits for any other replica's. A key recorded again is in use again.
// Keys replaced more than a week before at are deleted.
func (s *Store) RecordPassKey(ctx context.Context, kid string, jwk json.RawMessage, at time.Time) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `LOCK TABLE pass_keys IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO pass_keys (kid, jwk, recorded_at, replaced_at) VALUES ($1, $2, $3, NULL)
			ON CONFLICT (kid) DO UPDATE SET jwk = EXCLUDED.jwk, recorded_at = EXCLUDED.recorded_at, replaced_at = NULL`,
			kid, string(jwk), at); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE pass_keys SET replaced_at = $2 WHERE kid <> $1 AND replaced_at IS NULL`, kid, at); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `DELETE FROM pass_keys WHERE replaced_at < $1`, at.Add(-passKeysKept))
		return err
	})
}

// PassKeys are the public halves of the keys in use, and of those replaced
// after replacedAfter: the newest first.
func (s *Store) PassKeys(ctx context.Context, replacedAfter time.Time) ([]json.RawMessage, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT jwk FROM pass_keys WHERE replaced_at IS NULL OR replaced_at > $1
		ORDER BY replaced_at DESC NULLS FIRST, recorded_at DESC, kid`, replacedAfter)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (json.RawMessage, error) {
		var b []byte
		err := row.Scan(&b)
		return json.RawMessage(b), err
	})
}
