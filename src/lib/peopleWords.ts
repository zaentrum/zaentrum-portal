// Every word the people console shows, as the chapter "People and what they
// may do" has them (section Words). Labels in the monospace face are
// lowercase, sentences are in sentence case, and a name in a sentence is the
// person's own, never re-cased. No view writes a word of its own.

const count = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

// The console's name, and the views of its navigation. "watching now" comes
// with its page (P.C11): a view is listed only once it has one.
export const consoleWords = {
  app: 'people',
  group: 'work',
  people: 'people',
} as const;

export const listWords = {
  title: 'people',
  add: 'add person',
  search: 'search people…',
  role: 'role',
  allRoles: 'all roles',
  status: 'status',
  all: 'all',
  columns: { name: 'name', username: 'username', role: 'role', limits: 'limits', status: 'status', invite: 'invite' },
} as const;

export const cellWords = {
  you: 'you',
  admin: 'admin',
  user: 'user',
  identityProvider: 'identity provider',
  none: 'none',
  libraries: (n: number) => count(n, 'library', 'libraries'),
  upTo: (age: number) => `up to ${age}`,
  noDownloads: 'no downloads',
  quality: { 2160: 'Ultra (2160p)', 1080: 'High (1080p)', 720: 'Medium (720p)', 480: 'Low (480p)' } as Record<number, string>,
  streams: (n: number) => count(n, 'stream', 'streams'),
  // What limits stand in one value are joined by this.
  join: ' · ',
  enabled: 'enabled',
  disabled: 'disabled',
  invited: 'invited',
  joined: 'joined',
  linkExpired: 'link expired',
  linkRevoked: 'link revoked',
  noInvite: '—',
} as const;

export const hintWords = {
  invited: (days: number) => `The link works for ${count(days, 'more day', 'more days')}.`,
  joined: 'They chose their password with the link.',
  revoked: 'The link stopped working: send a new one.',
  expired: 'The link expired before it was used: send a new one.',
} as const;

export const addWords = {
  title: 'add person',
  name: 'Name',
  username: 'Username',
  usernameHint: 'What they sign in with, in every app: letters a to z, digits, and . _ - between them. It cannot change later.',
  role: 'Role',
  roleUser: 'user: watches',
  roleAdmin: 'admin: runs the server and its people',
  rating: 'Rating cap',
  ratingHint: 'An age from 0 to 21. Titles rated above it are hidden, in every app. Empty: no cap.',
  add: 'add person',
  cancel: 'cancel',
  noInvite: 'The person is added, but no invite link could be made: use new invite link.',
} as const;

// A person's address (chapter "Running the platform", People and addresses):
// the field of add person and of the account tab, and why a value is not taken.
export const emailWords = {
  label: 'email',
  hint: 'For their invite, and for a forgotten password. Optional.',
  taken: 'Another account already has this address.',
  not: 'This is not an e-mail address.',
  placeholder: 'This address is a placeholder: nothing is sent to it. Type another.',
  letters: 'Addresses with accented or non-Latin letters are not supported.',
} as const;

export const personWords = {
  newInvite: 'new invite link',
  switchOff: 'switch off',
  switchOn: 'switch on',
  delete: 'delete',
  account: 'account',
  rights: 'rights',
  security: 'security',
  cancel: 'cancel',
  save: 'save changes',
  unsaved: 'unsaved changes',
  name: 'Name',
  username: 'Username',
  role: 'Role',
  roleUser: 'user',
  roleAdmin: 'admin',
} as const;

export const rightsWords = {
  libraries: 'Libraries',
  everyLibrary: 'every library',
  librariesHint: 'None chosen: every library, and each one added later.',
  // The catalog did not say which libraries it has, and what a change of them
  // then is.
  catalogSilent: 'the catalog did not answer',
  librariesNotSaved: 'not saved: the catalog did not answer',
  // The name of the ids an account holds that the catalog has no library for.
  notInCatalog: 'not in the catalog',
  rating: 'Rating cap',
  downloads: 'Downloads',
  downloadsHint: 'Off: no app offers this account a download.',
  quality: 'Highest quality',
  noLimit: 'no limit',
  qualityHint: 'Nothing sharper plays for this account, on any device.',
  streams: 'Streams at once',
  streamsHint: 'How many devices this account plays on at the same time.',
  // How long a change takes, from the life of the admin's own access token;
  // without a number where it can't be read.
  change: (minutes: number | null) =>
    `A change applies to what this account starts next${minutes === null ? '' : `, within ${count(minutes, 'minute', 'minutes')}`}. A title that is playing plays on; stop it under watching now.`,
} as const;

export const securityWords = {
  lock: 'account lock',
  status: 'status',
  since: 'since',
  set: 'set',
  notSet: 'not set',
  // What keeps it did not say.
  unknown: 'unknown',
  clearCode: 'clear code',
  secondFactor: 'second factor',
  // on: a second factor of a kind without a word below.
  on: 'on',
  off: 'off',
  // By the credential types of the identity provider. A security key is one of
  // the kinds a passkey is kept as.
  kinds: {
    otp: 'authenticator app',
    webauthn: 'passkey',
    'webauthn-passwordless': 'passkey',
    'recovery-authn-codes': 'recovery codes',
  } as Record<string, string>,
  removeSecondFactor: 'remove second factor',
  // Why that button is off.
  ownAccount: 'own account',
  identityAdmin: 'administers the identity provider',
  password: 'password',
  couldnt: "couldn't load security",
} as const;

