// node --test (type stripping, Node >= 22.18): what the people console and the
// invite page read of portal-api's answers, what they send, and what they say.
// Excluded from the app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  accountOf,
  accountPatch,
  accountTrim,
  accountUnsaved,
  addProblems,
  addressRefusal,
  emailProblem,
  offersMail,
  reachOf,
  type NewPerson,
  consoleViews,
  createBody,
  daysLeft,
  deleteQuestion,
  emptyNewPerson,
  errorText,
  expiryText,
  filterPeople,
  inviteOf,
  inviteQuestion,
  inviteUrl,
  isInvitePath,
  lastAdmin,
  limitsOf,
  linkMail,
  lockSince,
  secondFactorStays,
  secondFactorText,
  setText,
  clearCodeQuestion,
  removeSecondFactorQuestion,
  NOT_HELD_YET,
  adminClears,
  accountSave,
  rightsSave,
  carriedRights,
  draftAfterSave,
  librariesOf,
  librariesShown,
  nameProblem,
  offReason,
  passwordProblem,
  peopleStepText,
  ratingOf,
  rightsPatch,
  rightsTrim,
  rightsUnsaved,
  stillOver,
  switchOffQuestion,
  tokenMinutes,
  tokenOfPath,
  typedSince,
  usernameProblem,
  type InviteStatus,
  type PasswordPolicy,
  type Person,
} from './people.ts';
import { questionWords, rightsWords } from './peopleWords.ts';

const now = Date.parse('2026-10-04T08:00:00Z');
const inDays = (d: number) => new Date(now + d * 24 * 60 * 60 * 1000).toISOString();

const person = (over: Partial<Person> = {}): Person => ({
  id: 'u-mia', username: 'mia', displayName: 'Mia', enabled: true, role: 'user', maxRating: null,
  libraries: null, downloads: true, maxHeight: null, maxStreams: null,
  createdAt: '2026-10-01T08:00:00Z', invite: null, self: false, ...over,
});
// Someone with every limit there is.
const held = { maxRating: 12, libraries: ['kids', 'shows'], downloads: false, maxHeight: 1080, maxStreams: 2 } as const;
const limited = (over: Partial<Person> = {}) => person({ ...held, libraries: [...held.libraries], ...over });

test('P.C3 the limits column says what the rights tab limits, in its order', () => {
  assert.equal(limitsOf(person(), []), 'none');
  assert.equal(limitsOf(limited(), []), '2 libraries · up to 12 · no downloads · High (1080p) · 2 streams');
  assert.equal(limitsOf(person({ libraries: ['kids'], maxStreams: 1 }), []), '1 library · 1 stream');
  assert.equal(limitsOf(person({ maxRating: 0 }), []), 'up to 0', 'a cap of 0 is a cap');
  assert.deepEqual(
    [2160, 1080, 720, 480].map((maxHeight) => limitsOf(person({ maxHeight }), [])),
    ['Ultra (2160p)', 'High (1080p)', 'Medium (720p)', 'Low (480p)'],
  );
});

test('P.C3 the limits column says what an admin’s account still holds', () => {
  assert.equal(limitsOf(limited({ role: 'admin', libraries: null, downloads: true, maxStreams: null }), []), 'up to 12 · High (1080p)');
});

test('P.C3 a save takes an admin’s limits off where one is shown', () => {
  const none = { maxRating: null, libraries: null, downloads: true, maxHeight: null, maxStreams: null };
  assert.deepEqual(adminClears(limited({ role: 'admin' }), []), none);
  assert.deepEqual(adminClears(limited(), []), {}, 'a user keeps theirs');
  assert.deepEqual(adminClears(person({ role: 'admin' }), []), {});
  assert.deepEqual(adminClears(limited({ role: 'admin', managed: 'keycloak' }), []), {});
  assert.deepEqual(adminClears(person({ role: 'admin', downloads: false }), ['downloads']), {}, 'what is not shown is left as it is');
});

test('P.C3 a save says which role it acted on wherever it takes something off untyped or changes the role', () => {
  const admin = limited({ role: 'admin' });
  const off = { maxRating: null, libraries: null, downloads: true, maxHeight: null, maxStreams: null };
  const was = { ifLibraries: ['kids', 'shows'] };
  assert.deepEqual(accountSave(admin, {}, false, []), { ...off, ifRole: 'admin', ...was });
  assert.deepEqual(rightsSave(admin, {}, true, false, []), { ...off, ifRole: 'admin', ...was });
  assert.deepEqual(accountSave(admin, { role: 'user' }, false, []), { role: 'user', ifRole: 'admin' });
  assert.deepEqual(accountSave(limited(), { role: 'admin' }, false, []), { role: 'admin', ...off, ifRole: 'user', ...was });
  // Nothing taken off that was not typed, and the same role: no condition.
  assert.deepEqual(accountSave(limited(), { displayName: 'Ada K' }, false, []), { displayName: 'Ada K' });
  assert.deepEqual(accountSave(person({ role: 'admin' }), { displayName: 'Ada K' }, false, []), { displayName: 'Ada K' });
  assert.deepEqual(rightsSave(limited(), { maxRating: '' }, false, false, []), { maxRating: null });
});

