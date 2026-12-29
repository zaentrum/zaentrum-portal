// node --test: the drawing's model, the changes an editor makes, and undo. What
// every change answers is written, read again and equal, and undo gives the code
// from before.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { check } from './check.ts';
import { drawing } from './drawing.ts';
import { HISTORY_LIMIT, begin, record, redo, undo } from './history.ts';
import {
  Refused, type RefusedCode, addAfter, addStart, addStep, connect, disconnect, freeID, move, orderBranches, removeBranch, removeStep,
  rename, reorder, resize, scriptsNaming, setField, setFirst, setFlowField, setRemark, tidy,
} from './model.ts';
import { parse } from './read.ts';
import { write } from './write.ts';
import { type Definition, type M, clone, stepIDs } from './form.ts';

const campaign = readFileSync(new URL('../../../server/internal/flow/testdata/shared/examples/campaign.yaml', import.meta.url), 'utf8');
const base = parse(campaign).definition!;

/** Applies a change and holds it to what every change keeps. */
function change(d: Definition, f: (d: Definition) => Definition): Definition {
  const before = clone(d);
  const text = write(d);
  const out = f(d);
  assert.deepStrictEqual(d, before, 'the old definition is left as it is');
  const after = write(out);
  assert.deepStrictEqual(parse(after).definition, out, after);
  const h = record(begin(text), after);
  assert.equal(undo(h).now, text);
  assert.equal(redo(undo(h)).now, after);
  return out;
}
const refused = (code: RefusedCode, f: () => unknown) => assert.throws(f, (e) => e instanceof Refused && e.code === code, code);

const all = (d: Definition) => {
  const out: M[] = [...((d.starts ?? []) as M[])];
  const walk = (steps: unknown) => {
    for (const s of (steps ?? []) as M[]) {
      out.push(s);
      walk(s.steps);
      for (const b of (s.branches ?? []) as M[]) walk(b.steps);
    }
  };
  walk(d.steps);
  return out;
};
const at = (d: Definition, id: string) => all(d).find((s) => s.id === id)!;
const layout = (d: Definition) => d.layout as Record<string, number[]>;
const notes = (d: Definition) => d.notes as Record<string, { above?: string[]; beside?: string }>;

test('the drawing has each start and step once, its exits, and the connections of one level', () => {
  const d = drawing(base);
  assert.deepStrictEqual([...d.cards, ...d.frames].map((c) => c.id).sort(), stepIDs(base).sort());
  assert.deepStrictEqual(d.frames.map((f) => [f.id, f.kind, f.position, f.size, f.branches]), [
    // The layout names 300, which holds what is in it and its own exit's row.
    ['look', 'parallel', { x: 260, y: 0 }, { width: 380, height: 300 }, ['disk', 'titles']],
    ['batch', 'each', { x: 980, y: 0 }, { width: 660, height: 240 }, undefined],
  ]);
  const choose = d.cards.find((c) => c.id === 'enough-room')!;
  assert.deepStrictEqual(choose.exits, [
    { id: 'case:below the floor', name: 'below the floor', head: false, to: 'tell-full' },
    { id: 'otherwise', name: 'otherwise', head: false, to: 'batch' },
  ]);
  const read = d.cards.find((c) => c.id === 'read-titles')!;
  assert.deepStrictEqual([read.frame, read.branch, read.position], ['look', 'titles', { x: 24, y: 176 }]);
  assert.deepStrictEqual(read.exits.map((e) => [e.id, e.head]), [['next', true], ['late', false], ['failed', false]]);
  assert.ok(d.connections.some((c) => c.id === 'look:next' && c.to === 'enough-room'));
  assert.ok(d.connections.some((c) => c.from === 'encode' && c.to === 'packaged'));
});

test('a step the layout does not name has a place', () => {
  const bare = { ...base };
  delete bare.layout;
  for (const c of drawing(bare).cards) assert.ok(Number.isInteger(c.position.x) && Number.isInteger(c.position.y), c.id);
});

