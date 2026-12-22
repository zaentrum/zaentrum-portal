// node --test: the backups page's reading (R.C15): the summary, the warnings,
// the table, the restore's dialog, the last restore and how a restore is
// followed while the platform is away. Excluded from the app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  CRON,
  backupOutcome,
  backupsWords,
  dateText,
  everyOf,
  firstRunText,
  followed,
  unanswered,
  lastRestoreOf,
  madeText,
  mayHaveRestored,
  mayRestore,
  problemOf,
  restoreDialogOf,
  restoreRuns,
  restoreToFollow,
  scheduleHintOf,
  scheduleText,
  sentence,
  setDateText,
  setsOf,
  settingsFormOf,
  settingsPatch,
  sizeText,
  summaryOf,
  underDate,
  warningsOf,
  type BackupSet,
  type BackupsDoc,
  type Restore,
} from './backups.ts';

const NEW = '2026-11-15T00-00-05Z';
const OLD = '2026-11-14T00-00-05Z';

const set = (over: Partial<BackupSet> = {}): BackupSet => ({
  name: NEW,
  madeAt: '2026-11-15T00:00:05Z',
  bytes: 1_200_000_000,
  version: 'v0.6.0',
  whole: true,
  own: true,
  restorable: 'yes',
  ...over,
});

const doc = (over: Partial<BackupsDoc> = {}): BackupsDoc => ({
  available: true,
  platform: 'media.example.org',
  version: 'v0.6.0',
  enabled: true,
  noVolume: false,
  restoreAsked: '',
  schedule: '@daily',
  retention: 7,
  claim: { name: 'backups', sizeBytes: 20_000_000_000, freeBytes: 15_500_000_000, withDatabases: false, request: '' },
  state: 'ok',
  last: { name: NEW, at: '2026-11-15T00:00:40Z', bytes: 1_200_000_000 },
  failure: null,
  backups: [set()],
  restore: null,
  request: '',
  ...over,
});

// The date as this machine's time zone writes it.
const at = (iso: string) => dateText(iso);

test('the summary names the schedule that runs, and apart the one that waits', () => {
  const labels = (d: BackupsDoc) => summaryOf(d).map((f) => f.label);
  const value = (d: BackupsDoc, label: string) => summaryOf(d).find((f) => f.label === label)?.value;
  const said = 'spec.backup.timeZone "Mars/Olympus" is not a name of the time zone database';
  const waits = doc({ schedule: '30 2 * * *', runningSchedule: '0 3 * * *', timeZone: 'Europe/Zurich', nextRun: '2026-11-16T02:00:00Z', timeZoneRefused: said });
  assert.deepEqual(labels(waits), ['last backup', 'where', 'schedule', 'next backup', 'kept', 'waiting schedule', 'time zone']);
  assert.equal(value(waits, 'schedule'), '0 3 * * *, Europe/Zurich');
  // Nothing says which zone it will be read in.
  assert.equal(value(waits, 'waiting schedule'), '30 2 * * *');

  const unzoned = doc({ schedule: '@daily', runningSchedule: '0 */6 * * *', timeZoneRefused: said });
  assert.equal(value(unzoned, 'schedule'), 'every 6 hours');
  assert.equal(value(unzoned, 'waiting schedule'), 'every day at 00:00');
  const own = doc({ schedule: 'CRON_TZ=Asia/Tokyo 30 2 * * *', runningSchedule: '@daily' });
  assert.equal(value(own, 'schedule'), "every day at 00:00, the cluster's time");
  assert.equal(value(own, 'waiting schedule'), '30 2 * * *, Asia/Tokyo');

  // The one asked for runs, or the operator names none: nothing waits.
  for (const runningSchedule of [undefined, '', '30 2 * * *']) {
    const d = doc({ schedule: '30 2 * * *', runningSchedule });
    assert.deepEqual(labels(d), ['last backup', 'where', 'schedule', 'kept'], String(runningSchedule));
    assert.equal(value(d, 'schedule'), "30 2 * * *, the cluster's time");
  }
});

test('the first backup runs when the schedule that runs says', () => {
  const d = doc({ state: 'none-yet', last: null, backups: [], schedule: '30 2 * * *', runningSchedule: '0 3 * * *' });
  assert.equal(firstRunText(d), "The first backup runs at 03:00, the cluster's time.");
});

