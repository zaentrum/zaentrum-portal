import assert from 'node:assert/strict';
import test from 'node:test';
import { markTold, toldListOf, type Question } from './automationNotices.ts';
import type { StepRow } from './automationRuns.ts';
import type { Definition } from './flow/form.ts';
import type { Palette } from './palette.ts';
import { answeredOf, factLabel, factsWaited, moved, occurredBefore } from './questions.ts';
import { framesNamed, itemLines } from './runItems.ts';

const question = (path: string, since: string, run = 'r1'): Question => ({
  automation: 'own.ask',
  title: 'retire originals',
  step: 'first batch',
  shows: [{ name: 'titles', value: 20 }],
  run,
  path,
  since,
  until: '2026-03-31T09:00:00Z',
});

const row = (path: string, more: Partial<StepRow> = {}): StepRow => ({
  path,
  step: 'first-batch',
  visit: 1,
  kind: 'ask',
  name: 'first batch',
  state: 'waiting',
  began: '2026-03-01T09:05:00Z',
  ...more,
});

test('R.C49 the bell reads the open questions, and an older portal-api has none', () => {
  const list = toldListOf({ notices: [], unseen: 0, questions: [question('a:1', '2026-03-01T09:00:00Z')], questionsTotal: 120 });
  assert.equal(list.questions.length, 1);
  assert.equal(list.questionsTotal, 120);
  // Marking a notice read says nothing of a question: it stays.
  assert.equal(markTold(list).questionsTotal, 120);
  assert.deepEqual(markTold(list).questions, list.questions);
  const old = toldListOf({ notices: [], unseen: 0 });
  assert.deepEqual([old.questions, old.questionsTotal], [[], 0]);
});

test('R.C49 the buttons hold where a card left or stands elsewhere, not where one is added after', () => {
  assert.equal(moved(['a', 'b'], ['a', 'b']), false);
  assert.equal(moved(['a'], ['a', 'b']), false);
  assert.equal(moved([], ['a']), false);
  assert.equal(moved(['a', 'b'], ['b']), true);
  assert.equal(moved(['a', 'b'], ['a']), true);
  assert.equal(moved(['a'], []), true);
  assert.equal(moved(['a', 'b'], ['b', 'a']), true);
  assert.equal(moved(['b'], ['a', 'b']), true);
});

test('R.C49 the items of a question name their frames themselves', () => {
  const items = [
    { frame: 'all', n: 2, of: 2, title: 'all', branch: 'two' },
    { frame: 'batches', n: 15, of: 20, title: 'batches' },
  ];
  assert.deepEqual(itemLines(items, framesNamed(items)), [{ text: 'two', name: true }, { text: 'item 15 of 20' }]);
  const loops = [
    { frame: 'o', n: 1, of: 3, title: 'outer' },
    { frame: 'i', n: 2, of: 5, title: 'inner' },
  ];
  assert.deepEqual(itemLines(loops, framesNamed(loops)), [
    { of: 'outer', text: 'item 1 of 3' },
    { of: 'inner', text: 'item 2 of 5' },
  ]);
  assert.deepEqual(itemLines(undefined, framesNamed(undefined)), []);
});

test('R.C49 what was answered: the exit, and who and when from the answer', () => {
  const answer = { text: '{"at":"2026-03-01T09:45:00Z","by":"second"}', size: 40, cut: false };
  assert.deepEqual(answeredOf(row('a:1', { exit: 'no', answer })), { answer: 'no', by: 'second', at: '2026-03-01T09:45:00Z' });
  assert.deepEqual(answeredOf(row('a:1', { exit: 'yes' })), { answer: 'yes' });
  assert.equal(answeredOf(row('a:1', { exit: 'late', answer })), null);
  assert.equal(answeredOf(row('a:1', { kind: 'action', exit: 'yes' })), null);
});

const flow: Definition = {
  flow: 1,
  starts: [],
  steps: [
    { id: 'a', kind: 'wait', fact: 'catalog.package.ready' },
    { id: 'p', kind: 'parallel', branches: [{ name: 'one', steps: [{ id: 'b', kind: 'each', steps: [{ id: 'c', kind: 'ask' }, { id: 'd', kind: 'wait', fact: 'catalog.gone' }] }] }] },
    { id: 'e', kind: 'wait', for: '5m' },
  ],
};

test('R.C49 the facts a run waits for, each once, and their labels', () => {
  const mark = (step: string, state: string) => ({ step, times: 1, path: `${step}:1`, state, began: '', exits: [] });
  assert.deepEqual(factsWaited(flow, [mark('a', 'done'), mark('d', 'waiting')], [row('a:1', { step: 'a', kind: 'wait' }), row('x', { step: 'd', kind: 'wait' })]), ['catalog.gone', 'catalog.package.ready']);
  assert.deepEqual(factsWaited(flow, [mark('e', 'waiting')], []), []);
  assert.deepEqual(factsWaited(null, [mark('a', 'waiting')], []), []);
  const palette = { facts: [{ name: 'catalog.package.ready', label: 'package ready', service: 'catalog' }] } as unknown as Palette;
  assert.equal(factLabel(palette, 'catalog.package.ready'), 'package ready');
  assert.equal(factLabel(palette, 'catalog.gone'), 'catalog.gone');
  assert.equal(factLabel(null, 'catalog.gone'), 'catalog.gone');
});

test('R.C49 when a fact occurred is said where the run began more than a minute after', () => {
  const run = (occurredAt?: string) => ({ began: '2026-03-01T09:01:00Z', fact: { name: 'f', eventId: 'e', ...(occurredAt && { occurredAt }) } });
  assert.equal(occurredBefore(run('2026-03-01T09:00:00Z')), null);
  assert.equal(occurredBefore(run('2026-03-01T08:59:59Z')), '2026-03-01T08:59:59Z');
  assert.equal(occurredBefore(run()), null);
  assert.equal(occurredBefore({ began: '2026-03-01T09:00:00Z' }), null);
});
