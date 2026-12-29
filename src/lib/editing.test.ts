// What the editor does to a draft (R.C46): one definition, changed by the
// functions of flow/model.ts, the history over the writer's code, and a step
// back as what a person did.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Draft, type DraftDoc, type DraftIo } from './draft.ts';
import { PAUSE_MS, Session, applied, back, editing, left } from './editing.ts';
import { entries, str, type Definition, type M } from './flow/form.ts';
import * as model from './flow/model.ts';
import { parse } from './flow/read.ts';
import { write } from './flow/write.ts';

const EMPTY = write({ flow: 1, title: 'x', starts: [], steps: [] });
const titled = (title: string) => (d: Definition) => model.setFlowField(d, 'title', title);
const titleOf = (code: string) => (parse(code) as { definition: Definition }).definition.title;

test('what is typed in one field is one step until it is left or nothing is typed for a second', () => {
  let e = editing(EMPTY);
  e = applied(e, titled('a'), 0, 'title');
  e = applied(e, titled('ab'), 500, 'title');
  e = applied(e, titled('abc'), 900, 'title');
  assert.equal(e.history.past.length, 1);
  // A second after the last key.
  e = applied(e, titled('abcd'), 900 + PAUSE_MS, 'title');
  assert.equal(e.history.past.length, 2);
  e = left(e);
  e = applied(e, titled('abcde'), 2000, 'title');
  assert.equal(e.history.past.length, 3);
  // Another field, and a change that is no typing, are steps of their own.
  e = applied(e, (d) => model.setFlowField(d, 'fills', true), 2001);
  e = applied(e, titled('abcdef'), 2002, 'title');
  assert.equal(e.history.past.length, 5);
  assert.equal(titleOf(back(back(back(e))).history.now), 'abcd');
});

test('typing back to what stood before leaves no step', () => {
  let e = editing(EMPTY);
  e = applied(e, titled('xy'), 0, 'title');
  e = applied(e, titled('x'), 10, 'title');
  assert.equal(e.history.past.length, 0);
  assert.equal(e.history.now, EMPTY);
});

test('a change that changes nothing does not rewrite hand-written code', () => {
  const byHand = '# mine\nflow: 1\ntitle:   x\nstarts: []\nsteps: []\n';
  const e = applied(editing(byHand), titled('x'), 0);
  assert.equal(e.history.now, byHand);
  assert.equal(e.history.past.length, 0);
});

test('code with a fault takes no change', () => {
  const e = editing('flow: 1\ntitle: x\nstarts: nonsense\n');
  assert.equal(applied(e, titled('y'), 0), e);
});

function session(code: string) {
  const server = { code, revision: 1 };
  const doc = (): DraftDoc => ({ name: 'own.x', revision: server.revision, code: server.code, fault: null, problems: [], noAnswer: [], same: false });
  const io: DraftIo = {
    get: async () => doc(),
    put: async () => doc(),
    drop: async () => doc(),
    base: async () => code,
    refusal: () => null,
    keep: () => {},
    // Nothing is sent while these tests run.
    after: () => () => {},
  };
  const draft = new Draft(io, doc(), code);
  return { server, draft, session: new Session(draft, () => 0) };
}

test('undo never takes back another admin’s change', async () => {
  const s = session(EMPTY);
  s.session.change(titled('mine'));
  assert.equal(s.session.get().editing.history.past.length, 1);
  // Saved, and then another saves over it.
  await s.draft.retry();
  s.server.code = write({ flow: 1, title: 'theirs', starts: [], steps: [] });
  s.server.revision = 5;
  await s.draft.takeTheirs();
  assert.equal(titleOf(s.session.get().editing.history.now), 'theirs');
  s.session.undo();
  assert.equal(titleOf(s.session.get().editing.history.now), 'theirs');
  assert.equal(s.session.get().draft.code, s.server.code);
});