test('a date is written as the chapter writes dates, in the browser’s time zone', () => {
  const d = new Date(2026, 10, 15, 0, 0);
  assert.equal(dateText(d.toISOString()), '15 November 2026, 00:00');
  assert.equal(dateText(new Date(2027, 0, 3, 14, 7).toISOString()), '3 January 2027, 14:07');
  assert.equal(dateText('not a time'), 'not a time');
  assert.equal(setDateText('2026-11-15T00-00-05Z'), at('2026-11-15T00:00:05Z'));
  assert.equal(setDateText('something'), 'something');
  assert.equal(madeText(set({ madeAt: null })), at('2026-11-15T00:00:05Z'));
});

test('a size is written as the storage page writes it', () => {
  assert.equal(sizeText(0), '0 MB');
  assert.equal(sizeText(312_400_000), '312 MB');
  assert.equal(sizeText(999_600_000), '1 GB');
  assert.equal(sizeText(1_250_000_000), '1.3 GB');
  assert.equal(sizeText(20_000_000_000), '20 GB');
  assert.equal(sizeText(1_500_000_000_000), '1.5 TB');
});

test('the schedule in the chapter’s words, a time of day and a cron schedule with the cluster’s time', () => {
  // The dates are in the browser's zone and nothing says the cluster's: its
  // midnight is named as the cluster's.
  for (const s of ['@daily', '@midnight', '0 0 * * *']) assert.equal(scheduleText(s), "every day at 00:00, the cluster's time", s);
  assert.equal(scheduleText(CRON.twelve), 'every 12 hours');
  assert.equal(scheduleText(CRON.six), 'every 6 hours');
  assert.equal(scheduleText(CRON.weekly), 'every week');
  assert.equal(scheduleText('15 3 * * *'), "15 3 * * *, the cluster's time");
  assert.equal(everyOf('15 3 * * *'), 'other');
  assert.equal(everyOf('toString'), 'other');
});

test('the summary: last backup, where, schedule and kept', () => {
  assert.deepEqual(summaryOf(doc()), [
    { label: 'last backup', value: `${at('2026-11-15T00:00:40Z')} · 1.2 GB` },
    { label: 'where', value: 'claim backups · 20 GB, 15.5 GB free' },
    { label: 'schedule', value: "every day at 00:00, the cluster's time" },
    { label: 'kept', value: 'the newest 7' },
  ]);
  const value = (d: BackupsDoc, i = 0) => summaryOf(d)[i].value;
  assert.equal(value(doc({ state: 'running' })), 'a backup runs');
  assert.equal(value(doc({ last: null, state: 'none-yet' })), 'none yet');
  // What is not measured is left out.
  assert.equal(value(doc({ last: { name: NEW, at: '2026-11-15T00:00:40Z', bytes: null } })), at('2026-11-15T00:00:40Z'));
  assert.equal(value(doc({ claim: { ...doc().claim, sizeBytes: null, freeBytes: null } }), 1), 'claim backups');
});

test('the warnings, in the chapter’s words', () => {
  const now = Date.parse('2026-11-19T01:00:00Z');
  assert.deepEqual(warningsOf(doc(), now), []);

  assert.deepEqual(warningsOf(doc({ state: 'failed', failure: { at: '2026-11-16T00:01:00Z', reason: 'no space left on device' } }), now), [
    { state: 'error', text: `The last backup failed: no space left on device. The newest good one is from ${at('2026-11-15T00:00:40Z')}.` },
  ]);
  // No good one: the second sentence has nothing to name.
  assert.equal(
    warningsOf(doc({ state: 'failed', last: null, failure: { at: '2026-11-16T00:01:00Z', reason: 'DeadlineExceeded.' } }), now)[0].text,
    'The last backup failed: DeadlineExceeded.',
  );
  assert.equal(warningsOf(doc({ state: 'old' }), now)[0].text, `No backup for 4 days. The newest is from ${at('2026-11-15T00:00:40Z')}.`);
  assert.match(warningsOf(doc({ state: 'old' }), Date.parse('2026-11-16T02:00:00Z'))[0].text, /^No backup for 1 day\. /);

  assert.deepEqual(warningsOf(doc({ claim: { ...doc().claim, withDatabases: true } }), now), [
    { state: 'warning', text: 'The backups are on the same disk as the databases: a dead disk takes both. Keep them on other storage.', action: 'how' },
  ]);
  assert.deepEqual(warningsOf(doc({ enabled: false, state: 'off' }), now), [
    { state: 'information', text: 'Backups are off. No new backup is made.', action: 'turnOn' },
  ]);
  // Off while a backup still runs: the state says running, the banner stays.
  assert.equal(warningsOf(doc({ enabled: false, state: 'running' }), now)[0].action, 'turnOn');
  // Waiting for the databases' volume is not being switched off.
  assert.deepEqual(warningsOf(doc({ enabled: false, noVolume: true, state: 'off' }), now), [
    { state: 'information', text: 'The databases are not on a volume of their own yet. Backups start once they are.' },
  ]);
});

