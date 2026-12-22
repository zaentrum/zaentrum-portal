// node --test (type stripping, Node >= 22.18): the home page's tiles. H.C9:
// no badge and no status square the portal doesn't check: the settings
// space's tiles, which the portal draws itself, have neither, and a badge or
// a status the registry answers for a tile is still drawn. H.C7: those
// tiles' words are the specification's, and the top bar writes an open
// console's name as its tile does. Excluded from the app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { Tile } from '@nalet/design-system';
import type { TileBadgeTone, TileStatus } from '@nalet/design-system';
import type { LaunchTile } from './api.ts';
import { SETTINGS_TILES } from './settingsTiles.ts';
import { appNameAt } from './topBar.ts';

const read = (path: string) => readFileSync(new URL(`../../${path}`, import.meta.url), 'utf8');

// The home page's source (src/Launchpad.tsx): the tiles it draws for a space
// of the registry. The settings space's consoles, which it draws itself, are in
// src/lib/settingsTiles.ts.
const launchpad = read('src/Launchpad.tsx');
const part = (from: string, to?: string) => launchpad.slice(launchpad.indexOf(from), to ? launchpad.indexOf(to) : undefined);
const registryTiles = part('function SpaceTiles(', 'function SettingsTiles(');

// What the server answers for a tile of the registry.
const answered = (over: Partial<LaunchTile>): LaunchTile => ({
  key: 'queue.open',
  title: 'queue',
  description: 'What is waiting',
  icon: '',
  href: '/queue/',
  order: 10,
  badge: '',
  badgeTone: '',
  status: '',
  external: false,
  open: 'inline',
  disabled: false,
  ...over,
});

// A tile of the registry as the home page hands it to the design system's
// Tile: what the registry answers, and nothing where it answers nothing.
const drawn = (t: LaunchTile) =>
  renderToStaticMarkup(
    createElement(Tile, {
      variant: 'app',
      title: t.title,
      description: t.description || undefined,
      status: (t.status || undefined) as TileStatus | undefined,
      badge: t.badge || undefined,
      badgeTone: (t.badgeTone || undefined) as TileBadgeTone | undefined,
      href: t.href || undefined,
    }),
  );

test('H.C9 the settings space’s tiles, which the portal draws itself, have no badge and no status square', () => {
  // The consoles, each a tile with its name.
  assert.deepEqual(
    SETTINGS_TILES.map((tile) => tile.title),
    ['registry', 'people', 'operator', 'mail', 'alerts', 'backups', 'storage', 'logs', 'events', 'database', 'export'],
  );
  for (const tile of SETTINGS_TILES) {
    // No “admin”: only the people a tile is for see it. No square: the
    // portal checks no console's state. The tile is drawn with its name,
    // its description and its icon alone.
    assert.deepEqual(Object.keys(tile).sort(), ['description', 'group', 'icon', 'key', 'route', 'title'], tile.title);
    const html = renderToStaticMarkup(createElement(Tile, { variant: 'app', title: tile.title, description: tile.description, icon: tile.icon, onClick: () => {} }));
    assert.doesNotMatch(html, /nc-tile__badge|nc-tile__status/, tile.title);
  }
  // The word is nowhere on the home page as a badge.
  assert.doesNotMatch(launchpad, /badge="|status="/);
});

test('H.C9 a badge or a status the registry answers for a tile is still drawn, and an empty one draws nothing', () => {
  // The home page hands a registry tile's badge, its tone and its status to
  // the design system's Tile as they were answered.
  assert.match(registryTiles, /\bbadge=\{t\.badge \|\| undefined\}/);
  assert.match(registryTiles, /\bbadgeTone=\{\(t\.badgeTone \|\| undefined\) as TileBadgeTone \| undefined\}/);
  assert.match(registryTiles, /\bstatus=\{\(t\.status \|\| undefined\) as TileStatus \| undefined\}/);

  // What an admin wrote in the registry: the badge in its tone, and the
  // square, named for a screen reader.
  const marked = drawn(answered({ badge: 'beta', badgeTone: 'warning', status: 'online' }));
  assert.match(marked, /<span class="nc-tile__badge nc-tile__badge--warning">beta<\/span>/);
  assert.match(marked, /<span class="nc-tile__status nc-tile__status--online"/);
  // A badge without a tone, in the design system's own, and a status alone.
  assert.match(drawn(answered({ badge: 'beta' })), /<span class="nc-tile__badge nc-tile__badge--info">beta<\/span>/);
  const square = drawn(answered({ status: 'offline' }));
  assert.match(square, /nc-tile__status--offline/);
  assert.doesNotMatch(square, /nc-tile__badge/);

  // A tile of the seed, as the server answers it since its badge and its
  // status are cleared: the name and the description, and nothing beside.
  const plain = drawn(answered({ title: 'chino', description: 'movies & shows' }));
  assert.doesNotMatch(plain, /nc-tile__badge|nc-tile__status/);
  assert.match(plain, /<span class="nc-tile__title">chino<\/span>/);
});

// The settings space's tiles as the home page writes them: the name, the
// description, and the route the tile opens.
const own = SETTINGS_TILES.map((tile) => ({ name: tile.title, description: tile.description, route: tile.route }));

test('H.C7 the settings space’s tiles have the names and descriptions of the specification, in its order', () => {
  // spec/portal/home.md, the section Words, the row of the tiles.
  assert.deepEqual(own, [
    { name: 'registry', description: 'Apps, spaces, tiles and addons', route: '/settings' },
    { name: 'people', description: 'Accounts, invites and rating caps', route: '/people' },
    { name: 'operator', description: 'Instances, scaling and updates', route: '/operator' },
    { name: 'mail', description: 'Mail server, and what is sent', route: '/mail' },
    { name: 'alerts', description: 'What is watched, and what is wrong', route: '/alerts' },
    { name: 'backups', description: 'Backups of the databases, and restoring', route: '/backups' },
    { name: 'storage', description: 'Volumes, and what takes the room', route: '/storage' },
    { name: 'logs', description: "Every container's logs, redacted", route: '/logs' },
    { name: 'events', description: 'The event bus and a live tail', route: '/events' },
    { name: 'database', description: 'Chosen tables, read-only', route: '/database' },
    { name: 'export', description: 'A support bundle, redacted', route: '/export' },
  ]);
  for (const { name, description } of own) {
    // A name is written as the tile shows it: in lowercase, and short enough
    // for the narrowest tile, which has room for 15 characters.
    assert.equal(name, name.toLowerCase());
    assert.ok(name.length <= 15, name);
    // A description is a sentence in sentence case, with words where the old
    // ones had “&” and “·”.
    assert.match(description, /^[A-Z][^A-Z&·]*$/, description);
  }
});

test('H.C7 a tile shows its name as it is written, and the top bar writes the same name for the open console', () => {
  assert.equal(own.length, 11);
  for (const { name, description, route } of own) {
    // What the design system's Tile draws: the name and the description as
    // they are given.
    const html = renderToStaticMarkup(createElement(Tile, { variant: 'app', title: name, description, onClick: () => {} }));
    assert.ok(html.includes(`<span class="nc-tile__title">${name}</span>`), name);
    assert.ok(html.includes(`<div class="nc-tile__desc">${description.replace("'", '&#x27;')}</div>`), description);
    // The name beside the product's in the top bar, at the console's route
    // and under it: the tile's, letter for letter.
    assert.equal(appNameAt(route), name);
    assert.equal(appNameAt(`${route}/somewhere`), name);
  }
});
