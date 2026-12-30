// R.C52: the loops and branches of a run: which item is asked for and which
// answer counts, what a frame's mark says and in which item a row was. Over the
// server's own answers where one holds the case.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import type { RunMark, StepRow } from './automationRuns.ts';
import { drawing } from './flow/drawing.ts';
import type { Definition } from './flow/form.ts';
import { openingStep, ownWords, sightOf } from './runDrawing.ts';
import { Items, countsText, framesOf, itemLines, itemQuery, typedItem, type Choice } from './runItems.ts';

const answer = (name: string) => JSON.parse(readFileSync(new URL(`../../server/internal/api/testdata/automations/${name}.json`, import.meta.url), 'utf8')).body;

const AT = Date.parse('2026-03-01T09:00:00Z');
const run = { start: 'by-hand', began: '2026-03-01T09:00:00Z' };
const nested = answer('run-each-in-each').definition as Definition;
const frames = framesOf(nested);
const of = (step: string, path: string, shownItem?: number): RunMark => ({
  step,
  times: 1,
  path,
  state: 'done',
  began: run.began,
  exits: [],
  ...(shownItem === undefined ? null : { total: 9, done: 9, failed: 0, left: 0, running: 0, shown: shownItem }),
});
const marks = (outer: number, inner: number) => [of('s1', 's1:1', outer), of('i', `s1:1[${outer}]/i:1`, inner)];

test('R.C52 the frames of a flow: each with the frame it stands in and its branches', () => {
  assert.deepEqual([...frames], [['s1', { kind: 'each', branches: [] }], ['i', { kind: 'each', parent: 's1', branches: [] }]]);
  assert.deepEqual([...framesOf(answer('run-parallel-failed').definition)], [['s0', { kind: 'parallel', branches: ['left', 'right'] }]]);
  assert.equal(framesOf(null).size, 0);
});

test('R.C52 presses add up, the last one counts, and each end holds', () => {
  const items = new Items();
  const press = (how: Choice) => items.choose(frames, 's1', 8, 9, how);
  assert.equal(press({ by: 1 }), true);
  // The number shown is still 8: the second press goes on from the first.
  assert.equal(press({ by: 1 }), false);
  assert.equal(press({ by: -1 }), true);
  assert.equal(press({ by: -1 }), true);
  assert.deepEqual([...items.chosen()], [['s1', 7]]);
  assert.equal(press({ to: 40 }), true);
  assert.deepEqual([...items.chosen()], [['s1', 9]]);
  assert.equal(press({ to: -3 }), true);
  assert.deepEqual([...items.chosen()], [['s1', 1]]);
  assert.equal(press({ to: 1 }), false);
});

test('R.C52 the number shown, typed, is chosen and then stays', () => {
  const items = new Items();
  assert.equal(items.choose(frames, 's1', 4, 9, { to: 4 }), true);
  assert.equal(itemQuery(items.chosen()), '&item=s1%3A4');
  // A step past the end of one nobody chose asks nothing.
  assert.equal(new Items().choose(frames, 's1', 9, 9, { by: 1 }), false);
});

test('R.C52 an answer that comes in another order is dropped', () => {
  const items = new Items();
  items.choose(frames, 's1', 1, 9, { by: 1 });
  const second = items.ask();
  items.choose(frames, 's1', 1, 9, { by: 1 });
  const third = items.ask();
  assert.equal(items.answered(third, frames, marks(1, 1), marks(3, 1)), 'take');
  assert.equal(items.answered(second, frames, marks(3, 1), marks(2, 1)), 'drop');
  // Of two reads of one choice the later one counts.
  const older = items.ask();
  const later = items.ask();
  assert.equal(items.answered(later, frames, marks(3, 1), marks(3, 1)), 'take');
  assert.equal(items.answered(older, frames, marks(3, 1), marks(3, 1)), 'drop');
  // One asked before a press, answered after it, is of what was chosen before.
  const before = items.ask();
  items.choose(frames, 's1', 3, 9, { by: 1 });
  assert.equal(items.answered(before, frames, marks(3, 1), marks(3, 1)), 'drop');
});