test('add a step: alone, in a frame, in a branch, and as a new frame', () => {
  let d = change(base, (d) => addStep(d, { id: freeID(d, 'tell'), kind: 'tell' }, { at: { x: 10.4, y: -0.2 } }));
  assert.deepStrictEqual(layout(d).tell, [10, 0]);
  d = change(d, (d) => addStep(d, { id: 'again', kind: 'end' }, { frame: 'batch' }));
  assert.equal((at(d, 'batch').steps as M[]).at(-1)!.id, 'again');
  d = change(d, (d) => addStep(d, { id: 'third', kind: 'end' }, { frame: 'look', branch: 'more' }));
  assert.equal((at(d, 'look').branches as M[])[2].first, 'third');
  d = change(d, (d) => addStep(d, { id: 'each-2', kind: 'each' }));
  d = change(d, (d) => addStep(d, { id: 'inner', kind: 'end' }, { frame: 'each-2' }));
  assert.equal(at(d, 'each-2').first, 'inner');
  d = change(d, (d) => addStart(d, { id: 'by-fact', kind: 'fact', fact: 'catalog.step.ended' }, { x: 0, y: 240 }));
  refused('twice', () => addStep(d, { id: 'look', kind: 'end' }));
  refused('reserved', () => addStep(d, { id: 'item', kind: 'end' }));
  refused('name', () => addStep(d, { id: 'A b', kind: 'end' }));
  refused('level', () => addStep(d, { id: 'x', kind: 'end' }, { frame: 'look' }));
  refused('level', () => addStep(d, { id: 'x', kind: 'end' }, { frame: 'encode' }));
  refused('value', () => addStep(d, { id: 'x', kind: 'end', nonsense: 1 }));
  assert.equal(freeID(d, 'look'), 'look-2');
  assert.equal(freeID(d, 'Retry all!'), 'retry-all');
});

test('add a step after another, on a free exit and between two', () => {
  let d = change(base, (d) => addAfter(d, 'tell-full', { id: 'then', kind: 'end' }));
  assert.equal(at(d, 'tell-full').next, 'then');
  d = change(d, (d) => addAfter(d, 'look', { id: 'between', kind: 'tell' }, { exit: 'next', at: { x: 5, y: 6 } }));
  assert.deepStrictEqual([at(d, 'look').next, at(d, 'between').next, layout(d).between], ['between', 'enough-room', [5, 6]]);
  d = change(d, (d) => addAfter(d, 'enough-room', { id: 'chosen', kind: 'choose' }, { exit: 'case:below the floor' }));
  assert.equal(at(d, 'chosen').otherwise, 'tell-full');
  d = change(d, (d) => addAfter(d, 'encode', { id: 'inside', kind: 'wait', for: '5m' }, { exit: 'late' }));
  assert.ok((at(d, 'batch').steps as M[]).some((s) => s.id === 'inside'));
  refused('no-exit', () => addAfter(d, 'stop', { id: 'x', kind: 'end' }));
});

test('take a step out: the ways to it, its place and its remarks go', () => {
  const d = change(base, (d) => removeStep(d, 'look'));
  assert.deepStrictEqual(stepIDs(d).filter((id) => ['look', 'read-disk', 'read-titles'].includes(id)), []);
  assert.equal(at(d, 'nightly').next, undefined);
  assert.equal(at(d, 'more-tonight').cases && (at(d, 'more-tonight').cases as M[])[0].next, undefined);
  assert.equal(layout(d).look, undefined);
  assert.ok(!Object.keys(notes(d)).some((p) => p.startsWith('steps/look')));
  const e = change(base, (d) => removeStep(d, 'encode'));
  assert.equal(at(e, 'batch').first, 'packaged');
  change(base, (d) => removeStep(d, 'nightly'));
  let empty = base;
  for (const id of ['packaged', 'hold-back', 'encode']) empty = change(empty, (d) => removeStep(d, id));
  assert.deepStrictEqual([at(empty, 'batch').steps, at(empty, 'batch').first], [[], undefined]);
  refused('no-step', () => removeStep(base, 'nothing'));
});

test('take a branch out, order the branches, choose the first step', () => {
  const d = change(base, (d) => removeBranch(d, 'look', 'disk'));
  assert.equal((at(d, 'look').branches as M[]).length, 1);
  assert.equal(layout(d)['read-disk'], undefined);
  const e = change(base, (d) => orderBranches(d, 'look', ['titles', 'disk']));
  assert.deepStrictEqual(drawing(e).frames[0].branches, ['titles', 'disk']);
  refused('name', () => orderBranches(base, 'look', ['titles', 'titles']));
  change(base, (d) => setFirst(d, 'batch', 'packaged'));
  change(base, (d) => setFirst(d, 'look', 'read-disk', 'disk'));
  refused('level', () => setFirst(base, 'batch', 'stop'));
});

