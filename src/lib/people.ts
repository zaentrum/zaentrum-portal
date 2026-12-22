import type { BadgeTone } from '@nalet/design-system';
import type { Confirmation } from './confirm';
import { causeOf, couldntLoadWords, failureOf } from './couldntLoad.ts';
import { addressProblem } from './mail.ts';
import { cellWords, consoleWords, emailWords, hintWords, linkWords, offWords, questionWords, securityWords } from './peopleWords.ts';

// The people console and the invite page: what they read of portal-api's
// answers, what they send, and what they say.
//
// One account per person. An admin adds people, sets what a user may do, and
// sends each an invite link, on which the person chooses their own password.
// portal-api does the work (GET/POST/PATCH/DELETE /api/portal/people,
// /api/portal/invites/{token}) and keeps the rules — never the last admin,
// never your own role or switch, never an administrator of Keycloak itself,
// no limits for an admin. The words are in peopleWords.ts. Pure, so npm test
// runs it under node.

// ─── the documents (mirror server/internal/api/people.go) ───────────────────

export type Role = 'admin' | 'user';
export type InviteStatus = 'pending' | 'expired' | 'used' | 'revoked';

export interface InviteState {
  status: InviteStatus;
  createdAt: string;
  expiresAt: string;
  usedAt?: string;
}

export interface Person {
  id: string;
  username: string;
  displayName: string;
  email?: string;
  enabled: boolean;
  role: Role;
  // The five limits of a user. maxRating: the rating cap, an age; null for
  // none. libraries: null for every library. maxHeight and maxStreams: null
  // for no limit.
  maxRating: number | null;
  libraries: string[] | null;
  downloads: boolean;
  maxHeight: number | null;
  maxStreams: number | null;
  // createdAt: null for an account Keycloak keeps no time of.
  createdAt: string | null;
  // managed: "keycloak" for an administrator of Keycloak itself, which is
  // changed in Keycloak's admin console.
  managed?: string;
  invite: InviteState | null;
  self: boolean;
}

// Security is what guards an account, of GET /people/{id}. lock: whether the
// person has a code, which chino-api keeps, and since when; null where it did
// not say. secondFactor: the identity provider's, by its credential types.
// password: whether the account has one; none before the invite link is used.
export interface Security {
  lock: { set: boolean; setAt?: string } | null;
  secondFactor: { set: boolean; kinds: string[] };
  password: { set: boolean };
}

export type PeopleMode = 'bundled' | 'external' | 'unavailable';

export interface Library {
  id: string;
  name: string;
}

export interface PeopleDoc {
  mode: PeopleMode;
  manageUrl?: string;
  note?: string;
  people: Person[];
  // libraries: the catalog's; null where it did not say.
  libraries: Library[] | null;
  // deletesData: deleting a person takes chino's data of them too.
  deletesData: boolean;
  inviteDays: number;
}

// InviteLink is a new invite, shown once, with what became of its mail where
// one was asked for.
export interface InviteLink extends InviteMail {
  url: string;
  path: string;
  token: string;
  expiresAt: string;
}

export interface InviteMail {
  mail?: 'sent' | 'not-set-up' | 'no-address' | 'failed';
  // Why it failed: portal-api's sentence, and apart from it the cluster's own
  // words.
  mailError?: { message: string; detail?: string };
  // The address the mail was for.
  email?: string;
}

export interface PasswordPolicy {
  minLength: number;
  maxLength?: number;
  digits?: number;
  lowerCase?: number;
  upperCase?: number;
  specialChars?: number;
  notUsername?: boolean;
  notEmail?: boolean;
  hints: string[];
}

// Invite is GET /api/portal/invites/{token} while the link works.
export interface Invite {
  valid: true;
  username: string;
  displayName: string;
  expiresAt: string;
  passwordPolicy: PasswordPolicy;
}

// ─── the console's views ────────────────────────────────────────────────────

// The views of the console's navigation, each with its own address. A view is
// listed only once it has a page.
export const consoleViews = [{ name: consoleWords.people, path: '/people' }] as const;

// ─── reading ─────────────────────────────────────────────────────────────────

export const MAX_RATING = 21;

export type LimitName = 'libraries' | 'maxRating' | 'downloads' | 'maxHeight' | 'maxStreams';

