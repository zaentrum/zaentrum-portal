-- catalog admin, a name that fits (H.C8).
--
-- The seed (002, 004) named the catalog's second app "Catalog Management",
-- with "scan & settings" under it. At 18 characters the name is cut to one
-- line with "…" on a tile narrower than 250 px, and a tile may be 224 px
-- wide. It becomes "catalog admin", 13 characters, with "Scans, processing
-- and rules": a name as the tile shows it, in lowercase, and a description
-- in sentence case, as 017 gave the other tiles.
--
-- The app and its tile carry the same words in two tables, and an admin
-- edits each on its own: so each word of each row is changed on its own, and
-- only while it is still the seed's. Every UPDATE names the seed's row by
-- its key and the word the seed wrote. A name or a description an admin
-- wrote in the registry stays, and so does every row that is not the seed's.
--
-- Applied on every boot, after the seed: a row an admin deleted comes back
-- from 002 and 004 with the seed's words, and gets these in the same boot.
-- Idempotent: a second run finds nothing to change. A row on which an admin
-- writes the seed's old word again gets the new one on the next boot.
--
-- The app's own heading and its name in its own top bar are that app's, in
-- its repository: nothing here changes them. Its key and its address stay.

UPDATE apps  SET title = 'catalog admin'
 WHERE key = 'katalog-manage' AND title = 'Catalog Management';
UPDATE apps  SET description = 'Scans, processing and rules'
 WHERE key = 'katalog-manage' AND description = 'scan & settings';
UPDATE tiles SET title = 'catalog admin'
 WHERE key = 'katalog-manage.open' AND title = 'Catalog Management';
UPDATE tiles SET description = 'Scans, processing and rules'
 WHERE key = 'katalog-manage.open' AND description = 'scan & settings';
