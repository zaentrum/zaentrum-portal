// What a test is asked with, when it may be, and what a refusal says (R.C51).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { STATE_STATUS, stateWord, type StepRow } from './automationRuns.ts';
import {
  answerable,
  callsAnswer,
  droppedCount,
  exitAnswer,
  factAnswer,
  fieldRaw,
  fieldText,
  goneAnswers,
  jsonAnswer,
  sentAnswers,
  shownWire,
  testBody,
  testOff,
  testSaid,
  testStarts,
  testsAt,
  typedInput,
  wrongAnswers,
  type HeldAnswer,
  type TestStart,
} from './automationTest.ts';
import type { Definition } from './flow/form.ts';
import type { PaletteFact } from './palette.ts';

const refused = (status: number, code: string, values: Record<string, unknown> = {}) => Object.assign(new Error(JSON.stringify({ error: code, values })), { status });
const sample = (name: string) => JSON.parse(readFileSync(new URL(`../../server/internal/api/testdata/automations/${name}.json`, import.meta.url), 'utf8')) as { path: string; status: number; body: Record<string, unknown>; sent?: unknown };

const flow = {
  flow: 1,
  starts: [
    { id: 'by-hand', kind: 'hand', takes: [{ name: 'count', type: 'int', default: 3, label: 'count' }, { name: 'note', type: 'text', label: 'note' }], next: 's0' },
    { id: 'on-fact', kind: 'fact', title: 'settled', fact: 'catalog.original.settled', next: 's0' },
    { id: 'later', kind: 'measured', next: 's0' },
  ],
  steps: [
    { id: 's0', kind: 'action', command: 'catalog queue', title: 'queue them', next: 's1' },
    { id: 's1', kind: 'ask', question: 'all?' },
    { id: 's2', kind: 'wait', fact: 'catalog.package.ready' },
    { id: 's3', kind: 'wait', for: '1h' },
    { id: 's4', kind: 'script', code: 'x' },
    { id: 'loop', kind: 'each', steps: [{ id: 'inner', kind: 'flow', flow: 'own.inner' }] },
  ],
} as unknown as Definition;

const row = (step: string, facts: Partial<StepRow> = {}): StepRow => ({ path: `${step}:1`, step, visit: 1, kind: 'action', name: step, state: 'not-called', began: '2026-03-01T09:00:00Z', ...facts });
const text = (s: string) => ({ text: s, size: s.length, cut: false });

test('R.C51: test is off with a fault, in a new and empty flow and while a form holds what was not taken; on with problems', () => {
  const on = { fault: false, blank: false, untaken: 0 };
  assert.equal(testOff(on), false);
  assert.equal(testOff({ ...on, fault: true }), true);
  assert.equal(testOff({ ...on, blank: true }), true);
  assert.equal(testOff({ ...on, untaken: 1 }), true);
});

test('R.C51: a server has a test where a read of its address is refused as a method', () => {
  assert.equal(testsAt(refused(405, 'x')), true);
  for (const status of [404, 403, 500, 502]) assert.equal(testsAt(refused(status, 'x')), false, String(status));
  assert.equal(testsAt(new TypeError('no network')), false);
});

test('R.C51: the starts that can be tested leave out the kinds no run begins by yet', () => {
  assert.deepEqual(
    testStarts(flow).map((s) => [s.id, s.title, s.kind, s.fact]),
    [
      ['by-hand', 'by-hand', 'hand', ''],
      ['on-fact', 'settled', 'fact', 'catalog.original.settled'],
    ],
  );
  assert.deepEqual(testStarts(null), []);
});

const hand = testStarts(flow)[0];
const fact: PaletteFact = {
  name: 'catalog.original.settled',
  label: 'settled',
  service: 'catalog',
  fields: [
    { path: 'outcome', type: 'string', values: ['kept', 'retired'] },
    { path: 'bytes', type: 'int' },
    { path: 'itemId', type: 'string' },
    { path: 'file.size', type: 'number' },
    { path: 'hdr', type: 'bool' },
    { path: 'tags', type: 'list' },
  ],
  example: { outcome: 'kept', bytes: 12, itemId: 'a', file: { size: 1.5 }, other: { x: 1 } },
};
const onFact = testStarts(flow)[1];

