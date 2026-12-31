// What a test is asked with, when it may be, and what a refusal says (R.C51).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { STATE_STATUS, stateWord, type StepRow } from './automationRuns.ts';
import {
  REASONS,
  answerable,
  answersToSend,
  callsAnswer,
  callsWire,
  droppedCount,
  exitsOf,
  factAnswer,
  fieldKey,
  fieldRaw,
  fieldText,
  goneAnswers,
  holdsAnswer,
  jsonAnswer,
  sameOf,
  testBody,
  testOff,
  testSaid,
  testStarts,
  testsAt,
  typedCalls,
  typedInput,
  unmet,
  untold,
  wrongAnswers,
  type HeldAnswer,
  type Same,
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

const of = (kind: string, more: Partial<Same> = {}): Same => ({ kind, command: '', flow: '', fact: '', ...more });
// The steps of the flow above, as answers are typed for them.
const S0 = of('action', { command: 'catalog queue' });
const INNER = of('flow', { flow: 'own.inner' });
const S2 = of('wait', { fact: 'catalog.package.ready' });
const json = (step: Same, typed: string) => jsonAnswer(step, { text: typed });

test('R.C51: an answer typed as JSON is sent as it stands, one with a fault is not', () => {
  assert.equal(json(S0, '{"n": 12345678901234567890}').wire, '{"answer":{"n": 12345678901234567890}}');
  assert.deepEqual([json(S0, '{').wire, json(S0, '{').wrong], [null, true]);
  assert.deepEqual([json(S0, '  ').wire, json(S0, '  ').wrong], [null, false]);
  // Nothing of the answer can be another field of the request.
  assert.equal(json(S0, '1},"x":{').wire, null);
  assert.equal(jsonAnswer(of('ask'), { exit: 'late' }).wire, '{"exit":"late"}');
  assert.equal(jsonAnswer(of('ask'), { exit: '' }).wire, null);
});

test('R.C51: an exit in place of an answer, those the server takes of the step, a failure with its reason', () => {
  assert.deepEqual(['action', 'flow', 'ask', 'wait', 'model', 'call', 'script', 'tell'].map(exitsOf), [
    ['failed', 'late'],
    ['failed', 'late'],
    ['yes', 'no', 'late'],
    ['late'],
    ['failed'],
    ['failed', 'late'],
    [],
    [],
  ]);
  assert.deepEqual(REASONS, ['refused', 'no-answer', 'selection-changed', 'answer-too-large']);
  // The text typed before stays beside the exit, and is no part of what is sent.
  assert.equal(jsonAnswer(S0, { text: '{', exit: 'failed' }).wire, '{"exit":"failed","reason":"refused"}');
  assert.equal(jsonAnswer(S0, { text: '{', exit: 'failed' }).wrong, false);
  assert.equal(jsonAnswer(S0, { exit: 'failed', reason: 'no-answer' }).wire, '{"exit":"failed","reason":"no-answer"}');
  assert.equal(jsonAnswer(S0, { text: '1', exit: 'late', reason: 'refused' }).wire, '{"exit":"late"}');
  assert.equal(factAnswer(S2, fact.fields!, { exit: 'late', [fieldKey('bytes')]: 'x' }).wire, '{"exit":"late"}');
  assert.equal(factAnswer(S2, fact.fields!, { exit: 'late', [fieldKey('bytes')]: 'x' }).wrong, false);
});

test('R.C51: the answer of a wait for a fact is its typed fields', () => {
  const typed = (values: Record<string, string>) => factAnswer(S2, fact.fields!, Object.fromEntries(Object.entries(values).map(([path, v]) => [fieldKey(path), v])));
  assert.equal(typed({ itemId: 'a', 'file.size': '2' }).wire, '{"answer":{"itemId":"a","file":{"size":2}}}');
  assert.equal(typed({ itemId: '' }).wire, null);
  assert.deepEqual([typed({ itemId: 'a', bytes: 'x' }).wire, typed({ itemId: 'a', bytes: 'x' }).wrong], [null, true]);
});

test('R.C51: a typed answer of a wait that does not meet its where', () => {
  const given = JSON.stringify({ fact: 'f', where: { itemId: 'a', 'file.size': [1, 2], tags: 'x' } });
  const meets = '{"answer":{"itemId":"a","file":{"size":2},"tags":["y","x"]}}';
  assert.deepEqual(unmet(given, meets), []);
  assert.deepEqual(unmet(given, '{"answer":{"itemId":"b","file":{"size":3},"tags":[]}}'), ['itemId', 'file.size', 'tags']);
  // A value of another type is not the same, and one that isn't there meets nothing.
  assert.deepEqual(unmet('{"where":{"n":1,"m":null}}', '{"answer":{"n":"1","m":null}}'), ['n', 'm']);
  // Nothing to judge: no answer, an exit, no where, or only its beginning.
  assert.deepEqual([unmet(given, null), unmet(given, '{"exit":"late"}'), unmet('{"fact":"f"}', meets), unmet('', meets)], [[], [], [], []]);
});

const call = (facts: Partial<StepRow>) => row('s4', { asked: true, command: 'catalog queue', given: text('{"n":1}'), ...facts });
const ran = (n: number, answer: string, facts: Partial<StepRow> = {}) => call({ state: 'done', given: text(`{"n":${n}}`), answer: text(answer), ...facts });
const AT = { run: 't1', path: 's4:1' };

test('R.C51: of a script only what was typed is kept, by the call it answers', () => {
  const held = callsAnswer(of('script'), { '1.text': '2', '2.exit': 'late', '0.text': ' ', '3.reason': 'refused' }, AT);
  assert.deepEqual([held.wire, held.wrong, held.at], [null, false, AT]);
  assert.deepEqual(typedCalls(held.typed), [1, 2]);
  assert.equal(callsAnswer(of('script'), { '0.text': '{' }, AT).wrong, true);
  assert.equal(callsAnswer(of('script'), { '0.text': '{', '0.exit': 'late' }, AT).wrong, false);
});

test('R.C51: a script’s calls are sent in their order, one before a typed one with the answer of the past run chosen', () => {
  const asked = [call({ given: text('{"n":1}') }), call({ given: text('{"n":2}') }), call({ given: text('{"n":3}') })];
  const past = [ran(2, '"two"'), ran(1, '"one"')];
  assert.deepEqual(callsWire({ '2.text': '3' }, asked, past), { wire: '{"calls":[{"answer":"one"},{"answer":"two"},{"answer":3}]}', unsent: [] });
  // All typed: nothing of a past run is needed.
  assert.deepEqual(callsWire({ '0.text': '1', '1.exit': 'failed', '1.reason': 'no-answer' }, asked, []), { wire: '{"calls":[{"answer":1},{"exit":"failed","reason":"no-answer"}]}', unsent: [] });
  // A call before that can't be had: what stands after it is not sent, and named.
  assert.deepEqual(callsWire({ '2.text': '3' }, asked, []), { wire: null, unsent: [2] });
  assert.deepEqual(callsWire({ '0.text': '0', '2.text': '3' }, asked, [ran(1, '"one"')]), { wire: '{"calls":[{"answer":0}]}', unsent: [2] });
  // Asked with other inputs, or of another kind or command, or kept in part, or
  // failed: not the answer of this call.
  for (const other of [ran(9, '1'), ran(1, '1', { kind: 'plan' }), ran(1, '1', { command: 'catalog note' }), ran(1, '1', { state: 'failed' })]) {
    assert.deepEqual(callsWire({ '1.text': '2' }, asked, [other]), { wire: null, unsent: [1] });
  }
  assert.deepEqual(callsWire({ '1.text': '2' }, asked, [call({ state: 'done', answer: { text: '{"a":', size: 90000, cut: true } })]), { wire: null, unsent: [1] });
  assert.deepEqual(callsWire({ '1.text': '2' }, [call({ given: { text: '{"n":', size: 90000, cut: true } })], past), { wire: null, unsent: [1] });
  // Two alike take two answers, each its own.
  const twice = [call({}), call({}), call({})];
  assert.equal(callsWire({ '2.text': '3' }, twice, [ran(1, '"b"'), ran(1, '"a"')]).wire, '{"calls":[{"answer":"b"},{"answer":"a"},{"answer":3}]}');
});

test('R.C51: the answers are put together as they are sent, from the past run chosen then', async () => {
  const reads: string[] = [];
  const runs: Record<string, StepRow[]> = {
    // The newest first, as the server lists them.
    't1 s4:1': [call({ given: text('{"n":2}') }), call({ given: text('{"n":1}'), state: 'done', answerFrom: 'run', answer: text('"of the test"') })],
    'p1 s4:1': [ran(1, '"of the first"')],
    'p2 s4:1': [ran(1, '"of the second"')],
  };
  const read = async (run: string, path: string) => {
    reads.push(`${run} ${path}`);
    return runs[`${run} ${path}`] ?? [];
  };
  const answers = { s0: json(S0, '1'), s4: callsAnswer(of('script'), { '1.text': '2' }, AT), gone: json(S0, '4') };
  const sent = (past?: string) => answersToSend(answers, flow, past, read);
  assert.deepEqual(await sent('p1'), { sent: [['s0', '{"answer":1}'], ['s4', '{"calls":[{"answer":"of the first"},{"answer":2}]}']], unsent: {} });
  assert.equal((await sent('p2')).sent[1][1], '{"calls":[{"answer":"of the second"},{"answer":2}]}');
  // Without a past run, and with one that didn't come there: named, not left
  // out silently.
  assert.deepEqual(await sent(), { sent: [['s0', '{"answer":1}']], unsent: { s4: [1] } });
  assert.deepEqual((await sent('p3')).unsent, { s4: [1] });
  // Nothing is read where every call before a typed one was typed.
  reads.length = 0;
  await answersToSend({ s4: callsAnswer(of('script'), { '0.text': '1', '1.text': '2' }, AT) }, flow, 'p1', read);
  assert.deepEqual(reads, []);
  // Said once with each past run, then sent without.
  const unsent = { s4: [1] };
  assert.deepEqual(untold(answers, unsent, undefined), ['s4']);
  const told = { ...answers, s4: { ...answers.s4, unsent: { past: '', calls: [1] } } };
  assert.deepEqual([untold(told, unsent, undefined), untold(told, unsent, 'p3'), untold(told, { s4: [2] }, undefined)], [[], ['s4'], ['s4']]);
});

test('R.C51: the field of a typed answer holds the very answer of the row, which then stands there alone', () => {
  const answered = (answer: string) => row('s0', { state: 'done', answerFrom: 'typed', answer: text(answer) });
  assert.equal(holdsAnswer(json(S0, '{"b": 2, "a": 1}'), answered('{"a":1,"b":2}')), true);
  assert.equal(holdsAnswer(json(S0, '{"a":2}'), answered('{"a":1}')), false);
  assert.equal(holdsAnswer(undefined, answered('1')), false);
  assert.equal(holdsAnswer(json(S0, '1'), { ...answered('1'), answerFrom: 'run' }), false);
  assert.equal(holdsAnswer(jsonAnswer(of('ask'), { exit: 'no' }), row('s1', { answerFrom: 'typed', exit: 'no' })), true);
  assert.equal(holdsAnswer(jsonAnswer(of('ask'), { exit: 'yes' }), row('s1', { answerFrom: 'typed', exit: 'no' })), false);
  assert.equal(holdsAnswer(callsAnswer(of('script'), { '0.text': '"x"', '1.text': '"y"' }, AT), answered('"y"')), true);
  assert.equal(holdsAnswer(callsAnswer(of('script'), { '0.text': '"x"' }, AT), answered('"y"')), false);
});

test('R.C51: a field stands at a step that was not called and at one whose answer was taken, in the form of its value', () => {
  const at = (r: StepRow) => answerable([r], 0, flow);
  assert.deepEqual(at(row('s0')), { form: 'json', of: S0 });
  assert.deepEqual(at(row('s0', { state: 'done', answerFrom: 'run' })), { form: 'json', of: S0 });
  assert.equal(at(row('s0', { state: 'done' })), null);
  assert.equal(at(row('s0', { state: 'failed' })), null);
  assert.equal(at(row('s0', { kind: 'plan' })), null);
  assert.deepEqual(at(row('s1', { kind: 'ask' })), { form: 'exit', of: of('ask') });
  assert.deepEqual(at(row('s2', { kind: 'wait', given: text('{"a":1}') })), { form: 'fact', of: S2, given: '{"a":1}' });
  assert.deepEqual(at(row('s2', { kind: 'wait', given: { text: '{"a":', size: 90000, cut: true } })), { form: 'fact', of: S2, given: '' });
  assert.equal(at(row('s3', { kind: 'wait' })), null);
  assert.deepEqual(at(row('inner', { kind: 'flow' })), { form: 'json', of: INNER });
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
  assert.deepEqual(at(0), { form: 'call', of: of('script'), index: 2 });
  assert.equal((at(1) as { index: number }).index, 1);
  assert.equal(at(2), null);
  assert.equal((at(3) as { index: number }).index, 0);
  assert.equal(at(4), null);
});

test('R.C51: an answer of a step that is gone, or is another step now, is dropped and counted', async () => {
  const answers: Record<string, HeldAnswer> = {
    s0: json(S0, '1'),
    inner: json(INNER, '2'),
    s1: json(S0, '3'),
    gone: json(S0, '4'),
    empty: json(S0, ''),
    s2: json(S2, '{'),
  };
  assert.deepEqual(goneAnswers(answers, flow), ['s1', 'gone', 'empty']);
  assert.equal(droppedCount(answers, goneAnswers(answers, flow)), 2);
  assert.deepEqual((await answersToSend(answers, flow, undefined, async () => [])).sent, [
    ['s0', '{"answer":1}'],
    ['inner', '{"answer":2}'],
  ]);
  assert.deepEqual(wrongAnswers(answers, flow), ['s2']);
  assert.deepEqual(wrongAnswers({ gone: json(S0, '{') }, flow), []);
});

test('R.C51: a step is the same by the server’s measure: its kind, command, flow and fact', () => {
  assert.deepEqual(sameOf({ id: 's', kind: 'action', command: 'catalog queue', title: 't', with: { a: 1 } }), S0);
  for (const other of [of('flow', { command: 'catalog queue' }), of('action', { command: 'catalog note' }), of('action', { command: 'catalog queue', flow: 'x' }), of('action', { command: 'catalog queue', fact: 'x' })]) {
    assert.deepEqual(goneAnswers({ s0: json(other, '1') }, flow), ['s0'], JSON.stringify(other));
  }
  assert.deepEqual(goneAnswers({ s0: json(S0, '1'), inner: json(of('flow', { flow: 'own.other' }), '1'), s2: json(of('wait', { fact: 'catalog.original.settled' }), '1') }, flow), ['inner', 's2']);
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
  assert.deepEqual(answerable(doc.steps, at, doc.definition), { form: 'json', of: INNER });
});
