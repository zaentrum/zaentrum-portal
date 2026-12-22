import { useSyncExternalStore } from 'react';
import { accountUnsaved, rightsUnsaved, type AccountDraft, type InviteLink, type Person, type RightsDraft } from '../lib/people';

// The two forms of a person's page: what was typed and not yet kept, and how
// saving it stands. Held beside the pages, as the mail page holds its form: a
// look at another tab, person or page of the portal loses none of it, and
// while something is not saved, or an invite link waits or is shown, the
// browser asks before a reload or a close. A reload or a sign-out forgets all
// of it.

export interface FormState<D> {
  draft: Partial<D>;
  // over: what was kept, of the drafted fields, when last seen.
  over: Partial<D>;
  // sent: the draft a save under way was made from; null while none is.
  sent: Partial<D> | null;
  // error: why the last save was refused.
  error: string | null;
  // tried: save was pressed, so a field that is not taken says why.
  tried: boolean;
  // refused: the address portal-api refused and why, the field's error while
  // that address stands in it.
  refused: { email: string; why: string } | null;
}

export interface Forms {
  // person: whose forms, as last seen.
  person: Person | null;
  account: FormState<AccountDraft>;
  rights: FormState<RightsDraft>;
}

const blank = { draft: {}, over: {}, sent: null, error: null, tried: false, refused: null };
const NONE: Forms = { person: null, account: blank, rights: blank };

// By who is signed in and by whose page: nobody else sees what was typed.
const held = new Map<string, Forms>();
const listeners = new Set<() => void>();
const keyOf = (who: string, id: string) => `${who}\n${id}`;

function ask(e: BeforeUnloadEvent) {
  e.preventDefault();
  e.returnValue = '';
}

function told() {
  const unsaved = [...held.values()].some((f) => !!f.person && (accountUnsaved(f.person, f.account.draft) || rightsUnsaved(f.person, f.rights.draft)));
  // An invite link is answered once: a reload would lose one that waits, or
  // that is shown and may not be copied yet.
  const link = showing > 0 || [...links.values()].some((l) => l !== null);
  if (unsaved || link) window.addEventListener('beforeunload', ask);
  else window.removeEventListener('beforeunload', ask);
  for (const listener of listeners) listener();
}

export const formsOf = (who: string, id: string): Forms => held.get(keyOf(who, id)) ?? NONE;

export function setForms(who: string, id: string, change: Partial<Forms>) {
  held.set(keyOf(who, id), { ...formsOf(who, id), ...change });
  told();
}

// An invite link that came once its page was left waits for the person to be
// opened again; null where none could be made, which the page then says.
const links = new Map<string, InviteLink | null>();
// How many dialogs show a link.
let showing = 0;

// linkShown is called as a dialog shows a link, and what it answers as the
// dialog closes.
export function linkShown() {
  showing++;
  told();
  return () => {
    showing--;
    told();
  };
}

export function keepLink(who: string, id: string, link: InviteLink | null) {
  links.set(keyOf(who, id), link);
  told();
}

export function dropLink(who: string, id: string) {
  if (links.delete(keyOf(who, id))) told();
}

// The requests for invite links, numbered in the order they were made. A new
// link replaces the older ones: an answer to a request made before one that is
// already in is dropped.
let asked = 0;
const answered = new Map<string, number>();

// linkAsked is called as a link is asked for. What it answers is called with
// the person once the link is there, and says whether it is still theirs.
export function linkAsked(who: string) {
  const mine = ++asked;
  return (id: string) => {
    const key = keyOf(who, id);
    if ((answered.get(key) ?? 0) > mine) return false;
    answered.set(key, mine);
    return true;
  };
}

// The people a list has had: one it has no more is gone, while one it never had
// may be added just now, by an answer newer than the list.
const listed = new Set<string>();

// forget drops the forms and the waiting links of anyone else's, and of people
// who are no more: people is who is listed now, nothing where that isn't known.
export function forget(who: string, people?: string[]) {
  for (const id of people ?? []) listed.add(id);
  const still = (id: string) => !people || people.includes(id);
  let gone = false;
  for (const key of [...held.keys()]) {
    const [by, id] = key.split('\n');
    if (by === who && still(id)) continue;
    held.delete(key);
    gone = true;
  }
  for (const key of [...links.keys()]) {
    const [by, id] = key.split('\n');
    if (by === who && (still(id) || !listed.has(id))) continue;
    links.delete(key);
    gone = true;
  }
  if (gone) told();
}

// forgetOthersPeople drops what another user than who typed, or was given.
export function forgetOthersPeople(who: string | undefined) {
  if (who !== undefined) forget(who);
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => void listeners.delete(listener);
}

export const useForms = (who: string, id: string) => useSyncExternalStore(subscribe, () => formsOf(who, id));

// useLink is what waits for the person whose page is open: undefined for nothing.
export const useLink = (who: string, id: string | null) => useSyncExternalStore(subscribe, () => (id ? links.get(keyOf(who, id)) : undefined));