test('R.C51: the typed input of a start by hand: a value without a default is needed, a default left alone is not sent', () => {
  assert.equal(typedInput(hand, undefined, {}), null);
  assert.equal(typedInput(hand, undefined, { 'by-hand/note': 'n' }), '{"note":"n"}');
  assert.equal(typedInput(hand, undefined, { 'by-hand/note': 'n', 'by-hand/count': '3' }), '{"note":"n"}');
  assert.equal(typedInput(hand, undefined, { 'by-hand/note': 'n', 'by-hand/count': '4' }), '{"count":4,"note":"n"}');
  assert.equal(typedInput(hand, undefined, { 'by-hand/note': 'n', 'by-hand/count': 'four' }), null);
  // Another start's value is not this one's.
  assert.equal(typedInput(hand, undefined, { 'other/note': 'n' }), null);
});

test('R.C51: the fields of a fact start as its example has them, and what is typed is sent as it was typed', () => {
  assert.deepEqual(
    fact.fields!.map((f) => fieldText(f, fact.example)),
    ['"kept"', '12', 'a', '1.5', '', ''],
  );
  // Nothing typed: the example, with what no field names.
  assert.deepEqual(JSON.parse(typedInput(onFact, fact, {})!), fact.example);
  const typed = { 'on-fact/outcome': '"retired"', 'on-fact/bytes': '12345678901234567890', 'on-fact/itemId': '', 'on-fact/file.size': '', 'on-fact/hdr': 'true', 'on-fact/tags': '["a"]' };
  assert.equal(typedInput(onFact, fact, typed), '{"outcome":"retired","bytes":12345678901234567890,"other":{"x":1},"hdr":true,"tags":["a"]}');
  assert.equal(typedInput(onFact, fact, { 'on-fact/bytes': '1.5' }), null);
  assert.equal(typedInput(onFact, fact, { 'on-fact/tags': '{}' }), null);
  assert.equal(typedInput(onFact, fact, { 'on-fact/tags': '[' }), null);
});

test('R.C51: a field takes only what is of its type', () => {
  assert.equal(fieldRaw({ path: 'n', type: 'int' }, ' 7 '), '7');
  assert.equal(fieldRaw({ path: 'n', type: 'int' }, '07'), null);
  assert.equal(fieldRaw({ path: 'n', type: 'number' }, '-1.5e3'), '-1.5e3');
  assert.equal(fieldRaw({ path: 'n', type: 'number' }, 'NaN'), null);
  assert.equal(fieldRaw({ path: 'n', type: 'string' }, '7'), '"7"');
  assert.equal(fieldRaw({ path: 'n', type: 'map' }, '[]'), null);
  assert.equal(fieldRaw({ path: 'n', type: 'any' }, '[]'), '[]');
  assert.equal(fieldRaw({ path: 'n', type: 'int' }, ''), undefined);
});

test('R.C51: a fact whose fields are not known is typed whole, as an object', () => {
  const bare: PaletteFact = { name: 'x', label: 'x', service: 's', example: { a: 1 } };
  assert.equal(typedInput(onFact, bare, {}), '{\n  "a": 1\n}');
  assert.equal(typedInput(onFact, bare, { 'on-fact/body': '{"a":2}' }), '{"a":2}');
  assert.equal(typedInput(onFact, bare, { 'on-fact/body': '[1]' }), null);
  assert.equal(typedInput(onFact, undefined, {}), '{}');
});

test('R.C51: a failed run gives what is typed of its five fields, a schedule nothing', () => {
  const failed: TestStart = { id: 'f', title: 'f', kind: 'failed', takes: [], fact: '' };
  assert.equal(typedInput(failed, undefined, {}), '{}');
  assert.equal(typedInput(failed, undefined, { 'f/run': 'r', 'f/reason': '', 'f/step': 's', 'f/more': 'x' }), '{"run":"r","step":"s"}');
  assert.equal(typedInput({ ...failed, kind: 'schedule' }, undefined, {}), undefined);
});

test('R.C51: an answer typed as JSON is sent as it stands, one with a fault is not', () => {
  assert.equal(jsonAnswer('action', '{"n": 12345678901234567890}').wire, '{"answer":{"n": 12345678901234567890}}');
  assert.deepEqual([jsonAnswer('action', '{').wire, jsonAnswer('action', '{').wrong], [null, true]);
  assert.deepEqual([jsonAnswer('action', '  ').wire, jsonAnswer('action', '  ').wrong], [null, false]);
  // Nothing of the answer can be another field of the request.
  assert.equal(jsonAnswer('action', '1},"x":{').wire, null);
  assert.equal(exitAnswer('late').wire, '{"exit":"late"}');
  assert.equal(exitAnswer('').wire, null);
});

