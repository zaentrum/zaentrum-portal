// A sign-in that failed, as the library reports it: what failed (source) and
// what was asked of it (args). Pure, so npm test runs it under node.
export interface SignInState {
  isAuthenticated: boolean;
  error?: { source?: string; args?: unknown };
}

// saidByThePage: the failure is the home page's to say. It asks for the
// sign-in after a 401, for someone signed in, naming the address to come back
// to; where that fails — the sign-in service can't be reached — the app stays
// as it is, and the page shows its state for no connection (H.C15). Every
// other sign-in failure is the app's own screen.
export function saidByThePage({ isAuthenticated, error }: SignInState): boolean {
  if (!isAuthenticated || error?.source !== 'signinRedirect') return false;
  const args = error.args as { state?: { returnTo?: unknown } } | undefined;
  return typeof args?.state?.returnTo === 'string';
}
