-- The accounts whose code chino-api has still to clear. An account's code is
-- chino-api's, which can't see that the account is gone: portal-api tells it
-- once the identity provider has deleted the account. The account's id is
-- written here before the account is deleted, and taken out once chino-api
-- has cleared the code, so that a chino-api that did not answer, or a
-- portal-api stopped in between, leaves it here to be tried again.
--
-- account_id is the account's id at the identity provider, and nothing else
-- of the person; whose sign-in asked is not kept. A row says that a deletion
-- was begun, not that it was done: before chino-api is asked, the identity
-- provider is. claimed_until holds the row for the one try that runs.
--
-- Idempotent: applied on every boot. Nothing older reads the table.

CREATE TABLE IF NOT EXISTS codes_to_clear (
    account_id    text PRIMARY KEY CHECK (length(account_id) BETWEEN 1 AND 255),
    opened_at     timestamptz NOT NULL DEFAULT now(),
    claimed_until timestamptz NOT NULL DEFAULT now()
);
