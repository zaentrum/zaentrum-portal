// The shell's top bar (H.C2): what the portal gives the design system's
// TopBar and UserMenu. The components draw the bar, the avatar with its
// initials and the menu; this file decides whose name they show, what the
// menu holds and where its items lead. Pure, so npm test runs it under node.
import type { UserMenuItem } from '@nalet/design-system';
import { SETTINGS_SPACE, spaceAddress } from './spaces.ts';

// The product's name, as the bar writes it before every app's.
export const PRODUCT = 'zaentrum';

// ─── the person ──────────────────────────────────────────────────────────────

export interface Person {
  name: string;
  // email: left out where the account has none, and where it is the name.
  email?: string;
}

const text = (v: unknown): string => (typeof v === 'string' ? v.trim() : '');

// personOf is who is signed in, from the claims of their sign-in: the name as
// the person writes it, else the account's name, else the email address. The
// address stands under the name, unless it is the name already. An account
// with none of the three is "you", as the old header called it.
export function personOf(claims: { name?: unknown; preferred_username?: unknown; email?: unknown } | null | undefined): Person {
  const email = text(claims?.email);
  const name = text(claims?.name) || text(claims?.preferred_username) || email || 'you';
  return email && email.toLowerCase() !== name.toLowerCase() ? { name, email } : { name };
}

// userMenuLabel is what the avatar's button is called to a screen reader:
// the person, and what the button opens.
export function userMenuLabel(name: string): string {
  return `${name}, user menu`;
}

// ─── the user menu ───────────────────────────────────────────────────────────

// Where settings leads: to the home page's settings space, at its own address
// (H.C3). The space is there for the people the menu offers settings to.
export const settingsRoute = spaceAddress(SETTINGS_SPACE);

// accountPageOf is the address of the account page of the person's identity
// provider, where they see their devices and change how they sign in: the
// `accountUrl` of GET /api/config (P.C15). Empty where the answer names none,
// something that is no web address, or one with a user or a password in it.
export function accountPageOf(config: unknown): string {
  const address = text((config as { accountUrl?: unknown } | null | undefined)?.accountUrl);
  if (!/^https?:\/\//i.test(address)) return '';
  try {
    const { username, password } = new URL(address);
    if (username || password) return '';
  } catch {
    return '';
  }
  return address;
}

// The account page is another service's: it opens beside the portal, and is
// handed nothing of the portal's window or address.
function openInNewTab(address: string): void {
  window.open(address, '_blank', 'noopener,noreferrer');
}

// userMenuItems is what the menu holds between the person and sign out:
// settings, for the people who may change the platform, and sign-in and
// security for everyone, where there is an account page to open (P.C15). It
// is a button, not a link: the design system's link item can't open a new
// tab. The portal has no help, so the menu offers none.
export function userMenuItems(isAdmin: boolean, openSettings: () => void, accountPage = '', open: (address: string) => void = openInNewTab): UserMenuItem[] {
  const items: UserMenuItem[] = [];
  if (isAdmin) items.push({ id: 'settings', label: 'settings', onSelect: openSettings });
  if (accountPage) items.push({ id: 'sign-in-and-security', label: 'sign-in and security', onSelect: () => open(accountPage) });
  return items;
}

// ─── the open app ────────────────────────────────────────────────────────────

// The consoles the portal draws itself, by the first part of their route,
// each with the word on its tile.
const CONSOLES = new Map([
  ['settings', 'registry'],
  ['people', 'people'],
  ['operator', 'operator'],
  ['mail', 'mail'],
  ['alerts', 'alerts'],
  ['backups', 'backups'],
  ['storage', 'storage'],
  ['automations', 'automations'],
  ['logs', 'logs'],
  ['events', 'events'],
  ['database', 'database'],
  ['export', 'export'],
]);

// appNameAt is the open app's name, which the bar writes beside the
// product's: a console's, at its route. The home page has none. A registered
// app the shell hosts (/app/<key>) has its name from the launchpad's answer:
// hostedAppName.
export function appNameAt(pathname: string): string | undefined {
  return CONSOLES.get(pathname.split('/')[1] ?? '');
}

// hostedKeyAt is the key of the registered app the shell hosts at an address,
// /app/<key>, or null where it hosts none.
export function hostedKeyAt(pathname: string): string | null {
  const key = /^\/app\/([^/]+)/.exec(pathname)?.[1];
  if (key === undefined) return null;
  try {
    return decodeURIComponent(key);
  } catch {
    return key;
  }
}

const bare = (path: string) => path.replace(/\/+$/, '');

// hostedAppName is the name the bar writes for a registered app the shell
// hosts: the word of the tile that opens it, the first in the answer whose
// address is the app's page in the shell (`href`, the browser's address of
// /app/<key>). An app without such a tile has no name in the bar.
export function hostedAppName(answer: { spaces?: { tiles?: { title: string; href: string }[] | null }[] | null } | null | undefined, href: string): string | undefined {
  const page = bare(href);
  for (const space of answer?.spaces ?? []) {
    for (const tile of space.tiles ?? []) {
      if (tile.href && bare(tile.href) === page && tile.title.trim()) return tile.title.trim();
    }
  }
  return undefined;
}