test('R.C51: the answer of a wait for a fact is its typed fields', () => {
  assert.equal(factAnswer(fact.fields!, { itemId: 'a', 'file.size': '2' }).wire, '{"answer":{"itemId":"a","file":{"size":2}}}');
  assert.equal(factAnswer(fact.fields!, { itemId: '' }).wire, null);
  assert.deepEqual([factAnswer(fact.fields!, { itemId: 'a', bytes: 'x' }).wire, factAnswer(fact.fields!, { itemId: 'a', bytes: 'x' }).wrong], [null, true]);
});

test('R.C51: a script’s calls are sent in their order, one before a typed one with the answer the test has', () => {
  const asks = [{ shown: '{"answer":1}' }, { shown: null }, { shown: null }];
  assert.equal(callsAnswer(asks, { 1: '2' }).wire, '{"calls":[{"answer":1},{"answer":2}]}');
  assert.equal(callsAnswer(asks, { 0: '"a"' }).wire, '{"calls":[{"answer":"a"}]}');
  // The second can't be had: the third is not sent in its place.
  assert.equal(callsAnswer(asks, { 2: '3' }).wire, '{"calls":[{"answer":1}]}');
  assert.equal(callsAnswer(asks, { 0: '' }).wire, null);
  assert.deepEqual([callsAnswer(asks, { 0: '{' }).wire, callsAnswer(asks, { 0: '{' }).wrong], [null, true]);
});

test('R.C51: what a call that was answered is sent with again', () => {
  assert.equal(shownWire(row('s4', { answerFrom: 'run', state: 'done', answer: text('{"a":1}') })), '{"answer":{"a":1}}');
  assert.equal(shownWire(row('s4', { answerFrom: 'typed', state: 'failed', exit: 'failed', reason: 'refused' })), '{"exit":"failed","reason":"refused"}');
  assert.equal(shownWire(row('s4', { answerFrom: 'typed', state: 'failed', exit: 'late', reason: 'no-answer' })), '{"exit":"late"}');
  assert.equal(shownWire(row('s4', { answerFrom: 'run', state: 'done', answer: { text: '{"a":', size: 9000, cut: true } })), null);
  assert.equal(shownWire(row('s4', { state: 'done', answer: text('1') })), null);
});

test('R.C51: a field stands at a step that was not called and at one whose answer was taken, in the form of its value', () => {
  const at = (r: StepRow) => answerable([r], 0, flow);
  assert.deepEqual(at(row('s0')), { form: 'json', kind: 'action' });
  assert.deepEqual(at(row('s0', { state: 'done', answerFrom: 'run' })), { form: 'json', kind: 'action' });
  assert.equal(at(row('s0', { state: 'done' })), null);
  assert.equal(at(row('s0', { state: 'failed' })), null);
  assert.equal(at(row('s0', { kind: 'plan' })), null);
  assert.deepEqual(at(row('s1', { kind: 'ask' })), { form: 'exit' });
  assert.deepEqual(at(row('s2', { kind: 'wait', given: text('{"a":1}') })), { form: 'fact', fact: 'catalog.package.ready', given: '{"a":1}' });
  assert.equal(at(row('s3', { kind: 'wait' })), null);
  assert.deepEqual(at(row('inner', { kind: 'flow' })), { form: 'json', kind: 'flow' });
  assert.equal(at(row('gone')), null);
  assert.equal(at(row('by-hand')), null);
});

test('R.C51: of a script each call that was not made has a field, counted in the order it asked', () => {
  // The newest first, as the server lists them.
  const rows = [
    row('s4', { asked: true, command: 'third' }),
    row('s4', { asked: true, command: 'second', state: 'done', answerFrom: 'typed', answer: text('2') }),
    row('s4', { asked: true, command: 'read', state: 'done' }),
    row('s4', { asked: true, command: 'first', state: 'done', answerFrom: 'run', answer: text('1') }),
    row('s4', { kind: 'script' }),
  ];
  const at = (i: number) => answerable(rows, i, flow);
  assert.deepEqual(at(0), { form: 'call', index: 2, asks: [{ shown: '{"answer":1}' }, { shown: '{"answer":2}' }, { shown: null }] });
  assert.equal((at(1) as { index: number }).index, 1);
  assert.equal(at(2), null);
  assert.equal((at(3) as { index: number }).index, 0);
  assert.equal(at(4), null);
});

