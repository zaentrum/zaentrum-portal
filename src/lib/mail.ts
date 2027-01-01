// The mail page (R.C3, spec/portal/operations.md, section The mail page): the
// mail server and the sender, what is sent, and who alerts go to. portal-api
// does the work (GET, PUT and DELETE /api/portal/mail, POST
// /api/portal/mail/test, and PATCH /api/portal/alerts/settings for the switch
// mail alerts) and keeps the rules. What is here is the reading: the words of
// the chapter, the form and what a save sends, the refusals the page finds
// itself, and how a refusal of portal-api's is shown. Pure, so npm test runs
// it under node.
//
// The password goes one way. portal-api never answers it, only whether one is
// kept, and a save that leaves the field empty sends none, so the one kept
// stays.
import { causeOf, couldntLoadWords, detailsOf, failureOf } from './couldntLoad.ts';
import { withoutTerminalWords } from './terminalWords.ts';

// ─── the documents (mirror server/internal/api/mail.go) ─────────────────────

export type Encryption = 'starttls' | 'tls' | 'none';

export interface MailAdmin {
  name: string;
  // address: "" for none.
  address: string;
}

export interface MailDoc {
  host: string;
  port: number;
  encryption: string;
  from: string;
  fromName: string;
  user: string;
  alertsTo: string[];
  passwordSet: boolean;
  setUp: boolean;
  ready: boolean;
  secretMissing: boolean;
  runByOperator: boolean;
  identity: 'bundled' | 'external';
  alertMail: boolean;
  // admins: null when they can't be read.
  recipients: { admins: MailAdmin[] | null; further: string[] };
}

// ─── the words (the chapter's section Words) ────────────────────────────────

export const mailWords = {
  title: 'mail',
  server: 'server',
  sender: 'sender',
  sent: 'what is sent',
  alertsGoTo: 'alerts go to',
  fields: {
    host: 'server',
    port: 'port',
    encryption: 'encryption',
    user: 'user',
    password: 'password',
    from: 'address',
    fromName: 'name',
    further: 'further addresses',
  },
  encryption: { starttls: 'STARTTLS', tls: 'TLS from the start', none: 'none' } satisfies Record<Encryption, string>,
  underStartTls:
    'A password reset mail goes out unencrypted if the mail server offers no encryption. Choose TLS from the start where the server has it.',
  under: {
    host: "The name of your mail provider's SMTP server.",
    user: 'Leave it empty if the server asks for none.',
    password: 'It is kept as a secret of the platform and never shown again.',
    passwordKept: 'A password is kept. Type a new one to replace it.',
    // Where the one kept is not for the server in the form.
    newServer: 'needed for a new server',
    further: 'Up to 10. They get every alert mail.',
  },
  // The password's field where nothing can be typed, as zae says it.
  kept: 'kept',
  save: 'save',
  sendTest: 'send test mail',
  remove: 'remove mail settings',
  notSetUp:
    'Mail is not set up. Invite links are handed over by hand, a forgotten password needs an admin, and alerts show in the bell only.',
  notSetUpExternal: 'Mail is not set up. Alerts show in the bell only.',
  noEncryption: 'Without encryption the password and every mail cross the network readable.',
  saved: 'Saved.',
  applying: 'Applying the settings…',
  ready: 'Mail is ready.',
  secretMissing: "The mail server's password is missing. Type it again.",
  invites: { name: 'Invite links', text: "When an admin adds a person or makes them a new link, to the person's address." },
  resets: {
    name: 'Password reset links',
    text: 'When somebody asks on the sign-in page, to their address.',
    external: 'Your identity provider sends its own.',
  },
  alerts: { name: 'Alerts', text: 'When one starts and when it ends, to the addresses below.' },
  mailAlerts: 'mail alerts',
  who: 'who',
  address: 'address',
  noAddress: 'no address',
  changeAddress: 'change your address',
  nobody: "No admin has an address, so alerts are not mailed. Add yours on your account page, or others' on the people page.",
  external: 'The platform cannot see who the admins are with your identity provider. Alert mail goes to the further addresses.',
  // The admins' row where portal-api couldn't read them.
  admins: 'admins',
  adminsUnread: "couldn't load",
  test: {
    title: 'send test mail',
    to: 'to',
    send: 'send',
    cancel: 'cancel',
    sent: (address: string) => `A test mail was sent to ${address}.`,
  },
  removing: {
    title: 'remove mail settings?',
    text: 'The platform stops sending mail: no invite, no password reset link and no alert leaves it. The settings and the password are deleted.',
    confirm: 'remove',
  },
  notByOperator: "This platform is not run by the operator. Mail is set in its chart's values.",
  couldntLoad: "couldn't load mail",
  tryAgain: 'try again',
  unsaved: 'unsaved changes',
  // Said to a screen reader alone, while the answer is on its way.
  loading: 'loading mail',
  // The refusals of save that the page finds itself.
  refusals: {
    noServer: 'Type the name of the mail server.',
    notAServer: 'The server is not a host name or an IP address.',
    port: 'The port is a number from 1 to 65535.',
    noSender: "Type the sender's address.",
    sender: "The sender's address is not an e-mail address.",
    senderName: "The sender's name has at most 60 characters.",
    further: 'One of the further addresses is not an e-mail address.',
    furtherLimit: 'There are more than 10 further addresses. Keep up to 10.',
    userNoPassword: 'Type the password of this user.',
    letters: 'Addresses with accented or non-Latin letters are not supported.',
    placeholder: 'This address is a placeholder: nothing is sent to it. Type another.',
  },
} as const;

