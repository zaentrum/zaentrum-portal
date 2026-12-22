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
type Reach = 'reachable' | 'unreachable' | 'away';
declare global {
  interface Window {
    harnessSignIn?: Reach;
    // harnessRenewFails plays the library's own silent renewal failing, as it
    // does while the sign-in service is down.
    harnessRenewFails?: () => void;
    // harnessRenews plays one that succeeds: the access token is another, and
    // what reads with it reads again.
    harnessRenews?: () => void;
  }
}
window.harnessSignIn = (params.get('signin') as Reach | null) ?? 'reachable';

// The access token in a token's shape, five minutes long: the console reads
// from its lifetime how long a change takes to apply.
const ACCESS_TOKEN = `harness.${btoa(JSON.stringify({ iat: 0, exp: 300 }))}.harness`;

type SignIn = { state?: { returnTo?: string } };
type Failure = { name: string; message: string; source: 'signinRedirect' | 'renewSilent'; args?: SignIn };

let failure: Failure | undefined;
const listeners = new Set<() => void>();
const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => void listeners.delete(listener);
};
window.harnessRenewFails = () => {
  failure = { name: 'TypeError', message: 'Failed to fetch', source: 'renewSilent' };
  listeners.forEach((listener) => listener());
};

// Who holds the session. window.harnessSignInAs(sub) plays another user
// signing in without the page loading anew, as a silent renewal does after a
// sign-in in another tab.
let user = { access_token: ACCESS_TOKEN, profile: { ...profile, sub: 'harness' } };
declare global {
  interface Window {
    harnessSignInAs?: (sub: string) => void;
  }
}
window.harnessSignInAs = (sub) => {
  user = { access_token: `harness-${sub}`, profile: { ...profile, sub } };
  listeners.forEach((listener) => listener());
};
window.harnessRenews = () => {
  user = { ...user, access_token: `${user.access_token}+` };
  listeners.forEach((listener) => listener());
};

export function useAuth() {
  const error = useSyncExternalStore(subscribe, () => failure);
  const signedIn = useSyncExternalStore(subscribe, () => user);
  return {
    isAuthenticated: true,
    isLoading: false,
    activeNavigator: undefined,
    error,
    user: signedIn,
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
    signoutRedirect: () => console.log('harness: signoutRedirect'),
  };
}
export function AuthProvider({ children }: { children: ReactNode }) {
  return <>{children}</>;
}
export function hasAuthParams() { return false; }