test('P.C3 on an admin’s page any limit a save takes off goes with the role the page acted on', () => {
  // Only a limit that isn't shown is held: it goes with the role left to send.
  const admin = limited({ role: 'admin', maxRating: null, downloads: true, maxHeight: null, maxStreams: null });
  assert.deepEqual(accountSave(admin, { role: 'admin' }, false, ['libraries']), { libraries: null, ifRole: 'admin', ifLibraries: ['kids', 'shows'] });
});

test('P.C3 while another save of the person runs, nothing is taken off that was not typed', () => {
  const admin = limited({ role: 'admin' });
  // Nothing is left to send: the save waits.
  assert.equal(accountSave(admin, {}, true, []), null);
  assert.equal(rightsSave(admin, {}, true, true, []), null);
  // What was typed goes, without the removals.
  assert.deepEqual(accountSave(admin, { displayName: 'Ada K' }, true, []), { displayName: 'Ada K' });
  assert.deepEqual(accountSave(admin, { role: 'user' }, true, []), { role: 'user', ifRole: 'admin' });
  // A role left to send by a change that stopped part way takes limits with it:
  // those were not typed either.
  assert.equal(accountSave(admin, { role: 'admin' }, true, []), null);
  assert.deepEqual(accountSave(admin, { role: 'admin', displayName: 'Ada K' }, true, []), { displayName: 'Ada K' });
  // A promotion goes with its removals, on the condition of the role.
  const off = { maxRating: null, libraries: null, downloads: true, maxHeight: null, maxStreams: null };
  assert.deepEqual(accountSave(limited(), { role: 'admin' }, true, []), { role: 'admin', ...off, ifRole: 'user', ifLibraries: ['kids', 'shows'] });
  // And where there is nothing to take off, a save is as at any other time.
  assert.deepEqual(accountSave(limited(), {}, true, []), {});
  assert.deepEqual(rightsSave(limited(), { maxRating: '6' }, false, true, []), { maxRating: 6 });
});

test('P.C6 the highest quality is offered', () => {
  assert.ok(!NOT_HELD_YET.includes('maxHeight'));
});

test('P.C5 the libraries are offered', () => {
  assert.ok(!NOT_HELD_YET.includes('libraries'));
  assert.equal(limitsOf(person({ libraries: ['kids'] })), '1 library');
});

const catalog = [{ id: 'kids', name: 'Kids' }, { id: 'movies', name: 'Movies' }];

test('P.C5 the field Libraries is there where there is a choice, or a list to take off', () => {
  assert.ok(librariesShown(person(), undefined, catalog));
  // One library, or none yet, and no list: everyone sees all there is.
  assert.ok(!librariesShown(person(), undefined, catalog.slice(0, 1)));
  assert.ok(!librariesShown(person(), undefined, []));
  // A list holds its person, however many libraries there are.
  assert.ok(librariesShown(person({ libraries: ['kids'] }), undefined, catalog.slice(0, 1)));
  assert.ok(librariesShown(person({ libraries: ['gone'] }), undefined, []));
  // One typed stays in view while the catalog changes under it.
  assert.ok(librariesShown(person(), ['kids'], catalog.slice(0, 1)));
  // A catalog that did not say: what the account holds is shown.
  assert.ok(librariesShown(person(), undefined, null));
});

test('P.C5 an id the catalog does not name is offered under itself, and said', () => {
  const { options, unknown } = librariesOf(catalog, ['attic', 'kids'], ['attic', 'kids']);
  assert.deepEqual(options, [{ value: 'kids', label: 'Kids' }, { value: 'movies', label: 'Movies' }, { value: 'attic', label: 'attic' }]);
  assert.deepEqual(unknown, ['attic']);
  // Taken out, it can still be put back; it is then not chosen.
  const out = librariesOf(catalog, ['attic'], []);
  assert.deepEqual(out.options.map((o) => o.value), ['kids', 'movies', 'attic']);
  assert.deepEqual(out.unknown, []);
  // Typed and gone from the catalog meanwhile.
  assert.deepEqual(librariesOf(catalog, null, ['cellar']).unknown, ['cellar']);
  // A catalog that did not say proves nothing about an id.
  assert.deepEqual(librariesOf(null, ['attic'], ['attic']), { options: [{ value: 'attic', label: 'attic' }], unknown: [] });
});