test('connect and disconnect an exit, inside one level alone', () => {
  let d = change(base, (d) => connect(d, 'tell-full', 'next', 'stop'));
  d = change(d, (d) => connect(d, 'enough-room', 'case:below the floor', 'stop'));
  d = change(d, (d) => disconnect(d, 'look', 'failed'));
  assert.equal(at(d, 'look').failed, undefined);
  d = change(d, (d) => disconnect(d, 'more-tonight', 'case:more titles'));
  refused('level', () => connect(base, 'stop', 'next', 'encode'));
  refused('level', () => connect(base, 'read-disk', 'next', 'read-titles'));
  refused('level', () => connect(base, 'stop', 'next', 'nightly'));
  refused('no-exit', () => connect(base, 'stop', 'next', 'look'));
  refused('no-exit', () => connect(base, 'enough-room', 'case:none', 'look'));
  refused('no-step', () => connect(base, 'stop', 'next', 'nothing'));
});

test('move a step, resize a frame', () => {
  let d = change(base, (d) => move(d, 'batch', { x: 1000.6, y: 20 }));
  assert.deepStrictEqual(layout(d).batch, [1001, 20, 660, 240]);
  d = change(d, (d) => resize(d, 'batch', { width: 700, height: 300 }));
  assert.deepStrictEqual(layout(d).batch, [1001, 20, 700, 300]);
  refused('field', () => resize(d, 'encode', { width: 1, height: 1 }));
  refused('value', () => move(d, 'encode', { x: NaN, y: 0 }));
});

test('set a field of a step and of the flow', () => {
  let d = change(base, (d) => setField(d, 'encode', 'title', 'Encode it'));
  d = change(d, (d) => setField(d, 'encode', 'with', { id: '{item.id}', many: [1, 2] }));
  d = change(d, (d) => setField(d, 'encode', 'title', undefined));
  d = change(d, (d) => setField(d, 'enough-room', 'cases', [{ name: 'full', is: ['below'] }, { name: 'near', is: ['near'] }]));
  d = change(d, (d) => setFlowField(d, 'title', 'another: title'));
  d = change(d, (d) => setFlowField(d, 'parameters', []));
  d = change(d, (d) => setFlowField(d, 'titles', undefined));
  // A remark of what is gone goes above what is left.
  assert.ok(notes(d).parameters.above!.includes('one night does about 60'));
  refused('field', () => setField(d, 'encode', 'id', 'x'));
  refused('field', () => setField(d, 'encode', 'next', 'look'));
  refused('field', () => setField(d, 'nightly', 'command', 'portal storage'));
  refused('field', () => setFlowField(d, 'steps', []));
  for (const bad of [-0, NaN, 2 ** 60, 'a\ud800', {}]) refused('value', () => setField(d, 'encode', 'title', bad));
  refused('too-large', () => setField(d, 'hold-back', 'code', 'x'.repeat(300000)));
});

test('another order', () => {
  const d = change(base, (d) => reorder(d, 'stop', 0));
  assert.equal((d.steps as M[])[0].id, 'stop');
  change(base, (d) => reorder(d, 'hold-back', 0));
  change(base, (d) => reorder(d, 'by-hand', 0));
});

test('another id is written into every connection, value and remark that names the step', () => {
  let d = setRemark(base, 'steps/stop', { above: ['after look, not looks, {look.reason}'], beside: 'look' });
  d = change(d, (d) => rename(d, 'look', 'gather'));
  const text = write(d);
  assert.equal(at(d, 'nightly').next, 'gather');
  assert.equal((at(d, 'more-tonight').cases as M[])[0].next, 'gather');
  assert.deepStrictEqual((at(d, 'tell-failed').show as M).reason, '{gather.reason}');
  assert.deepStrictEqual(layout(d).gather, [260, 0, 380, 300]);
  assert.deepStrictEqual(notes(d)['steps/stop'], { above: ['after gather, not looks, {gather.reason}'], beside: 'gather' });
  assert.ok(notes(d)['steps/gather'], 'its own remarks go with it');
  assert.doesNotMatch(text, /(?<![\w-])look(?![\w-])/);

  let e = change(base, (d) => rename(d, 'batch', 'round'));
  assert.deepStrictEqual(at(e, 'round').progress, { done: '{round.done}', of: '{read-titles.total}' });
  e = change(e, (d) => rename(d, 'encode', 'again'));
  assert.equal(at(e, 'round').first, 'again');
  assert.equal(at(e, 'round').gives, '{again.state}');
  e = change(e, (d) => rename(d, 'read-disk', 'disk'));
  assert.equal(at(e, 'enough-room').value, '{disk.floor.state}');
  assert.equal((at(e, 'look').branches as M[])[0].first, 'disk');
  assert.deepStrictEqual(check(e), []);
  refused('twice', () => rename(e, 'disk', 'look'));
  refused('reserved', () => rename(e, 'disk', 'start'));
  refused('name', () => rename(e, 'disk', 'a.b'));
  assert.equal(rename(e, 'disk', 'disk'), e);
});

