// node --test (type stripping, Node >= 22.18): H.C3, spaces under the top
// bar: which spaces a person has, the address of each, the space an address
// opens, the window's title, and the bar and the page the design system's
// parts draw from them. And H.C5: no greeting above a space's title and no
// foot under its tiles. Excluded from the app's tsc program.
import { test, type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { Portal, SpacesBar, Tile } from '@nalet/design-system';
import type { PortalProps } from '@nalet/design-system';
import type { LaunchSpace, LaunchTile } from './api.ts';
import { HOME, SETTINGS_SPACE, barOf, holdsSettings, hrefUnder, isPhone, namesNoSpace, partsOf, routeOf, spaceAddress, spaceAt, spaceKeyAt, spacesOf, windowTitle, type HomeSpace } from './spaces.ts';
import { SETTINGS_TILES } from './settingsTiles.ts';
import { PRODUCT } from './topBar.ts';

const read = (path: string) => readFileSync(new URL(`../../${path}`, import.meta.url), 'utf8');
const require = createRequire(import.meta.url);

// What the server answers: the registry's spaces the person may see, in its
// order, each with the tiles the person may see.
const tile = (key: string, title: string): LaunchTile => ({
  key,
  title,
  description: '',
  icon: '',
  href: `/${key}`,
  order: 10,
  badge: '',
  badgeTone: '',
  status: '',
  external: false,
  open: 'inline',
  disabled: false,
});
const space = (key: string, title: string, ...tiles: LaunchTile[]): LaunchSpace => ({ key, title, order: 10, tiles });
const apps = space('apps', 'apps', tile('chino', 'chino'));
const manage = space('manage', 'manage', tile('catalog', 'catalog'), tile('catalog-admin', 'catalog admin'));
const queue = space('queue', 'queue', tile('queue.open', 'queue'));

// Three people: an admin, with all; someone who looks after the library,
// with two; someone who only uses the apps, with one.
const admin = spacesOf({ spaces: [apps, manage] }, true);
const keeper = spacesOf({ spaces: [apps, manage] }, false);
const viewer = spacesOf({ spaces: [apps] }, false);

const keys = (spaces: HomeSpace[]) => spaces.map((s) => s.key);
const count = (html: string, part: RegExp) => [...html.matchAll(part)].length;

// The bar as the home page puts it together (src/Launchpad.tsx), drawn to
// markup by the design system's own part. On a server React warns that an
// effect of its does nothing there; the tests read the markup only.
function bar(t: TestContext, spaces: HomeSpace[], at: string, base = '/portal', touch = false): string {
  if (!('mock' in console.error)) t.mock.method(console, 'error', () => {});
  const current = spaceAt(spaces, at);
  return renderToStaticMarkup(
    createElement(SpacesBar, {
      spaces: barOf(spaces, base),
      current: current && hrefUnder(base, routeOf(spaces, current)),
      ...(touch ? { 'data-nc-screen': 'touch' } : {}),
    }),
  );
}

test('H.C3 a person’s spaces are the ones the server answered, in its order, and then settings for an admin, last', () => {
  assert.deepEqual(keys(admin), ['apps', 'manage', 'settings']);
  assert.deepEqual(keys(keeper), ['apps', 'manage']);
  assert.deepEqual(keys(viewer), ['apps']);
  // The order is the server's, whatever it is, and a space an admin added in
  // the registry is one more, before settings.
  assert.deepEqual(keys(spacesOf({ spaces: [manage, queue, apps] }, true)), ['manage', 'queue', 'apps', 'settings']);
  // A space's name is the registry's, and its tiles the ones answered.
  assert.deepEqual(
    admin.map((s) => s.name),
    ['apps', 'manage', 'settings'],
  );
  assert.deepEqual(admin[1].tiles, manage.tiles);
  // settings is the portal's own: the server answered no tiles for it.
  assert.equal(SETTINGS_SPACE, 'settings');
  assert.deepEqual(admin[2], { key: 'settings', name: 'settings', tiles: [], own: true });
  assert.ok(admin.slice(0, 2).every((s) => s.own === undefined));
});

test('H.C3 a space with nothing to open is hidden, and an answer without a list is no space', () => {
  const empty = space('empty', 'empty');
  assert.deepEqual(keys(spacesOf({ spaces: [apps, empty, manage] }, false)), ['apps', 'manage']);
  // The server writes a list without tiles as null.
  assert.deepEqual(keys(spacesOf({ spaces: [{ ...empty, tiles: null as unknown as LaunchTile[] }, apps] }, false)), ['apps']);
  // A tile that can't be opened still counts: the server decides what is
  // answered (H.C10).
  const soon = space('soon', 'soon', { ...tile('tv', 'tv'), disabled: true });
  assert.deepEqual(keys(spacesOf({ spaces: [soon] }, false)), ['soon']);

  // No list at all: nothing for someone who is not an admin, settings alone
  // for an admin.
  for (const answer of [{ spaces: null }, { spaces: [] }, {}, null, undefined]) {
    assert.deepEqual(spacesOf(answer, false), []);
    assert.deepEqual(keys(spacesOf(answer, true)), ['settings']);
  }

  // The key settings is the portal's own space for an admin: one settings,
  // last. A space of the registry that took the key gives it its tiles, so
  // nothing an admin could open before is lost. For someone who is not an
  // admin, the registry's space with that key is a space like any other.
  const taken = space('settings', 'my own', tile('mine', 'mine'));
  const forAdmin = spacesOf({ spaces: [apps, taken, manage] }, true);
  assert.deepEqual(keys(forAdmin), ['apps', 'manage', 'settings']);
  assert.equal(forAdmin[2].own, true);
  assert.equal(forAdmin[2].name, 'settings');
  assert.deepEqual(forAdmin[2].tiles.map((t) => t.key), ['mine']);
  // The list couldn't be loaded: an admin still has settings, which doesn't
  // come from the answer; someone who is not an admin has no space.
  assert.deepEqual(spacesOf(null, true), [{ key: 'settings', name: 'settings', tiles: [], own: true }]);
  assert.deepEqual(spacesOf(null, false), []);
  const forOthers = spacesOf({ spaces: [apps, taken] }, false);
  assert.deepEqual(keys(forOthers), ['apps', 'settings']);
  assert.equal(forOthers[1].own, undefined);
  assert.equal(forOthers[1].name, 'my own');

  // A space without a name is called by its key.
  assert.equal(spacesOf({ spaces: [space('queue', '  ', tile('q', 'q'))] }, false)[0].name, 'queue');
});

test('H.C3 the first space is at the home address, every other space at /spaces/ and its key', () => {
  assert.equal(HOME, '/');
  assert.deepEqual(
    admin.map((s) => routeOf(admin, s)),
    ['/', '/spaces/manage', '/spaces/settings'],
  );
  // The first space is the first one this person has.
  const withoutApps = spacesOf({ spaces: [manage] }, true);
  assert.deepEqual(
    withoutApps.map((s) => routeOf(withoutApps, s)),
    ['/', '/spaces/settings'],
  );
  // A key is written into the address as it is, and read back as it was.
  assert.equal(spaceAddress('manage'), '/spaces/manage');
  for (const key of ['manage', 'my space', 'a/b', 'größe', '100%']) assert.equal(spaceKeyAt(spaceAddress(key)), key);
  assert.equal(spaceAddress('my space'), '/spaces/my%20space');
  // An address that is not written well is read as it stands.
  assert.equal(spaceKeyAt('/spaces/100%'), '100%');

  // Under the portal's base, as the built app serves it and as the router
  // writes the base for a link, with or without its last stroke.
  for (const base of ['/portal', '/portal/']) {
    assert.deepEqual(
      barOf(admin, base).map((link) => link.href),
      ['/portal/', '/portal/spaces/manage', '/portal/spaces/settings'],
    );
  }
  assert.deepEqual(
    barOf(admin, '/').map((link) => link.href),
    ['/', '/spaces/manage', '/spaces/settings'],
  );
  assert.equal(hrefUnder('/portal', HOME), '/portal/');

  // The app has a route for those addresses.
  assert.match(read('src/App.tsx'), /<Route path="spaces\/:key" /);
});

test('H.C3 an address opens the space it names; the home address, a space the person may not open and one that isn’t there open the first space', () => {
  const at = (spaces: HomeSpace[], pathname: string) => spaceAt(spaces, pathname)?.key;
  // Each space at its own address, with or without a last stroke.
  assert.equal(at(admin, '/'), 'apps');
  assert.equal(at(admin, '/spaces/manage'), 'manage');
  assert.equal(at(admin, '/spaces/manage/'), 'manage');
  assert.equal(at(admin, '/spaces/settings'), 'settings');
  // The first space answers at its own address too, so a link to it holds
  // for someone whose first space is another one.
  assert.equal(at(admin, '/spaces/apps'), 'apps');
  for (const pathname of ['/', '/spaces/apps', '/spaces/manage', '/spaces/settings']) assert.equal(namesNoSpace(admin, pathname), false, pathname);

  // A space the person may not open: settings, for someone who is no admin.
  assert.equal(at(viewer, '/spaces/settings'), 'apps');
  assert.equal(namesNoSpace(viewer, '/spaces/settings'), true);
  assert.equal(at(keeper, '/spaces/settings'), 'apps');
  assert.equal(namesNoSpace(keeper, '/spaces/settings'), true);
  assert.equal(namesNoSpace(keeper, '/spaces/manage'), false);
  // One that isn't there, or isn't there any more.
  assert.equal(at(admin, '/spaces/nowhere'), 'apps');
  assert.equal(namesNoSpace(admin, '/spaces/nowhere'), true);
  assert.equal(namesNoSpace(admin, '/spaces/Manage'), true);

  // The first space is the first one this person may open.
  const withoutApps = spacesOf({ spaces: [manage] }, true);
  assert.equal(at(withoutApps, '/'), 'manage');
  assert.equal(at(withoutApps, '/spaces/apps'), 'manage');
  assert.equal(namesNoSpace(withoutApps, '/spaces/apps'), true);

  // Someone with no space has none to open, and no space's address holds.
  assert.equal(spaceAt([], '/'), undefined);
  assert.equal(spaceAt([], '/spaces/apps'), undefined);
  assert.equal(namesNoSpace([], '/spaces/apps'), true);
  assert.equal(namesNoSpace([], '/'), false);

  // The other pages of the portal name no space.
  for (const pathname of ['/', '', '/operator', '/settings', '/app/example', '/spaces', '/spaces/', '/spaces/a/b', '/portal/spaces/manage']) {
    assert.equal(spaceKeyAt(pathname), null, pathname);
  }
});

test('H.C3 the window’s title is the space’s name, then the product’s', () => {
  assert.equal(windowTitle(PRODUCT, 'manage'), 'manage · zaentrum');
  assert.deepEqual(
    admin.map((s) => windowTitle(PRODUCT, s.name)),
    ['apps · zaentrum', 'manage · zaentrum', 'settings · zaentrum'],
  );
  // The name as the bar and the page's title write it: in lowercase.
  assert.equal(windowTitle(PRODUCT, 'Manage'), 'manage · zaentrum');
  // No space on the page: while it loads, and where it couldn't.
  assert.equal(windowTitle(PRODUCT), 'zaentrum');
  assert.equal(windowTitle(PRODUCT, undefined), 'zaentrum');
});

test('H.C3 the bar is a landmark named “spaces”: each space a link at its address, the current one the current page', (t) => {
  const html = bar(t, admin, '/spaces/manage');
  assert.match(html, /^<nav class="nc-spacesbar" aria-label="spaces"><ul /);
  // Three links, in order, each with its own address and its name, and each
  // a stop for the Tab key of its own: nothing takes one out of the order.
  const links = [...html.matchAll(/<a class="([^"]*)" href="([^"]*)"( aria-current="page")?><span class="nc-spacesbar__name">([^<]*)<\/span><\/a>/g)];
  assert.deepEqual(
    links.map((m) => [m[2], m[4]]),
    [
      ['/portal/', 'apps'],
      ['/portal/spaces/manage', 'manage'],
      ['/portal/spaces/settings', 'settings'],
    ],
  );
  assert.equal(count(html, /<a /g), 3);
  assert.doesNotMatch(html, /tabindex|<button|role="tab/);
  // The current space is told, not only drawn: it alone is the current page.
  assert.deepEqual(
    links.map((m) => !!m[3]),
    [false, true, false],
  );
  assert.equal(count(html, /aria-current/g), 1);
  assert.match(links[1][1], /nc-spacesbar__space--current/);
  // No counts and no badges.
  assert.doesNotMatch(html, /nc-badge|count/);

  // The home address marks the first space, and so does the address of a
  // space this person may not open.
  for (const at of ['/', '/spaces/apps', '/spaces/nowhere']) {
    assert.match(bar(t, admin, at), /href="\/portal\/" aria-current="page"><span class="nc-spacesbar__name">apps</, at);
  }
  assert.match(bar(t, admin, '/spaces/settings'), /href="\/portal\/spaces\/settings" aria-current="page"/);

  // 35 px high, as a tab: the design system's own measure.
  const styles = readFileSync(require.resolve('@nalet/design-system/styles.css'), 'utf8');
  assert.match(/\.nc-spacesbar__space\{([^}]*)\}/.exec(styles)?.[1] ?? '', /min-block-size:2\.1875rem/);
});

test('H.C3 someone who may open one space sees no bar, and someone with two a bar of two', (t) => {
  assert.equal(bar(t, viewer, '/'), '');
  // An admin whose only space is settings.
  assert.equal(bar(t, spacesOf({ spaces: [] }, true), '/'), '');
  assert.equal(bar(t, [], '/'), '');

  const two = bar(t, keeper, '/');
  assert.equal(count(two, /<a /g), 2);
  assert.doesNotMatch(two, /settings/);
});

test('H.C3 on a phone, held either way, the bar is the touch screen’s, 48 px high', (t) => {
  // A screen or a window less than 600 px on its short side.
  for (const [width, height] of [
    [390, 844],
    [320, 568],
    [360, 780],
    [780, 360],
    [599, 2000],
    [1280, 599],
  ]) {
    assert.equal(isPhone(width, height), true, `${width} × ${height}`);
  }
  for (const [width, height] of [
    [1280, 800],
    [600, 600],
    [768, 1024],
    [1024, 768],
  ]) {
    assert.equal(isPhone(width, height), false, `${width} × ${height}`);
  }

  // The page says so to the bar, and the design system draws each space 48
  // by 48 at least.
  assert.match(bar(t, admin, '/', '/portal', true), /^<nav class="nc-spacesbar" aria-label="spaces" data-nc-screen="touch">/);
  assert.doesNotMatch(bar(t, admin, '/'), /data-nc-screen/);
  const styles = readFileSync(require.resolve('@nalet/design-system/styles.css'), 'utf8');
  assert.match(styles, /\[data-nc-screen=touch\] \.nc-spacesbar__space\{min-block-size:3rem;min-inline-size:3rem\}/);
});

test('H.C3 a space’s page is the design system’s home page: the space’s name is its title and the one main heading, the tiles stand under it without a group’s name', () => {
  // The page as the home page puts it together (src/Launchpad.tsx).
  const page = (s: HomeSpace) =>
    renderToStaticMarkup(
      createElement(
        Portal,
        { title: s.name, searchable: false } as PortalProps,
        createElement(
          'div',
          { className: 'lp__tiles' },
          s.tiles.map((t) => createElement(Tile, { key: t.key, variant: 'app', title: t.title, href: t.href })),
        ),
      ),
    );
  const html = page(admin[1]);
  // The title: the page's h1, led by the chevron, with the space's name.
  assert.match(html, /<h1 class="nc-portal__title"><svg class="nc-chevron[^>]*aria-hidden="true">.*?<\/svg>manage<\/h1>/);
  assert.equal(count(html, /<h1/g), 1);
  // No search box of its own: the search is the top bar's (H.C11).
  assert.doesNotMatch(html, /role="search"|<input/);
  // The tiles, and no group's name over them.
  assert.equal(count(html, /class="nc-tile /g), 2);
  assert.doesNotMatch(html, /<h2|nc-tilegroup/);

  const launchpad = read('src/Launchpad.tsx');
  // The bar and the page are the design system's parts.
  const taken = /import \{([^}]*)\} from '@nalet\/design-system'/.exec(launchpad)?.[1].split(',').map((name) => name.trim()) ?? [];
  for (const part of ['SpacesBar', 'Portal', 'Tile']) assert.ok(taken.includes(part), part);
});

test('H.C3 the bar stands under the top bar, in what the shell keeps in view', () => {
  // In the shell's markup: the top bar with the notices panel that hangs
  // under it, then the place for the bar, then the page.
  const shell = read('src/shell/Shell.tsx');
  const order = ['className="sh__top"', '<TopBar', '{bell.panel}', 'className="sh__under"', '<main'].map((part) => shell.indexOf(part));
  assert.ok(
    order.every((at, i) => at > (order[i - 1] ?? -1)),
    order.join(' '),
  );
  // The two bars stick as one, and the bar takes the page's side padding as
  // its inset, so the first space's name starts where the page's title does.
  const css = read('src/shell/shell.css');
  assert.match(/\.sh__top \{([^}]*)\}/.exec(css)?.[1] ?? '', /position: sticky/);
  assert.match(css, /--nc-spacesbar-inset: var\(--sh-home-side\)/);
});

test('H.C5 the home page has no greeting and no foot: the space’s title is the one heading it draws, and the page ends with its tiles', () => {
  const launchpad = read('src/Launchpad.tsx');
  // Neither “welcome back” with its line under it, nor “zaentrum · demo”.
  assert.doesNotMatch(launchpad, /welcome back|your spaces and apps|zaentrum · demo/);
  assert.doesNotMatch(launchpad, /<footer|lp__head|lp__foot/);
  // The page draws no heading of its own: the title of the design system's
  // home page, the space's name, is the page's main heading.
  const taken = /import \{([^}]*)\} from '@nalet\/design-system'/.exec(launchpad)?.[1].split(',').map((name) => name.trim()) ?? [];
  assert.ok(taken.includes('Portal'));
  assert.ok(!taken.includes('Heading'));
  assert.doesNotMatch(launchpad, /<h[1-6]\b/);
  // Their styles went with them.
  assert.doesNotMatch(read('src/app.css'), /lp__head|lp__foot/);
});

// The settings space as portal-api answers it to an admin since H.C4: last,
// with the consoles, then the tiles of a registry space keyed settings.
const served = (...joined: LaunchTile[]): LaunchSpace =>
  space(
    'settings',
    'settings',
    ...['registry', 'people', 'operator', 'mail', 'alerts', 'backups', 'storage', 'logs', 'events', 'database', 'export'].map((name) => ({ ...tile(`settings.${name}`, name), href: `/portal/${name === 'registry' ? 'settings' : name}` })),
    ...joined,
  );

test('H.C4 an answer that holds settings gives an admin that space as it comes, once, and the page draws none of its own', () => {
  const spaces = spacesOf({ spaces: [apps, manage, served()] }, true);
  assert.deepEqual(keys(spaces), ['apps', 'manage', 'settings']);
  const settings = spaces[2];
  assert.equal(settings.own, undefined);
  assert.deepEqual(settings.tiles.map((t) => t.title), ['registry', 'people', 'operator', 'mail', 'alerts', 'backups', 'storage', 'logs', 'events', 'database', 'export']);
  assert.equal(settings.name, 'settings');
  // A registry space keyed settings is joined by the server, after the consoles.
  const withJoined = spacesOf({ spaces: [apps, served(tile('queue.open', 'queue'))] }, true);
  assert.deepEqual(withJoined[1].tiles.map((t) => t.title).slice(-1), ['queue']);
  assert.equal(withJoined.filter((s) => s.key === 'settings').length, 1);
});

test('H.C4 an answer from before draws settings for an admin as before, and the registry’s settings space joins it', () => {
  assert.equal(holdsSettings({ spaces: [apps, manage] }), false);
  assert.equal(holdsSettings({ spaces: [apps, served()] }), true);
  // A registry space that took the key settings is not the server's.
  const registrySettings = space('settings', 'settings', tile('queue.open', 'queue'));
  assert.equal(holdsSettings({ spaces: [registrySettings] }), false);
  const spaces = spacesOf({ spaces: [apps, registrySettings] }, true);
  assert.deepEqual(keys(spaces), ['apps', 'settings']);
  assert.equal(spaces[1].own, true);
  assert.deepEqual(spaces[1].tiles.map((t) => t.title), ['queue']);
  assert.equal(holdsSettings(null), false);
  assert.equal(holdsSettings({ spaces: null }), false);
});

test('H.C4 someone who is not an admin keeps a registry space keyed settings as any other, and is drawn no settings', () => {
  const registrySettings = space('settings', 'settings', tile('queue.open', 'queue'));
  assert.deepEqual(keys(spacesOf({ spaces: [apps, registrySettings] }, false)), ['apps', 'settings']);
  assert.equal(spacesOf({ spaces: [apps, registrySettings] }, false)[1].own, undefined);
  assert.deepEqual(keys(spacesOf({ spaces: [apps, manage] }, false)), ['apps', 'manage']);
});

test('H.C6 a portal-api that answers settings without groups still has its consoles under platform and diagnostics', () => {
  // As portal-api answers since H.C4 and before H.C6: no group on any tile.
  const consoles = SETTINGS_TILES.map((t) => tile(`settings.${t.key}`, t.title));
  const answer = { spaces: [{ key: SETTINGS_SPACE, title: 'settings', order: 10, tiles: [...consoles, tile('example.mine', 'mine')] }] };
  const parts = partsOf(spacesOf(answer, true)[0]);
  assert.deepEqual(
    parts.map((part) => [part.name, part.tiles.map((t) => t.title)]),
    [
      ['platform', ['registry', 'people', 'operator', 'mail', 'alerts', 'backups', 'storage']],
      ['diagnostics', ['logs', 'events', 'database', 'export']],
      [undefined, ['mine']],
    ],
  );
});
