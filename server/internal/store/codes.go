package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/zaentrum/zaentrum-portal/server/internal/model"
)

// The accounts whose code chino-api has still to clear (migration 024).

// codeClaim is how long a claimed account is held for the one try that runs:
// longer than a try may take (api, codesTimeout). A try that ends sooner
// closes or releases it; one cut off leaves it to the next after this.
const codeClaim = 45 * time.Second

func scanCode(row pgx.CollectableRow) (model.CodeToClear, error) {
	var c model.CodeToClear
	err := row.Scan(&c.AccountID, &c.OpenedAt)
	return c, err
}

// OpenCode keeps the account as one whose code is to be cleared, opened now
// and claimed by the caller; one kept already is opened anew.
func (s *Store) OpenCode(ctx context.Context, accountID string) (model.CodeToClear, error) {
	rows, err := s.pool.Query(ctx, `
		INSERT INTO codes_to_clear (account_id, opened_at, claimed_until)
		VALUES ($1, now(), now() + make_interval(secs => $2))
		ON CONFLICT (account_id) DO UPDATE SET opened_at = EXCLUDED.opened_at, claimed_until = EXCLUDED.claimed_until
		RETURNING account_id, opened_at`, accountID, codeClaim.Seconds())
	if err != nil {
		return model.CodeToClear{}, err
	}
	return pgx.CollectExactlyOneRow(rows, scanCode)
}

// ClaimCodes claims at most limit accounts nobody has claimed, and answers
// them the one longest untried first: what an UPDATE returns has no order of
// its own. Two callers at once never get the same one.
func (s *Store) ClaimCodes(ctx context.Context, limit int) ([]model.CodeToClear, error) {
	rows, err := s.pool.Query(ctx, `
		WITH due AS (
			SELECT account_id, claimed_until FROM codes_to_clear WHERE claimed_until <= now()
			ORDER BY claimed_until, account_id LIMIT $2 FOR UPDATE SKIP LOCKED
		), claimed AS (
			UPDATE codes_to_clear c SET claimed_until = now() + make_interval(secs => $1)
			FROM due WHERE c.account_id = due.account_id
			RETURNING c.account_id, c.opened_at, due.claimed_until AS since
		)
		SELECT account_id, opened_at FROM claimed ORDER BY since, account_id`, codeClaim.Seconds(), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanCode)
}

// ReleaseCode ends the claim, for the next try; not where the account was
// opened anew since.
func (s *Store) ReleaseCode(ctx context.Context, c model.CodeToClear) error {
	_, err := s.pool.Exec(ctx, `UPDATE codes_to_clear SET claimed_until = now() WHERE account_id = $1 AND opened_at = $2`,
		c.AccountID, c.OpenedAt)
	return err
}

// CloseCode takes the account out: nothing is left to clear. Not where it was
// opened anew since.
func (s *Store) CloseCode(ctx context.Context, c model.CodeToClear) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM codes_to_clear WHERE account_id = $1 AND opened_at = $2`, c.AccountID, c.OpenedAt)
	return err
}
