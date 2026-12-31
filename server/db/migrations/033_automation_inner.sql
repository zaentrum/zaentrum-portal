-- Automations in automations, and runs a failure starts (package runner, the
-- step and the start `flow`, and the start `failed`).
--
-- An inner run is a run of its own. It says which run began it, by which step
-- and in which of the step's tries; there is no key to the outer run, as either
-- may go before the other. One try of one step has one inner run: the database
-- holds that.
--
-- Idempotent: applied on every boot. An older portal-api beside this one writes
-- none of the columns, and what it leaves out says what it meant: a run of its
-- own, stopped by an admin.
DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    IF NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'automation_runs'::regclass AND attname = 'outer_run') THEN
        ALTER TABLE automation_runs
            ADD COLUMN outer_run text NOT NULL DEFAULT '',
            ADD COLUMN outer_path text NOT NULL DEFAULT '', -- of its step
            ADD COLUMN outer_try int NOT NULL DEFAULT 0,
            ADD COLUMN outer_knows boolean NOT NULL DEFAULT false, -- its log has how this one ended
            ADD COLUMN depth int NOT NULL DEFAULT 1,
            -- A failure began it, or the run it is inside: its own failure
            -- starts nothing.
            ADD COLUMN by_failure boolean NOT NULL DEFAULT false;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'automation_run_stops'::regclass AND attname = 'reason') THEN
        ALTER TABLE automation_run_stops ADD COLUMN reason text NOT NULL DEFAULT 'by-admin';
    END IF;
    IF to_regclass('automation_runs_outer') IS NULL THEN
        CREATE UNIQUE INDEX automation_runs_outer ON automation_runs (outer_run, outer_path, outer_try) WHERE outer_run <> '';
    END IF;
    IF to_regclass('automation_runs_inner_ended') IS NULL THEN
        CREATE INDEX automation_runs_inner_ended ON automation_runs (outer_run)
            WHERE outer_run <> '' AND ended_at IS NOT NULL AND NOT outer_knows;
    END IF;
    IF to_regclass('automation_runs_inner_open') IS NULL THEN
        CREATE INDEX automation_runs_inner_open ON automation_runs (outer_run) WHERE outer_run <> '' AND ended_at IS NULL;
    END IF;
END $$;

-- What became of a failed run in an automation that starts by failures: one row
-- for the two, so it starts one run or none, whoever looks and however often.
-- started is the run it began, '' where it was passed over.
CREATE TABLE IF NOT EXISTS automation_failed_starts (
    run        text NOT NULL REFERENCES automation_runs (id) ON DELETE CASCADE,
    automation text NOT NULL REFERENCES automations (name) ON DELETE CASCADE,
    started    text NOT NULL DEFAULT '',
    limited    boolean NOT NULL DEFAULT false, -- written as past the limit
    at         timestamptz NOT NULL,
    PRIMARY KEY (run, automation)
);

DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    IF to_regclass('automation_failed_starts_of') IS NULL THEN
        CREATE INDEX automation_failed_starts_of ON automation_failed_starts (automation, at) WHERE started <> '';
    END IF;
    IF to_regclass('automation_failed_starts_run') IS NULL THEN
        CREATE INDEX automation_failed_starts_run ON automation_failed_starts (started) WHERE started <> '';
    END IF;
END $$;