test('200 random changes by the page’s own functions are read back, undone to the beginning and redone to the end', () => {
  let seed = 46;
  const rnd = (n: number) => {
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) % n;
  };
  const pick = <T>(a: readonly T[]): T => a[rnd(a.length)];
  const texts = ['on', 'null', 'a: b', 'a #b', '"', "it's", '- a', 'two\nlines', '{s.a}', '😀', 'x'.repeat(40)];
  const ids = (d: Definition, of: 'starts' | 'steps') => entries(d[of]).map((e) => str(e.id));
  const all = (d: Definition) => [...ids(d, 'starts'), ...ids(d, 'steps')];

  const { session: s } = session(EMPTY);
  const codes = [EMPTY];
  const done: Record<string, number> = {};
  for (let tries = 0; codes.length <= 200; tries++) {
    assert.ok(tries < 5000, 'too many changes that change nothing');
    const read = parse(s.get().editing.history.now);
    assert.ok(!read.fault);
    const d = read.definition;
    const some = (list: string[]) => (list.length ? pick(list) : 'none');
    const kinds: [string, (d: Definition) => Definition][] = [
      ['start', (d) => model.addStart(d, { id: model.freeID(d, 'go'), kind: pick(['hand', 'schedule']) })],
      ['step', (d) => model.addStep(d, { id: model.freeID(d, 's'), kind: pick(['action', 'choose', 'wait', 'tell', 'end']) })],
      ['after', (d) => model.addAfter(d, some(all(d)), { id: model.freeID(d, 'n'), kind: 'action' })],
      ['connect', (d) => model.connect(d, some(all(d)), pick(['next', 'failed', 'late']), some(ids(d, 'steps')))],
      ['disconnect', (d) => model.disconnect(d, some(all(d)), 'next')],
      ['remove', (d) => model.removeStep(d, some(all(d)))],
      ['move', (d) => model.move(d, some(all(d)), { x: rnd(900), y: rnd(900) })],
      ['field', (d) => model.setField(d, some(all(d)), 'title', pick([undefined, ...texts.filter((t) => !t.includes('\n'))]))],
      ['flow', (d) => model.setFlowField(d, 'title', pick(texts.filter((t) => !t.includes('\n'))))],
      ['rename', (d) => model.rename(d, some(all(d)), model.freeID(d, 'r'))],
      ['remark', (d) => model.setRemark(d, `steps/${some(ids(d, 'steps'))}`, rnd(3) ? { above: [pick(texts.filter((t) => !t.includes('\n')))] } : undefined)],
      ['tidy', model.tidy],
    ];
    const [name, change] = pick(kinds);
    // A flow that grows without end says little: more is taken out of a big one.
    if (all(d).length > 14 && (name === 'step' || name === 'after')) continue;
    const before = s.get().editing.history.now;
    try {
      s.change(change);
    } catch (e) {
      assert.ok(e instanceof model.Refused, `${name}: ${(e as Error).stack}`);
      continue;
    }
    const after = s.get().editing.history.now;
    if (after === before) continue;
    const back = parse(after);
    assert.ok(!back.fault, `${name} wrote code that can't be read:\n${after}`);
    assert.equal(write(back.definition), after, name);
    assert.equal(s.get().draft.code, after);
    codes.push(after);
    done[name] = (done[name] ?? 0) + 1;
  }
  assert.deepEqual(Object.keys(done).sort(), ['after', 'connect', 'disconnect', 'field', 'flow', 'move', 'remark', 'remove', 'rename', 'start', 'step', 'tidy']);
  for (let i = codes.length - 2; i >= 0; i--) {
    s.undo();
    assert.equal(s.get().editing.history.now, codes[i]);
    assert.equal(s.get().draft.code, codes[i]);
  }
  s.undo();
  assert.equal(s.get().editing.history.now, codes[0]);
  for (let i = 1; i < codes.length; i++) {
    s.redo();
    assert.equal(s.get().editing.history.now, codes[i]);
  }
  assert.equal((s.get().editing.history.future as string[]).length, 0);
  assert.ok((entries((parse(codes.at(-1)!) as { definition: M }).definition.steps)).length > 0);
});
