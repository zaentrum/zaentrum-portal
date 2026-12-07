-- The switch of each contribution an addon adds to the apps (chapter 19,
-- section 19.4.4): on once it is approved, and off where an admin switched it
-- off. Off, no app is answered it.
--
-- The switches are kept on the addon's row, as the keys of its contributions
-- that are off, and not on each contribution's row: a writer that knows no
-- switches — an image before this one, during a rolling update or after a
-- rollback — writes an addon's contribution rows anew at a refresh, and would
-- switch every one on again. It writes the addon's row by its columns, and
-- leaves this one as it is. A contribution the manifest no longer declares
-- loses its switch at the next write that knows switches; one an addon adds
-- anew is on. One such a writer drops and adds again before then comes back
-- off where it was off: off is the safe direction. Removing the addon removes
-- its row, and its switches with it.
--
-- Idempotent: applied on every boot.

ALTER TABLE addons ADD COLUMN IF NOT EXISTS contributions_off text[] NOT NULL DEFAULT '{}';
