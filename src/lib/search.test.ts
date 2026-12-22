// node --test (type stripping, Node >= 22.18): H.C11, the search across
// spaces: what counts as words, which tiles match, what the search finds in
// each space, and the words it speaks. What a person sees and does with it is
// in browser/search.spec.ts. Excluded from the app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { Tile, english } from '@nalet/design-system';
import type { LaunchSpace, LaunchTile } from './api.ts';
import { SEARCH_LABEL, found, matches, searchWords, tilesOf, wordsIn } from './search.ts';
import { spacesOf } from './spaces.ts';

const tile = (key: string, title: string, description = '', over: Partial<LaunchTile> = {}): LaunchTile => ({
  key,
  title,
  description,
  icon: '',
  href: `/${key}/`,
  order: 10,
  badge: '',
  badgeTone: '',
  status: '',
  external: false,
  open: 'inline',
  disabled: false,
  ...over,
});
const space = (key: string, ...tiles: LaunchTile[]): LaunchSpace => ({ key, title: key, order: 10, tiles });
const apps = space('apps', tile('chino', 'chino', 'Movies and shows'));
const manage = space('manage', tile('catalog', 'catalog', 'Every title and its files'), tile('catalog-admin', 'catalog admin', 'Scans, processing and rules'));

const names = (groups: ReturnType<typeof found>) => groups.map((g) => [g.space.name, g.tiles.map((t) => t.title)]);

test('H.C11 the search looks for what was typed, without the spaces around it; spaces alone are no words', () => {
  assert.equal(wordsIn('  log '), 'log');
  assert.equal(wordsIn('   '), '');
  assert.equal(wordsIn(''), '');
  assert.equal(SEARCH_LABEL, 'search apps');
});

test('H.C11 a tile matches when its name or its description holds the words, whatever its case', () => {
  const logs = { title: 'logs', description: "Every container's logs, redacted" };
  assert.ok(matches(logs, 'log'));
  assert.ok(matches(logs, 'LOG'));
  assert.ok(matches(logs, 'Container'));
  assert.ok(matches(logs, ' redacted '));
  assert.ok(!matches(logs, 'backup'));
  // The rule is the design system's home page's, which narrows the tiles on
  // the home page: the list on another page holds what the home page would.
  const html = renderToStaticMarkup(createElement(Tile, { variant: 'app', title: logs.title, description: logs.description, href: '/logs' }));
  const hay = /data-nc-search="([^"]*)"/.exec(html)?.[1].replace(/&#x27;/g, "'");
  for (const words of ['log', 'LOG', 'container', 'redacted', 'backup', 's every']) {
    assert.equal(matches(logs, words), !!hay?.includes(wordsIn(words).toLowerCase()), words);
  }
});

test('H.C11 the search finds every space’s matching tiles, in the bar’s order, and steps over a space with none', () => {
  const admin = spacesOf({ spaces: [apps, manage] }, true);
  // Figure 10: “log” finds catalog and catalog admin in manage, and logs in
  // settings; apps has none.
  assert.deepEqual(names(found(admin, 'log')), [
    ['manage', ['catalog', 'catalog admin']],
    ['settings', ['logs']],
  ]);
  assert.deepEqual(names(found(admin, 'restoring')), [['settings', ['backups']]]);
  assert.deepEqual(names(found(admin, 'printer')), []);
  // Someone who is not an admin has no settings space, so nothing of it is found.
  const viewer = spacesOf({ spaces: [apps, manage] }, false);
  assert.deepEqual(names(found(viewer, 'log')), [['manage', ['catalog', 'catalog admin']]]);
  assert.deepEqual(names(found(viewer, 'logs')), []);
});

test('H.C11 a tile that can’t be opened is nothing the search lists', () => {
  const spaces = spacesOf(
    { spaces: [space('apps', tile('chino', 'chino'), tile('tv', 'tv', 'Live tv', { disabled: true }), tile('radio', 'radio', 'Live radio', { href: '' }))] },
    false,
  );
  assert.deepEqual(tilesOf(spaces[0]).map((t) => t.title), ['chino']);
  assert.deepEqual(names(found(spaces, 'live')), []);
  // A tile the registry opens in a new tab is listed as one.
  const newTab = spacesOf({ spaces: [space('apps', tile('docs', 'docs', '', { open: 'newtab' }))] }, false);
  assert.equal(tilesOf(newTab[0])[0].newTab, true);
});

test('H.C11 the search speaks the words of the specification, where the design system’s differ', () => {
  assert.deepEqual(searchWords.portal?.matches, { one: '{n} app matches', other: '{n} apps match' });
  assert.equal(searchWords.portal?.noMatch, 'No apps match “{query}”. Try another word.');
  assert.deepEqual(searchWords.topBar?.results, searchWords.portal?.matches);
  // The design system's own say “1 app match” and leave out the advice.
  assert.notDeepEqual(english.portal.matches, searchWords.portal?.matches);
  assert.notEqual(english.portal.noMatch, searchWords.portal?.noMatch);
});