// ─── the form ───────────────────────────────────────────────────────────────

export interface Form {
  host: string;
  port: string;
  encryption: Encryption;
  from: string;
  fromName: string;
  user: string;
  // password: what was typed; "" keeps the one kept. Never filled from an
  // answer.
  password: string;
  // further: the further addresses as typed, one a line.
  further: string;
  alerts: boolean;
}

export const ENCRYPTIONS: readonly Encryption[] = ['starttls', 'tls', 'none'];

const DEFAULT_PORT: Record<Encryption, number> = { starttls: 587, tls: 465, none: 25 };

// The sender's name a mail has when none is set.
const DEFAULT_FROM_NAME = 'zaentrum';

export const MAX_FURTHER = 10;
export const MAX_FROM_NAME = 60;

const encryptionOf = (v: string): Encryption => ((ENCRYPTIONS as readonly string[]).includes(v) ? (v as Encryption) : 'starttls');

// formOf is the form an answer fills. The password field stays empty. While
// mail isn't set up the form is empty: the default sender's name, which
// portal-api fills into its answer, isn't written into it.
export function formOf(doc: MailDoc): Form {
  const encryption = encryptionOf(doc.encryption);
  return {
    host: doc.host,
    port: String(doc.port || DEFAULT_PORT[encryption]),
    encryption,
    from: doc.from,
    fromName: !doc.setUp && doc.fromName === DEFAULT_FROM_NAME ? '' : doc.fromName,
    user: doc.user,
    password: '',
    further: doc.alertsTo.join('\n'),
    alerts: doc.alertMail,
  };
}

// withEncryption chooses an encryption. A port that is the old one's own, or
// none, follows to the new one's; a port typed for a server stays.
export function withEncryption(form: Form, encryption: Encryption): Form {
  const own = form.port.trim() === '' || form.port.trim() === String(DEFAULT_PORT[form.encryption]);
  return { ...form, encryption, port: own ? String(DEFAULT_PORT[encryption]) : form.port };
}

// furtherOf are the addresses of the field: one a line, or with commas,
// semicolons or spaces between them; one address once, whatever its letters.
export function furtherOf(text: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const address of text.split(/[\s,;]+/)) {
    if (!address || seen.has(address.toLowerCase())) continue;
    seen.add(address.toLowerCase());
    out.push(address);
  }
  return out;
}

// settingsOf is the mail settings a form holds, as PUT /mail takes them but
// for the password.
function settingsOf(form: Form) {
  const port = form.port.trim();
  return {
    host: form.host.trim(),
    ...(port ? { port: Number(port) } : {}),
    encryption: form.encryption,
    from: form.from.trim(),
    fromName: form.fromName.trim(),
    user: form.user.trim(),
    alertsTo: furtherOf(form.further),
  };
}

// bodyOf is what save sends to PUT /mail: the whole setting, and the password
// only where one was typed, as it was typed. Left out, the one kept stays.
export function bodyOf(form: Form) {
  return { ...settingsOf(form), ...(form.password ? { password: form.password } : {}) };
}

// mailChanged: the form holds other mail settings than base, or a password.
export function mailChanged(base: Form, form: Form): boolean {
  return form.password !== '' || JSON.stringify(settingsOf(base)) !== JSON.stringify(settingsOf(form));
}

// changed: there is something to save.
export function changed(base: Form, form: Form): boolean {
  return mailChanged(base, form) || base.alerts !== form.alerts;
}

// keptOver is what was edited over the settings was, laid over the settings as
// they are now: null where the mail settings are others by now. The switch
// mail alerts is its own setting: where it wasn't touched, it is what it is
// now.
export function keptOver(was: Form, edited: Form, now: Form): Form | null {
  // A port and a sender's name left empty are the defaults the answer fills
  // in.
  const filled = (f: Form) =>
    JSON.stringify(settingsOf({ ...f, port: f.port.trim() || String(DEFAULT_PORT[f.encryption]), fromName: f.fromName.trim() || DEFAULT_FROM_NAME }));
  if (filled(was) !== filled(now)) return null;
  return edited.alerts === was.alerts ? { ...edited, alerts: now.alerts } : edited;
}