test('when the first backup runs, where the schedule names a time of day', () => {
  const none = (schedule: string) => firstRunText(doc({ state: 'none-yet', last: null, backups: [], schedule }));
  for (const s of ['@daily', '@midnight', '0 0 * * *']) assert.equal(none(s), "The first backup runs at 00:00, the cluster's time.", s);
  assert.equal(none('5 3 * * *'), "The first backup runs at 03:05, the cluster's time.");
  assert.equal(none('45 23 * * *'), "The first backup runs at 23:45, the cluster's time.");
  // Every few hours, every week and every other schedule name no one time: it
  // depends on what time it is in the cluster, which nothing says.
  for (const s of [CRON.twelve, CRON.six, CRON.weekly, '0 3 * * 1', '*/15 * * * *', '0 3 1 * *', '60 3 * * *', '0 24 * * *', 'toString']) {
    assert.equal(none(s), '', s);
  }
  // Only while none has run yet.
  for (const state of ['ok', 'failed', 'old', 'off', 'running'] as const) assert.equal(firstRunText(doc({ state, last: null })), '', state);
});

test('a restore to follow: one that runs, else one asked for and not yet taken up', () => {
  assert.equal(restoreToFollow(doc()), '');
  assert.equal(restoreToFollow(doc({ restoreAsked: `${OLD}#new` })), `${OLD}#new`);
  assert.equal(restoreToFollow(doc({ restore: restore({ request: `${OLD}#1`, result: 'Succeeded' }), restoreAsked: `${OLD}#2` })), `${OLD}#2`);
  for (const result of ['Stopping', 'Running']) assert.equal(restoreToFollow(doc({ restore: restore({ request: `${OLD}#1`, result }) })), `${OLD}#1`, result);
  assert.equal(restoreToFollow(doc({ restore: restore({ request: `${OLD}#1`, result: 'Failed' }) })), '');
  // An older server's answer has neither field.
  const older = doc();
  delete (older as Partial<BackupsDoc>).restoreAsked;
  assert.equal(restoreToFollow(older), '');
});

test('the table: newest first, and under a date what the set says of itself', () => {
  const sets = [set({ name: OLD }), set()];
  assert.deepEqual(setsOf(doc({ backups: sets })).map((s) => s.name), [NEW, OLD]);
  assert.deepEqual(underDate(set()), []);
  assert.deepEqual(underDate(set({ own: false })), ['from another platform']);
  assert.deepEqual(underDate(set({ own: null, version: '', restorable: 'not-comparable' })), ['version unknown']);
  assert.deepEqual(underDate(set({ version: 'latest', restorable: 'not-comparable' })), ['made by latest']);
  assert.deepEqual(underDate(set({ own: false, version: 'v0.7.0', restorable: 'newer' })), ['from another platform']);
});

