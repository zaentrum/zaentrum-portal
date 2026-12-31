import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import {
  asText,
  clockText,
  failedRows,
  fuller,
  handStarts,
  hasCut,
  keyed,
  labelled,
  logSize,
  mayStop,
  mergeNewest,
  newKey,
  press,
  progressOf,
  reasonOf,
  relativeText,
  startedBy,
  stepTime,
  tookText,
  tryWord,
  unanswered,
  visitKey,
  visitsOf,
  type RunFacts,
  type StepRow,
} from './automationRuns.ts';

const answer = (name: string) => JSON.parse(readFileSync(new URL(`../../server/internal/api/testdata/automations/${name}.json`, import.meta.url), 'utf8')).body;

const run = (over: Partial<RunFacts>): RunFacts => ({
  id: 'a',
  version: 1,
  start: 'by-hand',
  startKind: 'hand',
  startedByLine: 'hand',
  began: '2026-03-01T09:00:00Z',
  state: 'running',
  ...over,
});

test('who started it: the person under a start by hand, for a schedule nothing more', () => {
  assert.deepEqual(startedBy(run({ startedBy: 'first' })), { kind: 'by hand', person: 'first' });
  assert.deepEqual(startedBy(run({ startKind: 'schedule', startedBy: 'first' })), { kind: 'schedule' });
});

test('why: a failure its reason, a stop who stopped it, a run that is done none', () => {
  assert.equal(reasonOf(run({ state: 'done', stoppedBy: 'first' })), null);
  assert.equal(reasonOf(run({ state: 'running' })), null);
  assert.deepEqual(reasonOf(run({ state: 'failed', reason: 'refused' })), { word: 'refused' });
  assert.deepEqual(reasonOf(run({ state: 'paused', stoppedBy: 'first' })), { word: 'by an admin', person: 'first' });
  assert.deepEqual(reasonOf(run({ state: 'stopped', reason: 'withdrawn' })), { word: 'approval withdrawn' });
});

test('stop is offered while the run goes on and nobody has asked', () => {
  for (const state of ['running', 'waiting', 'paused']) assert.equal(mayStop(run({ state })), true, state);
  for (const state of ['done', 'stopped', 'failed']) assert.equal(mayStop(run({ state })), false, state);
  assert.equal(mayStop(run({ state: 'paused', stoppedBy: 'first' })), false);
});

test('how long it took, and how long ago it was', () => {
  const from = '2026-03-01T09:00:00Z';
  assert.equal(tookText(from, undefined), null);
  assert.equal(tookText(from, '2026-03-01T09:00:01Z'), '1 s');
  assert.equal(tookText(from, '2026-03-01T09:11:30Z'), '11 min');
  assert.equal(tookText(from, '2026-03-01T12:12:00Z'), '3 h 12 min');
  assert.equal(tookText(from, '2026-03-03T10:00:00Z'), '2 d 1 h');
  const now = Date.parse(from);
  assert.equal(relativeText('2026-03-01T00:00:00Z', now), '9 hours ago');
  assert.equal(relativeText('2026-03-01T18:00:00Z', now), 'in 9 hours');
  assert.equal(relativeText('2026-02-26T09:00:00Z', now), '3 days ago');
  assert.equal(relativeText('2026-03-01T08:59:00Z', now), '1 minute ago');
});

test('progress: a value that is not there is a dash, and then there is no bar', () => {
  assert.deepEqual(progressOf({ done: 40, of: 120 }), { text: '40 of 120', bar: { value: 40, max: 120 } });
  assert.deepEqual(progressOf({ done: null, of: 1200 }), { text: '— of 1,200', bar: null });
  assert.deepEqual(progressOf({ done: 0, of: 0 }), { text: '0 of 0', bar: null });
});

test('a step’s answer: the named paths, four at most, without lists and objects', () => {
  const of = (body: unknown, cut = false) => ({ text: JSON.stringify(body), size: 10, cut });
  const outputs = ['a', 'list', 'deep.b', 'missing', 'none', 'yes', 'no', 'e'].map((path) => ({ path }));
  const said = labelled(of({ a: 1, list: [1], deep: { b: '' }, none: null, yes: true, no: false, e: 'x' }), [{ path: 'a', label: 'first' }, ...outputs.slice(1)]);
  assert.deepEqual(
    said.map((l) => `${l.label}=${l.value}`),
    ['first=1', 'deep.b=""', 'none=—', 'yes=yes'],
  );
  assert.deepEqual(labelled(of({ a: 1 }, true), outputs), []);
  assert.deepEqual(labelled(undefined, outputs), []);
  assert.deepEqual(labelled(of({ a: 1 }), [{ path: 'constructor' }]), []);
});

