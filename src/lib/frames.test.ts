// Loops and branches in the editor (R.C48): where a step let go or asked for
// lands, and that no change of the drawing leads out of a frame or into one.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { addedAt, dropped, moved, removed } from './drawn.ts';
import { drawing, sizeOf, type Frame } from './flow/drawing.ts';
import { entries, own, str, type Definition, type M } from './flow/form.ts';
import { Refused, addBranch, moveAll, removeBranch, renameBranch } from './flow/model.ts';
import { parse } from './flow/read.ts';
import { write } from './flow/write.ts';
import { controlsOf, runsNow } from './forms.ts';
import { allOf, listOf } from './flowList.ts';
import { added, entryFor, entryOfID, newBranch, type Item } from './steps.ts';

const read = (code: string): Definition => {
  const out = parse(code);
  assert.equal(out.fault, undefined, code);
  return out.definition!;
};
const empty = () => read('flow: 1\ntitle: frames\n\nstarts:\n  - id: by-hand\n    kind: hand\n');

const tell: Item = { of: 'step', kind: 'tell' };
const loop: Item = { of: 'step', kind: 'each' };
const side: Item = { of: 'step', kind: 'parallel' };

const step = (d: Definition, id: string): M => entryOfID(d, id)!.entry;
const ids = (holder: M) => entries(own(holder, 'steps')).map((s) => str(s.id));
const branch = (d: Definition, frame: string, name: string): M => entries(own(step(d, frame), 'branches')).find((b) => b.name === name)!;
const placed = (d: Definition, id: string) => (d.layout as Record<string, number[]>)[id];
const frame = (d: Definition, id: string): Frame => drawing(d).frames.find((f) => f.id === id)!;

// A side by side after the start, its two branches empty.
const both = () => added(empty(), side, { id: 'by-hand' });

test('R.C48 a new for each is an empty frame, a new side by side has two empty branches', () => {
  assert.deepEqual(entryFor(empty(), loop), { id: 'each', kind: 'each', steps: [] });
  assert.deepEqual(entryFor(empty(), side), { id: 'parallel', kind: 'parallel', branches: [{ name: 'branch', steps: [] }, { name: 'branch-2', steps: [] }] });
  assert.deepEqual(newBranch(['branch', 'branch-2']), { name: 'branch-3', steps: [] });
  // An empty branch is drawn: its name, and the room of one card under it.
  const { definition, id } = both();
  const [first, second] = frame(definition, id).rows!;
  assert.deepEqual([first.name, second.name], ['branch', 'branch-2']);
  assert.ok(second.top - first.top >= 62 + 18, String(second.top - first.top));
  assert.ok(frame(definition, id).size.height >= second.top + 18 + 62);
});

test('R.C48 a step let go in a side by side goes into the branch whose row it is let go in', () => {
  const { definition: d, id } = both();
  const [first, second] = frame(d, id).rows!;
  const into = (y: number, x = 40) => {
    const made = dropped(d, tell, { frame: id, position: { x, y } })!;
    const names = entries(own(step(made.definition, id), 'branches')).filter((b) => ids(b).includes(made.id)).map((b) => str(b.name));
    return [names[0], placed(made.definition, made.id)];
  };
  assert.deepEqual(into(first.top + 30), ['branch', [40, first.top + 30]]);
  assert.deepEqual(into(second.top + 30), ['branch-2', [40, second.top + 30]]);
  // A row reaches from its name to the next one's.
  assert.equal(into(second.top - 1)[0], 'branch');
  assert.equal(into(second.top)[0], 'branch-2');
  // Above the first, on the head: the first, below its name and clear of the edge.
  assert.deepEqual(into(0, -5), ['branch', [8, first.top + 18]]);
  // Below the last: the last.
  assert.equal(into(4000)[0], 'branch-2');
});

test('R.C48 a step let go in a frame begins it, or stands connected to nothing', () => {
  const loopOnly = added(empty(), loop, { id: 'by-hand' });
  const one = dropped(loopOnly.definition, tell, { frame: loopOnly.id, position: { x: 20, y: 0 } })!;
  assert.equal(step(one.definition, loopOnly.id).first, one.id);
  assert.deepEqual(placed(one.definition, one.id), [20, 34]);
  const two = dropped(one.definition, tell, { frame: loopOnly.id, position: { x: 240, y: 90 } })!;
  assert.equal(step(two.definition, loopOnly.id).first, one.id);
  assert.deepEqual(ids(step(two.definition, loopOnly.id)), [one.id, two.id]);
  assert.equal(step(two.definition, one.id).next, undefined);
  assert.deepEqual(placed(two.definition, two.id), [240, 90]);
});