test('the restore’s dialog says what happens, by the set', () => {
  const d = restoreDialogOf(set(), 'v0.6.0');
  assert.equal(d.title, `restore from ${at('2026-11-15T00:00:05Z')}?`);
  assert.deepEqual(d.lines, [
    'The platform goes down for a few minutes.',
    "Its databases are set back to this backup: the accounts, the watch history, the lists, the catalog and the portal's settings as they were then. Everything written since is lost.",
    "The library's files are not set back.",
    'Whoever signed in after this backup was made signs in again.',
  ]);
  assert.equal(d.blocked, null);
  assert.equal(d.anyVersion, null);
  assert.equal(
    restoreDialogOf(set({ own: false }), 'v0.6.0').lines.at(-1),
    'This backup is from another platform. Afterwards, sign in with an account of that platform.',
  );
  assert.equal(restoreDialogOf(set({ version: '', restorable: 'not-comparable' }), 'v0.6.0').anyVersion, 'Restore although its version is unknown.');
  assert.equal(
    restoreDialogOf(set({ version: 'latest', restorable: 'not-comparable' }), 'v0.6.0').anyVersion,
    "Restore although its version, latest, cannot be compared with this platform's.",
  );
  assert.equal(
    restoreDialogOf(set({ version: 'v0.7.0', restorable: 'newer' }), 'v0.6.0').blocked,
    'This backup was made by v0.7.0, which is newer than this platform (v0.6.0). Update the platform first.',
  );
});

test('restore is off until the name matches to the letter', () => {
  const platform = 'media.example.org';
  const plain = restoreDialogOf(set(), 'v0.6.0');
  assert.equal(mayRestore(plain, platform, platform, false), true);
  for (const typed of ['', 'media.example.or', 'MEDIA.example.org', ' media.example.org', 'media.example.org ']) {
    assert.equal(mayRestore(plain, platform, typed, false), false, JSON.stringify(typed));
  }
  const unknown = restoreDialogOf(set({ version: '', restorable: 'not-comparable' }), 'v0.6.0');
  assert.equal(mayRestore(unknown, platform, platform, false), false);
  assert.equal(mayRestore(unknown, platform, platform, true), true);
  const newer = restoreDialogOf(set({ version: 'v0.7.0', restorable: 'newer' }), 'v0.6.0');
  assert.equal(mayRestore(newer, platform, platform, true), false);
});

const restore = (over: Partial<Restore> = {}): Restore => ({
  request: `${OLD}#abc`,
  result: 'Succeeded',
  finishedAt: '2026-11-15T10:04:00Z',
  ...over,
});

test('the last restore, in the chapter’s words', () => {
  const from = at('2026-11-14T00:00:05Z');
  assert.deepEqual(lastRestoreOf(doc()), { text: 'none' });
  assert.equal(lastRestoreOf(doc({ restore: restore() })).text, `Restored from ${from}, on ${at('2026-11-15T10:04:00Z')}.`);

  const refused = (reason: string, backups: BackupSet[] = [set({ name: OLD, version: 'v0.7.0' })]) =>
    lastRestoreOf(doc({ backups, restore: restore({ result: 'Refused', reason, message: 'refused: …; nothing was changed' }) }));
  const cases: [string, string][] = [
    ['NewerVersion', 'It was made by v0.7.0, which is newer than this platform (v0.6.0).'],
    ['VersionNotComparable', "Its version cannot be compared with this platform's."],
    ['NoClaim', "There is no backups' claim to restore from."],
    ['NotOnClaim', "The backups' claim does not hold it."],
    ['ClaimUnreadable', "The backups' claim could not be read."],
    ['Refused', "It did not pass the restore's check."],
  ];
  for (const [reason, text] of cases) {
    assert.deepEqual(refused(reason), {
      text: `The restore from ${from} was refused: ${text} Nothing was changed.`,
      detail: 'refused: …; nothing was changed',
      failed: true,
    });
  }
  // A reason that cannot be told is left out, not guessed.
  assert.equal(refused('NewerVersion', []).text, `The restore from ${from} was refused: Nothing was changed.`);
  assert.equal(refused('').text, `The restore from ${from} was refused: Nothing was changed.`);
  // A restore that runs is the restoring page's, not the last one.
  for (const result of ['Stopping', 'Running']) {
    assert.equal(restoreRuns(restore({ result })), true);
    assert.equal(lastRestoreOf(doc({ restore: restore({ result }) })).text, 'none');
  }
  assert.equal(restoreRuns(restore()), false);
  assert.equal(restoreRuns(null), false);
});

