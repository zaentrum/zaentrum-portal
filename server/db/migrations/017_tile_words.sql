-- The tiles' words (H.C7): a name is stored as the tile shows it, in
-- lowercase, and a description is a sentence, in sentence case.
--
-- The seed (002, 004) wrote "Catalog" with a capital, which the tile showed
-- in lowercase anyway, and descriptions in lowercase with "&": "movies &
-- shows", "browse the catalog". An app and its tile carry the same words, in
-- two tables, and an admin edits each on its own: so each word of each row
-- is changed on its own, and only while it is still the seed's. Every UPDATE
-- names the seed's row by its key and the word the seed wrote. A name or a
-- description an admin wrote in the registry stays, and so does every row
-- that is not the seed's: an admin's, an addon's.
--
-- A registry from before the catalog was split holds "katalog", "catalog
-- management"; 004, which runs before this file, makes them "Catalog",
-- "browse the catalog" where the name is still that seed's, and they are
-- changed here in the same boot.
--
-- Applied on every boot, after the seed: a seed row an admin deleted comes
-- back from 002 with the seed's words, and gets these in the same boot.
-- Idempotent: a second run finds nothing to change. A seed row on which an
-- admin writes the seed's old word again gets the new one on the next boot.
--
-- Left as they are: tv and musig, whose tiles can't be opened, and "Catalog
-- Management", which H.C8 renames.

-- chino: "movies & shows" becomes "Movies and shows".
UPDATE apps  SET description = 'Movies and shows'
 WHERE key = 'chino' AND description = 'movies & shows';
UPDATE tiles SET description = 'Movies and shows'
 WHERE key = 'chino.open' AND description = 'movies & shows';

-- catalog: "Catalog", "browse the catalog" becomes "catalog", "Every title
-- and its files".
UPDATE apps  SET title = 'catalog'
 WHERE key = 'katalog' AND title = 'Catalog';
UPDATE apps  SET description = 'Every title and its files'
 WHERE key = 'katalog' AND description = 'browse the catalog';
UPDATE tiles SET title = 'catalog'
 WHERE key = 'katalog.catalog' AND title = 'Catalog';
UPDATE tiles SET description = 'Every title and its files'
 WHERE key = 'katalog.catalog' AND description = 'browse the catalog';
