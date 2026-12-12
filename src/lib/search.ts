// The search across spaces (H.C11): the one search, in the top bar. While it
// holds words, the home page shows every space's tiles in groups named after
// their spaces, and the design system's home page narrows them; on any other
// page the bar lists the same tiles under the field. This file decides what
// counts as words, which tiles match, and the words the search speaks. Pure,
// so npm test runs it under node.
import type { WordsOverride } from '@nalet/design-system';
import type { HomeSpace } from './spaces.ts';
import { SETTINGS_TILES, type OwnTile } from './settingsTiles.ts';

// The search's name, which the design system's bar also gives its field and
// the icon it folds into; the placeholder is the name with an ellipsis,
// “search apps…”.
export const SEARCH_LABEL = 'search apps';

// wordsIn is what the search looks for: what was typed, without the spaces
// around it. Spaces alone are no words.
export function wordsIn(typed: string): string {
  return typed.trim();
}

// What a screen reader hears while the search holds words, and the sentence
// when nothing matches (section Words). The design system's home page says
// the count and the sentence; the bar says the count over its list, and
// names the icon the search folds into on a phone as it names the field.
const counted = { one: '{n} app matches', other: '{n} apps match' };
export const searchWords: WordsOverride = {
  portal: { matches: counted, noMatch: 'No apps match “{query}”. Try another word.' },
  topBar: { results: counted, search: SEARCH_LABEL },
};

// A tile as the search reads it.
export interface Findable {
  key: string;
  title: string;
  description: string;
  // icon: the registry's name of the tile's icon; glyph: the settings
  // space's own tiles' icon.
  icon: string;
  glyph?: OwnTile['icon'];
  // href: where a tile of the registry leads; route: the console a tile of
  // the settings space opens inside the shell.
  href?: string;
  route?: string;
  newTab?: boolean;
}

// matches says whether a tile stays while the search holds words: its name or
// its description holds them, whatever its case. The rule is the design
// system's home page's, which narrows the tiles on the home page itself.
export function matches(tile: { title: string; description?: string }, words: string): boolean {
  const looked = wordsIn(words).toLowerCase();
  if (!looked) return true;
  return `${tile.title} ${tile.description ?? ''}`.trim().toLowerCase().includes(looked);
}

// tilesOf is what a space holds, as the home page draws it: the settings
// space's own tiles first, then the ones the registry answered. A tile that
// can't be opened is left out: it is nothing to go to.
export function tilesOf(space: HomeSpace): Findable[] {
  const own: Findable[] = space.own ? SETTINGS_TILES.map((t) => ({ key: t.key, title: t.title, description: t.description, icon: '', glyph: t.icon, route: t.route })) : [];
  const registry: Findable[] = space.tiles
    .filter((t) => !t.disabled && !!t.href)
    .map((t) => ({ key: t.key, title: t.title, description: t.description, icon: t.icon, href: t.href, newTab: t.open === 'newtab' }));
  return [...own, ...registry];
}

// found is what the search finds: for each space, in the bar's order, its
// tiles that match, and no space that has none.
export function found(spaces: HomeSpace[], words: string): { space: HomeSpace; tiles: Findable[] }[] {
  return spaces
    .map((space) => ({ space, tiles: tilesOf(space).filter((t) => matches(t, words)) }))
    .filter((group) => group.tiles.length > 0);
}