test('what was given and answered, as text', () => {
  const of = (text: string, cut = false) => ({ text, size: text.length, cut });
  assert.equal(asText(of('{"id":"t1","tags":["a"],"n":2}')), 'id: t1\ntags: ["a"]\nn: 2');
  assert.equal(asText(of('[1,2]')), '[\n  1,\n  2\n]');
  assert.equal(asText(of('{"id":"t1"', true)), '{"id":"t1"');
  assert.equal(asText(of('{"n":9007199254740993}')), '{"n":9007199254740993}');
  assert.equal(asText(of('<b>&amp;</b>')), '<b>&amp;</b>');
  assert.equal(logSize(900), '900 B');
  assert.equal(logSize(65_536), '64 KiB');
  assert.equal(logSize(2_621_440), '2.5 MiB');
});

test('a try by what came back', () => {
  const t = (over: object) => tryWord({ at: '2026-03-01T09:00:00Z', ...over });
  assert.equal(t({}), 'running');
  assert.equal(t({ came: 'answered' }), 'done');
  assert.equal(t({ came: 'silent' }), 'no answer');
  assert.equal(t({ came: 'refused' }), 'refused');
});

const step = (path: string, kind: string, state = 'done'): StepRow => ({ path, step: path.split(':')[0], visit: 1, kind, name: path, state, began: '2026-03-01T09:00:00Z' });

test('a plan and its call are two rows of one visit, with keys that stay', () => {
  const before = keyed(visitsOf([step('s0:1', 'plan')]));
  const after = keyed(visitsOf([step('s0:2', 'action'), step('s0:1', 'action'), step('s0:1', 'plan')]));
  assert.equal(before[0].key, 's0:1 plan 0');
  assert.deepEqual(
    after.map((r) => r.key),
    ['s0:2 step 0', 's0:1 step 0', 's0:1 plan 0'],
  );
});

test('a script’s own row and what it asked for are rows of one visit, each with a key that stays', () => {
  const steps = answer('run-script').steps as StepRow[];
  const of = keyed(visitsOf(steps.filter((r) => r.step === 's1')));
  assert.deepEqual(
    of.map(({ key, row }) => [key, row.kind, row.asked ?? false]),
    [
      ['s1:1 step 1', 'action', true],
      ['s1:1 plan 0', 'plan', true],
      ['s1:1 step 0', 'script', false],
    ],
  );
  const failed = failedRows(keyed(visitsOf(answer('run-script-failed').steps)));
  assert.deepEqual(failed.map(({ row }) => [row.kind, row.reason, row.line]), [['script', 'script-error', 2]]);
});

test('what is read anew stands first, and nothing shown is dropped', () => {
  const held = visitsOf([step('b', 'action', 'running'), step('a', 'action')]);
  const read = visitsOf([step('c', 'wait'), step('b', 'action')]);
  const merged = mergeNewest(read, held, visitKey);
  assert.deepEqual(
    merged.map((v) => `${v.path} ${v.rows[0].state}`),
    ['c done', 'b done', 'a done'],
  );
});

test('the step that failed: not the end where another did, and its plan with it', () => {
  const rows = keyed(visitsOf([step('e', 'end', 'failed'), step('b', 'action', 'failed'), step('b', 'plan', 'failed'), step('a', 'action', 'failed')]));
  const of = (some: typeof rows) => failedRows(some).map((r) => r.key);
  assert.deepEqual(of(rows), ['b step 0', 'b plan 0']);
  assert.deepEqual(of(rows.slice(0, 1)), ['e step 0']);
  assert.deepEqual(of([]), []);
});

test('a row with a text the list only began', () => {
  const of = (cut: boolean) => ({ text: '{}', size: 2, cut });
  const row = step('s0:1', 'action');
  assert.equal(hasCut({ ...row, given: of(false), answer: of(false) }), false);
  for (const name of ['given', 'answer', 'followed']) assert.equal(hasCut({ ...row, [name]: of(true) }), true, name);
});

