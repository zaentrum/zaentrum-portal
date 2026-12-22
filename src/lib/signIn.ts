// A sign-in that failed, as the library reports it: what failed (source) and
// what was asked of it (args). Pure, so npm test runs it under node.
export interface SignInState {
  isAuthenticated: boolean;
  error?: { source?: string; args?: unknown };
}

// FROM_APP marks a sign-in the app itself asked for, in the state it names.
export const FROM_APP = 'app';

// saidByThePage: the failure is the home page's to say. It asks for the
// sign-in after a 401, for someone signed in, naming the address to come back
// to; where that fails — the sign-in service can't be reached — the app stays
// as it is, and the page shows its state for no connection (H.C15). Every
// other sign-in failure is the app's own screen, as is one of the app's own
// asking.
export function saidByThePage({ isAuthenticated, error }: SignInState): boolean {
  if (!isAuthenticated || error?.source !== 'signinRedirect') return false;
  const args = error.args as { state?: { returnTo?: unknown; from?: unknown } } | undefined;
  return typeof args?.state?.returnTo === 'string' && args.state.from !== FROM_APP;
}
