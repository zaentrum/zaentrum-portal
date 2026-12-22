// node --test (type stripping, Node >= 22.18): H.C2, the design system's top
// bar in the shell: what the bar holds, whose name and initials it shows, what
// the user menu offers an admin and someone who is not, and where its
// settings leads (H.C3: to the settings space). Excluded from the app's tsc
// program.
import { test, type TestContext } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { Language, TopBar, UserMenu, english } from '@nalet/design-system';
import { bellWords } from './notices.ts';
import { HOME, routeOf, spaceAt, spacesOf } from './spaces.ts';
import { SETTINGS_TILES } from './settingsTiles.ts';
import { PRODUCT, accountPageOf, appNameAt, hostedAppName, hostedKeyAt, personOf, settingsRoute, userMenuItems, userMenuLabel } from './topBar.ts';

const read = (path: string) => readFileSync(new URL(`../../${path}`, import.meta.url), 'utf8');

type Claims = Parameters<typeof personOf>[0];
const alex = { name: 'Alex Urban', preferred_username: 'alex', email: 'alex.urban@example.org' };

// The bar as the shell puts it together (src/shell/Shell.tsx), drawn to
// markup by the design system's own parts. On a server React warns that an
// effect of theirs does nothing there; the tests read the markup only.
function bar(t: TestContext, { claims = alex as Claims, isAdmin = false, unread = 0, pathname = '/', open = false } = {}): string {
  if (!('mock' in console.error)) t.mock.method(console, 'error', () => {});
  const person = personOf(claims);
  return renderToStaticMarkup(
    createElement(
      Language,
      { words: { topBar: bellWords } },
      createElement(TopBar, {
        product: PRODUCT,
        app: appNameAt(pathname),
        unread,
        onNotifications: () => {},
        userMenu: createElement(UserMenu, {
          name: person.name,
          email: person.email,
          label: userMenuLabel(person.name),
          items: userMenuItems(isAdmin, () => {}),
          onSignOut: () => {},
          defaultOpen: open,
        }),
      }),
    ),
  );
}

const count = (html: string, part: RegExp) => [...html.matchAll(part)].length;
const menuItems = (html: string) => [...html.matchAll(/role="menuitem"[^>]*><span class="nc-usermenu__label">([^<]*)</g)].map((m) => m[1]);

