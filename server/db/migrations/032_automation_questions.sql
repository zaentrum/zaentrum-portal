-- The questions runs ask the admins (package runner, the step ask). A question
-- is written in the change that writes its entry in the run's log, and is
-- answered once: yes, no, or late where its time was over. One that is open goes
-- with its step, and with its run.
CREATE TABLE IF NOT EXISTS automation_questions (
    run         text NOT NULL REFERENCES automation_runs (id) ON DELETE CASCADE,
    path        text NOT NULL,
    automation  text NOT NULL,
    step        text NOT NULL,
    title       text NOT NULL,
    shows       text NOT NULL,                      -- as a tell of the same names
    since       timestamptz NOT NULL,
    until       timestamptz NOT NULL,
    answer      text NOT NULL DEFAULT '' CHECK (answer IN ('', 'yes', 'no', 'late')),
    by_name     text NOT NULL DEFAULT '',
    answered_at timestamptz,
    logged      boolean NOT NULL DEFAULT false,     -- the run's log has the answer
    PRIMARY KEY (run, path)
);

-- Indexes are made only where they are missing, as in migration 025: a start
-- takes no lock on a table that is written.
DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    IF to_regclass('automation_questions_open') IS NULL THEN
        CREATE INDEX automation_questions_open ON automation_questions (since) WHERE answer = '';
    END IF;
    IF to_regclass('automation_questions_said') IS NULL THEN
        CREATE INDEX automation_questions_said ON automation_questions (run) WHERE NOT logged AND answer IN ('yes', 'no');
    END IF;
END $$;
