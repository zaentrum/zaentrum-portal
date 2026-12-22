import { useEffect, useRef, useState } from 'react';
import type { MouseEvent } from 'react';
import { Language, Portal, SpacesBar, Tile, TileGroup, Text } from '@nalet/design-system';
import type { NavigateHandler, TileBadgeTone, TileStatus } from '@nalet/design-system';
import { Navigate, useHref, useLocation, useNavigate, useNavigationType } from 'react-router-dom';
import { useAuth } from 'react-oidc-context';
import type { Me } from './lib/api';
import { useLaunchpad } from './lib/launchpad';
import { CouldntLoad, CouldntLoadBanner } from './home/CouldntLoad';
import { Loading } from './home/Loading';
import { NothingToOpen } from './home/NothingToOpen';
import { useSetupStates } from './home/useSetupStates';
import { setupAsked, withSetupState } from './lib/addonSetup';
import { causeOf, noConnection, type LoadFailure } from './lib/couldntLoad';
import { adminElsewhere } from './lib/access';
import { shellRoute } from './lib/notices';
import { resolveIcon } from './lib/icons';
import { searchWords, wordsIn } from './lib/search';
import { SETTINGS_TILES, type OwnTile } from './lib/settingsTiles';
import { HOME, barOf, hrefUnder, namesNoSpace, partsOf, routeOf, spaceAt, spaceKeyAt, spacesOf, windowTitle, type HomeSpace } from './lib/spaces';
import { PRODUCT } from './lib/topBar';
import { SetupCard } from './setup/SetupCard';
import { useShellSearch } from './shell/search';
import { UnderTopBar } from './shell/Shell';
import { usePhone } from './shell/usePhone';
import './app.css';

