// The home page's spaces (H.C3): which spaces a person has, the address of
// each, the space an address opens, and the window's title. The design
// system's SpacesBar draws the bar and its home page a space's title and
// tiles; this file decides what they are given. Pure, so npm test runs it
// under node.
import type { SpacesBarItem } from '@nalet/design-system';
import type { LaunchSpace, LaunchTile } from './api';
import { SETTINGS_TILES, type OwnTile } from './settingsTiles.ts';

// ─── the spaces a person has ─────────────────────────────────────────────────

// The key of the settings space. The portal draws that space itself, for
// admins, until the server's answer holds it (H.C4).
export const SETTINGS_SPACE = 'settings';

export interface HomeSpace {
  // key: the registry's. The space's address is written with it.
  key: string;
  // name: one word, the same in the bar, as the page's title and in the
  // window's title.
  name: string;
  // tiles: the ones the server answered for this person. The portal's own
  // space has none here, as a rule: the home page draws its tiles. It holds
  // the tiles of a registry space that took its key, drawn after its own.
  tiles: LaunchTile[];
  // own: the settings space, which is the portal's and not the registry's.
  own?: true;
}

// SERVED_SETTINGS is the key of the settings space's first tile when the
// server's answer holds the space (H.C4): the registry console's.
const SERVED_SETTINGS = 'settings.registry';

// holdsSettings says whether the server's answer holds the settings space
// itself, with the portal's consoles as its tiles (H.C4). A portal-api from
// before answers the registry's spaces alone; one of those may have taken the
// key settings, but never holds the consoles' tiles.
export function holdsSettings(answer: { spaces?: LaunchSpace[] | null } | null | undefined): boolean {
  return (answer?.spaces ?? []).some((space) => space.key === SETTINGS_SPACE && (space.tiles ?? []).some((t) => t.key === SERVED_SETTINGS));
}

// spacesOf is the spaces of a person's home page, in the bar's order: the
// ones the server answered, in its order. The server leaves out what the
// person may not see; a space that comes with no tile has nothing to open,
// and is hidden too. Since H.C4 the server answers settings itself, last and
// to admins alone, with the consoles as its tiles, and the page takes it as
// it comes. A portal-api from before doesn't: for an admin the page then
// draws settings itself, last, and a space of the registry that took that key
// gives it its tiles, which stand after the portal's own, so nothing an admin
// could open is lost. An answer without a list is no space of the registry's:
// an admin still has settings, which then doesn't come from the answer.
export function spacesOf(answer: { spaces?: LaunchSpace[] | null } | null | undefined, isAdmin: boolean): HomeSpace[] {
  const served = holdsSettings(answer);
  const spaces: HomeSpace[] = [];
  const joined: LaunchTile[] = [];
  for (const space of answer?.spaces ?? []) {
    if (!space.tiles?.length) continue;
    if (isAdmin && !served && space.key === SETTINGS_SPACE) {
      joined.push(...space.tiles);
      continue;
    }
    spaces.push({ key: space.key, name: space.title?.trim() || space.key, tiles: space.tiles });
  }
  if (isAdmin && !served) spaces.push({ key: SETTINGS_SPACE, name: 'settings', tiles: joined, own: true });
  return spaces;
}

// ─── a space's groups ────────────────────────────────────────────────────────

// The settings space's tile groups, in their order (H.C6). addons holds the
// addons' setup tiles (H.C17).
const GROUPS = ['platform', 'diagnostics', 'addons'];

// A part of a space's page: the tiles of one group, under its name, or the
// tiles of no group, under the space's title alone.
export interface SpacePart {
  name?: string;
  // own: the settings space's tiles that the page draws itself.
  own: readonly OwnTile[];
  tiles: LaunchTile[];
}