// The questions before what can't be undone: the action and the person as the
// title, the button naming the action, and the lines.
export const questionWords = {
  switchOff: {
    title: (name: string) => `switch ${name} off?`,
    confirm: 'switch off',
    lines: ['They cannot sign in any more; where they are signed in, the apps stop within five minutes.', 'Their account, history and lists stay: switch them on again any time.'],
    openInvite: 'Their open invite link stops working.',
  },
  delete: {
    title: (name: string) => `delete ${name}?`,
    confirm: 'delete',
    account: (username: string) => `The account ${username} goes: they cannot sign in any more.`,
    data: 'Their watch history, progress, lists and likes go with it.',
    dataKept: 'Their watch history and lists stay on the server: chino-api is not set up to remove them.',
    undone: 'This cannot be undone; switching them off can.',
  },
  invite: {
    title: (name: string) => `new invite link for ${name}?`,
    confirm: 'make link',
    works: (days: number) => `A new link that works once, for ${count(days, 'day', 'days')}: with it they choose a new password.`,
    open: 'The link you sent before stops working.',
    older: 'Any link sent before stays revoked.',
    password: 'Their current password works until they use the new link.',
  },
  clearCode: {
    title: 'clear code',
    confirm: 'clear code',
    line: (name: string) => `${name}'s account opens without a code on a shared device until ${name} sets a new one.`,
  },
  removeSecondFactor: {
    title: 'remove second factor',
    confirm: 'remove second factor',
    line: (name: string) => `${name} signs in with the password alone until ${name} adds a second factor again.`,
  },
  lastAdmin: (name: string) => `${name} is the last admin: make someone else an admin first.`,
} as const;

// Why an action or a field is off.
export const offWords = {
  keycloak: "Administers Keycloak itself: changed in Keycloak's admin console.",
  invite: 'You are signed in: change your password in your account settings.',
  switchSelf: 'You cannot switch yourself off: another admin can.',
  deleteSelf: 'You cannot delete yourself here: another admin can, or you delete your account from the apps.',
  switchedOff: 'Switched off: switch them on first.',
  roleSelf: 'You cannot change your own role or switch yourself off: another admin can.',
} as const;

export const linkWords = {
  title: (name: string) => `invite link for ${name}`,
  send: (name: string) => `Send ${name} this link. With it they choose their own password, then sign in on any app with their username.`,
  copy: 'copy invite link',
  copied: 'copied',
  works: (days: number, until: string) => `Works once, for ${count(days, 'day', 'days')}, until ${until}. It is shown only now; a new one replaces it.`,
  done: 'done',
  byMail: 'send the link by mail',
  // What the dialog says of the mail (chapter "Running the platform").
  sent: (address: string) => `The link was sent to ${address}. It is also here, and shown only now.`,
  failed: (address: string, why: string) => `The mail to ${address} could not be sent. ${why} Hand the link over yourself.`,
  notSetUp: 'Mail is not set up, so the link is not sent. Hand it over yourself.',
  setUp: 'set up mail',
  noAddress: (name: string) => `${name} has no address, so the link is not sent. Hand it over yourself.`,
} as const;

export const toastWords = {
  added: (name: string) => `${name} added`,
  saved: 'Changes saved',
  nothing: 'No changes to save',
  switchedOff: (name: string) => `${name} switched off`,
  switchedOn: (name: string) => `${name} switched on`,
  deleted: (name: string) => `${name} deleted`,
  codeCleared: (name: string) => `${name}'s code cleared`,
  secondFactorRemoved: (name: string) => `${name}'s second factor removed`,
} as const;

export const stateWords = {
  loading: 'Loading the people',
  noMatch: 'no people match',
  noMatchText: 'Change the search or the filters.',
  couldnt: "couldn't load the people",
  tryAgain: 'try again',
  gone: "this person isn't here anymore",
  back: 'back',
  identityAdmin: "This account administers the identity provider itself. Change it in the identity provider's admin console.",
  adminNoLimits: 'An admin has no limits. Make this account a user to set some.',
} as const;

export const externalWords = {
  text: 'People sign in with your identity provider. Add them, change them and give them their roles there.',
  open: 'open identity provider',
  claimsIntro: 'What a person may do travels in their token. To limit a person, map these claims in your identity provider:',
  // By the limit each claim holds: only those of the limits offered are listed.
  claims: {
    libraries: 'libraries, a list of library ids',
    maxRating: 'max_rating, an age',
    downloads: 'downloads, false to switch them off',
    maxHeight: 'max_height, 480, 720, 1080 or 2160',
    maxStreams: 'max_streams, a whole number',
  },
} as const;
