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
    IF to_regclass('automation_facts_when') IS NULL THEN
        CREATE INDEX automation_facts_when ON automation_facts (name, occurred_at);
    END IF;
    IF to_regclass('automation_facts_old') IS NULL THEN
        CREATE INDEX automation_facts_old ON automation_facts (keep_from);
    END IF;
END $$;

-- The runs that facts start (package runner). Each automation has a place in the
-- facts' numbers, which moves in the change that begins the runs. None of the
-- facts up to floor, and none from before since, is for the approval that stands.
CREATE TABLE IF NOT EXISTS automation_fact_places (
    name     text PRIMARY KEY REFERENCES automations (name) ON DELETE CASCADE,
    floor    bigint NOT NULL,
    number   bigint NOT NULL,
    since    timestamptz NOT NULL,
    held     boolean NOT NULL DEFAULT false, -- as many runs wait as may
    lost     boolean NOT NULL DEFAULT false, -- facts got too old meanwhile
    failing  bigint NOT NULL DEFAULT 0,      -- a fact that can't be dealt with
    failures integer NOT NULL DEFAULT 0,     -- and how often in a row
    tried    timestamptz,                    -- when the last of these was
    names    text[] NOT NULL DEFAULT '{}'    -- the facts it starts by
);

-- A time an automation was paused in: a fact with a number after `after` and up
-- to upto, and one that happened from from_at until till_at, starts nothing.
CREATE TABLE IF NOT EXISTS automation_fact_gaps (
    name    text NOT NULL REFERENCES automations (name) ON DELETE CASCADE,
    after   bigint NOT NULL,
    upto    bigint,
    from_at timestamptz NOT NULL,
    till_at timestamptz
);

-- The mark of the switch: off is set where it ends every run, and the runner
-- takes it as it looks again. Nothing from up to then starts anything.
CREATE TABLE IF NOT EXISTS automation_fact_switch (
    one   boolean PRIMARY KEY DEFAULT true CHECK (one),
    off   boolean NOT NULL DEFAULT false,
    after bigint NOT NULL DEFAULT 0,
    since timestamptz
);
INSERT INTO automation_fact_switch DEFAULT VALUES ON CONFLICT DO NOTHING;

-- An approval and a pause are kept here by the database, so that they hold
-- whoever writes them, an older portal-api beside this one too.
CREATE OR REPLACE FUNCTION automation_fact_number() RETURNS bigint LANGUAGE plpgsql AS $$
DECLARE n bigint;
BEGIN
    -- The lock facts are numbered under: every number up to this one is seen.
    PERFORM pg_advisory_xact_lock(('x7a61656e66616374')::bit(64)::bigint);
    SELECT CASE WHEN is_called THEN last_value ELSE 0 END INTO n FROM automation_fact_numbers;
    RETURN n;
END $$;

CREATE OR REPLACE FUNCTION automation_fact_approved() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE n bigint := automation_fact_number();
BEGIN
    -- An approval that is carried over keeps the floor and the place.
    IF NEW.carried THEN
        INSERT INTO automation_fact_places (name, floor, number, since) VALUES (NEW.name, n, n, clock_timestamp())
        ON CONFLICT (name) DO NOTHING;
    ELSE
        INSERT INTO automation_fact_places (name, floor, number, since) VALUES (NEW.name, n, n, clock_timestamp())
        ON CONFLICT (name) DO UPDATE SET floor = excluded.floor, number = excluded.number, since = excluded.since,
            held = false, lost = false, failing = 0, failures = 0;
    END IF;
    RETURN NULL;
END $$;

CREATE OR REPLACE FUNCTION automation_fact_paused() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        IF NOT EXISTS (SELECT 1 FROM automation_fact_gaps WHERE name = NEW.name AND till_at IS NULL) THEN
            INSERT INTO automation_fact_gaps (name, after, from_at) VALUES (NEW.name, automation_fact_number(), clock_timestamp());
        END IF;
    ELSIF NOT EXISTS (SELECT 1 FROM automation_pauses WHERE name = OLD.name) THEN
        UPDATE automation_fact_gaps SET upto = automation_fact_number(), till_at = clock_timestamp()
        WHERE name = OLD.name AND till_at IS NULL;
    END IF;
    RETURN NULL;
