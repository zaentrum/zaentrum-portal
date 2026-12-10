-- A notice that opens a page (chino, chapter 19, section 19.5.6): an addon's
-- service account may name, in place of a link, a page for one thing of its
-- own — a detail contribution of its extends.chino — with the values that
-- page takes, which an app opens it with.
--
-- open_key is the contribution's key, '' for none; open_with the values, by
-- name, as text, '{}' for none. portal-api holds both to the addon's section
-- as the notice is posted. Whether the page is still offered to the person
-- when they open the notice is the app's to look up, in the contributions
-- the server answers it.
--
-- Idempotent: applied on every boot.

ALTER TABLE notices ADD COLUMN IF NOT EXISTS open_key text NOT NULL DEFAULT ''
  CHECK (length(open_key) <= 32);
ALTER TABLE notices ADD COLUMN IF NOT EXISTS open_with jsonb NOT NULL DEFAULT '{}'::jsonb
  CHECK (jsonb_typeof(open_with) = 'object');
