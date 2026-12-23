// node --test (type stripping, Node >= 22.18): the pure helpers behind the
// verification card. Excluded from the app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  RESULT_ERROR,
  RESULT_FAILED,
  RESULT_PASSED,
  RESULT_RUNNING,
  RESULT_SKIPPED,
  isAnswered,
  since,
  verificationAttention,
  verificationBusy,
  verificationCounts,
  verificationFinished,
  verificationLabel,
  verificationDetails,
  verificationOrigin,
  verificationTone,
  verificationWaiting,
} from './verification.ts';
import type { OperatorVerification } from './api.ts';

const never: OperatorVerification = { enabled: true, result: null };

const failed: OperatorVerification = {
  enabled: true,
  result: RESULT_FAILED,
  trigger: 'update',
  request: 'tok-1',
  version: 'v0.5.0',
  startedAt: '2026-10-03T08:00:00Z',
  finishedAt: '2026-10-03T08:01:30Z',
  job: 'zaentrum-verify-7f3k2',
  passed: 11,
  failed: 2,
  warned: 1,
  skipped: 0,
  checks: [
    { name: 'workloads ready', status: 'ok', detail: '' },
    { name: 'issuer latency', status: 'warn', detail: '1.8 s, over 1 s' },
    { name: 'katalog-api health', status: 'fail', detail: '503 from /healthz' },
    { name: 'search index', status: 'skip', detail: 'not installed' },
    { name: 'transcoder ready', status: 'fail', detail: '0/1 ready' },
  ],
  message: '2 of 14 checks failed',
};

test('a result has a tone and a lower-case label; no result is "never"', () => {
  assert.equal(verificationTone(RESULT_PASSED), 'green');
  assert.equal(verificationTone(RESULT_RUNNING), 'blue');
  // No red in the design system: both kinds of failure want attention.
  assert.equal(verificationTone(RESULT_FAILED), 'amber');
  assert.equal(verificationTone(RESULT_ERROR), 'amber');
  assert.equal(verificationTone(RESULT_SKIPPED), 'neutral');
  assert.equal(verificationTone(null), 'neutral');

  assert.equal(verificationLabel({ result: RESULT_PASSED }), 'passed');
  assert.equal(verificationLabel(failed), 'failed');
  assert.equal(verificationLabel(never), 'never');
  assert.equal(verificationLabel(undefined), 'never');
  assert.equal(verificationLabel({ result: '  ' }), 'never');
  // A record that could not be read is not the absence of one.
  assert.equal(verificationLabel({ result: null, note: 'the record cannot be read' }), 'unknown');
  // A result this build has not heard of is still the operator's answer.
  assert.equal(verificationLabel({ result: 'Flaky' }), 'flaky');
  assert.equal(verificationTone('Flaky'), 'neutral');
});

test('busy while a run is in progress or a request waits', () => {
  assert.equal(verificationBusy({ ...failed, result: RESULT_RUNNING }), true);
  assert.equal(verificationBusy({ ...failed, pendingRequest: 'tok-2' }), true);
  assert.equal(verificationBusy({ ...never, pendingRequest: 'tok-2' }), true);
  assert.equal(verificationBusy(failed), false);
  assert.equal(verificationBusy(never), false);
  assert.equal(verificationBusy(undefined), false);
});

// The run that answers a request is the one carrying its token — a newer run
// for another reason is not the answer, and a run still going has not ended.
test('a request is answered by its own run, once that run has ended', () => {
  assert.equal(isAnswered({ ...failed, request: 'tok-2' }, 'tok-2'), true);
  assert.equal(isAnswered({ ...failed, request: 'tok-2', result: RESULT_RUNNING }, 'tok-2'), false);
  assert.equal(isAnswered({ ...failed, request: 'tok-1', pendingRequest: 'tok-2' }, 'tok-2'), false);
  assert.equal(isAnswered({ ...failed, request: '' }, ''), false);
  assert.equal(isAnswered(never, 'tok-2'), false);
  assert.equal(isAnswered(undefined, 'tok-2'), false);
});

const named = (facts: { name: string; value: string }[]) => facts.map((f) => [f.name, f.value]);

test('each count stands by its name, zero as 0, and none when nothing has been counted', () => {
  assert.deepEqual(named(verificationCounts(failed)), [['passed', '11'], ['failed', '2'], ['warned', '1'], ['skipped', '0']]);
  // A row of zeros would claim that checks ran.
  const inProgress = { ...failed, result: RESULT_RUNNING, passed: 0, failed: 0, warned: 0 };
  for (const v of [never, inProgress, undefined]) assert.deepEqual(verificationCounts(v), []);
});

