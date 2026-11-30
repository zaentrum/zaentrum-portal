// node --test (type stripping, Node >= 22.18): the home page's tiles. H.C9:
// no badge and no status square the portal doesn't check: the settings
// space's tiles, which the portal draws itself, have neither, and a badge or
// a status the registry answers for a tile is still drawn. Excluded from the
// app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { Tile } from '@nalet/design-system';
import type { TileBadgeTone, TileStatus } from '@nalet/design-system';
import type { LaunchTile } from './api.ts';

const read = (path: string) => readFileSync(new URL(`../../${path}`, import.meta.url), 'utf8');

// The home page's source (src/Launchpad.tsx): the tiles it draws for a space
// of the registry, and the settings space's seven, which it draws itself.
const launchpad = read('src/Launchpad.tsx');
const part = (from: string, to?: string) => launchpad.slice(launchpad.indexOf(from), to ? launchpad.indexOf(to) : undefined);
const registryTiles = part('function SpaceTiles(', 'function SettingsTiles(');
const ownTiles = [...part('function SettingsTiles(').matchAll(/<Tile\b[\s\S]*?\/>/g)].map((m) => m[0]);
const prop = (tile: string, name: string) => new RegExp(`\\b${name}=(?:"([^"]*)"|\\{)`).exec(tile);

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
  // The seven consoles, each a tile with its name.
  assert.deepEqual(
    ownTiles.map((tile) => prop(tile, 'title')?.[1].toLowerCase()),
    ['registry', 'people', 'operator', 'logs', 'events', 'database', 'export'],
  );
  for (const tile of ownTiles) {
    const name = prop(tile, 'title')?.[1];
    // No “admin”: only the people a tile is for see it. No square: the
    // portal checks no console's state.
    assert.equal(prop(tile, 'badge'), null, name);
    assert.equal(prop(tile, 'badgeTone'), null, name);
    assert.equal(prop(tile, 'status'), null, name);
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
