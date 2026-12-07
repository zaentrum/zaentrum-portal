-- The public halves of the keys portal-api signs passes with (chapter 19,
-- section 19.4.2, change 19.C5). A pass is what portal-api hands an addon in
-- place of the person's token; an addon checks it against the JWK Set
-- portal-api publishes at GET /api/portal/pass/keys.
--
-- The key itself is the operator's, in a Secret every replica reads; only its
-- public half is kept here, so that every replica answers one set. Each
-- replica records the key it signs with (replaced_at NULL) and marks the one
-- in use before it replaced; the set holds a replaced key for ten minutes,
-- so a pass signed with it just before the replacement is still checked. One
-- replaced more than a week before is deleted.
--
-- Idempotent: applied on every boot.

CREATE TABLE IF NOT EXISTS pass_keys (
    kid         text PRIMARY KEY,
    jwk         jsonb NOT NULL,
    recorded_at timestamptz NOT NULL,
    replaced_at timestamptz
);
