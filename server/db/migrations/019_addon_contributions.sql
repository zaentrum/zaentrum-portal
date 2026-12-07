-- What an addon adds to the apps, and an admin's approval of it (chapter 19,
-- section 19.4.3).
--
-- An install keeps an addon's section extends.chino with its manifest. This
-- table keeps, for each contribution of it, where it goes, what the addon is
-- handed for it and who is answered it, whether an admin approved it, and
-- what they approved: its slot, its handover and its role. An install the
-- admin confirmed approves each one; a refresh leaves one that is new, moved
-- to another slot, handed more than was approved or answered to more people
-- waiting, and keeps what was approved of it. No content is kept here. Rows
-- go with the addon.
--
-- Idempotent: applied on every boot.

CREATE TABLE IF NOT EXISTS addon_contributions (
  addon_key       text    NOT NULL REFERENCES addons(key) ON DELETE CASCADE,
  key             text    NOT NULL,
  slot            text    NOT NULL,                -- search.group | title.section | page | detail
  handed          text[]  NOT NULL DEFAULT '{}',   -- what its values take: search.words, title.id, …
  role            text    NOT NULL DEFAULT 'user', -- who is answered it: user or admin
  approved        boolean NOT NULL DEFAULT false,  -- approved as it is now; else it waits
  approved_slot   text    NOT NULL DEFAULT '',     -- what was approved; '' while nothing of it ever was
  approved_handed text[]  NOT NULL DEFAULT '{}',
  approved_role   text    NOT NULL DEFAULT '',     -- '': no role approved, so nothing is
  ord             int     NOT NULL DEFAULT 0,      -- its place in the manifest's section
  PRIMARY KEY (addon_key, key)
);

-- The hash of the manifest the addon's contribution rows were decided for. A
-- writer that knows no contributions — an image before this one, during a
-- rolling update or after a rollback — changes the manifest and not this, so
-- where the two differ the rows are decided again for the manifest kept, by
-- the rule of a refresh: at boot (Store.ReconcileContributions) and on every
-- read. An addon installed before this boots with each contribution waiting.
ALTER TABLE addons ADD COLUMN IF NOT EXISTS contributions_for text NOT NULL DEFAULT '';
