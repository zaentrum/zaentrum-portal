// Loops and branches in the editor (R.C48): where a step let go or asked for
// lands, and that no change of the drawing leads out of a frame or into one.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { addedAt, dropped, moved, removed } from './drawn.ts';
import { drawing, type Frame } from './flow/drawing.ts';
import { entries, own, str, type Definition, type M } from './flow/form.ts';
import { Refused, addBranch, removeBranch, renameBranch } from './flow/model.ts';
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
  // A side by side fills the first branch without a step, then the next.
  const s = both();
  const left = added(s.definition, tell, { id: s.id });
  const right = added(left.definition, tell, { id: s.id });
  const behind = added(right.definition, tell, { id: s.id });
  assert.deepEqual(ids(branch(behind.definition, s.id, 'branch')), [left.id]);
  assert.deepEqual(ids(branch(behind.definition, s.id, 'branch-2')), [right.id]);
  assert.equal(step(behind.definition, s.id).next, behind.id);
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
        const out = dropped(d, item, { position: at(), connection: c.id, ...(into === '' ? null : { frame: into }) })!;
        d = out.definition;
        assert.equal(levels(d).get(out.id), before.get(c.from), of);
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