test('a failed restore shows the operator’s message whole', () => {
  const message =
    'zaentrum-restore-x1 failed: the databases are restored from 2026-11-14T00-00-05Z, the identity provider is not in step with this install: ' +
    'the realm master of the set holds an account admin that is not marked as the provider\'s own admin, and it was left as it is: name another username in Secret zaentrum-keycloak-admin. ' +
    'A second sentence stays too';
  const last = lastRestoreOf(doc({ restore: restore({ result: 'Failed', message }) }));
  assert.equal(last.text, `The restore from ${at('2026-11-14T00:00:05Z')} failed: ${message}. Restore again.`);
  assert.equal(sentence('done.'), 'done.');
  assert.equal(sentence('  '), '');
});

const REQUEST = `${OLD}#new`;

test('a restore is followed while the platform is away', () => {
  const answer = (result?: string, request = REQUEST) => ({
    doc: doc({ restore: result ? restore({ request, result }) : null, restoreAsked: result && request === REQUEST ? '' : REQUEST }),
  });
  // Not taken yet: the status still says the last one, or none.
  assert.equal(followed(REQUEST, answer()), 'restoring');
  assert.equal(followed(REQUEST, answer('Succeeded', `${OLD}#earlier`)), 'restoring');
  assert.equal(followed(REQUEST, answer('Stopping')), 'restoring');
  assert.equal(followed(REQUEST, answer('Running')), 'restoring');
  // Nothing answers, or something that is not portal-api's answer.
  assert.equal(followed(REQUEST, { error: new TypeError('Failed to fetch') }), 'restoring');
  for (const status of [404, 500, 502, 503, 504]) assert.equal(followed(REQUEST, { error: { status } }), 'restoring', String(status));
  assert.equal(followed(REQUEST, { error: new DOMException('timed out', 'TimeoutError') }), 'restoring');
  assert.equal(followed(REQUEST, { doc: { available: false, reason: 'no-operator' } }), 'restoring');
  // portal-api answers again.
  assert.equal(followed(REQUEST, answer('Succeeded')), 'ended');
  assert.equal(followed(REQUEST, answer('Failed')), 'ended');
  // A sign-in not taken says neither: a token that ran out is answered so too.
  assert.equal(followed(REQUEST, { error: { status: 401 } }), 'unsigned');
  assert.equal(followed(REQUEST, { error: { status: 403 } }), 'unsigned');
  assert.equal(followed(REQUEST, { error: { status: 401 } }, true), 'unsigned');
  // And it is an answer: the platform is not away.
  for (const status of [401, 403]) assert.equal(unanswered({ error: { status } }), false, String(status));
  for (const error of [new TypeError('Failed to fetch'), { status: 503 }]) assert.equal(unanswered({ error }), true);
  assert.equal(unanswered({ doc: { available: false, reason: 'no-operator' } }), true);
  assert.equal(unanswered(answer('Running')), false);
  // Refused before anything stopped: nothing changed, the sign-in stands.
  assert.equal(followed(REQUEST, answer('Refused')), 'refused');
});

test('an answer that is none is read as still restoring', () => {
  for (const none of [undefined, null]) {
    assert.equal(followed(REQUEST, { doc: none as unknown as BackupsDoc }), 'restoring', String(none));
    assert.equal(followed(REQUEST, { doc: none as unknown as BackupsDoc }, true), 'restoring', String(none));
  }
});

test('a restore that neither waits nor runs is over: ended where the platform was away, else the page', () => {
  const other = (result: string, restoreAsked = '') => ({ doc: doc({ restore: restore({ request: `${OLD}#other`, result }), restoreAsked }) });
  // Nothing waits, or another request does; the status has another restore, or none.
  const gone = [
    ...['Succeeded', 'Failed', 'Refused'].flatMap((result) => [other(result), other(result, `${OLD}#next`)]),
    { doc: doc() },
    { doc: doc({ restoreAsked: `${OLD}#next` }) },
  ];
  for (const [i, answer] of gone.entries()) {
    assert.equal(followed(REQUEST, answer, true), 'ended', String(i));
    assert.equal(followed(REQUEST, answer), 'left', String(i));
  }
  // While this one still waits to be taken up, and while another runs, it is followed.
  for (const result of ['Succeeded', 'Failed', 'Refused']) assert.equal(followed(REQUEST, other(result, REQUEST), true), 'restoring', result);
  for (const result of ['Stopping', 'Running']) assert.equal(followed(REQUEST, other(result), true), 'restoring', result);
  // An answer that is not the platform's document ends nothing.
  assert.equal(followed(REQUEST, { doc: { available: false, reason: 'no-operator' } }, true), 'restoring');
});