// partsOf is a space's page: its groups that have a tile, in their order, then
// the tiles that name none. A space of one kind, as every space but settings,
// is that last part alone; in settings it holds the tiles of a registry space
// that took its key, which stand after the portal's own. A portal-api that
// answers settings without groups (H.C4, before H.C6) has each console in the
// group the page's own tile of that key stands in.
export function partsOf(space: HomeSpace): SpacePart[] {
  const own = space.own ? SETTINGS_TILES : [];
  const groupOf = (tile: LaunchTile): string =>
    tile.group ?? (space.key === SETTINGS_SPACE ? SETTINGS_TILES.find((t) => `settings.${t.key}` === tile.key)?.group : undefined) ?? '';
  const parts: SpacePart[] = GROUPS.map((name) => ({ name, own: own.filter((t) => t.group === name), tiles: space.tiles.filter((t) => groupOf(t) === name) }));
  parts.push({ own: [], tiles: space.tiles.filter((t) => !GROUPS.includes(groupOf(t))) });
  return parts.filter((part) => part.own.length > 0 || part.tiles.length > 0);
}

// ─── addresses ───────────────────────────────────────────────────────────────

// The home address, under the portal's base. It is the first space's, and
// where the product's name in the top bar leads.
export const HOME = '/';

// spaceAddress is a space's own address, written with its key:
// /spaces/manage, which the built app serves as /portal/spaces/manage.
export function spaceAddress(key: string): string {
  return `/spaces/${encodeURIComponent(key)}`;
}

// spaceKeyAt is the key an address names, or null where it names none: the
// home address, and every other page of the portal.
export function spaceKeyAt(pathname: string): string | null {
  const named = /^\/spaces\/([^/]+)\/?$/.exec(pathname)?.[1];
  if (named === undefined) return null;
  try {
    return decodeURIComponent(named);
  } catch {
    return named;
  }
}

// routeOf is where the bar leads for a space: the first one is at the home
// address, every other at its own.
export function routeOf(spaces: HomeSpace[], space: HomeSpace): string {
  return space.key === spaces[0]?.key ? HOME : spaceAddress(space.key);
}

// spaceAt is the space an address opens: the one it names, where the person
// has it, and else the first one. That is the first space at the home
// address, at the address of a space the person may not open, and at the
// address of one that isn't there. Undefined for someone with no space.
export function spaceAt(spaces: HomeSpace[], pathname: string): HomeSpace | undefined {
  const key = spaceKeyAt(pathname);
  return (key === null ? undefined : spaces.find((space) => space.key === key)) ?? spaces[0];
}

// namesNoSpace says whether an address names a space this person doesn't
// have. The home page then moves to the home address, so that the address,
// a reload and a bookmark say what is on the page.
export function namesNoSpace(spaces: HomeSpace[], pathname: string): boolean {
  const key = spaceKeyAt(pathname);
  return key !== null && !spaces.some((space) => space.key === key);
}

// atHome says whether an address is the home page's: the first space's, or a
// space's own. There the page answers the top bar's search itself (H.C11).
export function atHome(pathname: string): boolean {
  return pathname === HOME || pathname === '' || spaceKeyAt(pathname) !== null;
}

// ─── the bar ─────────────────────────────────────────────────────────────────

// hrefUnder is a route as the browser's address, under the portal's base:
// "/portal" and "/spaces/manage" give "/portal/spaces/manage", and the home
// address "/portal/". `base` is the home address as the router writes it for
// a link.
export function hrefUnder(base: string, route: string): string {
  return `${base}/${route}`.replace(/\/{2,}/g, '/');
}

// barOf is what the design system's SpacesBar is given: each space as a link
// with its own address, in order. The bar draws nothing for fewer than two.
export function barOf(spaces: HomeSpace[], base: string): SpacesBarItem[] {
  return spaces.map((space) => ({ href: hrefUnder(base, routeOf(spaces, space)), name: space.name }));
}

// isPhone says whether a screen or a window is a phone's, held either way:
// less than 600 px on its short side. There the bar is the touch screen's,
// 48 px high.
export function isPhone(width: number, height: number): boolean {
  return Math.min(width, height) < 600;
}

// ─── the window's title ──────────────────────────────────────────────────────

// windowTitle is what the browser's tab, its history and a bookmark say: the
// space's name as the bar writes it, in lowercase, then the product's:
// "manage · zaentrum". The product's alone where no space is shown.
export function windowTitle(product: string, space?: string): string {
  return space ? `${space.toLowerCase()} · ${product}` : product;
}