END $$;

-- A run of this version may hold what an older portal-api can't read. That one
-- leaves such a run: it counts no fault against it, so that whoever takes it up
-- after does not give it up for those, and does not end it as one it failed on.
-- It gives its hold up as that runs out, not at once: it would take the run
-- again at once, and fail on it over and over.
CREATE OR REPLACE FUNCTION automation_run_newer_counts() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF coalesce(current_setting('zaentrum.runner', true), '') <> 'on' THEN
        NEW.faults := OLD.faults;
        NEW.held_at := clock_timestamp();
        NEW.held_by := OLD.held_by;
    END IF;
    RETURN NEW;
END $$;

-- The entry is read as the text it is, as SQL casts nothing here to JSON: a
-- quote inside a value is written with a backslash, so this is the key alone.
CREATE OR REPLACE FUNCTION automation_run_newer_stays() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF coalesce(current_setting('zaentrum.runner', true), '') <> 'on' THEN
        IF strpos(NEW.entry, '"reason":"runner-stopped"') > 0 THEN
            IF EXISTS (SELECT 1 FROM automation_runs WHERE id = NEW.run AND newer) THEN
                RAISE EXCEPTION 'run % is of a later portal-api, which alone ends it so', NEW.run;
            END IF;
        END IF;
    END IF;
    RETURN NEW;
END $$;

DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    -- What a run keeps of the fact that began it. newer marks a run that waits
    -- for a fact or for a person.
    IF NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'automation_runs'::regclass AND attname = 'about') THEN
        ALTER TABLE automation_runs
            ADD COLUMN about text NOT NULL DEFAULT '',
            ADD COLUMN fact_name text NOT NULL DEFAULT '',
            ADD COLUMN fact_event text NOT NULL DEFAULT '',
            ADD COLUMN fact_at timestamptz,
            ADD COLUMN fact_number bigint NOT NULL DEFAULT 0,
            ADD COLUMN limited boolean NOT NULL DEFAULT false, -- written as past the limit
            ADD COLUMN newer boolean NOT NULL DEFAULT false;
    END IF;
    IF to_regclass('automation_runs_about') IS NULL THEN
        CREATE INDEX automation_runs_about ON automation_runs (automation, about, began_at) WHERE fact_name <> '';
    END IF;
    IF to_regclass('automation_fact_gaps_of') IS NULL THEN
        CREATE INDEX automation_fact_gaps_of ON automation_fact_gaps (name);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid = 'automation_approvals'::regclass AND tgname = 'automation_fact_approved') THEN
        CREATE TRIGGER automation_fact_approved AFTER INSERT ON automation_approvals
            FOR EACH ROW EXECUTE FUNCTION automation_fact_approved();
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid = 'automation_pauses'::regclass AND tgname = 'automation_fact_paused') THEN
        CREATE TRIGGER automation_fact_paused AFTER INSERT OR DELETE ON automation_pauses
            FOR EACH ROW EXECUTE FUNCTION automation_fact_paused();
    END IF;
    -- A pause from before the trigger has no gap: it gets the one it would have.
    INSERT INTO automation_fact_gaps (name, after, from_at)
        SELECT z.name, coalesce((SELECT max(f.number) FROM automation_facts f WHERE f.came_at < min(z.paused_at)), 0), min(z.paused_at)
        FROM automation_pauses z
        WHERE NOT EXISTS (SELECT 1 FROM automation_fact_gaps g WHERE g.name = z.name AND g.till_at IS NULL)
        GROUP BY z.name;
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid = 'automation_runs'::regclass AND tgname = 'automation_run_newer_counts') THEN
        CREATE TRIGGER automation_run_newer_counts BEFORE UPDATE OF faults ON automation_runs
            FOR EACH ROW WHEN (OLD.newer AND NEW.faults > OLD.faults) EXECUTE FUNCTION automation_run_newer_counts();
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid = 'automation_run_log'::regclass AND tgname = 'automation_run_newer_stays') THEN
        CREATE TRIGGER automation_run_newer_stays BEFORE INSERT ON automation_run_log
            FOR EACH ROW WHEN (NEW.kind = 'end') EXECUTE FUNCTION automation_run_newer_stays();
    END IF;
END $$;