test('an older portal-api does not say what waits: another restore that ended while it was away ends this one', () => {
  const older = (result?: string) => {
    const next = doc({ restore: result ? restore({ request: `${OLD}#other`, result }) : null });
    delete (next as Partial<BackupsDoc>).restoreAsked;
    return { doc: next };
  };
  for (const result of ['Succeeded', 'Failed', 'Refused']) {
    assert.equal(followed(REQUEST, older(result), true), 'ended', result);
    assert.equal(followed(REQUEST, older(result)), 'restoring', result);
  }
  for (const result of ['Stopping', 'Running', undefined]) assert.equal(followed(REQUEST, older(result), true), 'restoring', result);
});

test('only a refusal by name says that no restore was asked for', () => {
  const refused = (error: string) => Object.assign(new Error(JSON.stringify({ error, message: 'A sentence.' })), { status: 409 });
  for (const error of ['restore_running', 'restore_name_mismatch', 'backups_write_refused', 'platform_read_forbidden']) {
    assert.equal(mayHaveRestored(refused(error)), false, error);
  }
  // The answer was lost, something between answered, or portal-api says the
  // cluster may have taken it.
  assert.equal(mayHaveRestored(new TypeError('Failed to fetch')), true);
  assert.equal(mayHaveRestored(new DOMException('timed out', 'TimeoutError')), true);
  assert.equal(mayHaveRestored(Object.assign(new Error('<html>bad gateway</html>'), { status: 502 })), true);
  assert.equal(mayHaveRestored(Object.assign(new Error('portal-api 502'), { status: 502 })), true);
  assert.equal(mayHaveRestored(new SyntaxError('Unexpected token')), true);
  assert.equal(mayHaveRestored(refused('cluster_unexpected_answer')), true);
  assert.equal(backupsWords.details, 'details');
});

test('a backup now is said to be made only when a new one is there', () => {
  assert.deepEqual(backupOutcome(doc({ request: '' }), 'r1', OLD), { done: false });
  assert.deepEqual(backupOutcome(doc({ request: 'r1' }), 'r1', OLD), { done: true, made: 'A backup was made: 1.2 GB.' });
  assert.deepEqual(backupOutcome(doc({ request: 'r1', state: 'failed', failure: { at: '', reason: 'no space left' } }), 'r1', OLD), {
    done: true,
    failed: 'The backup failed: no space left',
  });
  // The size is waited for; an answer without a new backup says nothing.
  assert.deepEqual(backupOutcome(doc({ request: 'r1', last: { name: NEW, at: '', bytes: null } }), 'r1', OLD), { done: false });
  assert.deepEqual(backupOutcome(doc({ request: 'r1' }), 'r1', NEW), { done: true });
  assert.deepEqual(backupOutcome(doc({ request: 'r1', last: null }), 'r1', ''), { done: true });
});

test('the settings’ dialog sends what was changed, and nothing else', () => {
  const base = settingsFormOf(doc());
  assert.deepEqual(base, { enabled: true, every: 'daily', schedule: '@daily', keep: '7', claim: '' });
  assert.deepEqual(settingsPatch(base, base), {});
  assert.deepEqual(settingsPatch(base, { ...base, enabled: false }), { enabled: false });
  assert.deepEqual(settingsPatch(base, { ...base, every: 'six' }), { schedule: '0 */6 * * *' });
  assert.deepEqual(settingsPatch(base, { ...base, every: 'other', schedule: ' 15 3 * * * ' }), { schedule: '15 3 * * *' });
  assert.deepEqual(settingsPatch(base, { ...base, keep: '14' }), { retention: 14 });
  assert.deepEqual(settingsPatch(base, { ...base, keep: 'many' }), { retention: 'many' });
  assert.deepEqual(settingsPatch(base, { ...base, claim: 'old-sets' }), { claimName: 'old-sets' });
  // Another claim, and back to the platform's own.
  const named = settingsFormOf(doc({ claim: { ...doc().claim, name: 'old-sets' } }));
  assert.equal(named.claim, 'old-sets');
  assert.deepEqual(settingsPatch(named, { ...named, claim: '' }), { claimName: '' });
  // A cron schedule of its own stays unless it is edited.
  const cron = settingsFormOf(doc({ schedule: '15 3 * * *' }));
  assert.deepEqual(settingsPatch(cron, cron), {});
});

