-- The facts the runner of automations reads from the bus (sections The runner,
-- and Automations from a terminal, of the specification; R.C49).
--
-- A fact is one row, written before its offset is committed. Rows are given
-- their numbers under one lock that is held until they are seen, so that no
-- lower number appears after a higher one. One name and event is one row. The
-- body is text, as everything that is JSON is here (migration 025).
--
-- Idempotent: applied on every boot. Nothing older reads these tables.

CREATE SEQUENCE IF NOT EXISTS automation_fact_numbers;

CREATE TABLE IF NOT EXISTS automation_facts (
    number      bigint PRIMARY KEY,
    name        text NOT NULL, -- its topic after the prefix
    event       text NOT NULL, -- the eventId, else where it stood on the bus
    occurred_at timestamptz NOT NULL,
    -- Its time was told in whole seconds: ours is cut to the second where the
    -- two are held against each other.
    coarse      boolean NOT NULL DEFAULT false,
    came_at     timestamptz NOT NULL,
    -- The title or the extra it is about, "" where it is about neither.
    subject     text NOT NULL DEFAULT '',
    run_id      text NOT NULL DEFAULT '', -- the run that asked for what it says
    body        text NOT NULL,
    -- From when its days are counted: when it happened, or when it came where
    -- that was before.
    keep_from   timestamptz NOT NULL,
    UNIQUE (name, event)
);

-- The id the bus gave each topic that is read, as it was when the topic was
-- last read from its beginning or first seen. One that was deleted and made
-- again has another.
CREATE TABLE IF NOT EXISTS automation_fact_topics (
    topic text PRIMARY KEY,
    id    text NOT NULL
);

-- Indexes are made only where they are missing, as in migration 025: a start
-- takes no lock on a table that is written.
DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    IF to_regclass('automation_facts_of') IS NULL THEN
        CREATE INDEX automation_facts_of ON automation_facts (name, number);
    END IF;
    IF to_regclass('automation_facts_old') IS NULL THEN
        CREATE INDEX automation_facts_old ON automation_facts (keep_from);
    END IF;
END $$;
