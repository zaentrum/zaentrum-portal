-- Automations (section Automations of the specification; R.C30, R.C32).
--
-- What is kept of a definition is its code, as text: of a version the one text
-- the writer makes of it, of a draft what was saved, a fault as it was typed.
-- Never jsonb, which takes no U+0000 and rewrites numbers; the server reads the
-- definition from the text. What else is JSON here (the parameters' values,
-- what the commands declared, why one is left out) is text too.
--
-- A version never changes, and the database refuses it: no UPDATE and no
-- TRUNCATE, and a DELETE only as its automation goes, which only one of the
-- installation's own does.
--
-- Idempotent: applied on every boot. Nothing older reads these tables.

CREATE SEQUENCE IF NOT EXISTS automation_revisions;

CREATE TABLE IF NOT EXISTS automations (
    name            text PRIMARY KEY CHECK (name ~ '^[a-z0-9-]+\.[a-z0-9-]+$'),
    origin          text NOT NULL CHECK (origin IN ('platform', 'addon', 'own')),
    title           text NOT NULL DEFAULT '',
    -- The draft and the number a save names: it moves with every change of the
    -- draft, its dropping and its publishing among them, and no two are alike.
    revision        bigint NOT NULL DEFAULT nextval('automation_revisions'),
    draft           text,
    draft_by        text NOT NULL DEFAULT '',
    draft_at        timestamptz,
    last_number     int NOT NULL DEFAULT 0,
    checksum        text NOT NULL DEFAULT '',
    created_by      text NOT NULL DEFAULT '',
    created_at      timestamptz NOT NULL DEFAULT now(),
    removed_at      timestamptz,
    copied_from     text NOT NULL DEFAULT '',
    copied_version  int NOT NULL DEFAULT 0,
    resumed_by      text NOT NULL DEFAULT '',
    resumed_at      timestamptz,
    parameters      text NOT NULL DEFAULT '{}',
    back_to_default text[] NOT NULL DEFAULT '{}'
);

CREATE TABLE IF NOT EXISTS automation_versions (
    name       text NOT NULL REFERENCES automations (name) ON DELETE CASCADE,
    number     int NOT NULL CHECK (number > 0),
    code       text NOT NULL,
    hash       text NOT NULL,
    release    text NOT NULL DEFAULT '',
    note       text NOT NULL DEFAULT '',
    created_by text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    PRIMARY KEY (name, number)
);

-- One row for each approval, with what each command declared then. A carried
-- one is an approval that went on to a newer version without an admin, with
-- who approved and when as they were.
CREATE TABLE IF NOT EXISTS automation_approvals (
    id            bigserial PRIMARY KEY,
    name          text NOT NULL,
    number        int NOT NULL,
    declared      text NOT NULL,
    declared_hash text NOT NULL,
    approved_by   text NOT NULL,
    approved_at   timestamptz NOT NULL,
    carried       boolean NOT NULL DEFAULT false,
    withdrawn_by  text NOT NULL DEFAULT '',
    withdrawn_at  timestamptz,
    FOREIGN KEY (name, number) REFERENCES automation_versions (name, number) ON DELETE CASCADE
);

-- Who paused it. One of an admin, one of each automation, one of a restore.
CREATE TABLE IF NOT EXISTS automation_pauses (
    name      text NOT NULL REFERENCES automations (name) ON DELETE CASCADE,
    by_kind   text NOT NULL CHECK (by_kind IN ('admin', 'automation', 'restore')),
    by_name   text NOT NULL DEFAULT '',
    who       text NOT NULL DEFAULT '',
    paused_at timestamptz NOT NULL,
    PRIMARY KEY (name, by_kind, by_name)
);

-- What ships and was not loaded, with why. A version loaded before goes on.
CREATE TABLE IF NOT EXISTS automation_left_out (
    name    text PRIMARY KEY,
    origin  text NOT NULL CHECK (origin IN ('platform', 'addon')),
    addon   text NOT NULL DEFAULT '',
    release text NOT NULL DEFAULT '',
    why     text NOT NULL
);

-- For each addon, when the reading of the descriptors began that its
-- automations were loaded from last: one that began before changes nothing.
CREATE TABLE IF NOT EXISTS automation_loads (
    addon   text PRIMARY KEY,
    read_at timestamptz NOT NULL
);

CREATE OR REPLACE FUNCTION automation_version_stays() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        -- The versions of an automation that is removed go with it: its row is
        -- gone when they do.
        IF NOT EXISTS (SELECT 1 FROM automations WHERE name = OLD.name) THEN
            RETURN OLD;
        END IF;
    END IF;
    RAISE EXCEPTION 'a version of an automation never changes' USING ERRCODE = 'restrict_violation';
END $$;

CREATE OR REPLACE FUNCTION automation_stays() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.origin <> 'own' THEN
        RAISE EXCEPTION 'only an automation of the installation''s own is removed' USING ERRCODE = 'restrict_violation';
    END IF;
    RETURN OLD;
END $$;

-- What an addon brought goes with its row, in the change that deletes it,
-- whatever deletes it: its automations are removed and their approvals
-- withdrawn, so that another addon under the same key has none of them.
CREATE OR REPLACE FUNCTION automations_go_with_addon() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    brought text[];
BEGIN
    -- In the order of their names, as every change of more than one locks them.
    SELECT coalesce(array_agg(name), '{}') INTO brought FROM (
        SELECT name FROM automations WHERE origin = 'addon' AND split_part(name, '.', 1) = OLD.key
        ORDER BY name FOR UPDATE) AS theirs;
    UPDATE automations SET removed_at = now() WHERE name = ANY (brought) AND removed_at IS NULL;
    UPDATE automation_approvals SET withdrawn_at = now() WHERE name = ANY (brought) AND withdrawn_at IS NULL;
    DELETE FROM automation_left_out WHERE origin = 'addon' AND addon = OLD.key;
    DELETE FROM automation_loads WHERE addon = OLD.key;
    RETURN OLD;
END $$;

-- The index and the triggers are made only where they are missing: CREATE
-- INDEX and CREATE TRIGGER lock their table even where there is nothing to do,
-- and every start would wait for, and hold up, what changes these tables.
DO $$
BEGIN
    PERFORM set_config('lock_timeout', '10s', true);
    IF to_regclass('automation_approvals_of') IS NULL THEN
        CREATE INDEX automation_approvals_of ON automation_approvals (name, id);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid = 'automation_versions'::regclass AND tgname = 'automation_versions_stay') THEN
        CREATE TRIGGER automation_versions_stay BEFORE UPDATE OR DELETE ON automation_versions
            FOR EACH ROW EXECUTE FUNCTION automation_version_stays();
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid = 'automation_versions'::regclass AND tgname = 'automation_versions_kept') THEN
        CREATE TRIGGER automation_versions_kept BEFORE TRUNCATE ON automation_versions
            FOR EACH STATEMENT EXECUTE FUNCTION automation_version_stays();
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid = 'automations'::regclass AND tgname = 'automations_stay') THEN
        CREATE TRIGGER automations_stay BEFORE DELETE ON automations
            FOR EACH ROW EXECUTE FUNCTION automation_stays();
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_trigger WHERE tgrelid = 'addons'::regclass AND tgname = 'automations_go_with_addon') THEN
        CREATE TRIGGER automations_go_with_addon AFTER DELETE ON addons
            FOR EACH ROW EXECUTE FUNCTION automations_go_with_addon();
    END IF;
END $$;
