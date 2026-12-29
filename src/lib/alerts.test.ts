// node --test (type stripping, Node >= 22.18): the alerts (R.C9) as the page
// and the bell read them.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  alertsShown,
  allRead,
  bellAlertsOf,
  bellTitle,
  changedAt,
  changedOf,
  opensOn,
  patchOf,
  refusedOf,
  savedDoc,
  seeAlert,
  seeAllAlerts,
  typedOver,
  watchedRows,
  type Alert,
  type AlertsDoc,
} from './alerts.ts';

const NOW = Date.parse('2026-12-22T12:00:00Z');
const DAY = 24 * 60 * 60_000;
const ago = (ms: number) => new Date(NOW - ms).toISOString();

const alert = (id: string, over: Partial<Alert> = {}): Alert => ({
  id,
  kind: 'part-not-ready',
  about: 'transcoder',
  title: 'A part is not ready: transcoder',
  text: 'transcoder has not been ready for more than 10 minutes. Open operator to see why.',
  link: '/portal/operator',
  startedAt: ago(DAY),
  endedAt: null,
  mail: { state: 'sent', message: 'sent to 1 address' },
  seen: false,
  ...over,
});

const doc = (over: Partial<AlertsDoc> = {}): AlertsDoc => ({
  available: true,
  alerts: [],
  unseen: 0,
  watched: [
    { kind: 'part-not-ready', setting: { value: 10, least: 1, most: 1440 }, now: { state: 'ready', message: 'all 17 parts are ready' } },
    { kind: 'volume-full', setting: { value: 90, least: 50, most: 99 }, now: { state: 'fullest', message: 'the fullest is at 62 %' } },
    { kind: 'certificate-ends', setting: { value: 14, least: 1, most: 90 }, now: { state: 'ends', message: 'ends on 1 March 2027' } },
    { kind: 'no-good-backup', setting: { value: 2, least: 1, most: 30 }, now: { state: 'no-backup', message: 'no backup yet' } },
    { kind: 'update-failed', setting: null, now: { state: 'runs', message: 'v1.4.0 runs' } },
  ],
  ...over,
});

const said = (d: AlertsDoc, typed = {}) =>
  watchedRows(d, typed).map((r) => [r.name, r.threshold ? `${r.threshold.before} ${r.threshold.value} ${r.threshold.after}` : r.when, r.now]);

test('R.C9 what is watched: each alert with its threshold in a sentence and what the status says now', () => {
  assert.deepEqual(said(doc()), [
    ['A part is not ready', 'for 10 minutes', 'all 17 parts are ready'],
    ['A volume is almost full', 'at 90 % full', 'the fullest is at 62 %'],
    ['The certificate ends soon', 'within 14 days', 'ends on 1 March 2027'],
    ['No good backup', 'for 2 days, or when the last one failed', 'no backup yet'],
    ['An update failed', 'when a rollout gives up, or the check after an update fails', 'v1.4.0 runs'],
  ]);
});

test('R.C9 one is a minute and a day, as it is typed', () => {
  const rows = said(doc(), { 'part-not-ready': '1', 'certificate-ends': '1', 'no-good-backup': '1' });
  assert.deepEqual([rows[0][1], rows[2][1], rows[3][1]], ['for 1 minute', 'within 1 day', 'for 1 day, or when the last one failed']);
});

test('R.C9 a status that can’t be read: no threshold, and now says it', () => {
  const unread = doc({ watched: doc().watched!.map((w) => ({ ...w, setting: null, now: { state: 'status-unreadable' } })) });
  assert.deepEqual(said(unread).map((r) => r.slice(1)), [
    ['', "couldn't load"],
    ['', "couldn't load"],
    ['', "couldn't load"],
    ['', "couldn't load"],
    ['when a rollout gives up, or the check after an update fails', "couldn't load"],
  ]);
});

test('R.C9 a save sends what was changed alone, under the operator’s names', () => {
  const typed = { 'part-not-ready': '30', 'volume-full': ' 90 ', 'certificate-ends': '21', 'no-good-backup': '3' };
  const changed = changedOf(doc(), typed);
  assert.deepEqual(Object.keys(changed), ['part-not-ready', 'certificate-ends', 'no-good-backup']);
  assert.deepEqual(patchOf(changed), { partNotReadyMinutes: 30, certificateDays: 21, backupAgeDays: 3 });
  assert.deepEqual(patchOf({ 'volume-full': '85' }), { volumeFullPercent: 85 });
  assert.deepEqual(savedDoc(doc(), changed).watched?.map((w) => w.setting?.value), [30, 90, 21, 3, undefined]);
});