// The limits nothing holds a person to yet. A limit that is saved and does
// nothing would be trusted, so the console leaves these out: no field, no
// words in the limits column, no claim to map. What an account already has of
// one stays as it is. The change that makes the platform hold people to one
// takes its line out here.
export const NOT_HELD_YET: readonly LimitName[] = [
  'downloads', // P.C8 and P.C9: a download without a play session goes through
  'maxStreams', // P.C8
];

// limitsOf is the limits column: what the rights tab limits, in its order.
export function limitsOf(
  p: Pick<Person, 'libraries' | 'maxRating' | 'downloads' | 'maxHeight' | 'maxStreams'>,
  leftOut: readonly LimitName[] = NOT_HELD_YET,
): string {
  const said: Record<LimitName, string | null> = {
    libraries: p.libraries === null ? null : cellWords.libraries(p.libraries.length),
    maxRating: p.maxRating === null ? null : cellWords.upTo(p.maxRating),
    downloads: p.downloads ? null : cellWords.noDownloads,
    maxHeight: p.maxHeight === null ? null : (cellWords.quality[p.maxHeight] ?? `${p.maxHeight}p`),
    maxStreams: p.maxStreams === null ? null : cellWords.streams(p.maxStreams),
  };
  const out = Object.entries(said).flatMap(([name, words]) => (words === null || leftOut.includes(name as LimitName) ? [] : [words]));
  return out.length ? out.join(cellWords.join) : cellWords.none;
}

const DAY = 24 * 60 * 60 * 1000;

