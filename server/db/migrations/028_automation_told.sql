-- What an automation tells, and how the log of its runs is kept (sections The
-- runner, Asking and telling, and The run log of the specification; R.C33).
--
-- A notice is written in the transaction of the step's entry, under the run's
-- hold: a run and a step's path name it, so it is there once or not at all.
-- Past 20 told in 60 minutes one automation's further ones are one notice with
-- their number. automation_told holds when each was told, for as long as it
-- counts. A notice is read or not for each admin, with the number they saw.
--
-- The log of a run goes with the run, some days after its end, a piece at a
-- time: the run is marked first, and only the entries of a marked run, which
-- has ended, may go.
--
-- Idempotent: applied on every boot.

-- The columns come before the tables: the key of a notice holds the runs
-- against a change, and a column added after it could deadlock with a run that
-- is written. Each is added only where it is missing, as in migration 025: a
-- start takes no lock on a table that is written.
DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    IF NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'automation_runs'::regclass AND attname = 'swept') THEN
        ALTER TABLE automation_runs ADD COLUMN swept boolean NOT NULL DEFAULT false;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'automation_runs'::regclass AND conname = 'automation_runs_swept_ended') THEN
        ALTER TABLE automation_runs ADD CONSTRAINT automation_runs_swept_ended CHECK (NOT swept OR ended_at IS NOT NULL);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'automation_run_texts'::regclass AND attname = 'cut') THEN
        ALTER TABLE automation_run_texts ADD COLUMN cut boolean NOT NULL DEFAULT false;
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS automation_notices (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    automation text NOT NULL,
    title      text NOT NULL, -- the automation's
    step       text NOT NULL, -- the step's title, '' where it holds several
    shows      text NOT NULL, -- names with their values, a JSON list
    run        text REFERENCES automation_runs (id) ON DELETE SET NULL,
    path       text NOT NULL, -- of the step, with its visit
    since      timestamptz NOT NULL, -- when it was told first
    at         timestamptz NOT NULL, -- and last
    count      int NOT NULL DEFAULT 1 CHECK (count > 0),
    more       boolean NOT NULL DEFAULT false -- the further ones of an hour
);

CREATE TABLE IF NOT EXISTS automation_notice_seen (
    notice uuid NOT NULL REFERENCES automation_notices (id) ON DELETE CASCADE,
    sub    text NOT NULL,
    count  int NOT NULL,
    at     timestamptz NOT NULL,
    PRIMARY KEY (notice, sub)
);

CREATE TABLE IF NOT EXISTS automation_told (
    automation text NOT NULL,
    at         timestamptz NOT NULL
);

-- When the log was last gone through: one portal-api does it, once an hour.
CREATE TABLE IF NOT EXISTS automation_keeping (
    one boolean PRIMARY KEY DEFAULT true CHECK (one),
    at  timestamptz NOT NULL
);
INSERT INTO automation_keeping (at) VALUES ('-infinity') ON CONFLICT DO NOTHING;

-- Entries never change; those of a run that is marked, and has ended, may go.
-- Migration 027 has the same body, so that a portal-api with no more than that
-- one does not put an older one back.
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

DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    IF to_regclass('automation_runs_ended') IS NULL THEN
        CREATE INDEX automation_runs_ended ON automation_runs (ended_at) WHERE ended_at IS NOT NULL AND NOT swept;
    END IF;
    IF to_regclass('automation_runs_swept') IS NULL THEN
        CREATE INDEX automation_runs_swept ON automation_runs (number) WHERE swept;
    END IF;
    -- The failed runs that keep a later done one.
    IF to_regclass('automation_runs_trouble') IS NULL THEN
        CREATE INDEX automation_runs_trouble ON automation_runs (automation, began_at) WHERE state = 'failed' AND NOT swept;
    END IF;
    IF to_regclass('automation_run_texts_long') IS NULL THEN
        CREATE INDEX automation_run_texts_long ON automation_run_texts (run) WHERE size > 65536 AND NOT cut;
    END IF;
    IF to_regclass('automation_times_old') IS NULL THEN
        CREATE INDEX automation_times_old ON automation_times (at);
    END IF;
    IF to_regclass('automation_notices_of') IS NULL THEN
        CREATE UNIQUE INDEX automation_notices_of ON automation_notices (run, path) WHERE run IS NOT NULL;
    END IF;
    IF to_regclass('automation_notices_at') IS NULL THEN
        CREATE INDEX automation_notices_at ON automation_notices (at);
    END IF;
    IF to_regclass('automation_notices_more') IS NULL THEN
        CREATE INDEX automation_notices_more ON automation_notices (automation, since) WHERE more;
    END IF;
    IF to_regclass('automation_told_of') IS NULL THEN
        CREATE INDEX automation_told_of ON automation_told (automation, at);
    END IF;
END $$;