test('P.C5 while the catalog does not say its libraries, a save carries the rest and leaves them typed', () => {
  const mia = person({ libraries: ['kids'], maxRating: 12 });
  const draft = { libraries: ['kids', 'movies'], maxRating: '6' };
  assert.deepEqual(carriedRights(mia, draft, false), { maxRating: '6' });
  assert.deepEqual(rightsSave(mia, carriedRights(mia, draft, false), false, false), { maxRating: 6 });
  assert.deepEqual(carriedRights(mia, draft, true), draft);
  // Every library is no list: portal-api takes it without the catalog, so it
  // goes with the rest.
  assert.deepEqual(rightsSave(mia, carriedRights(mia, { libraries: [], maxRating: '6' }, false), false, false), { libraries: null, maxRating: 6, ifLibraries: ['kids'] });
  // A list alone goes, so that portal-api says why it was not kept.
  assert.deepEqual(carriedRights(mia, { libraries: ['movies'] }, false), { libraries: ['movies'] });
  assert.deepEqual(carriedRights(mia, { libraries: ['movies'], maxRating: '12' }, false), { libraries: ['movies'], maxRating: '12' }, 'a cap typed as it is kept is nothing else to save');
});

test('P.C5 a change of the libraries says which list the page showed, and no other change does', () => {
  const mia = person({ libraries: ['kids', 'movies'] });
  assert.deepEqual(rightsSave(mia, { libraries: ['kids'] }, false, false), { libraries: ['kids'], ifLibraries: ['kids', 'movies'] });
  assert.deepEqual(rightsSave(person(), { libraries: ['kids'] }, false, false), { libraries: ['kids'], ifLibraries: null });
  assert.deepEqual(rightsSave(mia, { maxRating: '6' }, false, false), { maxRating: 6 });
});

test('P.C5 libraries typed over a list that has changed, or was refused for that, are let go after a save', () => {
  const draft = { libraries: ['kids', 'movies'], maxRating: '6' };
  const shown = person({ libraries: ['kids', 'movies', 'shows'] });
  assert.deepEqual(draftAfterSave(draft, shown, person({ libraries: ['shows', 'kids', 'movies'] })), draft, 'the same list in another order');
  assert.deepEqual(draftAfterSave(draft, shown, person({ libraries: ['kids'] })), { maxRating: '6' });
  assert.deepEqual(draftAfterSave(draft, shown, person()), { maxRating: '6' });
  assert.deepEqual(draftAfterSave(draft, person(), person({ libraries: ['kids'] })), { maxRating: '6' });
  // Refused for it, and the person could not be read anew.
  assert.deepEqual(draftAfterSave(draft, shown, shown, 'libraries_changed'), { maxRating: '6' });
  assert.deepEqual(draftAfterSave(draft, shown, shown, 'role_changed'), draft);
});

test('P.C3 a limit nothing holds a person to yet is not said', () => {
  const others = ['libraries', 'downloads', 'maxHeight', 'maxStreams'] as const;
  assert.equal(limitsOf(limited(), others), 'up to 12');
  assert.equal(limitsOf(limited({ maxRating: null }), others), 'none', 'held on the account, and holding it to nothing');
  assert.equal(limitsOf(limited(), ['downloads']), '2 libraries · up to 12 · High (1080p) · 2 streams');
  // Without a list of its own it is the console's, and the age cap, which
  // every app is held to, is never on it.
  assert.equal(limitsOf(limited()), limitsOf(limited(), NOT_HELD_YET));
  assert.ok(!NOT_HELD_YET.includes('maxRating'));
});

test('P.C3 an invite reads as what became of it, with its hint', () => {
  const inv = (status: InviteStatus, expiresAt: string) => person({ invite: { status, createdAt: inDays(-1), expiresAt } });
  assert.deepEqual(inviteOf(inv('pending', inDays(2.5)), now), { text: 'invited', tone: 'amber', hint: 'The link works for 3 more days.' });
  assert.equal(inviteOf(inv('pending', inDays(0.5)), now)!.hint, 'The link works for 1 more day.');
  // Pending in the store, past its time on this clock: expired.
  assert.equal(inviteOf(inv('pending', inDays(-0.1)), now)!.text, 'link expired');
  assert.equal(inviteOf(inv('expired', inDays(-1)), now)!.hint, 'The link expired before it was used: send a new one.');
  assert.deepEqual(inviteOf(inv('used', inDays(3)), now), { text: 'joined', tone: 'green', hint: 'They chose their password with the link.' });
  assert.equal(inviteOf(inv('revoked', inDays(3)), now)!.text, 'link revoked');
  assert.equal(inviteOf(person(), now), null, 'never invited from here');
  assert.equal(inviteOf({ ...inv('used', inDays(1)), managed: 'keycloak' }, now), null);
  assert.equal(daysLeft('not a date', now), 0);
});