test('R.C48 a step let go on a connection in a frame goes between its ends', () => {
  const l = added(empty(), loop, { id: 'by-hand' });
  const a = added(l.definition, tell, { id: l.id });
  const b = added(a.definition, tell, { id: a.id });
  const mid = dropped(b.definition, tell, { frame: l.id, connection: `${a.id}:next`, position: { x: 100, y: 60 } })!;
  assert.deepEqual(ids(step(mid.definition, l.id)), [a.id, b.id, mid.id]);
  assert.equal(step(mid.definition, a.id).next, mid.id);
  assert.equal(step(mid.definition, mid.id).next, b.id);
});

test('R.C48 frames in frames take what is let go in them; a start goes into none', () => {
  const outer = both();
  const [, second] = frame(outer.definition, outer.id).rows!;
  const inner = dropped(outer.definition, loop, { frame: outer.id, position: { x: 20, y: second.top + 20 } })!;
  assert.deepEqual(ids(branch(inner.definition, outer.id, 'branch-2')), [inner.id]);
  const deep = dropped(inner.definition, side, { frame: inner.id, position: { x: 8, y: 34 } })!;
  const deeper = dropped(deep.definition, tell, { frame: deep.id, position: { x: 8, y: 900 } })!;
  assert.deepEqual(ids(branch(deeper.definition, deep.id, 'branch-2')), [deeper.id]);
  assert.equal(dropped(deeper.definition, { of: 'start', kind: 'hand' }, { frame: inner.id, position: { x: 1, y: 1 } }), null);
  assert.equal(dropped(deeper.definition, tell, { frame: 'gone', position: { x: 1, y: 1 } }), null);
});

test('R.C48 by keyboard a step goes into an empty frame chosen, and after one with something in it', () => {
  const l = added(empty(), loop, { id: 'by-hand' });
  const first = added(l.definition, tell, { id: l.id });
  assert.deepEqual([ids(step(first.definition, l.id)), step(first.definition, l.id).first], [[first.id], first.id]);
  const after = added(first.definition, tell, { id: l.id });
  assert.equal(step(after.definition, l.id).next, after.id);
  assert.deepEqual(ids(step(after.definition, l.id)), [first.id]);
});

test('R.C48 by keyboard a side by side takes a step only while all its branches are empty', () => {
  const s = both();
  const left = added(s.definition, tell, { id: s.id });
  assert.deepEqual(ids(branch(left.definition, s.id, 'branch')), [left.id]);
  const behind = added(left.definition, tell, { id: s.id });
  assert.deepEqual(ids(branch(behind.definition, s.id, 'branch-2')), []);
  assert.equal(step(behind.definition, s.id).next, behind.id);
  // Also where the branch with a step is not the first.
  const second = added(s.definition, tell, { id: s.id, inside: { branch: 'branch-2' } });
  const past = added(second.definition, tell, { id: s.id });
  assert.deepEqual(ids(branch(past.definition, s.id, 'branch')), []);
  assert.equal(step(past.definition, s.id).next, past.id);
});

const choice: Item = { of: 'step', kind: 'choose' };
const stop: Item = { of: 'step', kind: 'end' };

test('R.C48 a new first step of a frame or a branch leads on to the one that was first', () => {
  const l = added(empty(), loop, { id: 'by-hand' });
  const a = added(l.definition, tell, { id: l.id });
  const b = added(a.definition, tell, { id: l.id, inside: {} });
  assert.deepEqual([step(b.definition, l.id).first, step(b.definition, b.id).next], [b.id, a.id]);
  const s = both();
  const x = added(s.definition, tell, { id: s.id, inside: { branch: 'branch-2' } });
  const y = added(x.definition, choice, { id: s.id, inside: { branch: 'branch-2' } });
  assert.deepEqual([branch(y.definition, s.id, 'branch-2').first, step(y.definition, y.id).otherwise], [y.id, x.id]);
  // An end leads nowhere on: it stands in the loop, and what was first stays first.
  const e = added(a.definition, stop, { id: l.id, inside: {} });
  assert.deepEqual([step(e.definition, l.id).first, ids(step(e.definition, l.id))], [a.id, [a.id, e.id]]);
});