test('H.C2 the bar holds the product’s name leading home, the bell and the avatar, each once', (t) => {
  const html = bar(t, { unread: 2 });
  // The page's header, and the product's name in it: a link named after
  // where it leads, the chevron before it.
  assert.match(html, /^<header class="nc-topbar/);
  assert.match(html, /<a class="nc-topbar__home" href="\/" aria-label="zaentrum, home"><svg class="nc-chevron"[^>]*aria-hidden="true">/);
  assert.match(html, /<span class="nc-topbar__product">zaentrum<\/span>/);
  // One link and two buttons: home, the bell, the avatar. Nothing twice.
  assert.equal(count(html, /<a /g), 1);
  assert.equal(count(html, /<button /g), 2);
  // The search is the shell's to give (H.C11): drawn here without one, the
  // bar has none. No badge with the name and no sign out in the bar: sign
  // out is in the menu, which is closed.
  assert.doesNotMatch(html, /role="search"|<input/);
  assert.doesNotMatch(html, /nc-badge|sign out/);
});

test('H.C2 the bell keeps its name, and the bar writes the count of unread notices', (t) => {
  // The words the portal gives are the bar's own for its bell.
  assert.deepEqual(Object.keys(bellWords).sort(), ['notifications', 'unread']);
  assert.equal(typeof english.topBar.notifications, 'string');
  assert.equal(typeof english.topBar.unread.other, 'string');

  const none = bar(t);
  assert.match(none, /<button type="button" class="nc-topbar__button" aria-label="Notices" /);
  assert.doesNotMatch(none, /nc-topbar__count/);
  const two = bar(t, { unread: 2 });
  assert.match(two, /aria-label="Notices, 2 unread"/);
  assert.match(two, /<span class="nc-topbar__count" aria-hidden="true">2<\/span>/);
  const one = bar(t, { unread: 1 });
  assert.match(one, /aria-label="Notices, 1 unread"/);
  // Every unread notice is counted, as the design system writes a count.
  const many = bar(t, { unread: 2500 });
  assert.match(many, /aria-label="Notices, 2,500 unread"/);
  assert.match(many, /<span class="nc-topbar__count" aria-hidden="true">2,500<\/span>/);
});

test('H.C2 the person is their name as they write it, else the account’s name, else the address', () => {
  assert.deepEqual(personOf(alex), { name: 'Alex Urban', email: 'alex.urban@example.org' });
  // Without an email address the menu's header is the name alone.
  assert.deepEqual(personOf({ name: 'Alex Urban', preferred_username: 'alex' }), { name: 'Alex Urban' });
  // Without a name of their own: the account's.
  assert.deepEqual(personOf({ preferred_username: 'demo', email: 'demo@example.org' }), { name: 'demo', email: 'demo@example.org' });
  assert.deepEqual(personOf({ name: '   ', preferred_username: ' demo ' }), { name: 'demo' });
  // Without either: the address, once.
  assert.deepEqual(personOf({ email: 'demo@example.org' }), { name: 'demo@example.org' });
  assert.deepEqual(personOf({ preferred_username: 'demo@example.org', email: 'demo@example.org' }), { name: 'demo@example.org' });
  // The account's name is the address written with capitals: still once.
  assert.deepEqual(personOf({ preferred_username: 'Demo@Example.org', email: 'demo@example.org' }), { name: 'Demo@Example.org' });
  // With nothing at all, and with claims that are no text.
  assert.deepEqual(personOf({}), { name: 'you' });
  assert.deepEqual(personOf(undefined), { name: 'you' });
  assert.deepEqual(personOf({ name: 7, preferred_username: null, email: ['a'] }), { name: 'you' });
});

test('H.C2 the avatar shows the design system’s initials of that name, and its button is named after the person', (t) => {
  const long = 'Alexandria Theodora Wilhelmina van der Beispiel-Mustermann';
  for (const [claims, initials, name] of [
    [alex, 'au', 'Alex Urban'],
    // A name of one word gives one letter.
    [{ name: 'Alex' }, 'a', 'Alex'],
    [{ preferred_username: 'demo' }, 'd', 'demo'],
    // The first and the last word of a long name.
    [{ name: long }, 'ab', long],
    [{ name: '  Åsa   van der  Muster ' }, 'åm', 'Åsa   van der  Muster'],
    [{ email: 'demo@example.org' }, 'd', 'demo@example.org'],
    // No name at all.
    [{}, 'y', 'you'],
  ] as const) {
    const html = bar(t, { claims });
    assert.match(html, new RegExp(`<span class="nc-avatar__initials" aria-hidden="true">${initials}</span>`), name);
    // “Alex Urban, user menu”: the person, and what the button opens.
    assert.ok(html.includes(`class="nc-usermenu__trigger" aria-label="${name}, user menu"`), name);
    assert.match(html, /aria-haspopup="menu" aria-expanded="false"/);
  }
  assert.equal(userMenuLabel('Alex Urban'), 'Alex Urban, user menu');
});

test('H.C2 the user menu says who is signed in, offers settings to an admin only, and ends with sign out, set apart', (t) => {
  const admin = bar(t, { isAdmin: true, open: true });
  // The person's name, and their email address under it; neither is an item.
  assert.match(admin, /<span id="[^"]*" class="nc-usermenu__name">Alex Urban<\/span><span id="[^"]*" class="nc-usermenu__email">alex\.urban@example\.org<\/span>/);
  assert.deepEqual(menuItems(admin), ['settings', 'sign out']);
  assert.match(admin, /settings<\/span><\/button><div role="separator"/);

  // Someone who may not change the platform, where the server names no account
  // page: sign out alone, nothing to set it apart from. No help for anyone.
  const viewer = bar(t, { open: true });
  assert.deepEqual(menuItems(viewer), ['sign out']);
  assert.doesNotMatch(viewer, /role="separator"/);
  assert.deepEqual(userMenuItems(false, () => {}), []);

  // An account without an address: the name alone.
  const bare = bar(t, { claims: { name: 'Alex Urban' }, open: true });
  assert.match(bare, /class="nc-usermenu__name">Alex Urban</);
  assert.doesNotMatch(bare, /nc-usermenu__email/);

  // “sign out” is the design system's own word for its last item.
  assert.equal(english.userMenu.signOut, 'sign out');
});

test('P.C15 the account page is the web address /api/config names, and nothing else', () => {
  const page = 'https://id.example.org/realms/media/account/';
  assert.equal(accountPageOf({ oidcIssuer: 'https://id.example.org/realms/media', accountUrl: page }), page);
  assert.equal(accountPageOf({ accountUrl: `  ${page} ` }), page);
  // An installation without TLS has its identity provider on http.
  assert.equal(accountPageOf({ accountUrl: 'http://media.example.org/auth/realms/zaentrum/account/' }), 'http://media.example.org/auth/realms/zaentrum/account/');
  // None named, an answer of an older server, or none at all.
  for (const config of [{}, { accountUrl: '' }, { accountUrl: null }, { accountUrl: 7 }, { accountUrl: [page] }, null, undefined, 'x']) {
    assert.equal(accountPageOf(config), '', JSON.stringify(config));
  }
  // What the menu would hand to the browser is a web address or nothing.
  for (const accountUrl of ['javascript:alert(1)', 'data:text/html,x', '/account/', 'id.example.org/account', '//id.example.org/account', 'https://', 'https://exa mple.org/']) {
    assert.equal(accountPageOf({ accountUrl }), '', accountUrl);
  }
});

test('P.C15 an account address with a user or a password in it is none', () => {
  for (const accountUrl of [
    'https://user:secret@id.example.org/account/',
    'https://user@id.example.org/account/',
    'https://:secret@id.example.org/account/',
    // What reads as one host and leads to another.
    'https://id.example.org@other.example.net/account/',
  ]) {
    assert.equal(accountPageOf({ accountUrl }), '', accountUrl);
  }
  // An @ further on is part of the address.
  assert.equal(accountPageOf({ accountUrl: 'https://id.example.org/account/?as=a@example.org' }), 'https://id.example.org/account/?as=a@example.org');
});

test('P.C15 the user menu holds sign-in and security for everyone, between settings and sign out, where there is an account page', (t) => {
  const page = 'https://id.example.org/realms/media/account/';
  const opened: string[] = [];
  const items = userMenuItems(true, () => {}, page, (address) => opened.push(address));
  assert.deepEqual(items.map((item) => item.label), ['settings', 'sign-in and security']);
  // A button, not the design system's link item, which would leave the portal.
  assert.equal(items[1].href, undefined);
  items[1].onSelect?.();
  assert.deepEqual(opened, [page]);
  assert.deepEqual(userMenuItems(false, () => {}, page).map((item) => item.label), ['sign-in and security']);

  // It opens beside the portal, and is handed neither its window nor its address.
  const calls: unknown[][] = [];
  const before = Object.getOwnPropertyDescriptor(globalThis, 'window');
  Object.defineProperty(globalThis, 'window', { configurable: true, value: { open: (...args: unknown[]) => calls.push(args) } });
  t.after(() => {
    if (before) Object.defineProperty(globalThis, 'window', before);
    else delete (globalThis as { window?: unknown }).window;
  });
  userMenuItems(false, () => {}, page)[0].onSelect?.();
  assert.deepEqual(calls, [[page, '_blank', 'noopener,noreferrer']]);

  // Without one the entry is left out.
  assert.deepEqual(userMenuItems(true, () => {}, '').map((item) => item.label), ['settings']);
  assert.deepEqual(userMenuItems(false, () => {}, ''), []);
});

test('H.C3 the user menu’s settings opens the settings space, and the product’s name the first space', () => {
  let opened = 0;
  const [settings] = userMenuItems(true, () => opened++);
  assert.equal(settings.label, 'settings');
  // No address of its own: the shell routes it.
  assert.equal(settings.href, undefined);
  settings.onSelect?.();
  assert.equal(opened, 1);

  // Where the shell routes it: the settings space's own address, which opens
  // that space for the people the menu offers settings to.
  assert.equal(settingsRoute, '/spaces/settings');
  const spaces = { spaces: [{ key: 'apps', title: 'apps', order: 10, tiles: [{ key: 'chino' }] }] } as unknown as Parameters<typeof spacesOf>[0];
  const admin = spacesOf(spaces, true);
  assert.equal(spaceAt(admin, settingsRoute)?.own, true);
  assert.equal(routeOf(admin, admin[admin.length - 1]), settingsRoute);
  // Also for an admin whose one space it is.
  assert.equal(spaceAt(spacesOf(null, true), settingsRoute)?.own, true);
  // Someone who is no admin is offered no settings, and has no such space.
  assert.deepEqual(userMenuItems(false, () => {}), []);
  assert.equal(spaceAt(spacesOf(spaces, false), settingsRoute)?.key, 'apps');

  // The product's name leads to the home address, which is the first space's.
  assert.equal(spaceAt(admin, HOME)?.key, 'apps');
  assert.equal(routeOf(admin, admin[0]), HOME);
  const shell = read('src/shell/Shell.tsx');
  assert.match(shell, /const home = useHref\(HOME\);/);
  assert.match(shell, /navigate\(settingsRoute\b/);

  // Nothing of the settings group as a place to go to is left: no id on the
  // home page, no arrival to answer, no styles for it.
  const topBar = read('src/lib/topBar.ts');
  assert.doesNotMatch(topBar, /SETTINGS_GROUP|arrivesAtSettings/);
  assert.doesNotMatch(read('src/Launchpad.tsx'), /SETTINGS_GROUP|arrivesAtSettings/);
  assert.doesNotMatch(read('src/app.css'), /lp__settings/);
});

test('H.C2 an open console’s name stands beside the product’s, the word on its tile', (t) => {
  // The tiles the launchpad draws for the portal's own consoles, each with
  // the route it opens. (They become the server's with H.C4.)
  const tiles = SETTINGS_TILES;
  assert.deepEqual(tiles.map((tile) => tile.route), ['/settings', '/people', '/operator', '/mail', '/alerts', '/backups', '/storage', '/logs', '/events', '/database', '/export']);
  // The bar writes an app's name in lowercase, as a tile does.
  for (const tile of tiles) assert.equal(appNameAt(tile.route), tile.title.toLowerCase());
  assert.equal(appNameAt('/settings'), 'registry');
  assert.equal(appNameAt('/operator/instances'), 'operator');

  // The home page has no app open. A registered app the shell hosts has a
  // name in the registry, which the shell does not hold at its route.
  for (const path of ['/', '', '/app/example', '/app/operator', '/constructor', '/nowhere']) assert.equal(appNameAt(path), undefined, path);

  assert.match(bar(t, { pathname: '/operator' }), /<span class="nc-topbar__slash" aria-hidden="true">\/<\/span><span class="nc-topbar__app-name">operator<\/span>/);
  assert.doesNotMatch(bar(t), /nc-topbar__app/);
});

test('H.C2 the shell draws that bar, and nothing of the old header is left', () => {
  const shell = read('src/shell/Shell.tsx');
  // The bar and the menu are the design system's, whatever else the shell takes from it.
  const taken = /import \{([^}]*)\} from '@nalet\/design-system'/.exec(shell)?.[1].split(',').map((name) => name.trim()) ?? [];
  for (const part of ['TopBar', 'UserMenu']) assert.ok(taken.includes(part), part);
  // The old header's lockup, its sign-out icon and its own header element
  // are gone, with their styles and the bell's own count.
  assert.doesNotMatch(shell, /ZaentrumLockup|LogOut|<header/);
  assert.doesNotMatch(read('src/shell/shell.css'), /\.sh__bar|\.sh__brand/);
  assert.doesNotMatch(read('src/shell/notices.css'), /\.nb__count/);
  // Sign out is the old button's: the sign-in service's own.
  assert.match(shell, /onSignOut=\{\(\) => void auth\.signoutRedirect\(\)\}/);
});

test('H.C2 a registered app the shell hosts is named with the word of the tile that opens it', () => {
  assert.equal(hostedKeyAt('/app/example'), 'example');
  assert.equal(hostedKeyAt('/app/example/queue'), 'example');
  assert.equal(hostedKeyAt('/app/my%20app'), 'my app');
  for (const path of ['/', '/operator', '/spaces/apps', '/apps/example']) assert.equal(hostedKeyAt(path), null, path);

  const answer = {
    spaces: [
      { tiles: [{ title: 'chino', href: 'https://chino.example.com' }] },
      { tiles: [{ title: 'example queue', href: '/portal/app/example' }, { title: 'second', href: '/portal/app/example/' }] },
    ],
  };
  assert.equal(hostedAppName(answer, '/portal/app/example'), 'example queue');
  assert.equal(hostedAppName(answer, '/portal/app/example/'), 'example queue');
  // An app no tile of the person's opens has no name, nor has any before the answer.
  assert.equal(hostedAppName(answer, '/portal/app/other'), undefined);
  // The whole address, not its start or a part of it, and its case as it is.
  for (const page of ['/portal/app/exam', '/portal/app/example2', '/portal/app/example/queue', '/portal/app/Example', '/portal/app', '/app/example']) {
    assert.equal(hostedAppName(answer, page), undefined, page);
  }
  assert.equal(hostedAppName({ spaces: [{ tiles: [{ title: 'q', href: '/portal/app/example/queue' }] }] }, '/portal/app/example'), undefined);
  assert.equal(hostedAppName(null, '/portal/app/example'), undefined);
  assert.equal(hostedAppName({ spaces: null }, '/portal/app/example'), undefined);
  assert.equal(hostedAppName({ spaces: [{ tiles: [{ title: '  ', href: '/portal/app/example' }] }] }, '/portal/app/example'), undefined);
});