test('R.C9 a threshold typed as it is set is no change, and one that can’t be read now keeps what was typed', () => {
  assert.deepEqual(typedOver(doc(), { 'part-not-ready': '30', 'volume-full': ' 90 ', 'no-good-backup': '' }), {
    'part-not-ready': '30',
    'no-good-backup': '',
  });
  const unread = doc({ watched: doc().watched!.map((w) => ({ ...w, setting: null, now: { state: 'status-unreadable' } })) } as Partial<AlertsDoc>);
  assert.deepEqual(typedOver(unread, { 'volume-full': '90' }), { 'volume-full': '90' });
});

test('R.C9 one of what is watched that can’t be read, or is in a state not known here, is not all read', () => {
  const withState = (state: string) => {
    const [first, ...others] = doc().watched!;
    return doc({ watched: [{ ...first, now: { state } }, ...others] });
  };
  // Every state portal-api says (server/internal/alerts).
  const states = ['watch.go', 'automations.go'].flatMap((file) => {
    const source = readFileSync(new URL(`../../server/internal/alerts/${file}`, import.meta.url), 'utf8');
    return [...source.matchAll(/^\tNow\w+ += "([a-z-]+)"$/gm)].map((m) => m[1]);
  });
  assert.equal(states.length, 18);
  assert.deepEqual(states.filter((state) => !allRead(withState(state))), ['unreadable', 'not-learned', 'status-unreadable']);
  assert.equal(allRead(withState('a-later-state')), false);
  assert.equal(allRead(doc()), true);
});

test('R.C39 with the sixth row read as well nothing is wrong, automations on or off', () => {
  // The sixth row as portal-api answers it, from its answer file.
  const answer = new URL('../../server/internal/api/testdata/automations/alert-automation.json', import.meta.url);
  const sixth = (JSON.parse(readFileSync(answer, 'utf8')) as { body: AlertsDoc }).body.watched![0];
  for (const now of [
    sixth.now,
    { state: 'automations-off', message: 'not watched: automations are off' },
  ]) {
    const six = doc({ watched: [...doc().watched!, { ...sixth, now }] });
    assert.equal(allRead(six), true, now.state);
    assert.deepEqual(said(six)[5], ['An automation stopped', 'run: failed · pause: by an automation', now.message]);
  }
});

test('R.C9 a threshold outside its range, or no whole number, is refused with the range', () => {
  const range = { 'volume-full': 'A number from 50 to 99.' };
  for (const value of ['49', '100', '', '80.5', '-60', '6e1', 'many']) assert.deepEqual(refusedOf(doc(), { 'volume-full': value }), range, value);
  for (const value of ['50', '99', ' 75 ']) assert.deepEqual(refusedOf(doc(), { 'volume-full': value }), {}, value);
});

test('R.C9 the filter opens on active where an alert is, and on the last 90 days otherwise', () => {
  const ended = alert('b', { endedAt: ago(DAY) });
  const some = doc({ alerts: [alert('a'), ended] });
  assert.equal(opensOn(some), 'active');
  assert.equal(opensOn(doc({ alerts: [ended] })), 'last90');
  assert.equal(opensOn({ available: false }), 'last90');
  assert.deepEqual(alertsShown(some, 'active').map((a) => a.id), ['a']);
  assert.deepEqual(alertsShown(some, 'last90').map((a) => a.id), ['a', 'b']);
});

test('R.C9 the bell has the active alerts and those that ended within 7 days', () => {
  const alerts = [
    alert('old-active', { startedAt: ago(60 * DAY) }),
    alert('just', { endedAt: ago(7 * DAY), seen: true }),
    alert('past', { endedAt: ago(7 * DAY + 1) }),
  ];
  const bell = bellAlertsOf(doc({ alerts, unseen: 1 }), NOW);
  assert.deepEqual(bell.alerts.map((a) => a.id), ['old-active', 'just']);
  assert.equal(bell.unseen, 1);
  assert.deepEqual(bellAlertsOf({ available: false }, NOW), { alerts: [], unseen: 0 });
});

test('R.C9 an ended alert says so in the bell, and its age is since it ended', () => {
  const active = alert('a');
  const ended = alert('b', { endedAt: ago(1000) });
  assert.equal(bellTitle(active), 'A part is not ready: transcoder');
  assert.equal(bellTitle(ended), 'Ended: A part is not ready: transcoder');
  assert.equal(changedAt(active), active.startedAt);
  assert.equal(changedAt(ended), ended.endedAt);
});

test('R.C9 an alert that is seen is counted off once', () => {
  const list = { alerts: [alert('a'), alert('b')], unseen: 2 };
  const one = seeAlert(list, 'a');
  assert.deepEqual([one.unseen, one.alerts.map((a) => a.seen)], [1, [true, false]]);
  assert.equal(seeAlert(one, 'a').unseen, 1);
  const all = seeAllAlerts(list);
  assert.deepEqual([all.unseen, all.alerts.map((a) => a.seen)], [0, [true, true]]);
});