// The home page — rendered inside the portal shell (which owns the top bar and
// sign-out). It is assembled at runtime from the portal-api registry: spaces →
// tiles → apps, and shows one space at a time: the spaces bar under the top
// bar, then the space's name as the page's title, and its tiles. The first
// space is at the home address, each space at its own. Tiles launch
// products/apps (siblings on this origin via SSO, a full-page nav) or open
// external tools in a new tab. Admins additionally have the settings space,
// whose tiles open the in-shell consoles. While the top bar's search holds
// words, no space is current: the page shows every space's tiles, each space
// a group under its name, and the design system's home page narrows them.
export function Launchpad({
  me,
}: {
  // me: who is signed in; null until portal-api has said. An admin has the
  // settings space. Someone who holds the admin role in a token issued to a
  // client the admin routes do not take has none, and the page says why.
  // askAgain is set where portal-api answered with nothing who that is.
  me: (Me & { askAgain?: () => void }) | null;
}) {
  const { pathname, key: arrival } = useLocation();
  const arrivedBy = useNavigationType();
  const search = useShellSearch();
  const words = wordsIn(search.words);
  const looking = words !== '';
  const page = useRef<HTMLDivElement>(null);

  // The answer the shell holds, asked for again each time the home page
  // opens, and again when the address names a space the held answer doesn't
  // have, as a notice's link to a space added since may. Whether the address
  // names no space of the person's is judged only from an answer asked for
  // after the person arrived at it; until then the page is loading. A request
  // that fails after an earlier answer keeps that answer, with the line that
  // says why above it, as the search does on another page; one that fails
  // with no answer held shows why in the space's place (H.C15).
  const { answer, error: err, settled, reload } = useLaunchpad();
  const [asked, setAsked] = useState({ arrival, at: settled });
  const answeredSince = settled > asked.at;
  const fresh = asked.arrival === arrival && answeredSince;
  useEffect(reload, [reload]);

  const isAdmin = !!me?.isAdmin;
  const elsewhere = adminElsewhere(me);
  // The person's spaces are known once the list and who they are have both
  // arrived: only then is it sure whether there is a settings space, a bar,
  // and a space at this address.
  const unanswered = me?.askAgain;
  const held = me && !unanswered && answer ? spacesOf(answer, isAdmin) : null;
  const unknown = !!held && namesNoSpace(held, pathname);
  useEffect(() => {
    if (!unknown || asked.arrival === arrival) return;
    setAsked({ arrival, at: settled });
    reload();
  }, [unknown, arrival, asked.arrival, settled, reload]);
  const spaces = unknown && !fresh ? null : held;
  const space = spaces ? spaceAt(spaces, pathname) : undefined;
  const astray = !!spaces && unknown;
  // An addon's setup tile says what the addon reports (H.C17), asked while
  // the tile is on the page: in its space, or among every space's tiles.
  const onPage = looking ? (spaces ?? []) : space ? [space] : [];
  const setups = useSetupStates(setupAsked(onPage.flatMap((s) => s.tiles)));
  const stated = (tiles: HomeSpace['tiles']) => tiles.map((t) => (t.setup ? withSetupState(t, setups[t.setup.addon]) : t));
  const failed = answeredSince ? err : null;
  // Signed out: no empty state, the portal signs the person in again and
  // comes back to this address. Once: a 401 that comes again right after is
  // shown as a request the server didn't accept. Where the sign-in service
  // can't be reached, the page says that there is no connection, and try
  // again tries the sign-in again.
  const auth = useAuth();
  const [signingIn, setSigningIn] = useState(false);
  const [unreached, setUnreached] = useState(false);
  const refusedSignIn = !!failed && causeOf(failed) === 'signedOut';
  const signedOut = refusedSignIn && !unreached && (signingIn || !signedInAgain);
  useEffect(() => {
    if (!signedOut || signingIn) return;
    sessionStorage.setItem(SIGNED_IN_AGAIN, '1');
    setSigningIn(true);
    const { pathname, search, hash } = window.location;
    // A sign-in that goes through leaves the page. Its promise resolves null
    // where the sign-in failed, and with something else where the browser's
    // Back brought the page back from the sign-in page: the page then starts
    // anew.
    void auth.signinRedirect({ state: { returnTo: pathname + search + hash } }).then((failed: unknown) => {
      if (failed !== null) return window.location.reload();
      sessionStorage.removeItem(SIGNED_IN_AGAIN);
      setUnreached(true);
    });
  }, [signedOut, signingIn, auth]);
  // retried: try again was pressed, and no good answer has come since.
  const retried = useRef(false);
  // pressed: the failure the banner said when its try again was pressed, until
  // a good answer.
  const [pressed, setPressed] = useState<LoadFailure | null>(null);
  useEffect(() => {
    if (!answer || err) return;
    signedInAgain = false;
    retried.current = false;
    setSigningIn(false);
    setUnreached(false);
    if (!pressed) return;
    // The banner and its button are gone: the focus they had goes to the
    // first tile, and it is taken from nothing else.
    if (document.activeElement === document.body) page.current?.querySelector<HTMLElement>('[data-nc-tile]')?.focus();
    setPressed(null);
  }, [answer, err, pressed]);
  const shownFailure = unreached ? noConnection : signedOut ? null : failed;
  // Not knowing who is signed in, the page can't say which spaces are theirs:
  // that is a problem on the server, whatever the launchpad's request did.
  const couldntLoad = unanswered ? problem : answer ? null : shownFailure;
  // While the banner's try again runs, the banner stays as it was.
  const running = !!pressed && !shownFailure && !(answeredSince && !err);
  const bannerFailure = answer && !unanswered ? (running ? pressed : shownFailure) : null;
  // try again asks once more. With no answer held, the page shows the loading
  // state until the answer comes.
  const tryAgain = () => {
    retried.current = true;
    setPressed(answer ? shownFailure : null);
    setSigningIn(false);
    setUnreached(false);
    setAsked({ arrival, at: settled });
    reload();
    unanswered?.();
  };
  // The first space is where the first-run checklist stands. Until the spaces
  // are known, the home address is the first space's.
  const first = !couldntLoad && (spaces ? space?.key === spaces[0]?.key : spaceKeyAt(pathname) === null);

  // The window's title names the space, so the browser's tabs, its history
  // and a bookmark tell the spaces apart.
  const name = astray ? undefined : space?.name;
  useEffect(() => {
    document.title = windowTitle(PRODUCT, name);
    return () => {
      document.title = PRODUCT;
    };
  }, [name]);

  // A space opened from the bar, the user menu or a link inside the portal
  // starts at its top. One the browser's back or a reload brings back keeps
  // its place.
  useEffect(() => {
    if (arrivedBy !== 'POP') window.scrollTo(0, 0);
  }, [arrivedBy, arrival]);

  // Esc in the search brings back the space it was typed in, with the focus
  // on its first tile.
  // Only an Esc pressed while this page is open counts: the page drawn anew,
  // as when the person comes back from a console, leaves the focus where it is.
  const escapesSeen = useRef(search.escapes);
  useEffect(() => {
    if (search.escapes === escapesSeen.current) return;
    escapesSeen.current = search.escapes;
    page.current?.querySelector<HTMLElement>('[data-nc-tile]')?.focus();
  }, [search.escapes]);

  // The address of a space the person may not open, or of one that isn't
  // there, opens the first space.
  if (astray) return <Navigate to={HOME} replace />;

  return (
    <div className="lp">
      {spaces && space && <Spaces spaces={spaces} current={looking ? undefined : space} clearSearch={search.clear} />}

      {/* Asking again failed with an answer held: the banner that says why is
          about every space, so it stands directly under the spaces bar, above
          the first space's checklist. */}
      {bannerFailure && <CouldntLoadBanner failure={bannerFailure} running={running} onTryAgain={tryAgain} refocus={retried} />}

      {/* The first-run checklist, above the first space's title and tiles, for
          an admin until one marks setup done. It renders nothing for anyone
          else. It stands outside the home page component, which takes the
          arrow keys of everything inside it: the checklist has a field. While
          the search holds words, no space is shown, and the first one's
          checklist steps aside with it. */}
      {first && !looking && <SetupCard isAdmin={isAdmin} />}

      {couldntLoad && <CouldntLoad failure={couldntLoad} isAdmin={isAdmin} onTryAgain={tryAgain} />}
      {!spaces && !couldntLoad && <Loading />}
      {/* An empty list of spaces is no error: the account may open nothing (H.C16). */}
      {spaces && spaces.length === 0 && <NothingToOpen />}

      {/* One space: the design system's home page, with the space's name as
          its title, the page's main heading, and no search box of its own:
          the search is the top bar's. A space whose tiles are of several
          kinds, settings alone, has a tile group for each (H.C6). While it
          holds words, every space's tiles, each space a tile group under its
          name, in the bar's order; the home page narrows them, says how many
          match and when none does. It stays the same home page either way, so
          that what it says to a screen reader is heard as the words change. */}
      {spaces && space && (
        <Language words={searchWords}>
          <Portal ref={page} title={looking ? undefined : space.name} searchable={false} query={looking ? words : undefined}>
            {looking ? (
              spaces.map((s) => (
                <TileGroup key={s.key} legend={s.name}>
                  <SpaceTiles own={s.own ? SETTINGS_TILES : []} tiles={stated(s.tiles)} />
                </TileGroup>
              ))
            ) : (
              partsOf(space).map((part) =>
                part.name ? (
                  <TileGroup key={part.name} legend={part.name}>
                    <SpaceTiles own={part.own} tiles={stated(part.tiles)} />
                  </TileGroup>
                ) : (
                  <div key="" className="lp__tiles">
                    <SpaceTiles own={part.own} tiles={stated(part.tiles)} />
                  </div>
                ),
              )
            )}
          </Portal>
        </Language>
      )}

      {first && !looking && elsewhere && (
        <Text variant="dim" as="p">
          you hold the {elsewhere.role} role, but signed in through {elsewhere.client ? `the client ${elsewhere.client}` : 'a client'}, which
          the portal does not take for admin requests — so its consoles stay closed. An operator names the portal&apos;s own clients in
          PORTAL_ADMIN_CLIENTS.
        </Text>
      )}
    </div>
  );
}

