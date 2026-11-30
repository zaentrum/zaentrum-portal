import { useEffect, useState, useSyncExternalStore } from 'react';
import { Portal, SpacesBar, Tile, Heading, Text, Spinner } from '@nalet/design-system';
import type { NavigateHandler, TileBadgeTone, TileStatus } from '@nalet/design-system';
import { Settings, Boxes, ScrollText, Radio, Database, LifeBuoy, Users } from 'lucide-react';
import { Navigate, useHref, useLocation, useNavigate, useNavigationType } from 'react-router-dom';
import { usePortalApi, type Launchpad as LaunchpadData, type Me } from './lib/api';
import { adminElsewhere } from './lib/access';
import { resolveIcon } from './lib/icons';
import { HOME, barOf, hrefUnder, isPhone, namesNoSpace, routeOf, spaceAt, spaceKeyAt, spacesOf, windowTitle, type HomeSpace } from './lib/spaces';
import { PRODUCT } from './lib/topBar';
import { SetupCard } from './setup/SetupCard';
import { UnderTopBar } from './shell/Shell';
import './app.css';

// The home page — rendered inside the portal shell (which owns the top bar and
// sign-out). It is assembled at runtime from the portal-api registry: spaces →
// tiles → apps, and shows one space at a time: the spaces bar under the top
// bar, then the space's name as the page's title, and its tiles. The first
// space is at the home address, each space at its own. Tiles launch
// products/apps (siblings on this origin via SSO, a full-page nav) or open
// external tools in a new tab. Admins additionally have the settings space,
// whose tiles open the in-shell consoles.
export function Launchpad({
  me,
}: {
  // me: who is signed in; null until portal-api has said. An admin has the
  // settings space. Someone who holds the admin role in a token issued to a
  // client the admin routes do not take has none, and the page says why.
  me: Me | null;
}) {
  const api = usePortalApi();
  const [lp, setLp] = useState<LaunchpadData | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const { pathname, key: arrival } = useLocation();
  const arrivedBy = useNavigationType();

  useEffect(() => {
    let live = true;
    api<LaunchpadData>('/launchpad')
      .then((d) => live && setLp(d))
      .catch((e) => live && setErr(e instanceof Error ? e.message : String(e)));
    return () => {
      live = false;
    };
  }, [api]);

  const isAdmin = !!me?.isAdmin;
  const elsewhere = adminElsewhere(me);
  // The person's spaces are known once the list and who they are have both
  // arrived: only then is it sure whether there is a settings space, a bar,
  // and a space at this address. A list that couldn't be loaded is no list:
  // an admin still has settings, which the portal draws itself, under the
  // line that says so.
  const spaces = me && (lp || err) ? spacesOf(lp, isAdmin) : null;
  const space = spaces ? spaceAt(spaces, pathname) : undefined;
  const astray = !!spaces && namesNoSpace(spaces, pathname);
  // The first space is where the first-run checklist stands. Until the spaces
  // are known, the home address is the first space's.
  const first = spaces ? space?.key === spaces[0]?.key : spaceKeyAt(pathname) === null;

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

  // The address of a space the person may not open, or of one that isn't
  // there, opens the first space.
  if (astray) return <Navigate to={HOME} replace />;

  return (
    <div className="lp">
      {spaces && space && <Spaces spaces={spaces} current={space} />}

      <div className="lp__head">
        <Heading level={2} chevron>
          welcome back
        </Heading>
        <Text variant="muted">your spaces and apps</Text>
      </div>

      {/* The first-run checklist, above the first space's title and tiles, for
          an admin until one marks setup done. It renders nothing for anyone
          else. It stands outside the home page component, which takes the
          arrow keys of everything inside it: the checklist has a field. */}
      {first && <SetupCard isAdmin={isAdmin} />}

      {err && <p style={{ color: 'var(--signal-red, #F85149)' }}>couldn’t load your launchpad: {err}</p>}
      {!spaces && !err && (
        <div className="lp__state">
          <Spinner /> <Text variant="muted">loading your launchpad…</Text>
        </div>
      )}

      {/* One space: the design system's home page, with the space's name as
          its title, the page's main heading, and no search box of its own. */}
      {space && (
        <Portal title={space.name} searchable={false}>
          <div className="lp__tiles">
            <SpaceTiles space={space} />
          </div>
        </Portal>
      )}

      {first && elsewhere && (
        <Text variant="dim" as="p">
          you hold the {elsewhere.role} role, but signed in through {elsewhere.client ? `the client ${elsewhere.client}` : 'a client'}, which
          the portal does not take for admin requests — so its consoles stay closed. An operator names the portal&apos;s own clients in
          PORTAL_ADMIN_CLIENTS.
        </Text>
      )}

      <footer className="lp__foot">
        <Text variant="dim">zaentrum · demo</Text>
      </footer>
    </div>
  );
}