test('R.C48 an end takes no connection’s place, and what is added after one stands beside it', () => {
  const l = added(empty(), loop, { id: 'by-hand' });
  const a = added(l.definition, tell, { id: l.id });
  const b = added(a.definition, tell, { id: a.id });
  const e = added(b.definition, stop, { id: a.id, exit: 'next' });
  assert.equal(step(e.definition, a.id).next, b.id);
  assert.deepEqual(ids(step(e.definition, l.id)), [a.id, b.id, e.id]);
  const f = added(b.definition, stop, { id: b.id });
  const more = added(f.definition, tell, { id: f.id });
  assert.deepEqual(ids(step(more.definition, l.id)), [a.id, b.id, f.id, more.id]);
});

test('R.C48 a step let go in a frame that stands over a connection goes into the frame, the innermost one', () => {
  // by-hand leads to a step far to its right; a loop with a loop in it stands on the way.
  const a = added(empty(), tell, { id: 'by-hand' });
  const l = added(a.definition, loop, null);
  const inner = added(l.definition, loop, { id: l.id });
  const at = moved(inner.definition, [
    { id: 'by-hand', position: { x: 0, y: 0 } },
    { id: a.id, position: { x: 900, y: 0 } },
    { id: l.id, position: { x: 300, y: -40 } },
  ]);
  const outer = frame(at, l.id);
  const deep = frame(at, inner.id);
  // The canvas reports the connection, and the place counted on its own level.
  const over = (x: number, y: number) => dropped(at, tell, { connection: 'by-hand:next', position: { x, y } })!;
  const one = over(outer.position.x + 2, outer.position.y + 2);
  assert.equal(step(one.definition, 'by-hand').next, a.id);
  assert.deepEqual(ids(step(one.definition, l.id)), [inner.id, one.id]);
  const two = over(outer.position.x + deep.position.x + 10, outer.position.y + deep.position.y + 40);
  assert.equal(step(two.definition, 'by-hand').next, a.id);
  assert.deepEqual(ids(step(two.definition, inner.id)), [two.id]);
  // Off every frame it goes between the ends.
  const three = over(outer.position.x - 40, 30);
  assert.equal(step(three.definition, 'by-hand').next, three.id);
  assert.equal(dropped(at, { of: 'start', kind: 'hand' }, { connection: 'by-hand:next', position: { x: outer.position.x + 2, y: outer.position.y + 2 } }), null);
});

// The cards of the frame of a card that it lies on.
function under(d: Definition, id: string): string[] {
  const { cards, frames } = drawing(d);
  const all = [...cards, ...frames];
  const me = all.find((c) => c.id === id)!;
  const mine = sizeOf(me);
  return all.filter((o) => {
    const size = sizeOf(o);
    return o.id !== id && o.frame === me.frame && me.position.x < o.position.x + size.width && o.position.x < me.position.x + mine.width && me.position.y < o.position.y + size.height && o.position.y < me.position.y + mine.height;
  }).map((o) => o.id);
}

const card = (d: Definition, id: string) => {
  const { cards, frames } = drawing(d);
  return [...cards, ...frames].find((c) => c.id === id)!;
};

// A side by side with one step let go in each branch, which writes every place.
function placedBoth() {
  const s = both();
  const a = dropped(s.definition, tell, { frame: s.id, position: { x: 16, y: frame(s.definition, s.id).rows![0].top + 18 } })!;
  const b = dropped(a.definition, tell, { frame: s.id, position: { x: 16, y: frame(a.definition, s.id).rows![1].top + 18 } })!;
  return { definition: b.definition, id: s.id, a: a.id, b: b.id };
}