// ─── whose password is kept ─────────────────────────────────────────────────

// The password kept belongs to the server it was typed for, so that pointing
// the settings elsewhere doesn't send it there. portal-api holds the rule; the
// page asks for the password before the save that it would refuse.
const STRENGTH: Record<Encryption, number> = { none: 0, starttls: 1, tls: 2 };
// A server's name is one whatever its case, a closing dot or brackets.
const serverName = (host: string) => host.trim().replace(/^\[(.*)\]$/, '$1').replace(/\.$/, '').toLowerCase();
const portOf = (form: Form) => Number(form.port.trim() || DEFAULT_PORT[form.encryption]);

// passwordNeeded: a password is kept, a user signs in with it, and form names
// another server, port or user than base, or a weaker encryption. A server or
// a port that is wrong in itself is told of under its own field, not as a new
// one.
export function passwordNeeded(base: Form, form: Form, passwordKept: boolean): boolean {
  if (!passwordKept || !form.user.trim()) return false;
  if (!isServer(form.host.trim()) || !isPort(form.port.trim())) return false;
  return (
    serverName(form.host) !== serverName(base.host) ||
    portOf(form) !== portOf(base) ||
    form.user.trim() !== base.user.trim() ||
    STRENGTH[form.encryption] < STRENGTH[base.encryption]
  );
}

// ─── the refusals the page finds ────────────────────────────────────────────

// The realm import's address for the first admin counts as none.
const PLACEHOLDER = '@zaentrum.local';
export const isPlaceholder = (address: string) => address.trim().toLowerCase().endsWith(PLACEHOLDER);

