-- The runs of automations and their log (sections The runner and The run log of
-- the specification; R.C33).
--
-- A run's state is its log: entries are only added, and the database refuses a
-- change of one. What automation_runs says beside them (state, reason, what the
-- run waits for, its step) is written in the same transaction as the entry and
-- is there to find and to show a run by.
--
-- A run stays when its automation, or the version it had, is removed, so it
-- names neither by a key and keeps the code it runs in automation_run_flows.
-- What is JSON here is text, as in migration 025.
--
-- Idempotent: applied on every boot. Nothing older reads these tables.

-- What a run runs: a version's code with what its commands declared as it was
-- approved. Runs of one approval share a row.
CREATE TABLE IF NOT EXISTS automation_run_flows (
    sum      text PRIMARY KEY,
    code     text NOT NULL,
    declared text NOT NULL
);

CREATE TABLE IF NOT EXISTS automation_runs (
    id         text PRIMARY KEY,
    number     bigint GENERATED ALWAYS AS IDENTITY UNIQUE, -- the order they came in
    automation text NOT NULL,
    version    int NOT NULL,
    approval   bigint NOT NULL,
    flow       text NOT NULL REFERENCES automation_run_flows (sum),
    at_once    int NOT NULL,
    start      text NOT NULL,
    started_by text NOT NULL DEFAULT '',
    began_at   timestamptz NOT NULL,
    -- Who has it: the number rises with each hold, and whatever is written
    -- names it. faults: how often the runner failed on it since its last entry.
    hold       bigint NOT NULL DEFAULT 0,
    held_by    text NOT NULL DEFAULT '',
    held_at    timestamptz,
    faults     int NOT NULL DEFAULT 0,
    -- What the log says.
    last_entry int NOT NULL,
    state      text NOT NULL CHECK (state IN ('running', 'waiting', 'paused', 'done', 'stopped', 'failed')),
    reason     text NOT NULL DEFAULT '',
    waits_for  text NOT NULL DEFAULT '',
    until      timestamptz,
    step       text NOT NULL DEFAULT '',
    progress   text NOT NULL DEFAULT '',
    begun      boolean NOT NULL DEFAULT false, -- it had a place once
    place      boolean NOT NULL DEFAULT false, -- it has one of the 10
    asked_at   timestamptz,                    -- since when it waits for one
    ended_at   timestamptz
);

CREATE TABLE IF NOT EXISTS automation_run_log (
    run    text NOT NULL REFERENCES automation_runs (id) ON DELETE CASCADE,
    number int NOT NULL CHECK (number > 0),
    at     timestamptz NOT NULL,
    kind   text NOT NULL,
    hold   bigint NOT NULL,
    entry  text NOT NULL,
    PRIMARY KEY (run, number)
);

-- What is long of an entry: what a step was given, a plan's answer, a request
-- and an answer. Read only where it is needed.
CREATE TABLE IF NOT EXISTS automation_run_texts (
    run    text NOT NULL,
    number int NOT NULL,
    part   text NOT NULL,
    size   bigint NOT NULL,
    body   text NOT NULL,
    PRIMARY KEY (run, number, part),
    FOREIGN KEY (run, number) REFERENCES automation_run_log (run, number) ON DELETE CASCADE
);

-- An admin's stop. Who has the run ends it.
CREATE TABLE IF NOT EXISTS automation_run_stops (
    run     text PRIMARY KEY REFERENCES automation_runs (id) ON DELETE CASCADE,
    by_name text NOT NULL,
    at      timestamptz NOT NULL
);

-- A schedule's time is one row: who writes it first makes the run. run is null
-- where the run that the start made last still went on.
CREATE TABLE IF NOT EXISTS automation_times (
    automation text NOT NULL,
    start      text NOT NULL,
    at         timestamptz NOT NULL,
    run        text REFERENCES automation_runs (id) ON DELETE SET NULL,
    PRIMARY KEY (automation, start, at)
);

-- Entries never change; those of a run that is gone, or that is marked and has
-- ended, may go. Migration 028 has the same body and the column swept: applied
-- alone, this one must not put an older body back.
CREATE OR REPLACE FUNCTION automation_run_log_stays() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        -- Its run is gone, and it goes with it.
        IF NOT EXISTS (SELECT 1 FROM automation_runs WHERE id = OLD.run) THEN
            RETURN OLD;
        END IF;
        -- Keeping takes a marked run apart. Asked second: where the column is
        -- not there yet, the line above has answered for a run that is gone.
        -- Asked as what may not go, so that the run is found by its id and not
        -- through the index of the marked ones, which a pass makes long.
        IF NOT EXISTS (SELECT 1 FROM automation_runs WHERE id = OLD.run AND (NOT swept OR ended_at IS NULL)) THEN
            RETURN OLD;
        END IF;
    END IF;
    RAISE EXCEPTION 'an entry of a run''s log never changes' USING ERRCODE = 'restrict_violation';
END $$;

-- Made only where they are missing, as in migration 025: a start takes no lock
-- on a table that is written.
DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    IF to_regclass('automation_runs_of') IS NULL THEN
        CREATE INDEX automation_runs_of ON automation_runs (automation, number);
    END IF;
    IF to_regclass('automation_runs_going') IS NULL THEN
        CREATE INDEX automation_runs_going ON automation_runs (automation, asked_at) WHERE ended_at IS NULL;
    END IF;
    IF to_regclass('automation_runs_open') IS NULL THEN
        CREATE INDEX automation_runs_open ON automation_runs (number) WHERE ended_at IS NULL;
    END IF;
    IF to_regclass('automation_runs_flow') IS NULL THEN
        CREATE INDEX automation_runs_flow ON automation_runs (flow);
    END IF;
    IF to_regclass('automation_times_run') IS NULL THEN
        CREATE INDEX automation_times_run ON automation_times (run);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid = 'automation_run_log'::regclass AND tgname = 'automation_run_log_stay') THEN
        CREATE TRIGGER automation_run_log_stay BEFORE UPDATE OR DELETE ON automation_run_log
            FOR EACH ROW EXECUTE FUNCTION automation_run_log_stays();
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid = 'automation_run_log'::regclass AND tgname = 'automation_run_log_kept') THEN
        CREATE TRIGGER automation_run_log_kept BEFORE TRUNCATE ON automation_run_log
            FOR EACH STATEMENT EXECUTE FUNCTION automation_run_log_stays();
    END IF;
END $$;