// daysLeft is how many days until at, rounded up; 0 once it passed.
export function daysLeft(at: string, now: number): number {
  const t = Date.parse(at);
  if (Number.isNaN(t) || t <= now) return 0;
  return Math.ceil((t - now) / DAY);
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

// inviteOf is the invite column: what became of the person's newest invite at
// now, with its hint. null when there is none to speak of: never sent from
// here, or an account of the identity provider's.
export function inviteOf(p: Pick<Person, 'invite' | 'managed'>, now: number): { text: string; tone: BadgeTone; hint: string } | null {
  const i = p.invite;
  if (!i || p.managed === 'keycloak') return null;
  const status = i.status === 'pending' && daysLeft(i.expiresAt, now) === 0 ? 'expired' : i.status;
  switch (status) {
    case 'pending':
      return { text: cellWords.invited, tone: 'amber', hint: hintWords.invited(daysLeft(i.expiresAt, now)) };
    case 'used':
      return { text: cellWords.joined, tone: 'green', hint: hintWords.joined };
    case 'revoked':
      return { text: cellWords.linkRevoked, tone: 'neutral', hint: hintWords.revoked };
    default:
      return { text: cellWords.linkExpired, tone: 'neutral', hint: hintWords.expired };
  }
}

export interface Filters {
  search: string;
  role: '' | Role;
  status: '' | 'enabled' | 'disabled';
}

// filterPeople is the list as the filter bar narrows it: the search over name,
// username and address, and the two selects.
export function filterPeople(people: Person[], f: Filters): Person[] {
  const q = f.search.trim().toLowerCase();
  return people.filter(
    (p) =>
      (!q || [p.displayName, p.username, p.email ?? ''].some((v) => v.toLowerCase().includes(q))) &&
      (!f.role || p.role === f.role) &&
      (!f.status || p.enabled === (f.status === 'enabled')),
  );
}

// errorText is a refused request in portal-api's sentence, and one with no
// answer by its cause.
export function errorText(e: unknown): string {
  const failure = failureOf(e);
  if (failure.status === null) {
    return causeOf(failure) === 'unreachable' ? couldntLoadWords.reasons.unreachable : couldntLoadWords.reasons.problem;
  }
  const text = (e as Error).message;
  // A portal-api older than this page refuses a field it doesn't know in its
  // decoder's words.
  if (text.startsWith('invalid json:')) return couldntLoadWords.reasons.refused;
  // Some refusals come as {error, message}.
  if (text.startsWith('{')) {
    try {
      const message: unknown = JSON.parse(text).message;
      if (typeof message === 'string') return message;
    } catch {
      // Not JSON after all: the text as it came.
    }
  }
  return text;
}

// expiryText says how long a new link works and until when.
export function expiryText(expiresAt: string, now: number): string {
  const d = new Date(expiresAt);
  const date = Number.isNaN(d.getTime())
    ? expiresAt
    : d.toLocaleString('en-GB', { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' });
  return linkWords.works(daysLeft(expiresAt, now), date);
}

// inviteUrl is the link to share: portal-api's, else this origin's.
export function inviteUrl(link: Pick<InviteLink, 'url' | 'path'>, origin: string): string {
  return link.url || `${origin}${link.path}`;
}

// tokenMinutes is how long an access token lives, rounded up to whole minutes:
// how long a change of rights takes to apply. null where it can't be read.
export function tokenMinutes(token: string | undefined): number | null {
  const payload = token?.split('.')[1];
  if (!payload) return null;
  try {
    const claims = JSON.parse(atob(payload.replace(/-/g, '+').replace(/_/g, '/'))) as { iat?: unknown; exp?: unknown };
    if (typeof claims.iat !== 'number' || typeof claims.exp !== 'number' || claims.exp <= claims.iat) return null;
    return Math.ceil((claims.exp - claims.iat) / 60);
  } catch {
    return null;
  }
}

// ─── what a change may be ────────────────────────────────────────────────────

export type Action = 'role' | 'invite' | 'switch' | 'delete';

// offReason says why an action or the role is off for a person, or null.
export function offReason(p: Person, action: Action): string | null {
  if (p.managed === 'keycloak') return offWords.keycloak;
  if (!p.self) return action === 'invite' && !p.enabled ? offWords.switchedOff : null;
  switch (action) {
    case 'role':
      return offWords.roleSelf;
    case 'invite':
      return offWords.invite;
    case 'switch':
      return offWords.switchSelf;
    case 'delete':
      return offWords.deleteSelf;
  }
}

// lastAdmin: p is the only enabled admin.
export function lastAdmin(people: Person[], p: Person): boolean {
  return p.role === 'admin' && p.enabled && !people.some((o) => o.id !== p.id && o.role === 'admin' && o.enabled);
}

// ─── the security tab ────────────────────────────────────────────────────────

// setText is the value of the account lock and of the password: set, not set,
// or unknown where nobody said. What is set is never answered.
export function setText(what: { set: boolean } | null | undefined): string {
  if (!what) return securityWords.unknown;
  return what.set ? securityWords.set : securityWords.notSet;
}

// lockSince is the day the code was set, or null where there is none to tell.
export function lockSince(lock: Security['lock']): string | null {
  const at = new Date((lock?.set && lock.setAt) || '');
  return Number.isNaN(at.getTime()) ? null : at.toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' });
}

// secondFactorText is the second factor's value: which kinds are set, each
// named once.
export function secondFactorText(factor: Security['secondFactor']): string {
  if (!factor.set) return securityWords.off;
  return [...new Set(factor.kinds.flatMap((kind) => securityWords.kinds[kind] ?? []))].join(', ') || securityWords.on;
}

// secondFactorStays is why a person's second factor is not removed here, or
// null.
export function secondFactorStays(p: Person): string | null {
  if (p.managed === 'keycloak') return securityWords.identityAdmin;
  return p.self ? securityWords.ownAccount : null;
}

// ─── the forms ───────────────────────────────────────────────────────────────

// usernameProblem is why a username is not one portal-api takes, or null:
// letters a to z, digits, and . _ - between them, 3 to 64.
export function usernameProblem(raw: string): string | null {
  const u = raw.trim().toLowerCase();
  if (!u) return 'A username is needed: what they sign in with.';
  if (u.length < 3 || u.length > 64) return 'A username has 3 to 64 characters.';
  if (!/^[a-z0-9]([a-z0-9._-]*[a-z0-9])?$/.test(u)) return 'Letters a to z, digits, and . _ - between them.';
  return null;
}

const NAME_PROHIBITED = /[<>&"$%!#?§;*~/\\|^=[\]{}()\p{Cc}]/u;

// nameProblem is why a display name is not taken, or null.
export function nameProblem(raw: string): string | null {
  const n = raw.trim();
  if (!n) return 'A name is needed: what the apps call them.';
  if ([...n].length > 100) return 'A name has at most 100 characters.';
  if (NAME_PROHIBITED.test(n)) return 'A name may not hold < > & " $ % ! # ? § ; * ~ / \\ | ^ = [ ] { } ( ).';
  return null;
}

// ratingOf reads a cap as typed: null for none, a number, or the problem.
export function ratingOf(raw: string): { cap: number | null; problem: string | null } {
  const s = raw.trim();
  if (!s) return { cap: null, problem: null };
  if (!/^\d+$/.test(s)) return { cap: null, problem: `An age from 0 to ${MAX_RATING}, or empty for no cap.` };
  const n = Number(s);
  if (n > MAX_RATING) return { cap: null, problem: `An age from 0 to ${MAX_RATING}, or empty for no cap.` };
  return { cap: n, problem: null };
}

// emailProblem is why an address typed is not taken, or null: none is one too,
// the field being optional. portal-api keeps the rules; the page finds what it
// can before it sends, in the same words.
export function emailProblem(raw: string): string | null {
  if (!raw.trim()) return null;
  const why = addressProblem(raw);
  return why ? emailWords[why] : null;
}

// The codes portal-api refuses an address with (server/internal/api).
const ADDRESS_REFUSALS: Record<string, string> = {
  address_taken: emailWords.taken,
  address_invalid: emailWords.not,
  address_placeholder: emailWords.placeholder,
  address_unsupported: emailWords.letters,
};

// addressRefusal is a refused request's sentence for the address field, or
// null where the refusal is of something else.
export function addressRefusal(e: unknown): string | null {
  const code = refusalCode(e);
  return code === null ? null : (ADDRESS_REFUSALS[code] ?? null);
}

// refusalCode is the code of a refusal that has one.
export function refusalCode(e: unknown): string | null {
  try {
    const code: unknown = JSON.parse((e as Error).message).error;
    return typeof code === 'string' ? code : null;
  } catch {
    return null;
  }
}

// ─── the invite by mail ──────────────────────────────────────────────────────

// Where mail stands, of GET /mail: ready to send, not set up, or set up and not
// ready yet; null while it isn't known.
export type MailReach = 'ready' | 'off' | 'pending' | null;

export const reachOf = (doc: { setUp: boolean; ready: boolean }): MailReach => (doc.ready ? 'ready' : doc.setUp ? 'pending' : 'off');

// offersMail: the switch send the link by mail is shown where mail is ready and
// the person has an address.
export function offersMail(reach: MailReach, email: string | undefined): boolean {
  return reach === 'ready' && !!email?.trim() && emailProblem(email) === null;
}

// LinkMail is what the link's dialog says of mail; state failed stands in an
// error banner.
export interface LinkMail {
  state: 'sent' | 'failed' | 'not-set-up' | 'no-address';
  text: string;
  detail?: string;
}

// linkMail is what the dialog of a link says of mail for the person name, whose
// address is kept: what became of the mail where one was asked for, else why
// no switch was offered, and null where there is nothing to say.
export function linkMail(link: InviteMail, name: string, kept: string | undefined, reach: MailReach): LinkMail | null {
  const address = link.email ?? kept ?? '';
  const notSetUp = { state: 'not-set-up', text: linkWords.notSetUp } as const;
  const noAddress = { state: 'no-address', text: linkWords.noAddress(name) } as const;
  switch (link.mail) {
    case 'sent':
      return { state: 'sent', text: linkWords.sent(address) };
    case 'failed': {
      const { message = '', detail } = link.mailError ?? {};
      return { state: 'failed', text: linkWords.failed(address, message), ...(detail ? { detail } : {}) };
    }
    case 'not-set-up':
      return notSetUp;
    case 'no-address':
      return noAddress;
  }
  if (reach === 'off') return notSetUp;
  // While it isn't known where mail stands, nothing is said of it: not set up
  // comes before an address that is missing.
  return address || reach === null ? null : noAddress;
}

// add person.

export interface NewPerson {
  username: string;
  displayName: string;
  // email as typed: '' for none.
  email: string;
  // send: the switch send the link by mail, on at first.
  send: boolean;
  role: Role;
  // maxRating as typed: '' for no cap.
  maxRating: string;
}

export const emptyNewPerson = (): NewPerson => ({ username: '', displayName: '', email: '', send: true, role: 'user', maxRating: '' });

// addProblems is what each field of add person lacks; nothing where it can be
// sent. A cap is a user's.
export function addProblems(d: NewPerson): Partial<Record<'username' | 'displayName' | 'email' | 'maxRating', string>> {
  const found = {
    username: usernameProblem(d.username),
    displayName: nameProblem(d.displayName),
    email: emailProblem(d.email),
    maxRating: d.role === 'user' ? ratingOf(d.maxRating).problem : null,
  };
  return Object.fromEntries(Object.entries(found).filter(([, problem]) => problem !== null));
}

// createBody is POST /people's body. sendInvite only where the switch is shown
// and on.
export function createBody(
  d: NewPerson,
  reach: MailReach = null,
): { username: string; displayName: string; role: Role; email?: string; maxRating?: number; sendInvite?: true } {
  const cap = d.role === 'user' ? ratingOf(d.maxRating).cap : null;
  const email = d.email.trim();
  return {
    username: d.username.trim().toLowerCase(),
    displayName: d.displayName.trim(),
    role: d.role,
    ...(email ? { email } : {}),
    ...(cap === null ? {} : { maxRating: cap }),
    ...(d.send && offersMail(reach, email) ? { sendInvite: true as const } : {}),
  };
}

// The account and rights tabs.

export interface AccountDraft {
  displayName: string;
  // '' for no address.
  email: string;
  role: Role;
}

export interface RightsDraft {
  libraries: string[];
  // '' for none, in the three that follow.
  maxRating: string;
  downloads: boolean;
  maxHeight: string;
  maxStreams: string;
}

export const accountOf = (p: Person): AccountDraft => ({ displayName: p.displayName, email: p.email ?? '', role: p.role });

export const rightsOf = (p: Person): RightsDraft => ({
  libraries: p.libraries ?? [],
  maxRating: p.maxRating === null ? '' : String(p.maxRating),
  downloads: p.downloads,
  maxHeight: p.maxHeight === null ? '' : String(p.maxHeight),
  maxStreams: p.maxStreams === null ? '' : String(p.maxStreams),
});

export interface Patch {
  displayName?: string;
  // An empty one removes the address.
  email?: string;
  role?: Role;
  enabled?: boolean;
  maxRating?: number | null;
  libraries?: string[] | null;
  downloads?: boolean;
  maxHeight?: number | null;
  maxStreams?: number | null;
  // The role the page acted on: where the person has another by now,
  // portal-api writes nothing.
  ifRole?: Role;
  // The same of the list of libraries the page showed, with each change of it.
  ifLibraries?: string[] | null;
}

// accountSave is what saving the account tab sends: what was typed, and for an
// admin who stays one the removal of what the account still holds of limits.
// busy says that another save of this person is under way, which may make them
// a user, who keeps their limits: then nothing is taken off that was not typed,
// and null says that there is nothing to send until that save is answered.
export function accountSave(p: Person, d: Partial<AccountDraft>, busy: boolean, leftOut: readonly LimitName[] = NOT_HELD_YET): Patch | null {
  const typed = accountPatch(p, d);
  const clears = (typed.role ?? p.role) === 'admin' ? adminClears(p, leftOut) : {};
  return saveOf(p, typed, clears, busy);
}

// rightsSave is the same for the rights tab, whose fields are off for an admin
// and for an account of the identity provider's.
export function rightsSave(p: Person, d: Partial<RightsDraft>, off: boolean, busy: boolean, leftOut: readonly LimitName[] = NOT_HELD_YET): Patch | null {
  return off ? saveOf(p, {}, adminClears(p, leftOut), busy) : saveOf(p, rightsPatch(p, d), {}, busy);
}

// The limits a change can name.
const LIMIT_KEYS = ['maxRating', 'libraries', 'downloads', 'maxHeight', 'maxStreams'] as const;

// saveOf joins what was typed with the removals nobody typed. An admin's limit
// fields are off, so every limit in a change to an admin is such a removal:
// while another save runs it waits, and it goes with the role it was decided
// for, as a change of the role does.
function saveOf(p: Person, typed: Patch, clears: Patch, busy: boolean): Patch | null {
  const body: Patch = { ...clears, ...typed };
  const untyped = p.role === 'admin' ? LIMIT_KEYS.filter((key) => key in body) : [];
  if (busy && untyped.length > 0) {
    for (const key of untyped) delete body[key];
    if (Object.keys(body).length === 0) return null;
  }
  const conditional = body.role !== undefined || (!busy && untyped.length > 0);
  return { ...body, ...(conditional ? { ifRole: p.role } : {}), ...('libraries' in body ? { ifLibraries: p.libraries } : {}) };
}

// adminClears is what a save takes off an admin's account. An admin has no
// limits, yet a change that stopped part way can leave some, which the
// services enforce: where one is shown, a save takes them off. A person who
// is the identity provider's is not changed here.
export function adminClears(p: Person, leftOut: readonly LimitName[] = NOT_HELD_YET): Patch {
  return p.role === 'admin' && p.managed !== 'keycloak' && limitsOf(p, leftOut) !== cellWords.none ? noLimits(p) : {};
}

// noLimits takes away each limit the person holds.
function noLimits(p: Person): Patch {
  return {
    ...(p.maxRating === null ? {} : { maxRating: null }),
    ...(p.libraries === null ? {} : { libraries: null }),
    ...(p.downloads ? {} : { downloads: true }),
    ...(p.maxHeight === null ? {} : { maxHeight: null }),
    ...(p.maxStreams === null ? {} : { maxStreams: null }),
  };
}

// accountPatch is what the account tab sends: what the draft changes, nothing
// else. An admin has no limits, so choosing admin takes them in the same
// change; after a change that stopped part way, sending it again does.
export function accountPatch(p: Person, d: Partial<AccountDraft>): Patch {
  const out: Patch = {};
  const name = d.displayName?.trim();
  if (name !== undefined && name !== p.displayName) out.displayName = name;
  const email = d.email?.trim();
  if (email !== undefined && email !== (p.email ?? '')) out.email = email;
  if (d.role !== undefined && d.role !== p.role) out.role = d.role;
  return d.role === 'admin' ? { ...out, ...noLimits(p) } : out;
}

const sameSet = (a: string[] | null, b: string[] | null) =>
  a === null || b === null ? a === b : a.length === b.length && a.every((v) => b.includes(v));

const numberOrNone = (raw: string) => (raw === '' ? null : Number(raw));

// rightsPatch is what the rights tab sends: what the draft changes, null for a
// limit taken away. A cap that is not an age changes nothing here: the form
// says what is wrong with it.
export function rightsPatch(p: Person, d: Partial<RightsDraft>): Patch {
  const out: Patch = {};
  if (d.libraries !== undefined) {
    const libraries = d.libraries.length ? d.libraries : null;
    if (!sameSet(libraries, p.libraries)) out.libraries = libraries;
  }
  if (d.maxRating !== undefined) {
    const { cap, problem } = ratingOf(d.maxRating);
    if (!problem && cap !== p.maxRating) out.maxRating = cap;
  }
  if (d.downloads !== undefined && d.downloads !== p.downloads) out.downloads = d.downloads;
  if (d.maxHeight !== undefined && numberOrNone(d.maxHeight) !== p.maxHeight) out.maxHeight = numberOrNone(d.maxHeight);
  if (d.maxStreams !== undefined && numberOrNone(d.maxStreams) !== p.maxStreams) out.maxStreams = numberOrNone(d.maxStreams);
  return out;
}

// ─── the libraries ───────────────────────────────────────────────────────────

// librariesShown: the field Libraries is there where there is something to
// choose between. With one library, or none yet, everyone sees all there is;
// but a list an account holds, or one typed, holds its person to it, so it is
// shown and can be taken off. Where the catalog did not say which libraries it
// has (null), what the account holds is shown.
export function librariesShown(p: Pick<Person, 'libraries'>, typed: string[] | undefined, catalog: Library[] | null): boolean {
  return catalog === null || catalog.length > 1 || p.libraries !== null || typed !== undefined;
}

// librariesOf are what the field offers: the catalog's libraries, then each id
// the account holds or the field names that the catalog does not, under the id
// itself: it is seen, kept by a save, and can be taken out and put back.
// unknown are the chosen ids the catalog does not name, as far as it said.
export function librariesOf(catalog: Library[] | null, kept: string[] | null, chosen: string[]): { options: { value: string; label: string }[]; unknown: string[] } {
  const known = (catalog ?? []).map((l) => ({ value: l.id, label: l.name }));
  const others = [...new Set([...(kept ?? []), ...chosen])].filter((id) => !known.some((o) => o.value === id));
  return {
    options: [...known, ...others.map((id) => ({ value: id, label: id }))],
    unknown: catalog === null ? [] : others.filter((id) => chosen.includes(id)),
  };
}

// carriedRights is what of a rights draft a save carries. While the catalog
// does not say which libraries it has, a list of them can't be kept: it stays
// typed, and the rest is saved without it. Where it is all there is to save,
// it is sent, and portal-api says why it was not. Every library is no list:
// portal-api takes it without the catalog, so it is carried.
export function carriedRights(p: Person, d: Partial<RightsDraft>, listed: boolean): Partial<RightsDraft> {
  const patch = rightsPatch(p, d);
  if (listed || !patch.libraries || Object.keys(patch).length === 1) return d;
  const rest = { ...d };
  delete rest.libraries;
  return rest;
}

// draftAfterSave is what of a draft holds once a save was answered and the
// person read anew. Libraries typed over a list that is another by now, or
// that portal-api refused for that, are let go: sent again over what stands,
// they would give back what was taken off.
export function draftAfterSave<D extends object>(d: Partial<D>, shown: Pick<Person, 'libraries'>, stands: Pick<Person, 'libraries'>, refused: string | null = null): Partial<D> {
  if (refused !== 'libraries_changed' && sameSet(shown.libraries, stands.libraries)) return d;
  return only<D>(d, (key) => (key as string) !== 'libraries');
}

// ─── typed, and not yet kept ─────────────────────────────────────────────────

// A draft holds what was typed and is not kept; a field not in it follows what
// is kept. A draft left holding what is kept would later be sent over what
// another admin changed meanwhile, so it holds differences alone.

const sameTyped = (a: unknown, b: unknown) => (Array.isArray(a) && Array.isArray(b) ? sameSet(a, b) : a === b);

// only is d with the keys that pass.
function only<D extends object>(d: Partial<D>, passes: (key: keyof D) => boolean): Partial<D> {
  return Object.fromEntries(Object.entries(d).filter(([key]) => passes(key as keyof D))) as Partial<D>;
}

// The fields of kept that d has.
export const under = <D extends object>(kept: D, d: Partial<D>): Partial<D> => only<D>(kept, (key) => key in d);

// accountTrim drops what equals what is kept. The role admin stays while it
// still takes limits away: after a change that stopped part way it is what
// sends the rest.
export function accountTrim(p: Person, d: Partial<AccountDraft>): Partial<AccountDraft> {
  if (p.managed === 'keycloak') return {};
  const kept = accountOf(p);
  return only<AccountDraft>(d, (key) => d[key] !== kept[key] || (key === 'role' && Object.keys(accountPatch(p, { role: d.role })).length > 0));
}

// rightsTrim is the same of the rights form, which is off, and so holds
// nothing, for an admin.
export function rightsTrim(p: Person, d: Partial<RightsDraft>): Partial<RightsDraft> {
  if (p.managed === 'keycloak' || p.role === 'admin') return {};
  const kept = rightsOf(p);
  return only<RightsDraft>(d, (key) => !sameTyped(d[key], kept[key]));
}

// typedSince is what of the draft was typed since sent was sent.
export function typedSince<D extends object>(d: Partial<D>, sent: Partial<D>): Partial<D> {
  return only<D>(d, (key) => !(key in sent) || !sameTyped(d[key], sent[key]));
}

// stillOver is what of a draft comes back with a page: what was typed over
// values that are still kept (over: what was kept when last seen).
export function stillOver<D extends object>(kept: D, d: Partial<D>, over: Partial<D>): Partial<D> {
  return only<D>(d, (key) => sameTyped(over[key], kept[key]) || sameTyped(d[key], kept[key]));
}

// accountUnsaved and rightsUnsaved: a value differs from what is kept. A cap
// that is not an age is typed and not kept, too.
export const accountUnsaved = (p: Person, d: Partial<AccountDraft>) => Object.keys(accountPatch(p, d)).length > 0;
export const rightsUnsaved = (p: Person, d: Partial<RightsDraft>) => Object.keys(rightsPatch(p, d)).length > 0 || !!ratingOf(d.maxRating ?? '').problem;

// NO_LIMITS is the rights form of someone who has none.
export const NO_LIMITS: RightsDraft = { libraries: [], maxRating: '', downloads: true, maxHeight: '', maxStreams: '' };

// ─── the questions ───────────────────────────────────────────────────────────

// A question before what can't be undone. blocked where the platform will not
// do it: the person is the last admin.
const blockedFor = (p: Person, last: boolean) => (last ? { blocked: questionWords.lastAdmin(p.displayName) } : {});

export function switchOffQuestion(p: Person, last: boolean): Confirmation {
  const words = questionWords.switchOff;
  return {
    title: words.title(p.displayName),
    name: p.displayName,
    lines: [...words.lines, ...(p.invite?.status === 'pending' ? [words.openInvite] : [])],
    confirm: words.confirm,
    danger: true,
    ...blockedFor(p, last),
  };
}

export function deleteQuestion(p: Person, deletesData: boolean, last: boolean): Confirmation {
  const words = questionWords.delete;
  return {
    title: words.title(p.displayName),
    name: p.displayName,
    lines: [words.account(p.username), deletesData ? words.data : words.dataKept, words.undone],
    confirm: words.confirm,
    danger: true,
    ...blockedFor(p, last),
  };
}

export function inviteQuestion(p: Person, inviteDays: number): Confirmation {
  const words = questionWords.invite;
  return {
    title: words.title(p.displayName),
    name: p.displayName,
    lines: [words.works(inviteDays), p.invite?.status === 'pending' ? words.open : words.older, words.password],
    confirm: words.confirm,
  };
}

// The two of the security tab have the action alone as their title, and the
// person in their line.
const securityQuestion = (words: { title: string; confirm: string; line: (name: string) => string }, p: Person): Confirmation => ({
  title: words.title,
  lines: [words.line(p.displayName)],
  confirm: words.confirm,
  danger: true,
});

export const clearCodeQuestion = (p: Person) => securityQuestion(questionWords.clearCode, p);
export const removeSecondFactorQuestion = (p: Person) => securityQuestion(questionWords.removeSecondFactor, p);

// ─── the invite page ─────────────────────────────────────────────────────────

// passwordProblem is why the password typed is not one to send, or null:
// the policy portal-api reads for the realm, and the two entries alike.
export function passwordProblem(pw: string, repeat: string, policy: PasswordPolicy, username: string): string | null {
  const chars = [...pw];
  if (!pw) return 'Choose a password.';
  if (chars.length < policy.minLength) return `At least ${policy.minLength} characters.`;
  if (policy.maxLength && chars.length > policy.maxLength) return `At most ${policy.maxLength} characters.`;
  const count = (re: RegExp) => chars.filter((c) => re.test(c)).length;
  if (policy.digits && count(/\p{Nd}/u) < policy.digits) return `At least ${plural(policy.digits, 'digit', 'digits')}.`;
  if (policy.upperCase && count(/\p{Lu}/u) < policy.upperCase) return `At least ${plural(policy.upperCase, 'capital letter', 'capital letters')}.`;
  if (policy.lowerCase && count(/\p{Ll}/u) < policy.lowerCase) return `At least ${plural(policy.lowerCase, 'small letter', 'small letters')}.`;
  if (policy.specialChars && count(/[^\p{L}\p{Nd}\s]/u) < policy.specialChars) {
    return `At least ${plural(policy.specialChars, 'symbol', 'symbols')}.`;
  }
  if (policy.notUsername && pw.toLowerCase() === username.toLowerCase()) return 'Not your username.';
  if (pw !== repeat) return 'The two passwords differ.';
  return null;
}

// tokenOfPath is the invite token of a path under the router's base
// (/invite/<token>), or null.
export function tokenOfPath(pathname: string): string | null {
  const m = /^\/invite\/([A-Za-z0-9_-]{43})\/?$/.exec(pathname);
  return m ? m[1] : null;
}

// isInvitePath: the path is the invite page's, which needs no sign-in.
export function isInvitePath(pathname: string): boolean {
  return pathname === '/invite' || pathname.startsWith('/invite/');
}

// ─── the setup checklist's step ──────────────────────────────────────────────

export interface PeopleStep {
  state: 'info';
  mode?: PeopleMode;
  manageUrl?: string;
  note?: string;
}

// peopleStepText is the setup step's sentence.
export function peopleStepText(s: PeopleStep): string {
  switch (s.mode) {
    case 'bundled':
      return 'Everyone who uses the server gets an account of their own on the People page, and a child a rating cap. They choose their password with an invite link.';
    case 'external':
      return 'People sign in with your identity provider: add them and give them roles there.';
    case 'unavailable':
      return s.note || 'The People page is not set up.';
    default:
      return "Accounts for the people who use this server are made in Keycloak's admin console, which is not on the public host.";
  }
}