const onResize = (changed: () => void) => {
  window.addEventListener('resize', changed);
  return () => window.removeEventListener('resize', changed);
};

// The spaces bar, the design system's, in the shell's place under the top
// bar: each space a link with its own address, the current one marked. It
// draws nothing for someone with one space. On a phone, held either way, it
// is the touch screen's bar, where each space is 48 px high.
function Spaces({ spaces, current }: { spaces: HomeSpace[]; current: HomeSpace }) {
  const navigate = useNavigate();
  const base = useHref(HOME);
  const phone = useSyncExternalStore(onResize, () => isPhone(window.innerWidth, window.innerHeight));
  const links = barOf(spaces, base);

  // A press that opens a space here is the router's: a step in the browser's
  // history, with the focus left on the space's link. The current space goes
  // back to its top.
  const open: NavigateHandler = (event, href) => {
    const space = spaces[links.findIndex((link) => link.href === href)];
    if (!space) return;
    event.preventDefault();
    if (space.key === current.key) window.scrollTo(0, 0);
    else navigate(routeOf(spaces, space));
  };

  return (
    <UnderTopBar>
      <SpacesBar spaces={links} current={hrefUnder(base, routeOf(spaces, current))} onNavigate={open} data-nc-screen={phone ? 'touch' : undefined} />
    </UnderTopBar>
  );
}

// A space's tiles. They are all of one kind, so they stand under the space's
// title without a group's name.
function SpaceTiles({ space }: { space: HomeSpace }) {
  return (
    <>
      {space.own && <SettingsTiles />}
      {space.tiles.map((t) => (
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
          // the tile's open mode (settings-editable): newtab renders a
          // target=_blank link with the external glyph; inline navigates here.
          external={t.open === 'newtab' || undefined}
        />
      ))}
    </>
  );
}

// The settings space's tiles, which the portal draws itself: they open the
// consoles inside the shell.
function SettingsTiles() {
  const nav = useNavigate();
  return (
    <>
      <Tile
        variant="app"
        title="registry"
        description="register apps, spaces & tiles"
        icon={Settings}
        badge="admin"
        badgeTone="info"
        onClick={() => nav('/settings')}
      />
      <Tile
        variant="app"
        title="People"
        description="accounts · invites · rating caps"
        icon={Users}
        badge="admin"
        badgeTone="info"
        onClick={() => nav('/people')}
      />
      <Tile
        variant="app"
        title="operator"
        description="instances · scale · update"
        icon={Boxes}
        status="online"
        badge="admin"
        badgeTone="info"
        onClick={() => nav('/operator')}
      />
      <Tile
        variant="app"
        title="logs"
        description="container logs · redacted"
        icon={ScrollText}
        badge="admin"
        badgeTone="info"
        onClick={() => nav('/logs')}
      />
      <Tile
        variant="app"
        title="events"
        description="kafka topology · live tail"
        icon={Radio}
        badge="admin"
        badgeTone="info"
        onClick={() => nav('/events')}
      />
      <Tile
        variant="app"
        title="database"
        description="curated tables · read-only"
        icon={Database}
        badge="admin"
        badgeTone="info"
        onClick={() => nav('/database')}
      />
      <Tile
        variant="app"
        title="export"
        description="support bundle · redacted"
        icon={LifeBuoy}
        badge="admin"
        badgeTone="info"
        onClick={() => nav('/export')}
      />
    </>
  );
}
