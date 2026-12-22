// The restore this page follows (R.C15). While the platform restores,
// portal-api and the sign-in service are away, and what the shell does when
// they don't answer must leave the restoring page where it is. The request's
// value is kept in the tab's storage besides, until the restore is over, so
// that a page loaded again meanwhile finds it: no name typed, no token. Pure,
// so npm test runs it under node.
import type { SignInState } from './signIn.ts';

export interface Following {
  // request: the value portal-api answered, or the one the status names.
  request: string;
  // ended: portal-api answered again; only signing in is left.
  ended: boolean;
}

// The request's place in the tab's storage.
export const KEPT = 'zaentrum.restore';

// A browser may refuse its storage; the restore is then followed for as long as
// the document is.
function keep(request: string): void {
  try {
    if (request) sessionStorage.setItem(KEPT, request);
    else sessionStorage.removeItem(KEPT);
  } catch {
    /* followed in memory alone */
  }
}

function kept(): Following | null {
  try {
    const request = sessionStorage.getItem(KEPT);
    return request ? { request, ended: false } : null;
  } catch {
    return null;
  }
}

// undefined: the storage has not been looked into yet.
let current: Following | null | undefined;
const listeners = new Set<() => void>();

function change(next: Following | null): void {
  current = next;
  listeners.forEach((listener) => listener());
}

// onFollowing tells listener of every change, and answers how to stop: with
// following, what React's useSyncExternalStore takes.
export function onFollowing(listener: () => void): () => void {
  listeners.add(listener);
  return () => void listeners.delete(listener);
}

export function following(): Following | null {
  if (current === undefined) current = kept();
  return current;
}

export function follow(request: string): void {
  keep(request);
  change({ request, ended: false });
}

// restoreEnded: the page says so for as long as it is there; a page loaded
// again is the page as ever.
export function restoreEnded(): void {
  const now = following();
  keep('');
  if (now) change({ ...now, ended: true });
}

export function stopFollowing(): void {
  keep('');
  change(null);
}

// keptWhileRestoring: a sign-in that failed while a restore is followed is no
// reason to take the app's place with "sign-in failed": the sign-in service is
// down with the platform, so a renewal fails, and so may signing in again. The
// restoring page stays, and offers sign in when portal-api answers again.
export function keptWhileRestoring({ isAuthenticated, error }: SignInState): boolean {
  return following() !== null && isAuthenticated && (error?.source === 'renewSilent' || error?.source === 'signinRedirect');
}
