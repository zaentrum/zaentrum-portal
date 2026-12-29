// Stands in for react-oidc-context so the console can render without Keycloak.
import { useSyncExternalStore, type ReactNode } from 'react';

// Who is signed in, for the shell's user menu: ?name=, ?email= and ?username=
// replace a claim, and an empty one plays an account without it.
const params = new URLSearchParams(location.search);
const profile = {
  preferred_username: params.get('username') ?? 'harness',
  name: params.get('name') ?? 'Anna Urban',
  email: params.get('email') ?? 'anna.urban@example.org',
};

// ?signin=unreachable plays a sign-in service that can't be reached. As the
// library does, signing in then fails without rejecting: its error is set,
// naming what was asked, and the promise resolves null. A test flips
// window.harnessSignIn to 'reachable' to bring the service back.
// ?signin=away plays a sign-in page that the person is on: the promise stays
// open, and as the library's does it resolves, not with null, on `pageshow`,
// when the browser's Back brings the document back.
//
// Not signed in: ?session=none plays a page that holds no sign-in, and
// ?session=expired one whose access token has run out, which the library
// reports as not signed in too. A renewal that is asked for fails, as after a
// restore or with the sign-in service down; window.harnessSilent = 'renews'
// has it sign in instead.
type Reach = 'reachable' | 'unreachable' | 'away';
declare global {
  interface Window {
    harnessSignIn?: Reach;
    harnessSilent?: 'renews';
    // harnessRenewFails plays the library's own silent renewal failing, as it
    // does while the sign-in service is down.
    harnessRenewFails?: () => void;
    // harnessRenews plays one that succeeds: the access token is another, and
    // what reads with it reads again.
    harnessRenews?: () => void;
  }
}
window.harnessSignIn = (params.get('signin') as Reach | null) ?? 'reachable';
const session = params.get('session');

// The access token in a token's shape, five minutes long: the console reads
// from its lifetime how long a change takes to apply.
const ACCESS_TOKEN = `harness.${btoa(JSON.stringify({ iat: 0, exp: 300 }))}.harness`;

type SignIn = { state?: { returnTo?: string } };
type Failure = { name: string; message: string; source: 'signinRedirect' | 'renewSilent' | 'signinSilent'; args?: SignIn };

let failure: Failure | undefined;
// A renewal asked for that is under way.
let renewing: 'signinSilent' | undefined;
const listeners = new Set<() => void>();
const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => void listeners.delete(listener);
};
const tell = () => listeners.forEach((listener) => listener());
window.harnessRenewFails = () => {
  failure = { name: 'TypeError', message: 'Failed to fetch', source: 'renewSilent' };
  tell();
};
// After the page has drawn the step before, on no clock a test can hold.
const next = () =>
  new Promise<void>((resolve) => {
    const channel = new MessageChannel();
    channel.port1.onmessage = () => resolve();
    channel.port2.postMessage(null);
  });

// Who holds the session. window.harnessSignInAs(sub) plays another user
// signing in without the page loading anew, as a silent renewal does after a
// sign-in in another tab.
let signedIn = session === null;
let user: { access_token: string; profile: typeof profile & { sub: string } } | undefined =
  session === 'none' ? undefined : { access_token: ACCESS_TOKEN, profile: { ...profile, sub: 'harness' } };
declare global {
  interface Window {
    harnessSignInAs?: (sub: string) => void;
  }
}
// What the library says to whoever listens when a sign-in is read or ends.
const onLoaded = new Set<(of: NonNullable<typeof user>) => void>();
const onUnloaded = new Set<() => void>();
const events = {
  addUserLoaded: (f: (of: NonNullable<typeof user>) => void) => {
    onLoaded.add(f);
    return () => void onLoaded.delete(f);
  },
  addUserUnloaded: (f: () => void) => {
    onUnloaded.add(f);
    return () => void onUnloaded.delete(f);
  },
};
const loaded = () => onLoaded.forEach((f) => f(user!));
window.harnessSignInAs = (sub) => {
  user = { access_token: `harness-${sub}`, profile: { ...profile, sub } };
  signedIn = true;
  loaded();
  tell();
};
window.harnessRenews = () => {
  user = { access_token: `${user?.access_token ?? ACCESS_TOKEN}+`, profile: user?.profile ?? { ...profile, sub: 'harness' } };
  signedIn = true;
  failure = undefined;
  loaded();
  tell();
};

export function useAuth() {
  const error = useSyncExternalStore(subscribe, () => failure);
  const holder = useSyncExternalStore(subscribe, () => user);
  const isAuthenticated = useSyncExternalStore(subscribe, () => signedIn);
  const activeNavigator = useSyncExternalStore(subscribe, () => renewing);
  return {
    isAuthenticated,
    isLoading: activeNavigator !== undefined,
    activeNavigator,
    error,
    user: holder,
    events,
    // As the library does it, a renewal that fails does not reject: its error
    // is set, and the promise resolves null.
    signinSilent: async () => {
      console.log('harness: signinSilent');
      renewing = 'signinSilent';
      tell();
      await next();
      renewing = undefined;
      if (window.harnessSilent === 'renews') window.harnessRenews!();
      else {
        failure = { name: 'Error', message: 'Session not active', source: 'signinSilent' };
        tell();
      }
      return window.harnessSilent === 'renews' ? user! : null;
    },
    // Said in the console, so a browser test can see the page sign in again;
    // like a sign-in that succeeds, it comes back to the address it is given
    // to return to, and the console says which. Its promise never resolves
    // then: the page is left.
    signinRedirect: (args?: SignIn): Promise<null | void> => {
      const returnTo = args?.state?.returnTo;
      console.log(returnTo ? `harness: signinRedirect ${returnTo}` : 'harness: signinRedirect');
      if (window.harnessSignIn === 'unreachable') {
        // Later, as a request that got no answer fails.
        return new Promise((resolve) =>
          setTimeout(() => {
            failure = { name: 'TypeError', message: 'Failed to fetch', source: 'signinRedirect', args };
            listeners.forEach((listener) => listener());
            resolve(null);
          }, 50),
        );
      }
      if (window.harnessSignIn === 'away') {
        return new Promise((resolve) => window.addEventListener('pageshow', () => resolve(), { once: true }));
      }
      if (returnTo) location.assign(returnTo);
      return new Promise(() => {});
    },
    // Said in the console, so a browser test can see the shell sign out.
    signoutRedirect: () => {
      console.log('harness: signoutRedirect');
      onUnloaded.forEach((f) => f());
    },
  };
}
export function AuthProvider({ children }: { children: ReactNode }) {
  return <>{children}</>;
}
export function hasAuthParams() { return false; }
