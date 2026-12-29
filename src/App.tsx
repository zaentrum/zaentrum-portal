import { Suspense, lazy, useEffect, useSyncExternalStore } from 'react';
import type { ReactNode } from 'react';
import { useAuth } from 'react-oidc-context';
import { Navigate, Route, Routes, useLocation } from 'react-router-dom';
import { Button, EmptyState, Spinner, Text } from '@nalet/design-system';
import { LoadBoundary } from './shell/LoadBoundary';
import { AUTOMATIONS_FAILED } from './lib/automationsFailed';
import { Shell } from './shell/Shell';
import { Launchpad } from './Launchpad';
import { AppHost } from './apps/AppHost';
import { SettingsConsole } from './settings/SettingsConsole';
import { OperatorConsole } from './operator/OperatorConsole';
import { LogsConsole } from './debug/LogsConsole';
import { KafkaConsole } from './debug/KafkaConsole';
import { DbConsole } from './debug/DbConsole';
import { ExportConsole } from './debug/ExportConsole';
import { PeopleConsole } from './people/PeopleConsole';
import { forgetOthersPeople } from './people/drafts';
import { MailPage, forgetOthersEdits } from './mail/MailPage';
import { BackupsPage } from './backups/BackupsPage';
import { StoragePage } from './storage/StoragePage';
import { AlertsPage } from './alerts/AlertsPage';
import { forgetOthersThresholds } from './alerts/kept';
import { InvitePage } from './invite/InvitePage';
import { useMe } from './lib/api';
import { automationsCode } from './lib/automationsLoad';
import { isInvitePath } from './lib/people';
import { following, keptWhileRestoring, onFollowing, stopFollowing } from './lib/restoring';
import { backupsWords } from './lib/backups';
import { FROM_APP, saidByThePage } from './lib/signIn';
import { Splash } from './Splash';

// The automations' pages (R.C38), loaded when one is opened.
const AutomationsPages = lazy(automationsCode);
// You sign into zaentrum (the portal) once; products + apps ride the same SSO
// session. Unauthenticated hits bounce to Keycloak — all but an invite link,
// whose person has no password to sign in with yet.
export function App() {
  const auth = useAuth();
  const { pathname } = useLocation();
  const inviting = isInvitePath(pathname);
  const restore = useSyncExternalStore(onFollowing, following);

  // Signs in, and comes back to where the user is; onSigninCallback restores
  // it.
  const signIn = () => {
    const { pathname, search, hash } = window.location;
    const returnTo = pathname.startsWith('/portal/auth/') ? '/portal/' : pathname + search + hash;
    void auth.signinRedirect({ state: { returnTo, from: FROM_APP } });
  };

  // A restore is followed on the backups page alone (R.C15). Left for another
  // page it is let go, and the backups page finds it in the status again. The
  // sign-in's own callback is on the way to a page, not one.
  // A sign-in that failed meanwhile went unsaid: let go, it is signed in anew.
  // Read as the page is drawn, as the restoring page, leaving, lets go first.
  const unsaid = !!auth.error && keptWhileRestoring(auth);
  useEffect(() => {
    if (pathname.startsWith('/backups') || pathname.startsWith('/auth/')) return;
    stopFollowing();
    if (unsaid) signIn();
  }, [pathname]);

  useEffect(() => {
    // While a restore is followed nobody is sent to sign in: the restoring
    // page says when (R.C15).
    if (inviting || (following() && pathname.startsWith('/backups'))) return;
    if (!auth.isLoading && !auth.isAuthenticated && !auth.activeNavigator && !auth.error) signIn();
  }, [inviting, pathname, restore !== null, auth.isLoading, auth.isAuthenticated, auth.activeNavigator, auth.error]);

  if (inviting) return <InvitePage />;
  // Where the sign-in the home page asked for after a 401 fails, the app
  // stays: the home page says so itself, with try again (H.C15). So it does
  // while a restore is followed: the sign-in service is down with the platform
  // (R.C15).
  if (auth.error && !saidByThePage(auth) && !keptWhileRestoring(auth)) {
    return (
      <Splash message={`sign-in failed: ${auth.error.message}`}>
        <Button variant="primary" loading={auth.activeNavigator === 'signinRedirect'} onClick={signIn}>
          {backupsWords.buttons.signIn}
        </Button>
      </Splash>
    );
  }
  if (!auth.isAuthenticated) {
    // A page loaded again while it restores may hold no sign-in it can use,
    // and the sign-in service is down with the platform: the restoring page
    // stays, outside the shell, which needs one.
    if (restore && pathname.startsWith('/backups') && !(auth.isLoading && !auth.activeNavigator)) {
      return (
        <main className="bkp-alone">
          <BackupsPage />
        </main>
      );
    }
    return <Splash message="signing you in…" />;
  }
  return <AuthedApp />;
}

