import assert from 'node:assert/strict';
import test from 'node:test';
import { markTold, toldListOf, type Question } from './automationNotices.ts';
import type { StepRow } from './automationRuns.ts';
import type { Definition } from './flow/form.ts';
import type { Palette } from './palette.ts';
import { answeredOf, askedOf, asks, cardOf, factLabel, factsWaited, occurredBefore, openQuestions, shownOf } from './questions.ts';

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

test('R.C49 a run has its own questions, the oldest first, and none once it ended', () => {
  const asked = askedOf('r1', { questions: [question('b:1', '2026-03-01T09:02:00Z'), question('x:1', '2026-03-01T09:00:00Z', 'r2'), question('a:1', '2026-03-01T09:01:00Z')], questionsTotal: 3 });
  assert.equal(asked.complete, true);
  assert.deepEqual(openQuestions('waiting', asked, []).map((q) => q.path), ['a:1', 'b:1']);
  // A paused run keeps them.
  assert.equal(openQuestions('paused', asked, []).length, 2);
  for (const state of ['done', 'failed', 'stopped']) assert.deepEqual(openQuestions(state, asked, [row('a:1')]), []);
  // The list holds every open one: a row that was held from before says nothing.
  assert.deepEqual(openQuestions('waiting', asked, [row('z:1')]).map((q) => q.path), ['a:1', 'b:1']);
  assert.deepEqual(openQuestions('waiting', undefined, [row('z:1')]), []);
});

test('R.C49 where the list holds only some, the steps that wait add theirs', () => {
  const asked = askedOf('r1', { questions: [question('b:1', '2026-03-01T09:30:00Z')], questionsTotal: 101 });
  assert.equal(asked.complete, false);
  const rows = [row('b:1'), row('c:1'), row('d:1', { state: 'done' }), row('e:1', { kind: 'wait' })];
  assert.deepEqual(openQuestions('waiting', asked, rows).map((q) => q.path), ['c:1', 'b:1']);
});

test('R.C49 a card says what the list says, else what the step was given', () => {
  const asked = askedOf('r1', { questions: [question('a:1', '2026-03-01T09:00:00Z')], questionsTotal: 1 });
  const items = [{ frame: 'batches', n: 15, of: 20 }];
  assert.deepEqual(cardOf('a:1', asked, row('a:1', { items })), {
    path: 'a:1',
    title: 'first batch',
    shows: [{ name: 'titles', value: 20 }],
    until: '2026-03-31T09:00:00Z',
    items,
  });
  const given = { text: '{"frees":"412 GB","kept":0}', size: 27, cut: false };
  assert.deepEqual(cardOf('z:1', asked, row('z:1', { given, until: 'u', title: 'second' })), {
    path: 'z:1',
    title: 'second',
    shows: [{ name: 'frees', value: '412 GB' }, { name: 'kept', value: 0 }],
    until: 'u',
    items: undefined,
  });
  assert.equal(cardOf('z:1', asked, undefined), null);
  assert.deepEqual(shownOf(row('a:1', { given: { text: '{"a', size: 9, cut: true } })), []);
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

test('R.C49 whether a flow asks, at any depth', () => {
  assert.equal(asks(flow), true);
  assert.equal(asks({ flow: 1, steps: [{ id: 'a', kind: 'wait', for: '1m' }] }), false);
  assert.equal(asks(null), false);
});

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