test('a remark', () => {
  let d = change(base, (d) => setRemark(d, 'steps/stop/outcome', { above: ['why  '], beside: 'so' }));
  assert.deepStrictEqual(notes(d)['steps/stop/outcome'], { above: ['why'], beside: 'so' });
  d = change(d, (d) => setRemark(d, 'steps/stop/outcome', undefined));
  assert.equal(notes(d)['steps/stop/outcome'], undefined);
  change(d, (d) => setRemark(d, 'end', { above: ['the last line'] }));
  refused('no-step', () => setRemark(d, 'steps/nothing', { beside: 'x' }));
  refused('value', () => setRemark(d, 'steps/stop', { beside: 'two\nlines' }));
});

test('tidy places every step anew, and nothing over another', () => {
  const d = change(base, tidy);
  assert.equal(Object.keys(layout(d)).length, stepIDs(base).length);
  const { cards, frames } = drawing(d);
  const boxes = [...cards.map((c) => ({ ...c, w: 168, h: 62 })), ...frames.map((f) => ({ ...f, w: f.size.width, h: f.size.height }))];
  for (const a of boxes) {
    for (const b of boxes) {
      if (a.id >= b.id || a.frame !== b.frame) continue;
      const apart = a.position.x + a.w <= b.position.x || b.position.x + b.w <= a.position.x
        || a.position.y + a.h <= b.position.y || b.position.y + b.h <= a.position.y;
      assert.ok(apart, `${a.id} over ${b.id}`);
    }
  }
  assert.deepStrictEqual(write(tidy(d)), write(d));
});

const read = (src: string) => {
  const got = parse(`flow: 1\ntitle: x\n${src}`);
  assert.ok(got.definition, JSON.stringify(got.fault));
  return got.definition;
};

test('an exit the kind lacks but the step holds is renamed, connected and disconnected', () => {
  for (const kind of ['    kind: tell\n    yes: b\n', '    next: b\n', '    kind: other\n    next: b\n']) {
    const d = read(`steps:\n  - id: a\n${kind}  - id: b\n    kind: end\n  - id: e\n    kind: end\n`);
    const exit = kind.includes('yes') ? 'yes' : 'next';
    assert.equal(at(change(d, (d) => rename(d, 'b', 'c')), 'a')[exit], 'c', kind);
    assert.equal(at(change(d, (d) => connect(d, 'a', exit, 'e')), 'a')[exit], 'e', kind);
    assert.equal(at(change(d, (d) => disconnect(d, 'a', exit)), 'a')[exit], undefined, kind);
    refused('no-exit', () => connect(d, 'a', 'late', 'e'));
    refused('no-exit', () => connect(d, 'a', 'title', 'e'));
  }
});

test('add a step on an exit whose target is gone or in another level', () => {
  const d = read('steps:\n  - id: a\n    kind: tell\n    next: gone\n    failed: inner\n  - id: f\n    kind: each\n    steps:\n      - id: inner\n        kind: end\n');
  for (const [exit, target] of [['next', 'gone'], ['failed', 'inner']]) {
    const out = change(d, (d) => addAfter(d, 'a', { id: 'new', kind: 'tell' }, { exit }));
    assert.deepStrictEqual([at(out, 'a')[exit], at(out, 'new').next], ['new', target]);
  }
});

