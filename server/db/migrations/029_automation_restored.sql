-- How a restore is told, and the alert of an automation that stopped (sections
-- The runner, After a restore, and The sixth alert of the specification; R.C33
-- and R.C39).
--
-- portal-api keeps the numbers Postgres gave the database, three tables and the
-- server: this table, the runs' and the approvals'. A restore makes the
-- database or the tables anew, with other numbers, while the set brings the old
-- ones along; a set from before this migration has no table of numbers, and a
-- clean restore of it leaves the one that is there and makes the other two
-- anew. A restart, a new image, a table rewritten and a copy the server made of
-- itself keep them all. A table's number is its oid, not that of its file.
-- Where the role may not read the server's number, it is left out until it can
-- be read.
--
-- So a later migration that makes one of the three tables anew counts as a
-- restore.
--
-- Idempotent: applied on every boot.

CREATE TABLE IF NOT EXISTS automation_home (
    one           boolean PRIMARY KEY DEFAULT true CHECK (one),
    database_oid  text NOT NULL,
    table_oid     text NOT NULL,
    runs_oid      text NOT NULL,
    approvals_oid text NOT NULL,
    system_id     text NOT NULL -- '' where it could not be read
);

-- The server's number, '' where the role may not read it.
CREATE OR REPLACE FUNCTION automation_server() RETURNS text LANGUAGE plpgsql STABLE AS $$
BEGIN
    RETURN (SELECT system_identifier::text FROM pg_control_system());
EXCEPTION WHEN insufficient_privilege THEN
    RETURN '';
END $$;

-- Whether the database is the one the numbers were written of. Whatever begins
-- a run or writes to one asks, in its own transaction.
CREATE OR REPLACE FUNCTION automation_at_home() RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM automation_home h
        WHERE h.database_oid = (SELECT d.oid::text FROM pg_database d WHERE d.datname = current_database())
          AND h.table_oid = 'automation_home'::regclass::oid::text
          AND h.runs_oid = 'automation_runs'::regclass::oid::text
          AND h.approvals_oid = 'automation_approvals'::regclass::oid::text
          AND (h.system_id = '' OR automation_server() IN ('', h.system_id)))
$$;

-- Columns, checks and indexes are made only where they are missing, as in
-- migration 025: a start takes no lock on a table that is written.
DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    -- When an admin resumed it last: what failed before is not told. Before
    -- the runs' table, as every change takes the two in this order.
    IF NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'automations'::regclass AND attname = 'resumed_last_at') THEN
        ALTER TABLE automations ADD COLUMN resumed_last_at timestamptz;
    END IF;
    -- Since when nobody holds a run that was let go.
    IF NOT EXISTS (SELECT 1 FROM pg_attribute WHERE attrelid = 'automation_runs'::regclass AND attname = 'let_go') THEN
        ALTER TABLE automation_runs ADD COLUMN let_go timestamptz;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conrelid = 'alerts'::regclass AND conname = 'alerts_kind_check'
            AND pg_get_constraintdef(oid) LIKE '%automation-stopped%') THEN
        ALTER TABLE alerts DROP CONSTRAINT IF EXISTS alerts_kind_check;
        ALTER TABLE alerts ADD CONSTRAINT alerts_kind_check CHECK (kind IN
            ('part-not-ready', 'volume-full', 'certificate-ends', 'no-good-backup', 'update-failed', 'automation-stopped'));
    END IF;
    IF to_regclass('automation_runs_failed') IS NULL THEN
        CREATE INDEX automation_runs_failed ON automation_runs (ended_at) WHERE state = 'failed';
    END IF;
    IF to_regclass('automation_runs_done') IS NULL THEN
        CREATE INDEX automation_runs_done ON automation_runs (automation, began_at) WHERE state = 'done';
    END IF;
END $$;
