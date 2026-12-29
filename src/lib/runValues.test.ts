import assert from 'node:assert/strict';
import test from 'node:test';
import type { StepRow } from './automationRuns.ts';
import { answerKey, countedOf, lastAnswers, MOST_PATHS, pathsOf } from './runValues.ts';

const row = (over: Partial<StepRow>): StepRow => ({ path: 'a:1', step: 'a', visit: 1, kind: 'action', name: 'a', command: 'catalog failed', state: 'done', began: '2026-03-02T03:00:00Z', ...over });
const text = (body: unknown, cut = false) => {
  const written = typeof body === 'string' ? body : JSON.stringify(body);
  return { text: written, size: written.length, cut };
};

test('the paths of an answer: each value and each list, objects gone into, a list’s entries not', () => {
  const answer = { total: 3, none: null, rows: [{ id: 1 }], disk: { free: 1, used: { of: 'x' }, empty: {} }, 'a b': 1, 'a.b': 2 };
  assert.deepEqual(pathsOf(JSON.stringify(answer)), ['total', 'none', 'rows', 'disk.free', 'disk.used.of']);
  for (const no of ['[1,2]', '3', 'null', '{"a":', 'bad gateway']) assert.deepEqual(pathsOf(no), [], no);
});

test('one step’s answer lists 100 paths at most', () => {
  const answer = { first: Object.fromEntries(Array.from({ length: 99 }, (_, i) => [`n${i}`, i])), last: 1, past: 2 };
  const listed = pathsOf(JSON.stringify(answer));
  assert.equal(listed.length, MOST_PATHS);
  assert.equal(listed.at(-1), 'last');
});

test('a step takes the newest answer of its id and command, never a plan’s', () => {
  const rows = [
    row({ path: 'a:3', answer: undefined, state: 'running' }),
    row({ path: 'a:2', kind: 'plan', answer: text({ plan: 1 }) }),
    row({ path: 'a:2', answer: text({ newer: 1 }) }),
    row({ path: 'a:1', answer: text({ older: 1 }) }),
    row({ path: 'b:1', step: 'b', command: 'catalog retry', answer: text({ other: 1 }) }),
  ];
  const last = lastAnswers(rows);
  assert.deepEqual([...last.keys()], [answerKey('a', 'catalog failed'), answerKey('b', 'catalog retry')]);
  assert.equal(last.get(answerKey('a', 'catalog failed'))!.answer!.text, '{"newer":1}');
  assert.equal(last.get(answerKey('b', 'catalog failed')), undefined);
});

test('a page is counted as the run kept it, else from the text, and not at all where it is cut', () => {
  const page = { list: 'items', total: 'count.all' };
  const answer = { items: [1, 2], count: { all: 1240 } };
  assert.deepEqual(countedOf(row({ answer: text(answer, true), page: { entries: 50, total: 90 } }), page), { entries: 50, total: 90 });
  assert.deepEqual(countedOf(row({ answer: text(answer) }), page), { entries: 2, total: 1240 });
  assert.deepEqual(countedOf(row({ answer: text(answer) }), { list: 'items' }), { entries: 2 });
  assert.deepEqual(countedOf(row({ answer: text([1, 2, 3]) }), { list: '' }), { entries: 3 });
  assert.deepEqual(countedOf(row({ answer: text({ items: null, count: { all: 0 } }) }), page), { entries: 0, total: 0 });
  assert.equal(countedOf(row({ answer: text(answer, true) }), page), null);
  assert.equal(countedOf(row({ answer: text({ items: [1] }) }), page), null);
  assert.equal(countedOf(row({ answer: text({ count: { all: 3 } }) }), page), null);
  assert.equal(countedOf(row({ answer: text({ items: {}, count: { all: 3 } }) }), page), null);
  assert.equal(countedOf(row({ answer: undefined }), page), null);
});
