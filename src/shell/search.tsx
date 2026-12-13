import { createContext, createElement, useContext, useEffect, useRef, useState } from 'react';
import type { KeyboardEvent } from 'react';
import type { TopBarResultGroup, TopBarSearch } from '@nalet/design-system';
import { useLocation, useNavigate } from 'react-router-dom';
import { useLaunchpad } from '../lib/launchpad';
import { shellRoute } from '../lib/notices';
import { resolveIcon } from '../lib/icons';
import { SEARCH_LABEL, found, wordsIn, type Findable } from '../lib/search';
import { atHome, spacesOf, type HomeSpace } from '../lib/spaces';

// The search across spaces (H.C11), as the shell holds it: the words in the
// top bar's field, which the home page reads to show what matches. The words
// are not part of the address: they stay while the page is turned or
// resized, and go when the person goes to another page.

export interface ShellSearch {
  // words: what the field holds, as typed.
  words: string;
  // clear empties the field.
  clear: () => void;
  // escapes counts the times Esc cleared the field on the home page: each
  // time, the home page puts the focus on its space's first tile.
  escapes: number;
}

const Search = createContext<ShellSearch>({ words: '', clear: () => {}, escapes: 0 });

// useShellSearch is the top bar's search, for the home page. Without a shell
// around, as in the harness's launchpad view, it holds no words.
export const useShellSearch = () => useContext(Search);
export const SearchProvider = Search.Provider;

// useSearch keeps the words and gives the design system's top bar its
// search: the field, named “search apps”, and on every page but the home page
// the list of the tiles that match under it, grouped by their spaces.
export function useSearch(isAdmin: boolean): {
  value: ShellSearch;
  bar: TopBarSearch;
  onKeyDownCapture: (e: KeyboardEvent<HTMLElement>) => void;
} {
  const { pathname, key } = useLocation();
  const navigate = useNavigate();
  const [words, setWords] = useState('');
  const [escapes, setEscapes] = useState(0);
  const escaping = useRef(false);
  const home = atHome(pathname);

  // Another page, or the same one opened again, starts without words.
  useEffect(() => setWords(''), [key]);

  const spaces = useSpacesFor(isAdmin, !home && wordsIn(words) !== '');
  const clear = () => setWords('');

  // The list under the field, on a page that doesn't answer the search: each
  // space that has a match, in the bar's order, with its tiles. A tile opens
  // its app, as it does on the home page; the words go with the page.
  // Spaces alone are no words, and find nothing.
  const results: TopBarResultGroup[] | undefined =
    home || !spaces
      ? undefined
      : wordsIn(words) === ''
        ? []
        : found(spaces, words).map(({ space, tiles }) => ({
          title: space.name,
          results: tiles.map((tile) => resultOf(space, tile, navigate, clear)),
        }));

  // Esc in a field that holds words on the home page: the design system's bar
  // empties it, and the home page brings back the space with the focus on its
  // first tile. Esc while a word is being composed belongs to the composing.
  // The key is seen on its way to the field, and counted once the field is
  // empty, so that the page draws the space before it moves the focus.
  const onKeyDownCapture = (e: KeyboardEvent<HTMLElement>) => {
    escaping.current = e.key === 'Escape' && !e.nativeEvent.isComposing && home && words !== '' && !!(e.target as HTMLElement).closest?.('[role="search"]');
  };
  const onChange = (value: string) => {
    setWords(value);
    if (value === '' && escaping.current) setEscapes((n) => n + 1);
    escaping.current = false;
  };

  return {
    value: { words, clear, escapes },
    bar: { value: words, onChange, label: SEARCH_LABEL, results },
    onKeyDownCapture,
  };
}

function resultOf(space: HomeSpace, tile: Findable, navigate: ReturnType<typeof useNavigate>, clear: () => void) {
  const Icon = tile.glyph ?? resolveIcon(tile.icon);
  const icon = createElement(Icon, { size: 16, 'aria-hidden': true });
  const id = `${space.key}/${tile.key}`;
  if (tile.route) {
    const route = tile.route;
    return { id, label: tile.title, icon, onSelect: () => navigate(route) };
  }
  // A tile the registry opens in a new tab opens there from the list too.
  if (tile.newTab) {
    const href = tile.href;
    return {
      id,
      label: tile.title,
      icon,
      onSelect: () => {
        clear();
        window.open(href, '_blank', 'noopener,noreferrer');
      },
    };
  }
  // A tile that leads to a page inside the shell opens there, as on the home page.
  const route = tile.href ? shellRoute(tile.href, window.location.href) : null;
  if (route) return { id, label: tile.title, icon, onSelect: () => navigate(route) };
  return { id, label: tile.title, icon, href: tile.href };
}

// useSpacesFor is the person's spaces, for the list under the field: the
// answer the shell holds, asked for again each time the search starts on a
// page that isn't the home page, so that the list holds what the home page
// would. Undefined until the first answer; a list that couldn't be loaded is
// no space of the registry's, as on the home page.
function useSpacesFor(isAdmin: boolean, wanted: boolean): HomeSpace[] | undefined {
  const { answer, error, reload } = useLaunchpad();
  useEffect(() => {
    if (wanted) reload();
  }, [wanted, reload]);
  return answer || error ? spacesOf(answer, isAdmin) : undefined;
}