const ZURICH = 'Europe/Zurich';

test('with a time zone the schedule names it, without one the time stays the cluster’s', () => {
  for (const s of ['@daily', '@midnight', '0 0 * * *']) assert.equal(scheduleText(s, ZURICH), 'every day at 00:00, Europe/Zurich', s);
  assert.equal(scheduleText('15 3 * * *', ZURICH), '15 3 * * *, Europe/Zurich');
  assert.equal(scheduleText(CRON.weekly, ZURICH), 'every week');
  // An older portal-api says no zone at all.
  assert.equal(scheduleText('15 3 * * *', undefined), "15 3 * * *, the cluster's time");
  assert.equal(scheduleText('15 3 * * *', ''), "15 3 * * *, the cluster's time");

  const none = (schedule: string) => firstRunText(doc({ state: 'none-yet', last: null, backups: [], schedule, timeZone: ZURICH }));
  assert.equal(none('@daily'), 'The first backup runs at 00:00, Europe/Zurich.');
  assert.equal(none('5 3 * * *'), 'The first backup runs at 03:05, Europe/Zurich.');
  assert.equal(none(CRON.weekly), '');

  assert.equal(scheduleHintOf(doc({ timeZone: ZURICH })), 'A cron schedule, in Europe/Zurich.');
  assert.equal(scheduleHintOf(doc()), "A cron schedule, in the cluster's time zone.");
  assert.equal(scheduleHintOf(doc({ timeZone: '' })), "A cron schedule, in the cluster's time zone.");
});

test('a schedule that names its own zone is read in that one, an interval in none', () => {
  for (const zone of [undefined, ZURICH]) {
    assert.equal(scheduleText('CRON_TZ=Asia/Tokyo 30 2 * * *', zone), '30 2 * * *, Asia/Tokyo');
    assert.equal(scheduleText('TZ=UTC @daily', zone), 'every day at 00:00, UTC');
    assert.equal(scheduleText('TZ=UTC 0 */6 * * *', zone), 'every 6 hours');
    assert.equal(scheduleText('@every 5h', zone), '@every 5h');
    assert.equal(scheduleText('@every 90m', zone), '@every 90m');
    assert.equal(scheduleText('@every 12h', zone), 'every 12 hours');
    assert.equal(scheduleText('CRON_TZ=UTC @every 5h', zone), '@every 5h');
  }
  const none = (schedule: string) => firstRunText(doc({ state: 'none-yet', last: null, backups: [], schedule }));
  assert.equal(none('CRON_TZ=Asia/Tokyo 30 2 * * *'), 'The first backup runs at 02:30, Asia/Tokyo.');
  assert.equal(none('TZ=UTC @daily'), 'The first backup runs at 00:00, UTC.');
  assert.equal(none('@every 5h'), '');
});

test('the summary has the next backup, in the browser’s time zone, and a refused time zone', () => {
  const labels = (d: BackupsDoc) => summaryOf(d).map((f) => f.label);
  const zoned = doc({ timeZone: ZURICH, nextRun: '2026-11-15T23:00:00Z', timeZoneRefused: '' });
  assert.deepEqual(labels(zoned), ['last backup', 'where', 'schedule', 'next backup', 'kept']);
  assert.deepEqual(summaryOf(zoned)[3], { label: 'next backup', value: at('2026-11-15T23:00:00Z') });
  assert.equal(summaryOf(zoned)[2].value, 'every day at 00:00, Europe/Zurich');

  // Where the resource says none, nothing is shown: an older operator.
  for (const d of [doc(), doc({ timeZone: '', nextRun: null, timeZoneRefused: '' })]) {
    assert.deepEqual(labels(d), ['last backup', 'where', 'schedule', 'kept']);
  }

  const said = 'spec.backup.timeZone "Mars/Olympus" is not a name of the time zone database; the schedule is applied without a zone';
  const refused = summaryOf(doc({ timeZone: '', nextRun: null, timeZoneRefused: said }));
  assert.deepEqual(refused.map((f) => f.label), ['last backup', 'where', 'schedule', 'kept', 'time zone']);
  // The operator's own words stand under details, never as the value.
  assert.deepEqual(refused[4], { label: 'time zone', value: 'refused', detail: said });
  assert.equal(refused[2].value, "every day at 00:00, the cluster's time");

  // A refusal over a zone that stays: the time is still the one that runs.
  const stays = summaryOf(doc({ timeZone: ZURICH, nextRun: '2026-11-15T23:00:00Z', timeZoneRefused: said }));
  assert.equal(stays[2].value, 'every day at 00:00, Europe/Zurich');
  assert.deepEqual(stays.map((f) => f.label), ['last backup', 'where', 'schedule', 'next backup', 'kept', 'time zone']);
});