// The reader's zone, whatever it is here: the moments are made of its clock.
test('a step’s time: with its date where it isn’t the day the run began', () => {
  const at = (day: number, hour: number, minute: number) => new Date(2026, 11, day, hour, minute).toISOString();
  assert.equal(stepTime(at(22, 23, 59), at(22, 0, 1)), '23:59');
  assert.equal(stepTime(at(23, 13, 1), at(22, 13, 0)), '23\u00a0December, 13:01');
  assert.equal(stepTime('', at(22, 0, 1)), clockText(''));
  // The same number of the month before.
  assert.equal(stepTime(at(23, 13, 1), new Date(2026, 10, 23, 13, 0).toISOString()), '23\u00a0December, 13:01');
});

test('no value can pass for the line of another name', () => {
  const of = (body: unknown) => asText({ text: JSON.stringify(body), size: 1, cut: false });
  assert.equal(of({ title: 'x\nqueued: 999' }), 'title: "x\\nqueued: 999"');
  assert.equal(of({ 'a\nqueued': 999 }), '"a\\nqueued": 999');
  assert.equal(of({ top: '\u202Eevil', deep: { b: '\u202Eevil\u200B', c: 'one\ntwo' } }), 'top: \\u202eevil\ndeep: {"b":"\\u202eevil\\u200b","c":"one\\ntwo"}');
  // A text that is no object stays as it came.
  assert.equal(asText({ text: '"one\\ntwo"', size: 1, cut: false }), '"one\\ntwo"');
});

test('the list’s text where it is the whole, else the one that was read', () => {
  const begun = { text: 'a', size: 9, cut: true };
  const whole = { text: 'abc', size: 9, cut: false };
  const short = { text: 'new', size: 3, cut: false };
  assert.equal(fuller(begun, undefined), begun);
  assert.equal(fuller(begun, whole), whole);
  // What has become short is the newer one.
  assert.equal(fuller(short, whole), short);
  assert.equal(fuller(undefined, whole), undefined);
});

test('the starts by hand with what each takes', () => {
  const [hand, ...more] = handStarts(answer('automation-runs').definition);
  assert.equal(more.length, 0);
  assert.equal(hand.title, 'by-hand');
  assert.deepEqual(
    hand.takes.map((t) => t.name),
    ['count', 'note'],
  );
  assert.deepEqual(handStarts(null), []);
});

// As callPortal throws it: the status, and the answer's text as the message.
const refusal = (status: number, code: string) => Object.assign(new Error(JSON.stringify({ error: code })), { status });
const broke = () => new TypeError('Failed to fetch');

test('nothing came back: broken off, timed out, or a proxy’s answer', () => {
  assert.equal(unanswered(broke()), true);
  assert.equal(unanswered(Object.assign(new Error('bad gateway'), { status: 502 })), true);
  assert.equal(unanswered(refusal(409, 'paused')), false);
  assert.equal(unanswered(refusal(503, 'no-runner')), false);
  assert.equal(unanswered(Object.assign(new Error('x'), { status: 500 })), false);
  assert.equal(unanswered(new SyntaxError('x')), false);
});

test('one key for each press, the same when it is sent again', async () => {
  assert.match(newKey(), /^[0-9a-f]{32}$/);
  const keys: string[] = [];
  const answers = [broke, () => refusal(409, 'key-running'), () => null];
  const call = async (key: string) => {
    keys.push(key);
    const failure = answers.shift()!();
    if (failure) throw failure;
    return 'run';
  };
  assert.equal(await press(call, async () => {}), 'run');
  assert.equal(keys.length, 3);
  assert.equal(new Set(keys).size, 1);
  answers.push(() => null);
  await press(call, async () => {});
  assert.notEqual(keys[3], keys[0]);
});

test('a refusal is not sent again, and a press gives up', async () => {
  let calls = 0;
  await assert.rejects(
    press(
      async () => {
        calls++;
        throw refusal(409, 'paused');
      },
      async () => {},
    ),
  );
  assert.equal(calls, 1);
  calls = 0;
  await assert.rejects(
    press(
      async () => {
        calls++;
        throw calls === 1 ? broke() : refusal(409, 'key-running');
      },
      async () => {},
    ),
  );
  assert.equal(calls, 7);
});
