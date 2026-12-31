import { StrictMode, Suspense, lazy, useEffect } from 'react';
import { createRoot } from 'react-dom/client';
import { MemoryRouter, Route, Routes, useNavigate, useParams } from 'react-router-dom';
import '@nalet/design-system/styles.css';
import '../src/app.css';
import { App } from '../src/App';
import { OperatorConsole } from '../src/operator/OperatorConsole';
import { SettingsConsole } from '../src/settings/SettingsConsole';
import { Launchpad } from '../src/Launchpad';
import { PeopleConsole } from '../src/people/PeopleConsole';
import { LeftOut } from '../src/people/limits';
import { NOT_HELD_YET, type LimitName } from '../src/lib/people';
import { MailPage } from '../src/mail/MailPage';
import { BackupsPage } from '../src/backups/BackupsPage';
import { StoragePage } from '../src/storage/StoragePage';
// Loaded on its own, as the app loads it: a test takes the file away.
import { automationsCode } from '../src/lib/automationsLoad';
import { AlertsPage } from '../src/alerts/AlertsPage';
import { InvitePage } from '../src/invite/InvitePage';
import { Shell } from '../src/shell/Shell';
import { PORTAL_API, useMe } from '../src/lib/api';
import { useConsoleSheet } from '../src/apps/consoleSheet';
import { LaunchpadProvider } from '../src/lib/launchpad';

// ?view=settings renders the registry console instead, ?view=launchpad the
// launchpad with its setup checklist, ?view=people the people console,
// ?view=shell the launchpad inside the shell — its top bar, the notices bell,
// the user menu — ?view=app the app as built, with its sign-in states
// (&signin=unreachable), ?view=invite&token=… the invite page a link opens
// (without the shell: it needs no sign-in). Any portal view can be added here — the
// point is that each one becomes viewable without a cluster.
const params = new URLSearchParams(location.search);
const view = params.get('view');
// The shell as the app mounts it: who is signed in decides what it and the
// launchpad offer, and the consoles the harness can play are at their routes.
// A hosted console as the shell mounts one at /app/<key>: the harness has no
// federation to load a remote's bundle, so this stand-in takes its place and
// links the console's stylesheet as AppHost does.
const HostedConsole = () => {
  const { key = '' } = useParams();
  useConsoleSheet(`${PORTAL_API}/apps/${encodeURIComponent(key)}/`, key);
  return <p className="harness-console" style={{ padding: 24 }}>the {key} console, hosted in the shell</p>;
};
// ?limits=all|age: the people console with every limit, or with the age cap
// alone; without it, with those the platform holds people to today.
const limits = params.get('limits');
const leftOut: readonly LimitName[] =
  limits === 'all' ? [] : limits === 'age' ? ['libraries', 'downloads', 'maxHeight', 'maxStreams'] : NOT_HELD_YET;
