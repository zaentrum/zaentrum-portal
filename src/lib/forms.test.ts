import assert from 'node:assert/strict';
import test from 'node:test';
import type { Definition } from './flow/form.ts';
import { codeOf, cronOf, everyOf, levelOf, pathOf, renamed, scalarOf } from './forms.ts';

const nested: Definition = {
  flow: 1,
  title: 'x',
  starts: [{ id: 'by-hand', kind: 'hand', next: 'loop' }],
  steps: [
    { id: 'loop', kind: 'each', title: 'every one', steps: [{ id: 'inner', kind: 'tell' }, { id: 'after', kind: 'end' }] },
    { id: 'both', kind: 'parallel', branches: [{ name: 'left', steps: [{ id: 'one', kind: 'tell' }] }] },
  ],
};

test('a start and a step have the path their problems and remarks use', () => {
  assert.equal(pathOf(nested, 'by-hand'), 'starts/by-hand');
  assert.equal(pathOf(nested, 'loop'), 'steps/loop');
  assert.equal(pathOf(nested, 'inner'), 'steps/loop/steps/inner');
  assert.equal(pathOf(nested, 'one'), 'steps/both/branches/left/steps/one');
  assert.equal(pathOf(nested, 'nowhere'), '');
});

test('an exit may lead to the other steps of its level, a start to the top ones', () => {
  assert.deepEqual(levelOf(nested, 'by-hand'), [{ id: 'loop', title: 'every one' }, { id: 'both', title: 'both' }]);
  assert.deepEqual(levelOf(nested, 'inner'), [{ id: 'after', title: 'after' }]);
  assert.deepEqual(levelOf(nested, 'loop'), [{ id: 'both', title: 'both' }]);
});

test('every day, week and month at one time is read, and written the same', () => {
  for (const [cron, every] of [
    ['0 3 * * *', { every: 'day', time: '03:00' }],
    ['30 23 * * 1', { every: 'week', time: '23:30', on: 1 }],
    ['5 0 28 * *', { every: 'month', time: '00:05', on: 28 }],
  ] as const) {
    assert.deepEqual(everyOf(cron), every);
    assert.equal(cronOf({ on: 0, ...every } as Parameters<typeof cronOf>[0]), cron);
  }
});

test('any other written schedule is other', () => {
  for (const cron of ['*/5 * * * *', '0 3 * 1 *', '0 3 1 * 1', '0 24 * * *', '0 3 29 * *', '0 3 * * 7', '', '0 3 * *']) {
    assert.deepEqual(everyOf(cron), { every: 'other' }, cron);
  }
});

test('a renamed entry of a map stays where it stood', () => {
  assert.deepEqual(Object.keys(renamed({ a: 1, b: 2, c: 3 }, 'b', 'z')), ['a', 'z', 'c']);
});

test('a typed line is a number or a yes and no where it is written as one, and a text stays a text', () => {
  assert.equal(scalarOf('12', undefined), 12);
  assert.equal(scalarOf('-1.5', 3), -1.5);
  assert.equal(scalarOf('true', undefined), true);
  assert.equal(scalarOf('false', 1), false);
  assert.equal(scalarOf('007', undefined), '007');
  assert.equal(scalarOf('1e3', undefined), '1e3');
  assert.equal(scalarOf('', undefined), '');
  assert.equal(scalarOf('12', 'twelve'), '12');
  assert.equal(scalarOf('true', 'yes'), 'true');
});

test('a kind the forms have no control for is read as the code has it', () => {
  const lines = codeOf({ id: 'ok', kind: 'ask', title: 'ask', yes: 'x', show: { what: 'go?' }, limit: '1d' });
  assert.ok(lines.includes('show:\n  what: "go?"'), lines);
  assert.ok(lines.includes('limit: 1d'), lines);
  assert.ok(!/\bid:|kind:|title:|yes:/.test(lines), lines);
  assert.equal(codeOf({ id: 'x', kind: 'end' }), '');
});