test('R.C52 in a loop inside a loop the inner choice goes as the outer item changes', () => {
  const items = new Items();
  items.choose(frames, 'i', 1, 9, { to: 5 });
  items.choose(frames, 's1', 2, 9, { to: 3 });
  assert.equal(itemQuery(items.chosen()), '&item=s1%3A3');
  // Chosen on the outer item that is still shown, while the new one is asked.
  items.choose(frames, 'i', 1, 9, { to: 4 });
  assert.equal(items.answered(items.ask(), frames, marks(2, 1), marks(3, 4)), 'again');
  assert.equal(itemQuery(items.chosen()), '&item=s1%3A3');
  // The server's own outer item moves while the run goes on.
  const moving = new Items();
  moving.choose(frames, 'i', 1, 9, { to: 6 });
  assert.equal(moving.answered(moving.ask(), frames, marks(4, 1), marks(4, 6)), 'take');
  assert.equal(moving.answered(moving.ask(), frames, marks(4, 6), marks(5, 6)), 'again');
  assert.equal(moving.chosen().size, 0);
  // The outer item's own choice stays.
  const outer = new Items();
  outer.choose(frames, 's1', 2, 9, { to: 3 });
  assert.equal(outer.answered(outer.ask(), frames, marks(3, 1), marks(3, 2)), 'take');
  assert.equal(itemQuery(outer.chosen()), '&item=s1%3A3');
});

test('R.C52 a read that failed leaves what is shown chosen', () => {
  const items = new Items();
  items.choose(frames, 's1', 4, 9, { to: 6 });
  assert.equal(items.answered(items.ask(), frames, marks(4, 1), marks(6, 1)), 'take');
  items.choose(frames, 's1', 6, 9, { to: 7 });
  const seventh = items.ask();
  items.choose(frames, 's1', 6, 9, { to: 8 });
  // A later press stands: its read says how it went.
  assert.equal(items.failed(seventh), false);
  assert.equal(items.failed(items.ask()), true);
  assert.equal(itemQuery(items.chosen()), '&item=s1%3A6');
});

test('R.C52 a loop that came back with fewer items: the number held is the one shown', () => {
  const items = new Items();
  items.choose(frames, 's1', 4, 9, { to: 7 });
  // The seventh is past the end of what the loop has now: the server shows the
  // third, and that is held.
  assert.equal(items.answered(items.ask(), frames, marks(4, 1), [{ ...of('s1', 's1:1', 3), total: 5 }]), 'take');
  assert.equal(itemQuery(items.chosen()), '&item=s1%3A3');
  // The next press goes on from the number that is read.
  assert.equal(items.choose(frames, 's1', 3, 5, { by: -1 }), true);
  assert.equal(itemQuery(items.chosen()), '&item=s1%3A2');
  // A read that fails goes back to what was shown, not to what was asked.
  assert.equal(items.failed(items.ask()), true);
  assert.equal(itemQuery(items.chosen()), '&item=s1%3A3');
});

test('R.C52 a number typed into the field', () => {
  assert.equal(typedItem('12', 20), 12);
  assert.equal(typedItem(' item 17 of 20 ', 20), 17);
  assert.equal(typedItem('99', 20), 20);
  assert.equal(typedItem('0', 20), 1);
  assert.equal(typedItem('-2', 20), 1);
  assert.equal(typedItem('10,000', 10_000), 10_000);
  assert.equal(typedItem('', 20), null);
  assert.equal(typedItem('item', 20), null);
});