test('R.C48 after places are written by hand a new card lies on no other, and in no other row', () => {
  const s = placedBoth();
  const adds: [string, Item, Parameters<typeof added>[2]][] = [
    ['after', tell, { id: s.a }],
    ['first of its branch', tell, { id: s.id, inside: { branch: 'branch' } }],
    ['a loop', loop, { id: s.a }],
    ['a choice', choice, { id: s.a }],
  ];
  // One after another, each on what the ones before left.
  let d = s.definition;
  for (const [of, item, after] of [...adds, ...adds]) {
    const made = added(d, item, after);
    d = made.definition;
    assert.deepEqual(under(d, made.id), [], of);
    const next = frame(d, s.id).rows![1];
    assert.ok(card(d, made.id).position.y + sizeOf(card(d, made.id)).height <= next.top, `${of}: ${JSON.stringify(card(d, made.id).position)}, next row ${next.top}`);
    assert.ok(card(d, s.b).position.y > next.top, of);
  }
  // Let go low in the upper row it is held above the lower one, which stays.
  const { top } = frame(s.definition, s.id).rows![1];
  const low = dropped(s.definition, tell, { frame: s.id, position: { x: 400, y: top - 4 } })!;
  assert.ok(card(low.definition, low.id).position.y + sizeOf(card(low.definition, low.id)).height <= top, JSON.stringify(card(low.definition, low.id).position));
  assert.deepEqual(card(low.definition, s.b).position, card(s.definition, s.b).position);
});

test('R.C48 a new card lies on no card that the code placed beside its branch', () => {
  const s = placedBoth();
  // Both branches at one height, side by side, as code can place them.
  const { x, y } = card(s.definition, s.a).position;
  const beside = moveAll(s.definition, [{ id: s.b, position: { x: x + 200, y } }]);
  const made = added(beside, tell, { id: s.a });
  assert.deepEqual(under(made.definition, made.id), []);
});

test('R.C48 200 side by sides laid by hand: no new card lies on another, or in the row below', () => {
  let looked = 0;
  for (let seed = 1; seed <= 200; seed++) {
    const next = chance(seed);
    const pick = <T>(list: T[]): T => list[Math.floor(next() * list.length)];
    const s = placedBoth();
    let d = s.definition;
    for (let turn = 0; turn < 12; turn++) {
      const of = `flow ${seed}, turn ${turn}`;
      const inside = drawing(d).cards.filter((c) => c.frame === s.id);
      const roll = next();
      if (roll < 0.3) d = moved(d, [{ id: pick(inside).id, position: { x: Math.round(next() * 500), y: Math.round(next() * 500) } }]);
      else {
        const item = pick([tell, tell, choice, loop]);
        const made = added(d, item, roll < 0.7 && inside.length ? { id: pick(inside).id } : { id: s.id, inside: { branch: pick(['branch', 'branch-2']) } });
        d = made.definition;
        assert.deepEqual(under(d, made.id), [], of);
        const me = card(d, made.id);
        const rows = frame(d, s.id).rows!;
        const mine = rows.find((r) => r.name === me.branch)!;
        for (const row of rows.filter((r) => r.top > mine.top)) assert.ok(me.position.y + sizeOf(me).height <= row.top, `${of}: ${JSON.stringify([me.position, row])}`);
        looked++;
      }
    }
  }
  assert.ok(looked > 1000, String(looked));
});

test('R.C48 a card moved by hand stays in its branch’s row', () => {
  const s = placedBoth();
  const down = moved(s.definition, [{ id: s.a, position: { x: 240, y: 4000 } }]);
  const [, second] = frame(down, s.id).rows!;
  assert.equal(card(down, s.a).position.x, 240);
  assert.ok(card(down, s.a).position.y + sizeOf(card(down, s.a)).height <= second.top, JSON.stringify([card(down, s.a).position, second]));
  const up = moved(down, [{ id: s.b, position: { x: 240, y: -4000 } }]);
  assert.ok(card(up, s.b).position.y >= card(up, s.a).position.y + sizeOf(card(up, s.a)).height + 18, JSON.stringify([card(up, s.a).position, card(up, s.b).position]));
  // In a loop, which has no rows, a card goes where it is moved.
  const l = added(empty(), loop, { id: 'by-hand' });
  const x = added(l.definition, tell, { id: l.id });
  assert.deepEqual(card(moved(x.definition, [{ id: x.id, position: { x: 300, y: 400 } }]), x.id).position, { x: 300, y: 400 });
});

test('R.C48 a new step asked for in the form of a frame begins it, or its branch', () => {
  const s = both();
  const one = added(s.definition, tell, { id: s.id, inside: { branch: 'branch-2' } });
  assert.equal(branch(one.definition, s.id, 'branch-2').first, one.id);
  const two = added(one.definition, tell, { id: s.id, inside: { branch: 'branch-2' } });
  assert.equal(branch(two.definition, s.id, 'branch-2').first, two.id);
  const l = added(empty(), loop, { id: 'by-hand' });
  const x = added(l.definition, tell, { id: l.id, inside: {} });
  const y = added(x.definition, tell, { id: l.id, inside: {} });
  assert.equal(step(y.definition, l.id).first, y.id);
});