test('the trigger and the version it checked are two facts', () => {
  assert.deepEqual(named(verificationOrigin(failed)), [['trigger', 'update'], ['version', 'v0.5.0']]);
  assert.deepEqual(named(verificationOrigin({ ...failed, trigger: 'request', version: '' })), [['trigger', 'request']]);
  assert.deepEqual(named(verificationOrigin({ ...failed, trigger: '' })), [['version', 'v0.5.0']]);
  assert.deepEqual(verificationOrigin(never), []);
});

test('failures are listed first, then warnings; ok and skip are only counted', () => {
  assert.deepEqual(
    verificationAttention(failed).map((c) => `${c.status} ${c.name}`),
    ['fail katalog-api health', 'fail transcoder ready', 'warn issuer latency'],
  );
  assert.deepEqual(verificationAttention(never), []);
  assert.deepEqual(verificationAttention(undefined), []);
});

test('since says how long ago, in short words', () => {
  const now = Date.parse('2026-10-03T10:00:00Z');
  assert.equal(since('2026-10-03T09:59:55Z', now), 'just now');
  assert.equal(since('2026-10-03T09:59:20Z', now), '40 s ago');
  assert.equal(since('2026-10-03T09:57:00Z', now), '3 min ago');
  assert.equal(since('2026-10-03T05:00:00Z', now), '5 h ago');
  assert.equal(since('2026-10-01T11:00:00Z', now), '47 h ago');
  assert.equal(since('2026-09-29T10:00:00Z', now), '4 d ago');
  // A clock ahead of the browser's is not a negative age.
  assert.equal(since('2026-10-03T10:05:00Z', now), 'just now');
  assert.equal(since('', now), '');
  assert.equal(since(undefined, now), '');
  assert.equal(since('yesterday', now), '');
});

test("the details are the server's own words and the condition, and no sentence of the portal's", () => {
  assert.equal(verificationDetails(failed), '2 of 14 checks failed');
  assert.equal(verificationDetails({ ...never, note: 'the record cannot be read' }), 'the record cannot be read');
  assert.equal(verificationDetails({ ...failed, message: '' }), '');
  assert.equal(verificationDetails(never), '');
  assert.equal(verificationDetails({ ...never, pendingRequest: 'tok-2' }), '');
  const condition = { status: 'False', reason: 'ChecksFailed', lastTransitionTime: '2026-10-03T08:01:30Z' };
  assert.equal(
    verificationDetails({ ...failed, condition }),
    '2 of 14 checks failed\nVerified False (ChecksFailed) since 2026-10-03T08:01:30Z',
  );
});

test('a run that waits says nothing of the run before', () => {
  assert.equal(verificationDetails({ ...failed, pendingRequest: 'tok-2' }), '');
  // Why the record could not be read is not of a run, and stays.
  assert.equal(verificationDetails({ ...failed, pendingRequest: 'tok-2', note: 'the record cannot be read' }), 'the record cannot be read');
});

test('a waiting request is queued, requested, or not started', () => {
  const asked = '2026-10-03T10:00:00Z';
  const at = (minutes: number) => Date.parse(asked) + minutes * 60_000;
  const waiting = { ...failed, pendingRequest: 'tok-2', pendingSince: asked };
  assert.equal(verificationWaiting(failed, at(1)), '');
  assert.equal(verificationWaiting(undefined, at(1)), '');
  assert.equal(verificationWaiting({ ...waiting, enabled: false }, at(60)), '');
  assert.equal(verificationWaiting({ ...waiting, result: RESULT_RUNNING }, at(60)), 'queued');
  assert.equal(verificationWaiting(waiting, at(9)), 'requested');
  assert.equal(verificationWaiting(waiting, at(10)), 'not started');
  // No time kept for the request: nothing says it has waited long.
  assert.equal(verificationWaiting({ ...failed, pendingRequest: 'tok-2' }, at(60)), 'requested');
  // An operator that reports nothing of verification starts none.
  assert.equal(verificationWaiting({ ...never, pendingRequest: 'tok-2', pendingSince: asked }, at(0)), 'not started');
  const condition = { status: 'Unknown', reason: 'NeverRun', lastTransitionTime: asked };
  assert.equal(verificationWaiting({ ...never, condition, pendingRequest: 'tok-2', pendingSince: asked }, at(1)), 'requested');
});

test('the toolbar says how a requested run ended, without the server’s words', () => {
  assert.equal(verificationFinished(failed), 'verification failed');
  assert.equal(verificationFinished({ ...failed, result: RESULT_PASSED, message: '' }), 'verification passed');
});