const ATEXT = /^[A-Za-z0-9!#$%&'*+\-/=?^_`{|}~\p{L}\p{M}\p{N}]+$/u;
const LABEL = /^[A-Za-z0-9\-\p{L}\p{M}\p{N}]{1,63}$/u;

// addressProblem is why an address isn't taken, or null: one bare address of
// at most 254 characters, its domain a host name of at least two parts, in
// ASCII letters, and no placeholder (as server/internal/mail has it).
export function addressProblem(raw: string): 'not' | 'letters' | 'placeholder' | null {
  const address = raw.trim();
  const parts = address.split('@');
  if ([...address].length > 254 || parts.length !== 2) return 'not';
  const [local, domain] = parts;
  const labels = domain.split('.');
  if (
    !local.split('.').every((atom) => ATEXT.test(atom)) ||
    labels.length < 2 ||
    !labels.every((l) => LABEL.test(l) && !l.startsWith('-') && !l.endsWith('-')) ||
    /^[0-9]+$/.test(labels[labels.length - 1])
  ) {
    return 'not';
  }
  // eslint-disable-next-line no-control-regex
  if (/[^\x00-\x7f]/.test(address)) return 'letters';
  return isPlaceholder(address) ? 'placeholder' : null;
}

const HOST_NAME = /^[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?(\.[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?)*\.?$/;

// A server's name is a host name or an IP address, without a port.
function isServer(host: string): boolean {
  const bare = host.startsWith('[') && host.endsWith(']') ? host.slice(1, -1) : host;
  // An IPv6 address has two colons at least; a name with a port has one.
  if ((bare.match(/:/g) ?? []).length >= 2) return /^[0-9A-Fa-f:.]+$/.test(bare);
  return bare.length <= 253 && HOST_NAME.test(bare);
}

// A port as typed: none, or a number from 1 to 65535.
const isPort = (port: string) => !port || (/^[0-9]+$/.test(port) && Number(port) >= 1 && Number(port) <= 65535);

export type FieldName = 'host' | 'port' | 'from' | 'fromName' | 'password' | 'further';
export type Problems = Partial<Record<FieldName, string>>;

// problemsOf are the refusals of save the page finds, each under its field.
// passwordKept: a password is kept, and its Secret isn't missing. base: the
// settings saved, which the password kept belongs to.
export function problemsOf(form: Form, passwordKept: boolean, base?: Form): Problems {
  const w = mailWords.refusals;
  const problems: Problems = {};
  const host = form.host.trim();
  if (!host) problems.host = w.noServer;
  else if (!isServer(host)) problems.host = w.notAServer;

  const port = form.port.trim();
  if (!isPort(port)) problems.port = w.port;

  const from = form.from.trim();
  if (!from) problems.from = w.noSender;
  else {
    const why = addressProblem(from);
    if (why) problems.from = why === 'not' ? w.sender : w[why];
  }
  if ([...form.fromName.trim()].length > MAX_FROM_NAME) problems.fromName = w.senderName;

  const further = furtherOf(form.further);
  const why = further.map(addressProblem).find((p) => p !== null);
  if (why) problems.further = why === 'not' ? w.further : w[why];
  else if (further.length > MAX_FURTHER) problems.further = w.furtherLimit;

  if (form.user.trim() && !form.password) {
    if (!passwordKept) problems.password = w.userNoPassword;
    else if (base && passwordNeeded(base, form, passwordKept)) problems.password = mailWords.under.newServer;
  }
  return problems;
}

// ─── a request that didn't go through ───────────────────────────────────────

// Problem is what the error banner shows: the sentence, and apart from it
// what stands under details.
export interface Problem {
  message: string;
  detail?: string;
}

// problemOf is a failed request as the page shows it. portal-api's refusals
// (ADR-0023, part 4) bring the chapter's sentence and, apart, the cluster's
// own words, which stand under details. Any other failure is told by its
// cause, and the status and the server's text stand under details.
export function problemOf(e: unknown): Problem {
  const text = withoutTerminalWords(e instanceof Error ? e.message : String(e));
  const refusal = refusalOf(text);
  if (refusal) return refusal;
  const failure = failureOf(e);
  const cause = causeOf(failure);
  const message = couldntLoadWords.reasons[cause === 'signedOut' ? 'refused' : cause];
  const said = failure.status !== null && !text.startsWith('<') && !text.startsWith('portal-api ') ? text.slice(0, 300) : null;
  const detail = [detailsOf(failure), said].filter(Boolean).join('\n');
  return detail ? { message, detail } : { message };
}

function refusalOf(text: string): Problem | null {
  try {
    const body = JSON.parse(text) as { error?: unknown; message?: unknown; detail?: unknown } | null;
    if (typeof body?.error !== 'string' || typeof body.message !== 'string') return null;
    return typeof body.detail === 'string' && body.detail ? { message: body.message, detail: body.detail } : { message: body.message };
  } catch {
    return null;
  }
}

// ─── where mail stands, and whom alerts go to ───────────────────────────────

// savedDoc is where mail stands right after a save of form, before portal-api
// answers again: saved, and not ready yet.
export function savedDoc(doc: MailDoc, form: Form): MailDoc {
  return {
    ...doc,
    setUp: true,
    ready: false,
    passwordSet: doc.passwordSet || form.password !== '',
    secretMissing: form.password ? false : doc.secretMissing,
  };
}

// removedDoc is where mail stands right after its settings were removed.
export function removedDoc(doc: MailDoc): MailDoc {
  return {
    ...doc,
    host: '',
    port: DEFAULT_PORT.starttls,
    encryption: 'starttls',
    from: '',
    fromName: '',
    user: '',
    alertsTo: [],
    passwordSet: false,
    setUp: false,
    ready: false,
    secretMissing: false,
    recipients: { admins: doc.recipients.admins, further: [] },
  };
}

// applying: saved, and the platform hasn't taken it over yet.
export function applying(doc: MailDoc): boolean {
  return doc.runByOperator && doc.setUp && !doc.ready && !doc.secretMissing;
}

export interface Recipient {
  key: string;
  // who: the admin's name; "" for a further address.
  who: string;
  // address: "" for none; null where the admins couldn't be read.
  address: string | null;
}

// recipientsOf are the rows of alerts go to: every admin, then the further
// addresses. With an external identity provider the further addresses alone.
export function recipientsOf(doc: MailDoc): Recipient[] {
  const further = doc.recipients.further.map((address) => ({ key: `to:${address}`, who: '', address }));
  if (doc.identity === 'external') return further;
  const admins: Recipient[] = doc.recipients.admins
    ? doc.recipients.admins.map((a, i) => ({ key: `admin:${i}`, who: a.name, address: a.address }))
    : [{ key: 'admins', who: mailWords.admins, address: null }];
  return [...admins, ...further];
}

// nobodyHasAnAddress: the admins are read, none has an address, and no
// further address stands in: alerts are mailed to nobody.
export function nobodyHasAnAddress(doc: MailDoc): boolean {
  const { admins, further } = doc.recipients;
  return doc.identity === 'bundled' && admins !== null && further.length === 0 && admins.every((a) => !a.address);
}

// accountUrl is the identity provider's account page of whoever is signed in.
export function accountUrl(issuer: string): string {
  return `${issuer.replace(/\/+$/, '')}/account`;
}

// testAddress is what the test mail's dialog is filled with: the admin's own
// address, but never the placeholder.
export function testAddress(email: unknown): string {
  return typeof email === 'string' && !isPlaceholder(email) ? email.trim() : '';
}