test('resize refuses what is drawn as no frame', () => {
  const start = read('starts:\n  - id: go\n    kind: each\n');
  refused('field', () => resize(start, 'go', { width: 1, height: 1 }));
  const both = read('steps:\n  - id: a\n    branches: []\n    steps:\n      - id: b\n        kind: each\n');
  refused('field', () => resize(both, 'b', { width: 1, height: 1 }));
});

test('there are no branches to order where the step has none', () => {
  refused('field', () => orderBranches(base, 'stop', []));
});

test('the remarks of a branch go with it', () => {
  let d = setRemark(base, 'steps/look/branches/disk', { beside: 'about the disk' });
  d = change(d, (d) => removeBranch(d, 'look', 'disk'));
  assert.ok(!write(d).includes('about the disk'));
});

test('two braces are a brace, and no value for another id', () => {
  const d = setField(base, 'tell-full', 'show', { text: '{{look}} {look.reason}' });
  const out = change(d, (d) => rename(d, 'look', 'gather'));
  assert.deepStrictEqual(at(out, 'tell-full').show, { text: '{{look}} {gather.reason}' });
});

test('redo after two undos, in the order they were made', () => {
  const h = record(record(begin('a'), 'b'), 'c');
  const back = undo(undo(h));
  assert.equal(redo(back).now, 'b');
  assert.deepStrictEqual(redo(redo(back)), h);
});

test('ways back take no column, and exit rows take room', () => {
  const d = read('starts:\n  - id: go\n    kind: hand\n    next: a\nsteps:\n'
    + '  - id: a\n    kind: choose\n    cases:\n      - name: one\n        next: b\n      - name: two\n        next: c\n    otherwise: go2\n'
    + '  - id: b\n    kind: choose\n    cases:\n      - name: back\n        next: a\n      - name: more\n  - id: c\n    kind: end\n'
    + '  - id: go2\n    kind: each\n    steps: []\n    next: a\n    failed: a\n');
  const { cards, frames } = drawing(d);
  const card = (id: string) => [...cards, ...frames].find((c) => c.id === id)!.position;
  assert.deepStrictEqual([card('go').x, card('a').x, card('b').x, card('c').x], [0, 240, 480, 480]);
  assert.equal(card('c').y, card('b').y + 62 + 3 * 18 + 24, 'two cases and otherwise');
  const tall = read('steps:\n  - id: f\n    kind: each\n    steps:\n      - id: x\n        kind: tell\n      - id: y\n        kind: tell\n      - id: z\n        kind: tell\n');
  assert.equal(drawing(tall).frames[0].size.height, 48 + 3 * (62 + 18) + 2 * 24 + 8 + 18, 'the frame’s own row');
});

test('the scripts that quote an id', () => {
  const script = (id: string, code: string) => ({ id, kind: 'script', code });
  const d = {
    flow: 1, title: 'x',
    steps: [
      script('double', 'return input["look"]'),
      script('single', "return input['look']"),
      script('back', 'return input[`look`]'),
      script('longer', 'return input["look.x"] + input["a look"] + look'),
      script('remark', '# input["look"]\nreturn 1 # "look"'),
      script('divided', 'x = 4 // 2; return input["look"]'),
      script('long', '""" it\'s # one\n """\nreturn input["look"]'),
      { id: 'told', kind: 'tell', code: '"look"' },
    ],
  };
  assert.deepStrictEqual(scriptsNaming(d, 'look'), ['double', 'single', 'back', 'divided', 'long']);
  const begun = performance.now();
  scriptsNaming({ flow: 1, title: 'x', steps: [script('s', '"\\'.repeat(100000))] }, 'look');
  assert.ok(performance.now() - begun < 500);
});

test('undo and redo go over typed code too, a fault among it, up to the limit', () => {
  let h = begin(campaign);
  h = record(h, 'flow: [');
  h = record(h, 'flow: [');
  assert.equal(h.past.length, 1);
  h = record(h, write(base));
  assert.equal(undo(h).now, 'flow: [');
  assert.equal(undo(undo(h)).now, campaign);
  assert.equal(undo(undo(undo(h))).now, campaign);
  assert.equal(redo(undo(undo(h))).now, 'flow: [');
  assert.equal(record(undo(h), 'x').future.length, 0);
  assert.equal(redo(h), h);
  for (let i = 0; i <= HISTORY_LIMIT + 5; i++) h = record(h, String(i));
  assert.equal(h.past.length, HISTORY_LIMIT);
});
