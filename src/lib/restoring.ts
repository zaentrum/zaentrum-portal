// The restore this page follows (R.C15), held for as long as the document is:
// while the platform restores, portal-api and the sign-in service are away,
// and what the shell does when they don't answer must leave the restoring
// page where it is. A reload forgets it; the server then says whether a
// restore still runs. Pure, so npm test runs it under node.
import type { SignInState } from './signIn.ts';

export interface Following {
  // request: the value portal-api answered, or the one the status names.
  request: string;
  // ended: portal-api answered again; only signing in is left.
  ended: boolean;
}

let current: Following | null = null;

export const following = (): Following | null => current;

export function follow(request: string): Following {
  current = { request, ended: false };
  return current;
}

export function restoreEnded(): Following | null {
  if (current) current = { ...current, ended: true };
  return current;
}

export function stopFollowing(): void {
  current = null;
}

// keptWhileRestoring: a sign-in that failed while a restore is followed is no
// reason to take the app's place with "sign-in failed": the sign-in service is
// down with the platform, so a renewal fails, and so may signing in again. The
// restoring page stays, and offers sign in when portal-api answers again.
export function keptWhileRestoring({ isAuthenticated, error }: SignInState): boolean {
  return current !== null && isAuthenticated && (error?.source === 'renewSilent' || error?.source === 'signinRedirect');
}