// An answer that came and can't be shown (H.C15).
const problem: LoadFailure = { status: null, unreachable: false };

// The mark that the portal is signing the person in again after a 401. The
// document the sign-in comes back to takes it from the tab's storage at once:
// a duplicated tab copies that storage, and must not start out as one that
// has signed in again already. It holds until the next good answer.
const SIGNED_IN_AGAIN = 'portal.signedInAgain';
let signedInAgain = sessionStorage.getItem(SIGNED_IN_AGAIN) !== null;
sessionStorage.removeItem(SIGNED_IN_AGAIN);

// The spaces bar, the design system's, in the shell's place under the top
// bar: each space a link with its own address, the current one marked. It
// draws nothing for someone with one space. On a phone, held either way, it
// is the touch screen's bar, where each space is 48 px high. While the search
// holds words, no space is current.
function Spaces({ spaces, current, clearSearch }: { spaces: HomeSpace[]; current?: HomeSpace; clearSearch: () => void }) {
  const navigate = useNavigate();
  const { pathname } = useLocation();
  const base = useHref(HOME);
  const phone = usePhone();
  const links = barOf(spaces, base);

  // A press that opens a space here is the router's: a step in the browser's
  // history, with the focus left on the space's link. The current space goes
  // back to its top. A press while the search holds words clears it and
  // opens that space, the one it was typed in too.
  const open: NavigateHandler = (event, href) => {
    const space = spaces[links.findIndex((link) => link.href === href)];
    if (!space) return;
    event.preventDefault();
    clearSearch();
    const shown = spaceAt(spaces, pathname);
    if (space.key === shown?.key) window.scrollTo(0, 0);
    else navigate(routeOf(spaces, space));
  };

  return (
    <UnderTopBar>
      <SpacesBar spaces={links} current={current && hrefUnder(base, routeOf(spaces, current))} onNavigate={open} data-nc-screen={phone ? 'touch' : undefined} />
    </UnderTopBar>
  );
}

