-- The keys of the calls of portal-api's own commands (section The runner,
-- Calling). A command that is called with a key is done once for it: the key
-- is written before the work begins, and a second call with it is answered
-- with the first one's answer. A row is the key of one caller, kept for 7
-- days.
--
-- A run that does the work says every few seconds that it still does, in
-- seen_at. One that says nothing for a minute, or that broke off, is never
-- done a second time.
--
-- Idempotent: applied on every boot. Nothing older reads this table.

CREATE TABLE IF NOT EXISTS command_keys (
    -- person:<subject> or automation:<name>.
    caller       text NOT NULL,
    key          text NOT NULL,
    -- The SHA-256 of the request's method, path and body: another request
    -- with the key is refused.
    request      text NOT NULL,
    command      text NOT NULL,
    -- The one run that does the work.
    holder       text NOT NULL,
    started_at   timestamptz NOT NULL DEFAULT now(),
    seen_at      timestamptz NOT NULL DEFAULT now(),
    -- The answer, once there is one.
    status       int,
    content_type text NOT NULL DEFAULT '',
    body         bytea,
    PRIMARY KEY (caller, key)
);
