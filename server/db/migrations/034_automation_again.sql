-- A run that goes on where another failed (package runner, again.go). It is a run
-- of its own, with everything it needs of the older one in its own log: there is
-- no key to that one, which may go before it.
--
-- One run that failed is run again once: the database holds that, whoever asks
-- and wherever. A run again that was stopped did not come to its end, and the
-- older one may be run again after it.
--
-- Idempotent: applied on every boot. An older portal-api beside this one writes
-- neither column. It can't read the log of such a run, which says so (reads,
-- migration 033): it counts no fault against it and doesn't end it, and one that
-- can read it goes on.
DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    IF NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'automation_runs'::regclass AND attname = 'again_of') THEN
        ALTER TABLE automation_runs
            ADD COLUMN again_of text NOT NULL DEFAULT '',
            ADD COLUMN again_step text NOT NULL DEFAULT '', -- the step it goes on at
            -- Of one by itself that goes on for an inner run: the run that one was
            -- inside, and at which step. Its own row may go before this one's.
            ADD COLUMN again_outer text NOT NULL DEFAULT '',
            ADD COLUMN again_path text NOT NULL DEFAULT '';
    END IF;
    IF to_regclass('automation_runs_again') IS NULL THEN
        CREATE UNIQUE INDEX automation_runs_again ON automation_runs (again_of) WHERE again_of <> '' AND state <> 'stopped';
    END IF;
    -- All of them, the stopped ones too: whoever runs one again looks at each.
    IF to_regclass('automation_runs_again_all') IS NULL THEN
        CREATE INDEX automation_runs_again_all ON automation_runs (again_of) WHERE again_of <> '';
    END IF;
    IF to_regclass('automation_runs_again_outer') IS NULL THEN
        CREATE INDEX automation_runs_again_outer ON automation_runs (again_outer) WHERE again_outer <> '';
    END IF;
END $$;