// Tiles of a space: the portal's own, then the ones answered. A badge or a
// status the registry answers for a tile is drawn as it is: an admin wrote it
// there (H.C9).
function SpaceTiles({ own, tiles }: { own: readonly OwnTile[]; tiles: ReturnType<typeof withSetupState>[] }) {
  const navigate = useNavigate();
  // A tile that leads to a page inside the shell, as the settings space's
  // that the server answers do (H.C4), opens there as a route, without a
  // reload; a press with a modifier key is the browser's, as on any link.
  const opensInShell = (t: (typeof tiles)[number]) => {
    const route = t.open !== 'newtab' && t.href ? shellRoute(t.href, window.location.href) : null;
    if (!route) return undefined;
    return (e: MouseEvent<HTMLElement>) => {
      if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
      e.preventDefault();
      navigate(route);
    };
  };
  return (
    <>
      <SettingsTiles tiles={own} />
      {tiles.map((t) => (
        <Tile
          key={t.key}
          variant="app"
          title={t.title}
          description={t.description || undefined}
          icon={resolveIcon(t.icon)}
          status={(t.status || undefined) as TileStatus | undefined}
          badge={t.badge || undefined}
          badgeTone={(t.badgeTone || undefined) as TileBadgeTone | undefined}
          disabled={t.disabled || undefined}
          href={t.href || undefined}
          onClick={opensInShell(t)}
          // the tile's open mode (settings-editable): newtab renders a
          // target=_blank link with the external glyph; inline navigates here.
          external={t.open === 'newtab' || undefined}
        />
      ))}
    </>
  );
}

// The settings space's own tiles (lib/settingsTiles.ts), which open the
// consoles inside the shell.
function SettingsTiles({ tiles }: { tiles: readonly OwnTile[] }) {
  const nav = useNavigate();
  return (
    <>
      {tiles.map((t) => (
        <Tile key={t.key} variant="app" title={t.title} description={t.description} icon={t.icon} onClick={() => nav(t.route)} />
      ))}
    </>
  );
}
