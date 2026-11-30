-- No badge and no status square the portal doesn't check (H.C9).
--
-- The seed (002, 004) wrote a badge and a status onto its tiles: chino "ready"
-- and online, tv and musig "soon" and offline, the two catalog tiles "admin"
-- and online. Nothing ever checked them. A badge said who a tile is for, which
-- the audience decides (001): only the people a tile is for see it. A status
-- drew a square, green or red, for a state nobody read.
--
-- They are cleared where they are still the seed's own: each UPDATE names the
-- seed's tile by its key and the value the seed wrote, the badge with its
-- tone, the status on its own. So a badge or a status an admin wrote in the
-- registry stays, and still shows on its tile, and so does every tile that is
-- not the seed's: an admin's, an addon's.
--
-- Applied on every boot, after the seed: a seed tile an admin deleted comes
-- back from 002 with the seed's badge and status, and loses them here in the
-- same boot. Idempotent: a second run finds nothing to change. A seed tile
-- on which an admin writes the seed's old badge again, with its old tone, or
-- its old status, loses it on the next boot; any other stays.

UPDATE tiles SET badge = '', badge_tone = ''
 WHERE (key, badge, badge_tone) IN (
         ('chino.open',          'ready', 'success'),
         ('tv.open',             'soon',  ''),
         ('musig.open',          'soon',  ''),
         ('katalog.catalog',     'admin', 'info'),
         ('katalog-manage.open', 'admin', 'info'));

UPDATE tiles SET status = ''
 WHERE (key, status) IN (
         ('chino.open',          'online'),
         ('tv.open',             'offline'),
         ('musig.open',          'offline'),
         ('katalog.catalog',     'online'),
         ('katalog-manage.open', 'online'));
