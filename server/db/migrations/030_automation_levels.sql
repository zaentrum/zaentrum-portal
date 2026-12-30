-- The page of a run with loops and branches (section A run's page of the
-- specification) shows the steps of one item of each. An entry is found by its
-- level: what its path begins with before its last step, '' for the run's own
-- steps and batch:1[17]/ for those of the 17th item. store.levelOf has the same
-- expression: the index is used only for that one.
--
-- The path is read from the entry's text, which begins with it, never through
-- jsonb: a step's progress holds what a service answered, and jsonb does not
-- take every value JSON has. With a cast here such an entry could not be
-- written, and this would fail over a log that holds one.
--
-- Idempotent: applied on every boot. Made only where it is missing, as in
-- migration 025: a start takes no lock on a table that is written.
DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    IF to_regclass('automation_run_log_level') IS NULL THEN
        CREATE INDEX automation_run_log_level ON automation_run_log (run, (
            CASE WHEN strpos(CASE WHEN starts_with(entry, '{"path":"') THEN split_part(substr(entry, 10), '"', 1) END, '/') = 0 THEN ''
            ELSE regexp_replace(CASE WHEN starts_with(entry, '{"path":"') THEN split_part(substr(entry, 10), '"', 1) END, '[^/]*$', '') END), number);
    END IF;
END $$;
