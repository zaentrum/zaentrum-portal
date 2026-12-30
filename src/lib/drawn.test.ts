import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { addedAt, dropped, mayConnect, moved, ofConnection, pinned, removed } from './drawn.ts';
import { CARD_HEIGHT, CARD_WIDTH, EXIT_LINE, drawing } from './flow/drawing.ts';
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
  // Past its size it is offered: what takes it then says why not.
  const room = 256 * 1024 - 4 - FLOW.length;
  const lines = `  # ${'x'.repeat(195)}\n`.repeat(Math.floor(room / 200) - 1);
  const rest = room - lines.length;
  const full = read(`${FLOW}${lines}  # ${'x'.repeat(rest - 5)}\n`);
  assert.equal(mayConnect(full, 'again', 'next', 'look'), true);
});

test('R.C46 a delete takes cards with their connections, and a connection alone', () => {
  assert.deepEqual(ofConnection('some:case:a'), { from: 'some', exit: 'case:a' });
  assert.deepEqual(connections(removed(flow(), [], ['look:next'])), ['by-hand:next>look']);
  const gone = removed(flow(), ['look'], ['by-hand:next', 'look:next']);
  assert.deepEqual(connections(gone), []);
  // A frame goes with what it holds, whichever is named first.
  assert.doesNotThrow(() => removed(flow(), ['every', 'one'], []));
});

const at = (d: Definition, id: string) => [...drawing(d).cards, ...drawing(d).frames].find((c) => c.id === id)!.position;
const places = (d: Definition) => Object.fromEntries([...drawing(d).cards, ...drawing(d).frames].map((c) => [c.id, c.position]));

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
  assert.deepEqual(at(laid, 'again'), { x: 240 + 168 + 48, y: 100 });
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
  assert.equal(again.x, 100 + 168 + 48);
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
  const { cards, frames } = drawing(laid);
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
  // In a frame, it goes into it: connected to nothing.
  const within = dropped(flow(), { of: 'step', kind: 'tell' }, { position: { x: 1, y: 2 }, frame: 'every' })!;
  assert.deepEqual(connections(within.definition), connections(flow()));
  assert.equal(drawing(within.definition).cards.find((c) => c.id === 'tell')!.frame, 'every');
  const start = dropped(flow(), { of: 'start', kind: 'hand' }, { position: { x: 1, y: 2 } })!;
  assert.equal(start.id, 'hand');
  assert.equal(dropped(flow(), { of: 'start', kind: 'hand' }, { position: { x: 1, y: 2 }, frame: 'every' }), null);
});

test('R.C46 the first place written by hand leaves every other card where it is seen', () => {
  const before = places(flow());
  const where = { x: 7, y: 9 };
  const tell = { of: 'step', kind: 'tell' } as const;
  for (const [how, made] of [
    ['let go on nothing', dropped(flow(), tell, { position: where })!],
    ['let go on a connection', dropped(flow(), tell, { position: where, connection: 'look:next' })!],
    ['a start', dropped(flow(), { of: 'start', kind: 'hand' }, { position: where })!],
    ['asked for by a connection drawn to nothing', addedAt(flow(), tell, { id: 'again', exit: 'next', at: where })],
  ] as const) {
    const after = places(read(write(made.definition)));
    for (const [id, place] of Object.entries(before)) assert.deepEqual(after[id], place, `${how}: ${id}`);
    assert.deepEqual(after[made.id], where, how);
  }
  // Where it covers another, it stands there all the same.
  const onto = dropped(flow(), tell, { position: before.look })!;
  assert.deepEqual(places(onto.definition).tell, before.look);
  // Added without a place, it writes none.
  assert.equal(addedAt(flow(), tell, { id: 'again' }).definition.layout, undefined);
  // With every card placed there is nothing to write.
  const whole = pinned(flow());
  assert.deepEqual(Object.keys(whole.layout as object).sort(), ['again', 'by-hand', 'every', 'look', 'one']);
  assert.equal(pinned(whole), whole);
});

const framed = (layout: string) =>
  read(`flow: 1
title: framed

starts:
  - id: by-hand
    kind: hand
    next: every

steps:
  - id: every
    kind: each
    in: "{by-hand.items}"
    first: one
    steps:
      - id: one
        kind: action
        command: catalog retry all
        next: two
      - id: two
        kind: end
        outcome: done

layout:
${layout}`);

test('R.C46 a step without a place stands free in a frame too, and the frame holds it', () => {
  // Nothing in the frame is placed: its steps stand as tidy puts them.
  const bare = framed('  every: [240, 0]\n');
  assert.deepEqual([at(bare, 'one'), at(bare, 'two')], [{ x: 16, y: 48 }, { x: 16 + CARD_WIDTH + 48, y: 48 }]);
  // One is placed: the other stands right of the one that leads to it.
  const laid = framed('  every: [240, 0, 216, 118]\n  one: [40, 200]\n');
  assert.deepEqual(at(laid, 'two'), { x: 40 + CARD_WIDTH + 48, y: 200 });
  const [frame] = drawing(laid).frames;
  // The size the layout names is too small for it, and is the least only.
  assert.equal(frame.size.width, 40 + CARD_WIDTH + 48 + CARD_WIDTH + 16);
  assert.ok(frame.size.height >= 200 + CARD_HEIGHT + 2 * EXIT_LINE + 8, String(frame.size.height));
  // A larger one is kept.
  assert.deepEqual(drawing(framed('  every: [240, 0, 900, 700]\n')).frames[0].size, { width: 900, height: 700 });
});

test('R.C46 no two cards or frames of the specification’s flow overlap', () => {
  const floor = parse(readFileSync(new URL('../../server/internal/flow/testdata/shared/examples/floor.yaml', import.meta.url), 'utf8'));
  assert.ok(!floor.fault);
  const { cards, frames } = drawing(floor.definition);
  assert.deepEqual(frames.map((f) => [f.id, f.size]), [['hold-back', { width: 400, height: 172 }], ['let-go', { width: 400, height: 172 }]]);
  const all = [
    ...cards.map((c) => ({ ...c, size: { width: CARD_WIDTH, height: CARD_HEIGHT + c.exits.filter((e) => !e.head).length * EXIT_LINE } })),
    ...frames,
  ];
  assert.equal(all.length, 16);
  for (const a of all) {
    for (const b of all) {
      if (a.id >= b.id || a.frame !== b.frame) continue;
      const apart = a.position.x + a.size.width <= b.position.x || b.position.x + b.size.width <= a.position.x
        || a.position.y + a.size.height <= b.position.y || b.position.y + b.size.height <= a.position.y;
      assert.ok(apart, `${a.id} on ${b.id}`);
    }
  }
});
