import assert from 'node:assert/strict';
import { test } from 'node:test';
import { drawn, dropped, mayConnect, moved, ofConnection, removed } from './drawn.ts';
import { drawing } from './flow/drawing.ts';
import { parse } from './flow/read.ts';
import { write } from './flow/write.ts';
import type { Definition } from './flow/form.ts';

const FLOW = `flow: 1
title: sweep

starts:
  - id: by-hand
    kind: hand
    next: look

steps:
  - id: look
    kind: action
    command: catalog failed
    next: again

  - id: again
    kind: action
    command: catalog retry all

  - id: every
    kind: each
    in: "{look.failed}"
    steps:
      - id: one
        kind: end
        outcome: done
`;

const read = (code: string): Definition => {
  const out = parse(code);
  assert.equal(out.fault, undefined);
  return out.definition!;
};
const flow = () => read(FLOW);
const connections = (d: Definition) => drawing(d).connections.map((c) => `${c.id}>${c.to}`);

test('R.C46 a connection is taken only where connect would take it', () => {
  const d = flow();
  assert.equal(mayConnect(d, 'again', 'next', 'look'), true);
  assert.equal(mayConnect(d, 'again', 'next', 'again'), false);
  assert.equal(mayConnect(d, 'again', 'next', 'by-hand'), false);
  assert.equal(mayConnect(d, 'again', 'next', 'one'), false);
});

test('R.C46 a delete takes cards with their connections, and a connection alone', () => {
  assert.deepEqual(ofConnection('some:case:a'), { from: 'some', exit: 'case:a' });
  assert.deepEqual(connections(removed(flow(), [], ['look:next'])), ['by-hand:next>look']);
  const gone = removed(flow(), ['look'], ['by-hand:next', 'look:next']);
  assert.deepEqual(connections(gone), []);
  // A frame goes with what it holds, whichever is named first.
  assert.doesNotThrow(() => removed(flow(), ['every', 'one'], []));
});

const at = (d: Definition, id: string) => [...drawn(d).cards, ...drawn(d).frames].find((c) => c.id === id)!.position;

test('R.C46 cards moved stand where they are let go; the others are left where they stand', () => {
  const before = flow();
  const d = moved(before, [
    { id: 'look', position: { x: 300.4, y: -0.2 } },
    { id: 'again', position: { x: 600, y: 40 } },
  ]);
  const layout = read(write(d)).layout as Record<string, number[]>;
  assert.deepEqual([layout.look, layout.again], [[300, 0], [600, 40]]);
  // Every other card had no place: it is given the one it was shown at.
  assert.deepEqual(Object.keys(layout).sort(), ['again', 'by-hand', 'every', 'look', 'one']);
  for (const id of ['by-hand', 'every', 'one']) assert.deepEqual(at(d, id), at(before, id), id);
});

test('R.C46 in a drawing laid by hand, a step without a place stands right of the one that leads to it', () => {
  const laid = read(`${FLOW}
layout:
  by-hand: [0, 0]
  look: [240, 100]
`);
  assert.deepEqual(at(laid, 'again'), { x: 240 + 168 + 72, y: 100 });
  // Two steps after one: the second stands under the first.
  const two = read(`flow: 1
title: two

starts:
  - id: by-hand
    kind: hand
    next: look

steps:
  - id: look
    kind: action
    command: catalog failed
    next: again
    failed: told

  - id: again
    kind: action
    command: catalog retry all

  - id: told
    kind: end
    outcome: failed

layout:
  look: [100, 50]
`);
  const [again, told] = [at(two, 'again'), at(two, 'told')];
  assert.equal(again.x, 100 + 168 + 72);
  assert.equal(told.x, again.x);
  assert.equal(again.y, 50);
  assert.ok(told.y >= again.y + 62 + 24, String(told.y));
});

test('R.C46 nothing stands on what has its place already', () => {
  const laid = read(`${FLOW}
layout:
  look: [0, 0]
  every: [240, 0]
`);
  const { cards, frames } = drawn(laid);
  const top = [...cards, ...frames].filter((c) => c.frame === undefined);
  const box = (c: (typeof top)[number]) => ({ ...c.position, w: 'size' in c ? (c.size as { width: number }).width : 168, h: 'size' in c ? (c.size as { height: number }).height : 62 });
  for (const a of top) {
    for (const b of top) {
      if (a.id >= b.id) continue;
      const [p, q] = [box(a), box(b)];
      assert.ok(p.x + p.w <= q.x || q.x + q.w <= p.x || p.y + p.h <= q.y || q.y + q.h <= p.y, `${a.id} on ${b.id}`);
    }
  }
});

test('R.C46 what is let go on the drawing stands there; on a connection, between', () => {
  const alone = dropped(flow(), { of: 'step', kind: 'tell' }, { position: { x: 10, y: 20 } })!;
  assert.equal(alone.id, 'tell');
  assert.deepEqual((alone.definition.layout as Record<string, number[]>).tell, [10, 20]);
  const between = dropped(flow(), { of: 'step', kind: 'tell' }, { position: { x: 1, y: 2 }, connection: 'look:next' })!;
  assert.deepEqual(connections(between.definition), ['by-hand:next>look', 'look:next>tell', 'tell:next>again']);
  assert.equal(dropped(flow(), { of: 'step', kind: 'tell' }, { position: { x: 1, y: 2 }, frame: 'every' }), null);
  const start = dropped(flow(), { of: 'start', kind: 'hand' }, { position: { x: 1, y: 2 } })!;
  assert.equal(start.id, 'hand');
});