const People = () => (
  <LeftOut.Provider value={leftOut}>
    <PeopleConsole />
  </LeftOut.Provider>
);
// The routes are kept in memory, so the browser's own back and forward don't
// move them: window.harnessGo(-1) and harnessGo(1) do.
const History = () => {
  const navigate = useNavigate();
  useEffect(() => {
    (window as unknown as { harnessGo: (by: number) => void }).harnessGo = (by) => navigate(by);
  }, [navigate]);
  return null;
};
const AutomationsPages = lazy(automationsCode);
const InShell = () => {
  const me = useMe();
  const isAdmin = !!me?.isAdmin;
  return (
    <>
    <History />
    <Routes>
      <Route element={<Shell isAdmin={isAdmin} />}>
        <Route element={<Launchpad me={me} />}>
          <Route index element={null} />
          <Route path="spaces/:key" element={null} />
        </Route>
        <Route path="settings/*" element={<SettingsConsole />} />
        <Route path="operator/*" element={<OperatorConsole />} />
        <Route path="people/*" element={<People />} />
        <Route path="mail/*" element={<MailPage />} />
        <Route path="alerts/*" element={<AlertsPage />} />
        <Route path="backups/*" element={<BackupsPage />} />
        <Route path="storage/*" element={<StoragePage />} />
        <Route path="automations/*" element={<Suspense><AutomationsPages /></Suspense>} />
        <Route path="app/:key" element={<HostedConsole />} />
        <Route path="*" element={<p style={{ padding: 24 }}>a page inside the shell: a notice's link opened it</p>} />
      </Route>
    </Routes>
    </>
  );
};
const View =
  view === 'settings'
    ? SettingsConsole
    : view === 'launchpad'
      ? () => (
          <LaunchpadProvider>
            <Launchpad me={{ username: 'harness', roles: [], isAdmin: true }} />
          </LaunchpadProvider>
        )
      : view === 'people'
        ? // Alone, the console takes the window's height, as the shell gives it.
          () => (
            <div style={{ display: 'flex', flexDirection: 'column', height: '100vh' }}>
              <People />
            </div>
          )
        : OperatorConsole;

// ?charts=off plays an older portal-api without chart addons, ?charts=nocrd a
// cluster without the ZaentrumAddon resource. The mock server reads it from a
// cookie, which the dev proxy passes on.
document.cookie = `mock-charts=${params.get('charts') ?? ''}; path=/; SameSite=Lax`;
// ?controller=olm|manifest|appliance|unknown|none picks how the operator
// reports its own controller — `none` being every operator older than the
// field, which the console has to render too.
document.cookie = `mock-controller=${params.get('controller') ?? ''}; path=/; SameSite=Lax`;
// ?verification=passed|running|requested|stalled|never|off|unreadable|old picks the
// record the platform's verification starts from (failed by default) — `old`
// being a portal-api older than the field, which sends none.
document.cookie = `mock-verification=${params.get('verification') ?? ''}; path=/; SameSite=Lax`;
// ?setup=filled|scanning|https|ready|done|unknown|old picks where first-run
// setup starts (a fresh appliance by default); ?gpu=1 gives the cluster a GPU
// node.
document.cookie = `mock-setup=${params.get('setup') ?? ''}; path=/; SameSite=Lax`;
document.cookie = `mock-gpu=${params.get('gpu') ?? ''}; path=/; SameSite=Lax`;
// ?people=external|unavailable: people in an identity provider, or a People
// page without its client's secret. ?libraries=one|empty|more|none: a catalog
// with one library, none yet, a fourth, or one that does not say.
// ?change=stops: a promotion stops part way.
document.cookie = `mock-people=${params.get('people') ?? ''}; path=/; SameSite=Lax`;
document.cookie = `mock-libraries=${params.get('libraries') ?? ''}; path=/; SameSite=Lax`;
document.cookie = `mock-change=${params.get('change') ?? ''}; path=/; SameSite=Lax`;
// ?security=nolock|stays|down: chino-api does not answer about codes, the
// identity provider keeps a second factor, or one person can't be read.
document.cookie = `mock-security=${params.get('security') ?? ''}; path=/; SameSite=Lax`;
// ?notices=none|old|down|space: no notices yet, a portal-api without notices (no
// bell), one that does not answer, or one more notice that links to the space
// at /portal/spaces/extra and one to another page inside the shell.
document.cookie = `mock-notices=${params.get('notices') ?? ''}; path=/; SameSite=Lax`;
// ?settings=old: a portal-api from before H.C4, which answers no settings
// space: the home page draws it itself for an admin.
document.cookie = `mock-settings=${params.get('settings') ?? ''}; path=/; SameSite=Lax`;
// ?me=viewer: someone who is not an admin is signed in.
document.cookie = `mock-me=${params.get('me') ?? ''}; path=/; SameSite=Lax`;
// ?mail=ready|applying|missing|external|external-off|unmanaged|nobody|unread|
// testfail|forbidden|down: where mail stands on the mail page (not set up by
// default).
document.cookie = `mock-mail=${params.get('mail') ?? ''}; path=/; SameSite=Lax`;
// ?backups=none|failed|old|disk|off|no-volume|running|restore-asked|
// restore-failed|restore-refused|external|unmanaged|forbidden: where the
// platform stands on the backups page (mock-backups.mjs).
document.cookie = `mock-backups=${params.get('backups') ?? ''}; path=/; SameSite=Lax`;
// ?storage=partial|full|failed|unmeasured|nocatalog|empty|external|unmanaged|
// down|refused|slow: what the storage page is answered (mock-storage.mjs).
document.cookie = `mock-storage=${params.get('storage') ?? ''}; path=/; SameSite=Lax`;
// ?automations=loaded|paused|copied|removed|none|down|old|slow and
// ?automations-on=1: what the automations' pages are answered, and whether
// automations run (mock-automations.mjs).
document.cookie = `mock-automations=${params.get('automations') ?? ''}; path=/; SameSite=Lax`;
document.cookie = `mock-automations-on=${params.get('automations-on') ?? ''}; path=/; SameSite=Lax`;
// ?told=some|old|down: what automations told an admin; ?switch=unrun|forbidden|
// refused|cluster: the automations' switch is refused (mock-automations.mjs).
document.cookie = `mock-questions=${params.get('questions') ?? ''}; path=/; SameSite=Lax`;
document.cookie = `mock-answer=${params.get('answer') ?? ''}; path=/; SameSite=Lax`;
document.cookie = `mock-away=${params.get('away') ?? ''}; path=/; SameSite=Lax`;
document.cookie = `mock-facts=${params.get('facts') ?? ''}; path=/; SameSite=Lax`;
document.cookie = `mock-told=${params.get('told') ?? ''}; path=/; SameSite=Lax`;
document.cookie = `mock-switch=${params.get('switch') ?? ''}; path=/; SameSite=Lax`;
// ?palette=unanswered|leftout: what the editor's palette says.
document.cookie = `mock-palette=${params.get('palette') ?? ''}; path=/; SameSite=Lax`;
// ?inner=1: automations inside others and runs begun by a failure
// (mock-inner.mjs).
document.cookie = `mock-inner=${params.get('inner') ?? ''}; path=/; SameSite=Lax`;
// ?again=1|old|forbidden|changed|not-told: failed runs that are run again
// (mock-again.mjs).
document.cookie = `mock-again=${params.get('again') ?? ''}; path=/; SameSite=Lax`;
// ?test=1|old|none|runs|slow|held|…: a flow that is tested, and ?starts=1 with a
// start of every kind (mock-test.mjs).
document.cookie = `mock-test=${params.get('test') ?? ''}; path=/; SameSite=Lax`;
document.cookie = `mock-starts=${params.get('starts') ?? ''}; path=/; SameSite=Lax`;
// ?alerts=some|ended|unread|older|unmanaged|refused|down|old: what the alerts
// page and an admin's bell are answered (mock-alerts.mjs).
document.cookie = `mock-alerts=${params.get('alerts') ?? ''}; path=/; SameSite=Lax`;

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    {view === 'invite' ? (
      <MemoryRouter initialEntries={[`/invite/${params.get('token') ?? ''}`]}>
        <InvitePage />
      </MemoryRouter>
    ) : view === 'app' ? (
      // The app itself, with its own routes and what it shows in their place
      // while nobody is signed in or a sign-in failed.
      <MemoryRouter basename="/portal" initialEntries={[`/portal${params.get('at') ?? '/'}`]}>
        <History />
        <App />
      </MemoryRouter>
    ) : view === 'shell' ? (
      // The shell is the window's frame, so it takes all of it. ?at=/operator
      // opens it at a route. Its routes are under /portal, as the built app's.
      <MemoryRouter basename="/portal" initialEntries={[`/portal${params.get('at') ?? '/'}`]}>
        <InShell />
      </MemoryRouter>
    ) : (
      // The settings console links into addon consoles, so it needs a router.
      <MemoryRouter>
        <div className="harness-page">
          <View />
        </div>
      </MemoryRouter>
    )}
  </StrictMode>,
);