test('R.C52 a loop’s mark is its counts, a side by side’s its time', () => {
  assert.equal(countsText({ done: 19, failed: 1 }), '19 done · 1 failed');
  assert.equal(countsText({ done: 20, failed: 0 }), '20 done');
  assert.equal(countsText({ done: 0, failed: 0 }), '0 done');
  assert.equal(countsText({ done: 9997, failed: 12 }), '9,997 done · 12 failed');
  const sight = (name: string) => {
    const body = answer(name);
    return sightOf(drawing(body.definition), body.marks, run, AT + 12_000);
  };
  assert.deepEqual(sight('run-each-going').cards.get('s1'), { state: 'running', value: '1 done', counted: true });
  assert.deepEqual(sight('run-each-stopped').cards.get('s1'), { state: 'failed', value: '1 done · 1 failed', counted: true });
  assert.deepEqual(sight('run-parallel-failed').cards.get('s0'), { state: 'failed', value: '2 s' });
  assert.deepEqual([...sight('run-each-in-each').items], [['s1', { n: 2, total: 2 }], ['i', { n: 2, total: 2 }]]);
  assert.deepEqual([...sight('run-parallel-failed').items], []);
  // Without counts the sign stands alone; without an item there is no field.
  const flow = answer('run-each-going').definition;
  const bare = sightOf(drawing(flow), [of('s1', 's1:1')], run, AT);
  assert.deepEqual(bare.cards.get('s1'), { state: 'done' });
  assert.equal(bare.items.size, 0);
  assert.equal(sightOf(drawing(flow), [{ ...of('s1', 's1:1'), total: 0, done: 0, failed: 0 }], run, AT).items.size, 0);
});

test('R.C52 on the card: the canvas’s own mark where it has the state, else the counts with the word read', () => {
  for (const state of ['done', 'failed', 'running', 'waiting']) assert.equal(ownWords({ state, value: '1 done', counted: true }), null);
  assert.deepEqual(ownWords({ state: 'stopped', value: '1 done', counted: true }), { shown: '1 done', heard: 'stopped, 1 done' });
  assert.deepEqual(ownWords({ state: 'paused', value: '1 done', counted: true }), { shown: '1 done', heard: 'paused, 1 done' });
});

test('R.C52 an item that hasn’t begun: all in it not reached, no way bright', () => {
  const body = answer('run-each-going');
  const drawn = drawing(body.definition);
  const inside = sightOf(drawn, answer('run-each-not-begun').marks, run, AT);
  assert.deepEqual(inside.cards.get('x'), { state: 'unreached' });
  assert.deepEqual(inside.items.get('s1'), { n: 7, total: 7 });
  assert.deepEqual([...inside.taken].sort(), ['by-hand:next', 's0:next']);
});

test('R.C52 the page opens on the step that failed, in the item that failed', () => {
  for (const [name, step] of [
    ['run-each-stopped', 'x'],
    ['run-each-went-on', 'x'],
    ['run-parallel-failed', 'r'],
  ]) {
    const body = answer(name);
    assert.equal(openingStep(body.state, [], drawing(body.definition), body.marks), step, name);
  }
});

test('R.C52 a row’s items, a line each from the outside in, a loop’s title in a loop in a loop', () => {
  const rows = answer('run-each-in-each').steps as StepRow[];
  const lines = (path: string, flow = frames) => itemLines(rows.find((r) => r.path === path)!.items, flow);
  assert.deepEqual(lines('s0:1'), []);
  assert.deepEqual(lines('s1:1[1]/y:1'), [{ text: 'item 1 of 2' }]);
  assert.deepEqual(lines('s1:1[2]/i:1[1]/x:1'), [{ of: 's1', text: 'item 2 of 2' }, { of: 'i', text: 'item 1 of 2' }]);
  const titled = framesOf({ steps: [{ id: 's1', kind: 'each', title: 'each title', steps: [{ id: 'i', kind: 'each', steps: [] }] }] });
  assert.equal(lines('s1:1[2]/i:1[1]/x:1', titled)[0].of, 'each title');
  const side = answer('run-parallel-failed');
  assert.deepEqual(itemLines((side.steps as StepRow[]).find((r) => r.path === 's0:1/r:1')!.items, framesOf(side.definition)), [{ text: 'right', name: true }]);
  // A branch in a loop: one loop, so no title before its item.
  const mixed = framesOf({ steps: [{ id: 'e', kind: 'each', steps: [{ id: 'p', kind: 'parallel', branches: [{ name: 'a', steps: [] }, { name: 'b', steps: [] }] }] }] });
  assert.deepEqual(itemLines([{ frame: 'e', n: 3, of: 4 }, { frame: 'p', n: 2, of: 2 }], mixed), [{ text: 'item 3 of 4' }, { text: 'b', name: true }]);
  // A flow that can't be read names no branch.
  assert.deepEqual(itemLines([{ frame: 'p', of: 2 }], new Map()), []);
});