test('R.C51: an answer of a step that is gone, or is of another kind now, is dropped and counted', () => {
  const answers: Record<string, HeldAnswer> = {
    s0: jsonAnswer('action', '1'),
    inner: jsonAnswer('flow', '2'),
    s1: jsonAnswer('action', '3'),
    gone: jsonAnswer('action', '4'),
    empty: jsonAnswer('action', ''),
    s2: jsonAnswer('wait', '{'),
  };
  assert.deepEqual(goneAnswers(answers, flow), ['s1', 'gone', 'empty']);
  assert.equal(droppedCount(answers, goneAnswers(answers, flow)), 2);
  assert.deepEqual(sentAnswers(answers, flow), [
    ['s0', '{"answer":1}'],
    ['inner', '{"answer":2}'],
  ]);
  assert.equal(wrongAnswers(answers, flow), true);
  assert.equal(wrongAnswers({ gone: jsonAnswer('action', '{') }, flow), false);
});

test('R.C51: the request names the revision or the version, the start only where asked, a past run or the typed input, and the answers', () => {
  assert.equal(testBody({ target: { revision: 3 }, answers: [] }), '{"revision":3}');
  assert.equal(testBody({ target: { version: 2 }, start: 'by-hand', input: '{"n":1}', answers: [['s0', '{"answer":1}']] }), '{"version":2,"start":"by-hand","input":{"n":1},"answers":{"s0":{"answer":1}}}');
  // Never both a past run and a typed input, which the server refuses.
  assert.equal(testBody({ target: { revision: 3 }, run: 'r"1', input: '{}', answers: [] }), '{"revision":3,"run":"r\\"1"}');
  assert.deepEqual(JSON.parse(testBody({ target: { revision: 1 }, answers: [] })), sample('test-changed-meanwhile').sent);
});

test('R.C51: each refusal in the words of the pages, an unknown one as the test that failed', () => {
  const said = (code: string, values: Record<string, unknown> = {}) => testSaid(refused(409, code, values), flow).message;
  assert.equal(said('tests-full'), 'tests: 3 running');
  assert.equal(said('changed-meanwhile', { by: 'second' }), 'changed by second');
  assert.equal(said('too-large', { limit: 1 }), 'input: too large');
  assert.equal(said('no-run'), 'no such run');
  assert.equal(said('cut'), 'log: cleared');
  assert.equal(said('automations-off'), 'automations off');
  assert.equal(said('fault', { line: 3, code: 'tab' }), 'line 3: tab: not allowed');
  assert.equal(said('no-start', { start: '' }), 'start: missing');
  assert.equal(said('start-needed', { starts: [] }), 'start: missing');
  assert.equal(said('value', { input: 'where' }), 'where: not met');
  assert.equal(said('value', { input: 'count', least: 1, most: 5 }), 'count: allowed: 1 to 5');
  assert.equal(said('value', { step: 's0' }), 'queue them: value: not allowed');
  assert.equal(said('not-declared', { step: 's9' }), 's9: not declared');
  assert.equal(said('value-missing', { input: 'note' }), 'note: value: missing');
  assert.equal(said('no-draft'), 'draft: changed');
  assert.equal(said('removed'), 'removed');
  assert.equal(said('unavailable'), 'test: failed');
  assert.match(testSaid(refused(409, 'brand-new', { n: 1 }), flow).detail!, /brand-new\nn: 1/);
  assert.deepEqual(testSaid(new Error('Failed to fetch'), flow), { message: 'test: failed', detail: 'Failed to fetch' });
});

test('R.C51: a test of one’s own that goes on is named, so that it can be opened and stopped', () => {
  const goes = sample('test-goes-on');
  const said = testSaid(Object.assign(new Error(JSON.stringify(goes.body)), { status: goes.status }), flow);
  assert.equal(said.message, 'test: running');
  assert.equal(said.going, (goes.body.values as { id: string }).id);
});

test('R.C51: a step that was not called says so', () => {
  assert.equal(stateWord('not-called'), 'not called');
  assert.equal(STATE_STATUS['not-called'], 'neutral');
  const doc = sample('test-not-called').body as { steps: StepRow[]; definition: Definition };
  const at = doc.steps.findIndex((s) => s.state === 'not-called');
  assert.deepEqual(answerable(doc.steps, at, doc.definition), { form: 'json', kind: 'flow' });
});
