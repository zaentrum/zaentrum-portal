// The harness's tests of a flow have the shape of the server's own answers,
// and its flow is one the editor takes (R.C51).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync, readdirSync } from 'node:fs';
// @ts-expect-error the harness is plain JavaScript
import { FLOW, PALETTE, STARTS, testRows } from '../../harness/mock-test.mjs';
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
