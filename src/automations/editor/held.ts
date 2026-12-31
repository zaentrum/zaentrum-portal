// The editor's drafts beyond its page (R.C46): each is saved with the sign-in's
// newest token whatever page of the portal is open, and while one of them is
// not saved the browser asks before the tab is closed.
import { useEffect, useLayoutEffect } from 'react';
import { useAuth } from 'react-oidc-context';
import { callPortal } from '../../lib/api';
import { refusalOf, type Doc } from '../../lib/automations';
import { Draft, type DraftDoc, type DraftIo, type Kept } from '../../lib/draft';
import { write } from '../../lib/flow/write';
import { Session } from '../../lib/editing';
import { HeldDrafts } from '../../lib/heldDrafts';
import { SEND_MS } from '../parts';

function ask(event: BeforeUnloadEvent) {
  event.preventDefault();
  event.returnValue = '';
}

export const drafts = new HeldDrafts((unsaved) => {
  if (unsaved) window.addEventListener('beforeunload', ask);
  else window.removeEventListener('beforeunload', ask);
});

export const pathOf = (name: string) => `/automations/${encodeURIComponent(name)}`;

let token: string | undefined;
let listening = false;

// useSignedIn hands the drafts whoever is signed in, and answers who that is.
// What the sign-in says later reaches them too, also while no editor is shown.
export function useSignedIn(): string {
  const auth = useAuth();
  const who = auth.user?.profile.sub ?? '';
  const now = auth.user?.access_token;
  // Before any effect of the page below, which reads the draft with it.
  useLayoutEffect(() => {
    token = now;
    if (who) drafts.forget(who);
  }, [who, now]);
  useEffect(() => {
    if (listening) return;
    listening = true;
    auth.events.addUserLoaded((user) => {
      token = user.access_token;
      drafts.forget(user.profile.sub);
    });
    auth.events.addUserUnloaded(() => drafts.forget());
  }, [auth.events]);
  return who;
}

// One call, ended after 30 seconds where it brings no end of its own.
function call<T>(path: string, init?: RequestInit): Promise<T> {
  const stop = new AbortController();
  const timer = window.setTimeout(() => stop.abort(), SEND_MS);
  return callPortal<T>(token, path, { ...init, signal: init?.signal ?? stop.signal }).finally(() => window.clearTimeout(timer));
}

// What a change not saved is kept under in this tab, for a page loaded anew.
const keptKey = (name: string) => `portal.flow.${name}`;

export function keptOf(name: string, who: string): Kept | null {
  try {
    const kept = JSON.parse(sessionStorage.getItem(keptKey(name)) ?? 'null') as (Kept & { who: string }) | null;
    return kept && kept.who === who && typeof kept.code === 'string' ? kept : null;
  } catch {
    return null;
  }
}

// What a flow that is read alone is held by: its code, which nothing changes,
// saves or reads again.
export function aloneDraft(name: string, code: string): Draft {
  const none: DraftDoc = { name, revision: 0, code: null, fault: null, problems: [], noAnswer: [], same: true };
  const never = () => Promise.reject(new Error('read alone'));
  return new Draft(
    { get: async () => none, put: never, drop: never, base: async () => code, refusal: refusalOf, keep: () => {}, after: () => () => {} },
    none,
    code,
  );
}

export function draftIo(name: string, who: string): DraftIo {
  const path = pathOf(name);
  // The version each code of base was of; of two with one code, the later read.
  const versions = new Map<string, number>();
  return {
    versionOf: (code) => versions.get(code) ?? null,
    get: () => call<DraftDoc>(`${path}/draft`),
    put: (code, revision, signal) => call<DraftDoc>(`${path}/draft`, { method: 'PUT', body: JSON.stringify({ code, revision }), signal }),
    drop: (revision) => call<DraftDoc>(`${path}/draft?revision=${revision}`, { method: 'DELETE' }),
    base: async () => {
      const now = await call<Doc>(path);
      if (now.version === null) return write({ flow: 1, title: now.title, starts: [], steps: [] });
      const { code } = await call<{ code: string }>(`${path}/versions/${now.version}`);
      versions.set(code, now.version);
      return code;
    },
    refusal: refusalOf,
    keep: (kept) => {
      try {
        if (kept) sessionStorage.setItem(keptKey(name), JSON.stringify({ ...kept, who }));
        else sessionStorage.removeItem(keptKey(name));
      } catch {
        // A tab that keeps nothing saves all the same.
      }
    },
    after: (ms, f) => {
      const timer = window.setTimeout(f, ms);
      return () => window.clearTimeout(timer);
    },
  };
}

// An automation's draft, read anew, with what a change not saved left in the tab.
export async function readSession(name: string, who: string): Promise<Session> {
  const io = draftIo(name, who);
  const draft = await io.get();
  const base = draft.code === null ? await io.base() : '';
  return new Session(new Draft(io, draft, base, keptOf(name, who)), Date.now);
}