// AuthedApp resolves the caller's identity (for admin gating) and mounts the
// launchpad shell. The launchpad is assembled from the portal-api registry; the
// katalog console is now its own service (a registry app at /katalog/), so it is
// no longer routed in-shell.
function AuthedApp() {
  const me = useMe();
  const isAdmin = !!me?.isAdmin;
  // Another user signed in without a reload: what the one before typed on the
  // mail or the alerts page or about a person and didn't save is dropped,
  // whatever page is shown.
  const who = useAuth().user?.profile.sub;
  useEffect(() => {
    forgetOthersEdits(who);
    forgetOthersPeople(who);
    forgetOthersThresholds(who);
  }, [who]);

  return (
    <Routes>
      <Route element={<Shell isAdmin={isAdmin} />}>
        {/* The home page: the first space at the home address, each space at
            its own. One element for both, so the page and its list stay as
            they are from space to space. */}
        <Route element={<Launchpad me={me} />}>
          <Route index element={null} />
          <Route path="spaces/:key" element={null} />
        </Route>
        {/* A registered app, hosted inside this shell (see AppHost). */}
        <Route path="app/:key" element={<AppHost />} />
        <Route
          path="settings/*"
          element={
            <RequireAdmin me={me}>
              <SettingsConsole />
            </RequireAdmin>
          }
        />
        <Route
          path="operator/*"
          element={
            <RequireAdmin me={me}>
              <OperatorConsole />
            </RequireAdmin>
          }
        />
        <Route
          path="logs/*"
          element={
            <RequireAdmin me={me}>
              <LogsConsole />
            </RequireAdmin>
          }
        />
        <Route
          path="events/*"
          element={
            <RequireAdmin me={me}>
              <KafkaConsole />
            </RequireAdmin>
          }
        />
        <Route
          path="database/*"
          element={
            <RequireAdmin me={me}>
              <DbConsole />
            </RequireAdmin>
          }
        />
        <Route
          path="people/*"
          element={
            <RequireAdmin me={me}>
              <PeopleConsole />
            </RequireAdmin>
          }
        />
        <Route
          path="mail/*"
          element={
            <RequireAdmin me={me}>
              <MailPage />
            </RequireAdmin>
          }
        />
        <Route
          path="alerts/*"
          element={
            <RequireAdmin me={me}>
              <AlertsPage />
            </RequireAdmin>
          }
        />
        <Route path="backups/*" element={<Backups me={me} />} />
        <Route
          path="storage/*"
          element={
            <RequireAdmin me={me}>
              <StoragePage />
            </RequireAdmin>
          }
        />
        <Route
          path="automations/*"
          element={
            <RequireAdmin me={me}>
              <LoadBoundary
                instead={
                  <EmptyState
                    illustration="error"
                    title={AUTOMATIONS_FAILED}
                    actions={<Button onClick={() => window.location.reload()}>{backupsWords.buttons.tryAgain}</Button>}
                  />
                }
              >
                <Suspense>
                  <AutomationsPages />
                </Suspense>
              </LoadBoundary>
            </RequireAdmin>
          }
        />
        <Route
          path="export/*"
          element={
            <RequireAdmin me={me}>
              <ExportConsole />
            </RequireAdmin>
          }
        />
        <Route path="*" element={<Navigate to="/" replace />} />
      </Route>
    </Routes>
  );
}

// The backups page. While a restore is followed it shows whatever is known of
// the caller: portal-api is away, so that a page loaded again could not learn
// who they are, and the restoring page asks nothing an admin alone may have
// that portal-api would not refuse them.
function Backups({ me }: { me: ReturnType<typeof useMe> }) {
  const restore = useSyncExternalStore(onFollowing, following);
  return (
    <RequireAdmin me={me} admit={restore !== null}>
      <BackupsPage />
    </RequireAdmin>
  );
}

// RequireAdmin waits for the identity to resolve, then admits admins or bounces
// everyone else home (settings is admin-only; the API also enforces this).
function RequireAdmin({ me, admit = false, children }: { me: ReturnType<typeof useMe>; admit?: boolean; children: ReactNode }) {
  if (!admit) {
    if (me === null) {
      return (
        <div style={{ display: 'flex', alignItems: 'center', gap: 10, padding: '24px 0' }}>
          <Spinner /> <Text variant="muted">checking access…</Text>
        </div>
      );
    }
    if (!me.isAdmin) return <Navigate to="/" replace />;
  }
  return <>{children}</>;
}
