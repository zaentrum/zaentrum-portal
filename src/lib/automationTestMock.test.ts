// The harness's tests of a flow have the shape of the server's own answers,
// and its flow is one the editor takes (R.C51).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
import { FLOW, PALETTE, STARTS, refusedAnswer, testRows } from '../../harness/mock-test.mjs';
import { write } from './flow/write.ts';
import { parse } from './flow/read.ts';
import { problemsOf } from './palette.ts';

const DIR = new URL('../../server/internal/api/testdata/automations/', import.meta.url);
const samples = readdirSync(DIR)
  .filter((f) => /^(run|test)-.*\.json$/.test(f))
  .map((f) => JSON.parse(readFileSync(new URL(f, DIR), 'utf8')) as { body: { steps?: object[]; marks?: object[] } });
const keysOf = (of: (object[] | undefined)[]) => new Set(of.flatMap((list) => (list ?? []).flatMap(Object.keys)));

test('R.C51: the harness’s flow is one the editor takes, with every kind of start', () => {
  for (const definition of [FLOW, { ...FLOW, starts: STARTS }]) {
    const read = parse(write(definition));
    assert.equal(read.fault, undefined);
    assert.deepEqual(problemsOf(read.definition!, read.lines, PALETTE), []);
  }
});

// automationtest.go: testAnswers and typedAnswer.of.
test('R.C51: the harness refuses a typed answer as the server does', () => {
  const of = (step: string, typed: object) => (refusedAnswer(FLOW, { [step]: typed }) as { error: string } | null)?.error ?? null;
  const taken: [string, object][] = [
    ['queue', { answer: {} }],
    ['queue', { exit: 'late' }],
    ['queue', { exit: 'failed' }],
    ['queue', { exit: 'failed', reason: 'answer-too-large' }],
    ['sure', { exit: 'no' }],
    ['ready', { exit: 'late' }],
    ['ready', { answer: { a: 1 } }],
    ['label', { exit: 'failed', reason: 'own-word' }],
    ['hold', { answer: 1 }],
    ['sweep', { calls: [{ answer: 1 }, { exit: 'late' }] }],
  ];
  for (const [step, typed] of taken) assert.equal(of(step, typed), null, `${step} ${JSON.stringify(typed)}`);
  const refused: [string, object][] = [
    ['queue', {}],
    ['queue', { exit: 'yes' }],
    ['queue', { exit: 'late', reason: 'refused' }],
    ['queue', { exit: 'failed', reason: 'own-word' }],
    ['queue', { answer: 1, exit: 'late' }],
    ['queue', { calls: [] }],
    ['sure', { answer: 1 }],
    ['ready', { exit: 'failed' }],
    ['label', { exit: 'failed', reason: 'command-changed' }],
    ['sweep', { answer: 1 }],
    ['sweep', { calls: [{}] }],
    ['sweep', { calls: [{ exit: 'yes' }] }],
    ['split', { answer: 1 }],
  ];
  for (const [step, typed] of refused) assert.equal(of(step, typed), 'value', `${step} ${JSON.stringify(typed)}`);
  assert.equal(of('gone', { answer: 1 }), 'not-declared');
});

test('R.C51: the rows and marks of the harness’s tests have no field the server’s answers don’t', () => {
  const given = [{}, { answers: { queue: { answer: {} }, sure: { exit: 'yes' }, sweep: { calls: [{ answer: 1 }] }, label: { exit: 'failed' } } }, { run: '9a570000000000000000000000000001' }];
  // A step's title stands in a row where the step has one; the samples' have none.
  const rows = keysOf(samples.map((s) => s.body.steps)).add('title');
  const marks = keysOf(samples.map((s) => s.body.marks));
  for (const asked of given) {
    const made = testRows(FLOW, asked) as { rows: object[]; marks: object[] };
    assert.ok(made.rows.length > 5);
    for (const row of made.rows) for (const key of Object.keys(row)) assert.ok(rows.has(key), `a row’s ${key}`);
    for (const mark of made.marks) for (const key of Object.keys(mark)) assert.ok(marks.has(key), `a mark’s ${key}`);
  }
});
