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
  approved_role   text    NOT NULL DEFAULT '',
  ord             int     NOT NULL DEFAULT 0,      -- its place in the manifest's section
  PRIMARY KEY (addon_key, key)
);

-- An addon installed with a section before approval was kept: each of its
-- contributions waits, as one a scripted install did not approve. What an
-- install wrote since stays as it is.
INSERT INTO addon_contributions (addon_key, key, slot, role, handed, ord)
SELECT ad.key, c.value->>'key', c.value->>'slot',
       CASE WHEN c.value->>'role' = 'admin' THEN 'admin' ELSE 'user' END,
       ARRAY(
         SELECT p.value->>'from'
         FROM jsonb_array_elements(
                CASE WHEN jsonb_typeof(c.value->'params') = 'array' THEN c.value->'params' ELSE '[]'::jsonb END
              ) WITH ORDINALITY AS p(value, n)
         WHERE coalesce(p.value->>'from', '') <> ''
         GROUP BY p.value->>'from'
         ORDER BY min(p.n)),
       c.n - 1
FROM addons ad
CROSS JOIN LATERAL jsonb_array_elements(
  CASE WHEN jsonb_typeof(ad.manifest->'extends'->'chino'->'contributions') = 'array'
       THEN ad.manifest->'extends'->'chino'->'contributions' ELSE '[]'::jsonb END
) WITH ORDINALITY AS c(value, n)
WHERE coalesce(c.value->>'key', '') <> '' AND coalesce(c.value->>'slot', '') <> ''
ON CONFLICT (addon_key, key) DO NOTHING;