test('R.C48 a connection drawn to nothing keeps its place only within the same row', () => {
  const s = both();
  const a = added(s.definition, tell, { id: s.id });
  const [first, second] = frame(a.definition, s.id).rows!;
  const same = addedAt(a.definition, tell, { id: a.id, exit: 'next', at: { x: 300, y: first.top + 40 } });
  assert.deepEqual(ids(branch(same.definition, s.id, 'branch')), [a.id, same.id]);
  assert.equal(placed(same.definition, same.id)[0], 300);
  const other = addedAt(a.definition, tell, { id: a.id, exit: 'next', at: { x: 300, y: second.top + 40 } });
  assert.deepEqual(ids(branch(other.definition, s.id, 'branch')), [a.id, other.id]);
  assert.equal(placed(other.definition, other.id), undefined);
});

test('R.C48 a frame taken out takes all in it, as one change', () => {
  const s = both();
  const inner = added(s.definition, loop, { id: s.id });
  const deep = added(inner.definition, tell, { id: inner.id });
  const gone = removed(deep.definition, [s.id], []);
  assert.deepEqual(drawing(gone).cards.map((c) => c.id), ['by-hand']);
  assert.deepEqual(drawing(gone).frames, []);
  assert.equal(step(gone, 'by-hand').next, undefined);
});

test('R.C48 branches are added, renamed and taken out, with what stands in them', () => {
  const s = both();
  const a = added(s.definition, tell, { id: s.id });
  const more = addBranch(a.definition, s.id, newBranch(['branch', 'branch-2']));
  assert.deepEqual(entries(own(step(more, s.id), 'branches')).map((b) => b.name), ['branch', 'branch-2', 'branch-3']);
  const named = renameBranch(more, s.id, 'branch', 'kept copies');
  assert.deepEqual(ids(branch(named, s.id, 'kept copies')), [a.id]);
  assert.throws(() => renameBranch(named, s.id, 'branch-2', 'branch-3'), (e) => e instanceof Refused && e.code === 'twice');
  assert.throws(() => renameBranch(named, s.id, 'branch-2', ''), (e) => e instanceof Refused && e.code === 'name');
  assert.throws(() => addBranch(named, s.id, { name: 'branch-2' }), (e) => e instanceof Refused && e.code === 'twice');
  const less = removeBranch(named, s.id, 'kept copies');
  assert.equal(entryOfID(less, a.id), null);
  assert.deepEqual(read(write(less)), less);
});

test('R.C48 the forms of the frames have a control for each of their fields', () => {
  for (const kind of ['each', 'parallel']) assert.equal(runsNow({ id: 'x', kind }, false), true, kind);
  const full = { id: 'x', kind: 'each', in: '{a.b}', 'at-once': 2, most: 3, 'on-failure': 'stop', gives: '{item}', first: 'y', progress: {}, steps: [] };
  assert.deepEqual(controlsOf(full, false).code, []);
  for (const name of ['in', 'at-once', 'most', 'on-failure', 'gives', 'first', 'progress']) assert.ok(controlsOf(full, false).controls.includes(name), name);
});

test('R.C48 the list says of a frame and of each branch with which step it begins', () => {
  const s = both();
  const l = added(s.definition, loop, { id: s.id });
  const x = added(l.definition, tell, { id: l.id });
  const all = allOf(listOf(x.definition));
  const par = all.find((e) => e.id === s.id)!;
  assert.deepEqual(par.branches!.map((b) => [b.name, b.first]), [['branch', l.id], ['branch-2', undefined]]);
  assert.equal(all.find((e) => e.id === l.id)!.first, x.id);
  assert.deepEqual(par.branches![1].steps, []);
});

