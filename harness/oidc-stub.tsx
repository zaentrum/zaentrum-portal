// Stands in for react-oidc-context so the console can render without Keycloak.
import type { ReactNode } from 'react';

// Who is signed in, for the shell's user menu: ?name=, ?email= and ?username=
// replace a claim, and an empty one plays an account without it.
const params = new URLSearchParams(location.search);
const profile = {
  preferred_username: params.get('username') ?? 'harness',
  name: params.get('name') ?? 'Anna Urban',
  email: params.get('email') ?? 'anna.urban@example.org',
};

export function useAuth() {
  return {
    isAuthenticated: true,
    isLoading: false,
    user: { access_token: 'harness', profile },
    // Said in the console, so a browser test can see the page sign in again.
    signinRedirect: () => console.log('harness: signinRedirect'),
    // Said in the console, so a browser test can see the shell sign out.
    signoutRedirect: () => console.log('harness: signoutRedirect'),
  };
}
export function AuthProvider({ children }: { children: ReactNode }) {
  return <>{children}</>;
}
export function hasAuthParams() { return false; }
