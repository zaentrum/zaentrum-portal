// The shell's top bar (H.C2): what the portal gives the design system's
// TopBar and UserMenu. The components draw the bar, the avatar with its
// initials and the menu; this file decides whose name they show, what the
// menu holds and where its items lead. Pure, so npm test runs it under node.
import type { UserMenuItem } from '@nalet/design-system';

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
  return email && email !== name ? { name, email } : { name };
}

// userMenuLabel is what the avatar's button is called to a screen reader:
// the person, and what the button opens.
export function userMenuLabel(name: string): string {
  return `${name}, user menu`;
}

// ─── the user menu ───────────────────────────────────────────────────────────

// Where settings leads until the home page has a settings space (H.C3, H.C4):
// to the home page's settings group, where the consoles are opened from
// today. The group carries the id.
export const SETTINGS_GROUP = 'settings';
export const settingsRoute = { pathname: '/', hash: `#${SETTINGS_GROUP}` };

// userMenuItems is what the menu holds between the person and sign out:
// settings, for the people who may change the platform. The portal has no
// account page and no help, so the menu offers neither.
export function userMenuItems(isAdmin: boolean, openSettings: () => void): UserMenuItem[] {
  return isAdmin ? [{ id: 'settings', label: 'settings', onSelect: openSettings }] : [];
}

// ─── the open app ────────────────────────────────────────────────────────────

// The consoles the portal draws itself, by the first part of their route,
// each with the word on its tile.
const CONSOLES = new Map([
  ['settings', 'registry'],
  ['people', 'people'],
  ['operator', 'operator'],
  ['logs', 'logs'],
  ['events', 'events'],
  ['database', 'database'],
  ['export', 'export'],
]);

// appNameAt is the open app's name, which the bar writes beside the
// product's: a console's, at its route. The home page has none. Nor has a
// registered app the shell hosts (/app/<key>): the shell holds its key there,
// and its name is the registry's.
export function appNameAt(pathname: string): string | undefined {
  return CONSOLES.get(pathname.split('/')[1] ?? '');
}