// A number from 0 up to 1, the same ones for the same seed.
function chance(seed: number): () => number {
  let a = seed;
  return () => {
    a = (a + 0x6d2b79f5) | 0;
    let t = Math.imul(a ^ (a >>> 15), 1 | a);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

// Where each start and step stands: its frame and branch, "" for the top.
function levels(d: Definition): Map<string, string> {
  const out = new Map<string, string>();
  const walk = (list: unknown, at: string) => {
    for (const s of entries(list)) {
      out.set(str(s.id), at);
      walk(own(s, 'steps'), `${str(s.id)}`);
      for (const b of entries(own(s, 'branches'))) walk(own(b, 'steps'), `${str(s.id)}/${str(b.name)}`);
    }
  };
  walk(own(d, 'starts'), '');
  walk(own(d, 'steps'), '');
  return out;
}

// The innermost frame under a point counted from a frame's corner, "" for none.
function innermost(d: Definition, from: string, at: { x: number; y: number }): string {
  const { frames } = drawing(d);
  const corner = (id: string | undefined): { x: number; y: number; depth: number } => {
    const f = frames.find((c) => c.id === id);
    if (!f) return { x: 0, y: 0, depth: 0 };
    const out = corner(f.frame);
    return { x: out.x + f.position.x, y: out.y + f.position.y, depth: out.depth + 1 };
  };
  const base = corner(from);
  const x = base.x + at.x;
  const y = base.y + at.y;
  const holding = frames.filter((f) => {
    const c = corner(f.id);
    return x >= c.x && y >= c.y && x <= c.x + f.size.width && y <= c.y + f.size.height;
  });
  return holding.sort((a, b) => corner(b.id).depth - corner(a.id).depth)[0]?.id ?? '';
}

// Every start and step a run can come to: from the starts on, and into each
// frame by the step it, or its branch, begins with.
function reached(d: Definition): Set<string> {
  const { cards, frames } = drawing(d);
  const all = new Map([...cards, ...frames].map((c) => [c.id, c]));
  const out = new Set<string>();
  const come = (id: unknown) => {
    const to = typeof id === 'string' ? all.get(id) : undefined;
    if (!to || out.has(to.id)) return;
    out.add(to.id);
    for (const e of to.exits) come(e.to);
    const entry = step(d, to.id);
    if (to.kind === 'each' || to.kind === 'parallel') for (const holder of [entry, ...entries(own(entry, 'branches'))]) come(holder.first);
  };
  for (const c of cards) if (c.start) come(c.id);
  return out;
}

test('R.C48 what was reached is reached after every way of adding one step', () => {
  const kinds = ['tell', 'tell', 'each', 'parallel', 'choose', 'wait', 'end'];
  let made = 0;
  let held = 0;
  for (let seed = 1; seed <= 300; seed++) {
    const next = chance(seed);
    const pick = <T>(list: T[]): T => list[Math.floor(next() * list.length)];
    const at = () => ({ x: Math.round(next() * 700) - 40, y: Math.round(next() * 500) - 40 });
    let d = empty();
    for (let turn = 0; turn < 20; turn++) {
      const of = `flow ${seed}, turn ${turn}`;
      const { cards, frames, connections } = drawing(d);
      const all = [...cards, ...frames];
      const item: Item = { of: 'step', kind: pick(kinds) };
      const before = reached(d);
      const roll = next();
      const source = pick(all);
      if (roll < 0.3) d = added(d, item, { id: source.id }).definition;
      else if (roll < 0.5) {
        if (!frames.length) continue;
        const f = pick(frames);
        if (f.branches && !f.branches.length) continue;
        d = added(d, item, { id: f.id, inside: { branch: f.branches && pick(f.branches) } }).definition;
      } else if (roll < 0.6) d = added(d, item, source.exits.length ? { id: source.id, exit: pick(source.exits).id } : null).definition;
      else if (roll < 0.75) d = addedAt(d, item, { id: source.id, exit: source.exits.length ? pick(source.exits).id : undefined, at: at() }).definition;
      else if (roll < 0.85) d = dropped(d, item, { position: at(), ...(frames.length && next() < 0.8 ? { frame: pick(frames).id } : null) })?.definition ?? d;
      else if (connections.length) {
        const c = pick(connections);
        const into = levels(d).get(c.from)!.split('/')[0];
        d = dropped(d, item, { position: at(), connection: c.id, ...(into === '' ? null : { frame: into }) })?.definition ?? d;
      }
      const after = reached(d);
      for (const id of before) assert.ok(after.has(id), `${of}: ${id} is not reached any more\n${write(d)}`);
      made++;
      held += before.size;
    }
  }
  assert.ok(made > 5000 && held > 20000, `${made} changes, ${held} steps looked for`);
});

// What holds of every flow the drawing changed.
function holds(d: Definition, of: string): void {
  assert.deepEqual(read(write(d)), d, of);
  const at = levels(d);
  const { cards, frames, connections } = drawing(d);
  for (const c of connections) assert.equal(at.get(c.from), at.get(c.to), `${of}: ${c.id} to ${c.to}`);
  for (const [id, level] of at) {
    const card = [...cards, ...frames].find((c) => c.id === id)!;
    assert.equal([card.frame, card.branch].filter(Boolean).join('/'), level, `${of}: ${id}`);
    const entry = step(d, id);
    for (const e of card.exits) if (e.to !== undefined && at.has(e.to)) assert.equal(at.get(e.to), level, `${of}: ${id}.${e.id}`);
    for (const holder of [entry, ...entries(own(entry, 'branches'))]) {
      if (holder.first !== undefined) assert.ok(ids(holder).includes(str(holder.first)), `${of}: first of ${id}`);
      else if (Object.hasOwn(holder, 'steps')) assert.equal(ids(holder).length, 0, `${of}: ${id} begins nowhere`);
    }
  }
}

test('R.C48 200 flows with frames: added, moved and taken out, each reads again as itself', () => {
  const kinds = ['tell', 'tell', 'each', 'parallel', 'choose', 'wait', 'end'];
  let made = 0;
  let inFrames = 0;
  for (let seed = 1; seed <= 200; seed++) {
    const next = chance(seed);
    const pick = <T>(list: T[]): T => list[Math.floor(next() * list.length)];
    const at = () => ({ x: Math.round(next() * 700) - 40, y: Math.round(next() * 500) - 40 });
    let d = empty();
    for (let turn = 0; turn < 24; turn++) {
      const of = `flow ${seed}, turn ${turn}`;
      const { cards, frames, connections } = drawing(d);
      const all = [...cards, ...frames];
      const roll = next();
      const item: Item = { of: 'step', kind: pick(kinds) };
      const before = levels(d);
      if (roll < 0.35) {
        const into = frames.length && next() < 0.8 ? pick(frames).id : undefined;
        const out = dropped(d, item, { position: at(), ...(into === undefined ? null : { frame: into }) });
        // A side by side whose branches are all gone takes nothing.
        if (!out) continue;
        d = out.definition;
        if (into !== undefined) inFrames++;
        assert.equal(levels(d).get(out.id)!.split('/')[0], into ?? '', of);
      } else if (roll < 0.45 && connections.length) {
        const c = pick(connections);
        const into = before.get(c.from)!.split('/')[0];
        const position = at();
        const out = dropped(d, item, { position, connection: c.id, ...(into === '' ? null : { frame: into }) })!;
        // The frame under the pointer, counted from the connection's frame.
        const pointer = innermost(d, into, position);
        d = out.definition;
        assert.equal(levels(d).get(out.id)!.split('/')[0], pointer, of);
        // Off a side by side a step on a connection of its own level stands on that level.
        if (pointer === into && !frames.some((f) => f.id === into && f.branches)) assert.equal(levels(d).get(out.id), before.get(c.from), of);
      } else if (roll < 0.65) {
        const source = pick(all);
        d = next() < 0.5 ? added(d, item, { id: source.id }).definition : addedAt(d, item, { id: source.id, exit: source.exits[0]?.id, at: at() }).definition;
      } else if (roll < 0.8) {
        const some = all.filter(() => next() < 0.3);
        d = moved(d, some.map((c) => ({ id: c.id, position: at() })));
        for (const [id, level] of before) assert.equal(levels(d).get(id), level, of);
      } else if (roll < 0.9 && all.length > 1) {
        const gone = pick(all.filter((c) => !c.start));
        d = removed(d, [gone.id], []);
        for (const [id, level] of before) assert.equal(levels(d).has(id), id !== gone.id && !level.split('/').includes(gone.id) && levels(d).has(id), of);
        assert.equal(levels(d).has(gone.id), false, of);
      } else {
        const sides = frames.filter((f) => f.branches);
        if (!sides.length) continue;
        const f = pick(sides);
        const names = f.branches!;
        d = names.length > 1 && next() < 0.5 ? removeBranch(d, f.id, pick(names)) : addBranch(d, f.id, newBranch(names));
      }
      made++;
      holds(d, of);
    }
  }
  // The changes were made, many of them into frames.
  assert.ok(made > 3000, String(made));
  assert.ok(inFrames > 400, String(inFrames));
});