test('where the summary says when the next backup is, the first run isn’t said a second time', () => {
  const none = (nextRun: string | null | undefined) => doc({ state: 'none-yet', last: null, backups: [], schedule: '@daily', timeZone: ZURICH, nextRun });
  const due = none('2026-11-15T23:00:00Z');
  assert.ok(summaryOf(due).some((f) => f.label === 'next backup'));
  assert.equal(firstRunText(due), '');
  // Where it doesn't, an older operator, the sentence stands.
  for (const nextRun of [null, undefined, '']) {
    assert.equal(firstRunText(none(nextRun)), 'The first backup runs at 00:00, Europe/Zurich.', String(nextRun));
  }
});

test('the hint under a schedule that names its own zone names that one', () => {
  for (const timeZone of [undefined, '', ZURICH]) {
    for (const schedule of ['CRON_TZ=Asia/Tokyo 30 2 * * *', 'TZ=Asia/Tokyo 30 2 * * *']) {
      assert.equal(scheduleHintOf(doc({ schedule, timeZone })), 'A cron schedule, in Asia/Tokyo.', `${schedule} ${timeZone}`);
    }
  }
});

test('saving the settings never sends a time zone, and keeps a schedule that names one', () => {
  const zoned = settingsFormOf(doc({ timeZone: ZURICH, nextRun: '2026-11-15T23:00:00Z', schedule: '15 3 * * *' }));
  assert.deepEqual(settingsPatch(zoned, zoned), {});
  assert.deepEqual(settingsPatch(zoned, { ...zoned, every: 'daily' }), { schedule: '@daily' });
  assert.deepEqual(settingsPatch(zoned, { ...zoned, keep: '9' }), { retention: 9 });
  const own = settingsFormOf(doc({ schedule: 'CRON_TZ=Asia/Tokyo 0 0 * * *' }));
  assert.equal(own.every, 'other');
  assert.equal(own.schedule, 'CRON_TZ=Asia/Tokyo 0 0 * * *');
  assert.deepEqual(settingsPatch(own, own), {});
  assert.deepEqual(settingsPatch(own, { ...own, enabled: false }), { enabled: false });
});

test('a refusal is shown with its sentence, the cluster’s words apart, under its field', () => {
  const refusal = (error: string, message: string, detail?: string) =>
    Object.assign(new Error(JSON.stringify({ error, message, detail })), { status: 400 });
  assert.deepEqual(problemOf(refusal('backups_schedule_invalid', 'This is not a cron schedule.')), {
    message: 'This is not a cron schedule.',
    field: 'schedule',
  });
  assert.equal(problemOf(refusal('backups_retention_invalid', 'A number from 1 to 365.')).field, 'keep');
  assert.equal(problemOf(refusal('backups_claim_invalid', 'This is not a name a claim can have.')).field, 'claim');
  assert.deepEqual(problemOf(refusal('backups_write_refused', 'The cluster refused the change.', 'spec.backup: Invalid')), {
    message: 'The cluster refused the change.',
    detail: 'spec.backup: Invalid',
  });
  assert.deepEqual(problemOf(new TypeError('Failed to fetch')), { message: "Can't reach the server." });
  assert.deepEqual(problemOf(Object.assign(new Error('<html>'), { status: 503 })), {
    message: 'The server ran into a problem.',
    detail: 'HTTP 503 Service Unavailable',
  });
});
