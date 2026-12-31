-- The tests of flows (section Testing a flow of the specification): a test has
-- the log of a run and is none. It stands in tables of its own, so nothing that
-- counts, lists, keeps, starts or ends runs can take one for a run, in this
-- portal-api or in an older one beside it.
--
-- The log and its texts are named as those of runs are (migrations 027 and 028),
-- as the same questions read them (store.OfTests). A test keeps the code it tests
-- and names neither its automation nor the run it took its input from by a key:
-- either may go before it.
--
-- Idempotent: applied on every boot. Nothing older reads these tables.
CREATE TABLE IF NOT EXISTS automation_tests (
    id         text PRIMARY KEY,
    automation text NOT NULL,
    version    int NOT NULL DEFAULT 0,       -- 0: the draft
    revision   bigint NOT NULL DEFAULT 0,    -- of the draft
    code       text NOT NULL,
    declared   text NOT NULL,
    start      text NOT NULL,
    from_run   text NOT NULL DEFAULT '',     -- whose input and answers it has
    -- Who tests: the subject holds them to one at a time, the name is shown.
    by_sub     text NOT NULL,
    by_name    text NOT NULL DEFAULT '',
    began_at   timestamptz NOT NULL,
    until      timestamptz NOT NULL,         -- it ends by then
    -- Which portal-api has it, and when that said so last. None takes one over.
    held_by    text NOT NULL,
    held_at    timestamptz NOT NULL,
    -- What the log says.
    last_entry int NOT NULL,
    state      text NOT NULL CHECK (state IN ('running', 'done', 'stopped', 'failed')),
    reason     text NOT NULL DEFAULT '',
    step       text NOT NULL DEFAULT '',
    progress   text NOT NULL DEFAULT '',
    not_called int NOT NULL DEFAULT 0,       -- where its path ended as nothing was called
    stopped_by text NOT NULL DEFAULT '',
    ended_at   timestamptz,
    CHECK ((state = 'running') = (ended_at IS NULL))
);

CREATE TABLE IF NOT EXISTS automation_test_log (
    run    text NOT NULL REFERENCES automation_tests (id) ON DELETE CASCADE,
    number int NOT NULL CHECK (number > 0),
    at     timestamptz NOT NULL,
    kind   text NOT NULL,
    entry  text NOT NULL,
    PRIMARY KEY (run, number)
);

CREATE TABLE IF NOT EXISTS automation_test_texts (
    run    text NOT NULL,
    number int NOT NULL,
    part   text NOT NULL,
    size   bigint NOT NULL,
    body   text NOT NULL,
    PRIMARY KEY (run, number, part),
    FOREIGN KEY (run, number) REFERENCES automation_test_log (run, number) ON DELETE CASCADE
);

DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    -- One for each admin at a time.
    IF to_regclass('automation_tests_one') IS NULL THEN
        CREATE UNIQUE INDEX automation_tests_one ON automation_tests (by_sub) WHERE ended_at IS NULL;
    END IF;
    IF to_regclass('automation_tests_ended') IS NULL THEN
        CREATE INDEX automation_tests_ended ON automation_tests (ended_at) WHERE ended_at IS NOT NULL;
    END IF;
    -- As that of migration 030, on the same expression.
    IF to_regclass('automation_test_log_level') IS NULL THEN
        CREATE INDEX automation_test_log_level ON automation_test_log (run, (
            CASE WHEN strpos(CASE WHEN starts_with(entry, '{"path":"') THEN split_part(substr(entry, 10), '"', 1) END, '/') = 0 THEN ''
            ELSE regexp_replace(CASE WHEN starts_with(entry, '{"path":"') THEN split_part(substr(entry, 10), '"', 1) END, '[^/]*$', '') END), number);
    END IF;
END $$;