test('P.C3 the list is searched over name, username and address, and narrowed by role and status', () => {
  const all = [
    person({ id: '1', displayName: 'Mia Urban', username: 'mia', email: 'mia@example.org' }),
    person({ id: '2', displayName: 'Alex', username: 'au', email: 'alex.urban@example.org', role: 'admin' }),
    person({ id: '3', displayName: 'Gast', username: 'guest', enabled: false }),
  ];
  const ids = (search: string, role: '' | 'admin' | 'user' = '', status: '' | 'enabled' | 'disabled' = '') =>
    filterPeople(all, { search, role, status }).map((p) => p.id);
  assert.deepEqual(ids(''), ['1', '2', '3']);
  assert.deepEqual(ids('  URBAN '), ['1', '2'], 'a name or an address, in any case');
  assert.deepEqual(ids('gue'), ['3'], 'a username');
  assert.deepEqual(ids('', 'admin'), ['2']);
  assert.deepEqual(ids('', 'user', 'disabled'), ['3']);
  assert.deepEqual(ids('mia', 'admin'), []);
});

test('P.C3 an action that is off says why', () => {
  const owner = person({ role: 'admin', managed: 'keycloak' });
  for (const a of ['role', 'invite', 'switch', 'delete'] as const) assert.match(offReason(owner, a)!, /Keycloak's admin console/);
  const me = person({ id: 'u-me', role: 'admin', self: true });
  assert.equal(offReason(me, 'role'), 'You cannot change your own role or switch yourself off: another admin can.');
  assert.equal(offReason(me, 'switch'), 'You cannot switch yourself off: another admin can.');
  assert.match(offReason(me, 'delete')!, /You cannot delete yourself here/);
  assert.equal(offReason(me, 'invite'), 'You are signed in: change your password in your account settings.');
  assert.equal(offReason(person({ enabled: false }), 'invite'), 'Switched off: switch them on first.');
  for (const a of ['role', 'invite', 'switch', 'delete'] as const) assert.equal(offReason(person(), a), null, a);
});

test('the last enabled admin is the only one', () => {
  const a = person({ id: 'a', role: 'admin' });
  const b = person({ id: 'b', role: 'admin' });
  const off = person({ id: 'c', role: 'admin', enabled: false });
  assert.equal(lastAdmin([a, b], a), false);
  assert.equal(lastAdmin([a, off], a), true, 'one switched off does not count');
  assert.equal(lastAdmin([a, person()], person()), false, 'a user is no admin');
});

test('P.C3 the account form sends what was changed, and no field that was not', () => {
  const mia = limited();
  assert.deepEqual(accountPatch(mia, {}), {});
  assert.deepEqual(accountPatch(mia, { displayName: ' Mia ', role: 'user' }), {}, 'typed back to what is kept');
  assert.deepEqual(accountPatch(mia, { displayName: 'Mia Sophie' }), { displayName: 'Mia Sophie' });
});

test('P.C3 choosing the role admin empties the rights in the same change', () => {
  assert.deepEqual(accountPatch(limited(), { role: 'admin' }), { role: 'admin', maxRating: null, libraries: null, downloads: true, maxHeight: null, maxStreams: null });
  assert.deepEqual(accountPatch(person({ maxRating: 6 }), { role: 'admin' }), { role: 'admin', maxRating: null }, 'only what is held');
  // A change that stopped after the role was granted: the admin still holds
  // limits, and sending it again takes them.
  assert.deepEqual(accountPatch(person({ role: 'admin', maxRating: 12 }), { role: 'admin' }), { maxRating: null });
  // An admin with a limit from elsewhere is renamed without touching it.
  assert.deepEqual(accountPatch(person({ role: 'admin', maxRating: 12 }), { displayName: 'Mo' }), { displayName: 'Mo' });
});

test('P.C3 the rights form sends what was changed, null for a limit taken away', () => {
  const mia = limited();
  assert.deepEqual(rightsPatch(mia, {}), {});
  assert.deepEqual(rightsPatch(mia, { libraries: ['shows', 'kids'], maxRating: '12', downloads: false, maxHeight: '1080', maxStreams: '2' }), {});
  assert.deepEqual(rightsPatch(mia, { libraries: [], maxRating: '', downloads: true, maxHeight: '', maxStreams: '' }), {
    libraries: null, maxRating: null, downloads: true, maxHeight: null, maxStreams: null,
  });
  assert.deepEqual(rightsPatch(person(), { libraries: ['kids'], maxRating: '0', downloads: false, maxHeight: '480', maxStreams: '10' }), {
    libraries: ['kids'], maxRating: 0, downloads: false, maxHeight: 480, maxStreams: 10,
  });
});

test('usernames, names and caps are checked as portal-api checks them', () => {
  for (const ok of ['mia', ' Mia ', 'anna-lena', 'leo.k', 'j_2']) assert.equal(usernameProblem(ok), null, ok);
  for (const bad of ['', 'ab', '-mia', 'mia.', 'mi a', 'mïa', 'a/b', 'x'.repeat(65)]) assert.ok(usernameProblem(bad), bad);
  for (const ok of ['Mia', 'Anna-Lena Müller', "O'Brien"]) assert.equal(nameProblem(ok), null, ok);
  for (const bad of ['', '  ', '<b>', 'a{b}', 'tab\tname', 'x'.repeat(101)]) assert.ok(nameProblem(bad), bad);
  assert.deepEqual(ratingOf(''), { cap: null, problem: null });
  assert.deepEqual(ratingOf(' 12 '), { cap: 12, problem: null });
  assert.deepEqual(ratingOf('0'), { cap: 0, problem: null });
  for (const bad of ['22', '-1', '12.5', 'twelve']) assert.ok(ratingOf(bad).problem, bad);
});

test('P.C3 add person checks its fields, and sends a cap for a user alone', () => {
  const typed = (d: Partial<NewPerson>): NewPerson => ({ ...emptyNewPerson(), ...d });
  assert.deepEqual(Object.keys(addProblems(emptyNewPerson())).sort(), ['displayName', 'username']);
  assert.deepEqual(addProblems(typed({ username: 'mia', displayName: 'Mia', maxRating: '12' })), {});
  assert.deepEqual(Object.keys(addProblems(typed({ username: 'mia', displayName: 'Mia', maxRating: '40' }))), ['maxRating']);
  assert.deepEqual(createBody(typed({ username: ' Mia ', displayName: ' Mia ', maxRating: '12' })), { username: 'mia', displayName: 'Mia', role: 'user', maxRating: 12 });
  assert.deepEqual(createBody(typed({ username: 'leo', displayName: 'Leo', role: 'admin' })), { username: 'leo', displayName: 'Leo', role: 'admin' });
});

test('R.C4 the address is optional, and one that is not an address is said at its field', () => {
  assert.equal(emailProblem(''), null);
  assert.equal(emailProblem('  '), null);
  assert.equal(emailProblem(' mia@example.org '), null);
  assert.equal(emailProblem('mia'), 'This is not an e-mail address.');
  assert.equal(emailProblem('Mia <mia@example.org>'), 'This is not an e-mail address.');
  assert.equal(emailProblem('mia@zaentrum.local'), 'This address is a placeholder: nothing is sent to it. Type another.');
  assert.equal(emailProblem('mïa@example.org'), 'Addresses with accented or non-Latin letters are not supported.');
  const mia = { ...emptyNewPerson(), username: 'mia', displayName: 'Mia' };
  assert.deepEqual(addProblems({ ...mia, email: 'mia' }), { email: 'This is not an e-mail address.' });
  assert.deepEqual(createBody({ ...mia, email: ' mia@example.org ' }), { username: 'mia', displayName: 'Mia', role: 'user', email: 'mia@example.org' });
  assert.equal('email' in createBody({ ...mia, email: ' ' }), false, 'no address, no key');
});

test('R.C4 send the link by mail is offered where mail is ready and the person has an address, and is on at first', () => {
  assert.equal(reachOf({ setUp: true, ready: true }), 'ready');
  assert.equal(reachOf({ setUp: false, ready: false }), 'off');
  assert.equal(reachOf({ setUp: true, ready: false }), 'pending', 'saved and not applied yet');
  assert.equal(offersMail('ready', 'mia@example.org'), true);
  for (const reach of ['off', 'pending', null] as const) assert.equal(offersMail(reach, 'mia@example.org'), false, String(reach));
  for (const none of [undefined, '', '  ', 'mia', 'mia@zaentrum.local']) assert.equal(offersMail('ready', none), false, String(none));

  const mia = { ...emptyNewPerson(), username: 'mia', displayName: 'Mia', email: 'mia@example.org' };
  assert.equal(mia.send, true);
  assert.equal(createBody(mia, 'ready').sendInvite, true);
  assert.equal('sendInvite' in createBody({ ...mia, send: false }, 'ready'), false);
  assert.equal('sendInvite' in createBody(mia, 'off'), false, 'no switch, nothing asked');
  assert.equal('sendInvite' in createBody({ ...mia, email: '' }, 'ready'), false);
});

test('R.C4 the link’s dialog says what became of the mail, in the chapter’s words', () => {
  const to = 'mia@example.org';
  const sent = 'The link was sent to mia@example.org. It is also here, and shown only now.';
  assert.deepEqual(linkMail({ mail: 'sent', email: to }, 'Mia', 'old@example.org', 'ready'), { state: 'sent', text: sent }, 'the address the answer names');
  assert.deepEqual(linkMail({ mail: 'sent' }, 'Mia', to, 'ready'), { state: 'sent', text: sent }, 'else the person’s');
  const mailError = { message: 'The mail server didn’t answer in time.', detail: 'as the cluster said' };
  assert.deepEqual(linkMail({ mail: 'failed', mailError, email: to }, 'Mia', to, 'ready'), {
    state: 'failed',
    text: 'The mail to mia@example.org could not be sent. The mail server didn’t answer in time. Hand the link over yourself.',
    detail: 'as the cluster said',
  });
  const notSetUp = { state: 'not-set-up', text: 'Mail is not set up, so the link is not sent. Hand it over yourself.' };
  const noAddress = { state: 'no-address', text: 'Mia has no address, so the link is not sent. Hand it over yourself.' };
  assert.deepEqual(linkMail({ mail: 'not-set-up' }, 'Mia', to, 'ready'), notSetUp);
  assert.deepEqual(linkMail({ mail: 'no-address' }, 'Mia', to, 'ready'), noAddress);
  // Nothing was asked: where no switch was offered, why.
  assert.deepEqual(linkMail({}, 'Mia', to, 'off'), notSetUp);
  assert.deepEqual(linkMail({}, 'Mia', undefined, 'off'), notSetUp, 'mail first, as portal-api answers');
  assert.deepEqual(linkMail({}, 'Mia', undefined, 'ready'), noAddress);
  // The switch was off, or where mail stands is not known: nothing of mail.
  assert.equal(linkMail({}, 'Mia', to, 'ready'), null);
  assert.equal(linkMail({}, 'Mia', to, 'pending'), null);
  assert.equal(linkMail({}, 'Mia', to, null), null);
  assert.equal(linkMail({}, 'Mia', undefined, null), null, 'not that there is no address, before it is known that mail is set up');
});

test('P.C14 the security tab’s values, in the chapter’s words', () => {
  assert.equal(setText({ set: true }), 'set');
  assert.equal(setText({ set: false }), 'not set');
  assert.equal(setText(null), 'unknown', 'not that there is none');
  assert.equal(setText(undefined), 'unknown');
  assert.equal(lockSince({ set: true, setAt: '2026-11-03T12:42:00Z' }), '3 Nov 2026');
  for (const lock of [{ set: true }, { set: true, setAt: 'then' }, { set: false }, null]) assert.equal(lockSince(lock), null);

  const on = (...kinds: string[]) => secondFactorText({ set: true, kinds });
  assert.equal(on('otp'), 'authenticator app');
  assert.equal(on('webauthn', 'webauthn-passwordless'), 'passkey', 'named once');
  assert.equal(on('otp', 'webauthn', 'recovery-authn-codes'), 'authenticator app, passkey, recovery codes');
  assert.equal(on('something-new'), 'on', 'a kind without a word is still one');
  assert.equal(secondFactorText({ set: false, kinds: [] }), 'off');
});

test('P.C14 the two clearings ask with their action and what it means for the person; who may not remove a second factor', () => {
  const mia = person();
  assert.deepEqual(clearCodeQuestion(mia), {
    title: 'clear code', confirm: 'clear code', danger: true,
    lines: ["Mia's account opens without a code on a shared device until Mia sets a new one."],
  });
  assert.deepEqual(removeSecondFactorQuestion(mia), {
    title: 'remove second factor', confirm: 'remove second factor', danger: true,
    lines: ['Mia signs in with the password alone until Mia adds a second factor again.'],
  });
  assert.equal(secondFactorStays(mia), null);
  assert.equal(secondFactorStays(person({ role: 'admin' })), null, 'another admin’s can be');
  assert.equal(secondFactorStays(person({ role: 'admin', self: true })), 'own account');
  assert.equal(secondFactorStays(person({ managed: 'keycloak' })), 'administers the identity provider');
});

test('R.C4 portal-api’s refusal of an address is the field’s, in the chapter’s words, and no other refusal is', () => {
  const refused = (error: string, status: number) => Object.assign(new Error(JSON.stringify({ error, message: 'as portal-api words it' })), { status });
  assert.equal(addressRefusal(refused('address_taken', 409)), 'Another account already has this address.');
  assert.equal(addressRefusal(refused('address_invalid', 400)), 'This is not an e-mail address.');
  assert.equal(addressRefusal(refused('address_placeholder', 400)), 'This address is a placeholder: nothing is sent to it. Type another.');
  assert.equal(addressRefusal(refused('address_unsupported', 400)), 'Addresses with accented or non-Latin letters are not supported.');
  assert.equal(addressRefusal(refused('role_changed', 409)), null);
  assert.equal(addressRefusal(Object.assign(new Error('That username is taken: choose another.'), { status: 409 })), null);
});

test('R.C4 the account form sends the address only where it was changed, and a change of role none', () => {
  const mia = limited({ email: 'mia@example.org' });
  assert.equal(accountOf(mia).email, 'mia@example.org');
  assert.equal(accountOf(person()).email, '');
  assert.deepEqual(accountPatch(mia, { email: ' mia@example.org ' }), {}, 'typed back to what is kept');
  assert.deepEqual(accountPatch(person(), { email: '' }), {});
  assert.deepEqual(accountSave(mia, { email: 'mo@example.org' }, false, []), { email: 'mo@example.org' }, 'no role and no limit with it');
  assert.deepEqual(accountPatch(mia, { email: '' }), { email: '' }, 'an empty one removes it');
  assert.deepEqual(accountPatch(mia, { role: 'admin' }).email, undefined);
  assert.deepEqual(rightsPatch(mia, { maxRating: '6' }), { maxRating: 6 });
  assert.deepEqual(accountTrim(mia, { email: 'mia@example.org' }), {});
  assert.equal(accountUnsaved(mia, { email: '' }), true);
});

test('P.C3 a question names the action and the person, its lines are sentences, its button the action', () => {
  const mia = person({ invite: { status: 'pending', createdAt: inDays(-1), expiresAt: inDays(6) } });
  const off = switchOffQuestion(mia, false);
  assert.deepEqual([off.title, off.confirm, off.danger, off.name], ['switch Mia off?', 'switch off', true, 'Mia']);
  assert.deepEqual(off.lines, [
    'They cannot sign in any more; where they are signed in, the apps stop within five minutes.',
    'Their account, history and lists stay: switch them on again any time.',
    'Their open invite link stops working.',
  ]);
  assert.equal(switchOffQuestion(person(), false).lines.length, 2);
  const del = deleteQuestion(mia, true, false);
  assert.deepEqual([del.title, del.confirm, del.danger], ['delete Mia?', 'delete', true]);
  assert.ok(del.lines.includes('Their watch history, progress, lists and likes go with it.'));
  assert.ok(deleteQuestion(mia, false, false).lines.some((l) => l.includes('stay on the server')));
  const invite = inviteQuestion(mia, 7);
  assert.deepEqual([invite.title, invite.confirm, invite.danger], ['new invite link for Mia?', 'make link', undefined]);
  assert.ok(invite.lines.includes('The link you sent before stops working.'));
  for (const line of [...off.lines, ...del.lines, ...invite.lines]) assert.match(line, /^[A-Z].*\.$/, line);
  // The last admin is neither switched off nor deleted: the question says why.
  assert.equal(switchOffQuestion(mia, true).blocked, questionWords.lastAdmin('Mia'));
  assert.equal(deleteQuestion(mia, true, true).blocked, questionWords.lastAdmin('Mia'));
});

test('P.C3 the rights tab says how long a change takes, from the admin’s own token', () => {
  const token = (claims: unknown) => `h.${Buffer.from(JSON.stringify(claims)).toString('base64url')}.s`;
  assert.equal(tokenMinutes(token({ iat: 1000, exp: 1300 })), 5);
  assert.equal(tokenMinutes(token({ iat: 1000, exp: 1301 })), 6, 'rounded up');
  for (const none of [undefined, '', 'opaque', 'a.b.c', token({ exp: 1300 }), token({ iat: 1300, exp: 1000 })]) assert.equal(tokenMinutes(none), null, String(none));
  assert.equal(rightsWords.change(5), 'A change applies to what this account starts next, within 5 minutes. A title that is playing plays on; stop it under watching now.');
  assert.match(rightsWords.change(1), /within 1 minute\./);
  assert.doesNotMatch(rightsWords.change(null), /within/);
});

test('P.C3 a draft holds what differs from what is kept, and nothing else', () => {
  const mia = limited();
  // Touched and put back: gone. Libraries are a set.
  assert.deepEqual(accountTrim(mia, { displayName: 'Mia', role: 'user' }), {});
  assert.deepEqual(accountTrim(mia, { displayName: 'Mia ', role: 'admin' }), { displayName: 'Mia ', role: 'admin' }, 'a space being typed stays');
  assert.deepEqual(rightsTrim(mia, { libraries: ['shows', 'kids'], maxRating: '12', downloads: false, maxHeight: '1080', maxStreams: '2' }), {});
  assert.deepEqual(rightsTrim(mia, { libraries: ['kids'], maxRating: '6' }), { libraries: ['kids'], maxRating: '6' });
  // The role admin stays while it takes limits away: a change that stopped
  // part way is sent again.
  assert.deepEqual(accountTrim(person({ role: 'admin', maxRating: 12 }), { role: 'admin' }), { role: 'admin' });
  assert.deepEqual(accountTrim(person({ role: 'admin' }), { role: 'admin' }), {});
  // A form that is off holds nothing.
  assert.deepEqual(rightsTrim(person({ role: 'admin' }), { maxRating: '6' }), {});
  assert.deepEqual(accountTrim(person({ managed: 'keycloak' }), { displayName: 'Mo' }), {});

  // What was typed while a save was under way stays.
  assert.deepEqual(typedSince({ displayName: 'Mo', role: 'admin' as const }, { displayName: 'Mo', role: 'user' }), { role: 'admin' });
  assert.deepEqual(typedSince({ libraries: ['a', 'b'] }, { libraries: ['b', 'a'] }), {});

  // A page that comes back shows what was typed over values that still stand.
  const over = { displayName: 'Mia', maxRating: '12' };
  const draft = { displayName: 'Mia King', maxRating: '6' };
  assert.deepEqual(stillOver({ displayName: 'Mia Other', maxRating: '12' }, draft, over), { maxRating: '6' });
  assert.deepEqual(stillOver({ displayName: 'Mia', maxRating: '12' }, draft, over), draft);
});

test('P.C3 the form says unsaved changes while a value differs from what is kept', () => {
  const mia = limited();
  assert.equal(accountUnsaved(mia, {}), false);
  assert.equal(accountUnsaved(mia, { displayName: 'Mia ' }), false);
  assert.equal(accountUnsaved(mia, { displayName: 'Mo' }), true);
  assert.equal(rightsUnsaved(mia, {}), false);
  assert.equal(rightsUnsaved(mia, { maxRating: '6' }), true);
  assert.equal(rightsUnsaved(mia, { maxRating: 'six' }), true, 'typed, and not kept');
});

test('P.C3 a view is listed only once it has a page: people, and not yet watching now', () => {
  assert.deepEqual(consoleViews.map((v) => [v.name, v.path]), [['people', '/people']]);
});

test('P.C3 a refused request reads in portal-api’s sentence, one with no answer by its cause', () => {
  assert.equal(errorText(Object.assign(new Error('That username is taken: choose another.'), { status: 409 })), 'That username is taken: choose another.');
  assert.equal(errorText(new TypeError('Failed to fetch')), "Can't reach the server.");
  assert.equal(errorText(Object.assign(new Error('{"error":"not-an-address","message":"That is not an address."}'), { status: 400 })), 'That is not an address.');
  // A portal-api from before a field the page sends refuses the body in its
  // decoder's words, which say nothing to an admin.
  assert.equal(errorText(Object.assign(new Error('invalid json: json: unknown field "ifRole"'), { status: 400 })), "The server didn't accept the request. Check for an app update.");
});

test('the link to share is portal-api’s, else this origin’s, and says until when', () => {
  assert.equal(inviteUrl({ url: 'https://media.example.org/portal/invite/t', path: '/portal/invite/t' }, 'https://x.example'), 'https://media.example.org/portal/invite/t');
  assert.equal(inviteUrl({ url: '', path: '/portal/invite/t' }, 'https://x.example'), 'https://x.example/portal/invite/t');
  assert.match(expiryText(inDays(7), now), /^Works once, for 7 days, until .+\. It is shown only now; a new one replaces it\.$/);
});

test('the invite page checks a password as the realm’s policy does', () => {
  const policy: PasswordPolicy = { minLength: 8, notUsername: true, notEmail: true, hints: ['At least 8 characters.', 'Not your username.'] };
  assert.equal(passwordProblem('', '', policy, 'mia'), 'Choose a password.');
  assert.equal(passwordProblem('short', 'short', policy, 'mia'), 'At least 8 characters.');
  assert.equal(passwordProblem('miamiamia', 'miamiamia', policy, 'MiaMiaMia'), 'Not your username.');
  assert.equal(passwordProblem('sternschnuppe', 'sternschnupe', policy, 'mia'), 'The two passwords differ.');
  assert.equal(passwordProblem('sternschnuppe', 'sternschnuppe', policy, 'mia'), null);
  const strict: PasswordPolicy = { minLength: 10, digits: 2, upperCase: 1, specialChars: 1, hints: [] };
  assert.equal(passwordProblem('Sternschnuppe', 'Sternschnuppe', strict, 'mia'), 'At least 2 digits.');
  assert.equal(passwordProblem('sternschnuppe42!', 'sternschnuppe42!', strict, 'mia'), 'At least 1 capital letter.');
  assert.equal(passwordProblem('Sternschnuppe42', 'Sternschnuppe42', strict, 'mia'), 'At least 1 symbol.');
  assert.equal(passwordProblem('Sternschnuppe42!', 'Sternschnuppe42!', strict, 'mia'), null);
});

test('the invite page is found by its path, which needs no sign-in', () => {
  const token = 'A'.repeat(43);
  assert.equal(tokenOfPath(`/invite/${token}`), token);
  assert.equal(tokenOfPath(`/invite/${token}/`), token);
  for (const bad of ['/invite/', '/invite/short', `/invite/${token}x`, `/people/${token}`, '/invite/' + 'A'.repeat(42) + '!']) {
    assert.equal(tokenOfPath(bad), null, bad);
  }
  assert.equal(isInvitePath(`/invite/${token}`), true);
  assert.equal(isInvitePath('/invite/garbage'), true, 'a broken link still shows the invite page, which says so');
  assert.equal(isInvitePath('/'), false);
  assert.equal(isInvitePath('/inviter'), false);
});

test('the setup step says where people get their accounts', () => {
  assert.match(peopleStepText({ state: 'info', mode: 'bundled' }), /People page/);
  assert.match(peopleStepText({ state: 'info', mode: 'external' }), /identity provider/);
  assert.equal(peopleStepText({ state: 'info', mode: 'unavailable', note: 'It needs Secret x.' }), 'It needs Secret x.');
  assert.match(peopleStepText({ state: 'info' }), /Keycloak's admin console/, 'an older portal-api names no mode');
});
