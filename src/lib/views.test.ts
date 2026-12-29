// The views show the same definition after every change (R.C46): a change of the
// drawing or the list goes through the session and is written into the field of
// the view code; what is typed there goes through the session too. Undo goes
// back over all of them.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { EditorState } from '@codemirror/state';
import { changesBetween, normalized } from './codeText.ts';
import { Draft, type DraftDoc, type DraftIo } from './draft.ts';
import { PAUSE_MS, READ_MS, Session, seenBy } from './editing.ts';
import { entries, str, type Definition } from './flow/form.ts';
import { HISTORY_LIMIT } from './flow/history.ts';
import * as model from './flow/model.ts';
import { parse } from './flow/read.ts';
import { write } from './flow/write.ts';

const EMPTY = write({ flow: 1, title: 'x', starts: [], steps: [] });

// A session with a clock and a timer of the test's own, and the field beside it,
// kept as the view code keeps it.
function editor(code: string) {
  const doc = (): DraftDoc => ({ name: 'own.x', revision: 1, code, fault: null, problems: [], noAnswer: [], same: false });
  const io: DraftIo = {
    get: async () => doc(),
    put: async () => doc(),
    drop: async () => doc(),
    base: async () => code,
    refusal: () => null,
    keep: () => {},
    after: () => () => {},
  };
  const clock = { now: 0 };
  let due: { run: () => void; at: number } | null = null;
  const session = new Session(
    new Draft(io, doc(), code),
    () => clock.now,
    (run, ms) => {
      const it = (due = { run, at: clock.now + ms });
      return () => {
        if (due === it) due = null;
      };
    },
  );
  const field = { state: EditorState.create({ doc: normalized(code) }) };
  session.subscribe(() => {
    const changes = changesBetween(field.state.doc.toString(), normalized(session.get().editing.history.now));
    if (changes.length) field.state = field.state.update({ changes }).state;
  });
  const wait = (ms: number) => {
    clock.now += ms;
    if (due && due.at <= clock.now) {
      const { run } = due;
      due = null;
      run();
    }
  };
  // A key in the field: what it holds now goes to the session.
  const key = (from: number, to: number, insert: string) => {
    field.state = field.state.update({ changes: { from, to, insert }, selection: { anchor: from + insert.length } }).state;
    session.type(field.state.doc.toString());
  };
  return { session, field, wait, key };
}

test('R.C46 what is typed is read once the keys rest, every other change at once', () => {
  const { session, key, wait } = editor(EMPTY);
  const seen = seenBy(session);
  const at = EMPTY.indexOf('x');
  key(at, at + 1, 'a');
  assert.equal(session.get().read, EMPTY);
  assert.equal(session.get().draft.code, session.get().editing.history.now);
  const first = seen();
  assert.deepEqual([first.unsaved, first.canUndo, first.read], [true, true, EMPTY]);
  wait(READ_MS - 1);
  key(at + 1, at + 1, 'b');
  // Nothing of the page changes while the keys go on.
  assert.equal(seen(), first);
  wait(READ_MS - 1);
  assert.equal(session.get().read, EMPTY);
  wait(1);
  assert.equal(session.get().read, EMPTY.replace('x', 'ab'));
  assert.notEqual(seen(), first);
  // One step, taken back at once and read at once.
  assert.equal(session.get().editing.history.past.length, 1);
  session.undo();
  assert.equal(session.get().read, EMPTY);
  // A pause of a second makes what follows a step of its own.
  key(at, at + 1, 'c');
  wait(PAUSE_MS);
  key(at + 1, at + 1, 'd');
  assert.equal(session.get().editing.history.past.length, 2);
  // A change elsewhere takes what was typed with it, and nothing waits after it.
  session.change((d) => model.setFlowField(d, 'fills', true));
  assert.equal(session.get().read, session.get().editing.history.now);
  assert.match(session.get().read, /title: cd\n/);
});

test('R.C46 another admin’s draft taken is told to the page, so that an open form starts anew', async () => {
  const { session } = editor(EMPTY);
  const seen = seenBy(session);
  const before = seen();
  await session.draft.takeTheirs();
  assert.notEqual(seen(), before);
  assert.equal(seen().theirs, before.theirs + 1);
});

test('R.C46 typing back to what stood before a step leaves the step before it alone', () => {
  const { session, key, wait } = editor(EMPTY);
  const at = EMPTY.indexOf('x');
  key(at, at + 1, 'a');
  wait(PAUSE_MS);
  key(at + 1, at + 1, 'b');
  key(at + 1, at + 2, '');
  key(at + 1, at + 1, 'c');
  assert.match(session.get().editing.history.now, /title: ac\n/);
  session.undo();
  assert.match(session.get().editing.history.now, /title: a\n/);
  session.undo();
  assert.equal(session.get().editing.history.now, EMPTY);
});

test('R.C46 300 random changes, each in a view: the three show the same after each, undone to the beginning and redone to the end', () => {
  let seed = 29;
  const rnd = (n: number) => {
    seed = (seed + 0x6d2b79f5) | 0;
    let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
    t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
    return ((t ^ (t >>> 14)) >>> 0) % n;
  };
  const pick = <T>(a: readonly T[]): T => a[rnd(a.length)];
  const texts = ['on', 'null', 'a: b', 'a #b', '"', "it's", '- a', '{s.a}', '😀', 'x'.repeat(40)];
  const ids = (d: Definition, of: 'starts' | 'steps') => entries(d[of]).map((e) => str(e.id));
  const all = (d: Definition) => [...ids(d, 'starts'), ...ids(d, 'steps')];
  const some = (list: string[]) => (list.length ? pick(list) : 'none');

  const { session, field, wait, key } = editor(EMPTY);
  const codes = [EMPTY];
  const done = { drawing: 0, list: 0, code: 0 };
  let kept = 0;
  for (let tries = 0; codes.length <= 300; tries++) {
    assert.ok(tries < 5000, 'too many changes that change nothing');
    wait(PAUSE_MS);
    assert.ok(!parse(session.get().editing.history.now).fault);
    const view = pick(['drawing', 'list', 'code'] as const);
    const before = session.get().editing.history.now;
    // The cursor at a place of a line, to see it stay.
    const lines = before.split('\n');
    const on = rnd(lines.length);
    const column = rnd(lines[on].length + 1);
    field.state = field.state.update({ selection: { anchor: field.state.doc.line(on + 1).from + column } }).state;
    try {
      if (view === 'drawing')
        session.change(
          pick([
            (d: Definition) => model.addStep(d, { id: model.freeID(d, 's'), kind: pick(['action', 'choose', 'wait', 'tell', 'end']) }),
            (d: Definition) => model.addStart(d, { id: model.freeID(d, 'go'), kind: pick(['hand', 'schedule']) }),
            (d: Definition) => model.connect(d, some(all(d)), pick(['next', 'failed', 'late']), some(ids(d, 'steps'))),
            (d: Definition) => model.move(d, some(all(d)), { x: rnd(900), y: rnd(900) }),
            model.tidy,
          ]),
        );
      else if (view === 'list')
        session.change(
          pick([
            (d: Definition) => model.removeStep(d, some(all(d))),
            (d: Definition) => model.addAfter(d, some(all(d)), { id: model.freeID(d, 'n'), kind: 'action' }),
            (d: Definition) => model.setField(d, some(all(d)), 'title', pick([undefined, ...texts])),
            (d: Definition) => model.rename(d, some(all(d)), model.freeID(d, 'r')),
          ]),
        );
      else if (rnd(2)) {
        // A remark, typed on a line of its own.
        const line = field.state.doc.line(1 + rnd(field.state.doc.lines));
        key(line.from, line.from, `${/^ */.exec(line.text)![0]}# r${tries}\n`);
      } else {
        // The flow's title, typed letter by letter.
        const line = [...Array(field.state.doc.lines).keys()].map((i) => field.state.doc.line(i + 1)).find((l) => l.text.startsWith('title:'))!;
        key(line.from, line.to, 'title: t');
        for (const letter of String(tries)) {
          const end = field.state.doc.lineAt(line.from).to;
          key(end, end, letter);
        }
      }
    } catch (e) {
      assert.ok(e instanceof model.Refused, (e as Error).stack);
      continue;
    }
    const after = session.get().editing.history.now;
    if (after === before) continue;
    // A remark where the reader takes none: the text has a fault. It is taken
    // back, as a person would.
    if (parse(after).fault) {
      session.undo();
      continue;
    }
    wait(READ_MS);
    // The three: the field's text, and the definition the drawing and the list
    // are made from.
    assert.equal(field.state.doc.toString(), after, view);
    assert.equal(session.get().read, after, view);
    assert.equal(session.get().draft.code, after, view);
    // A change from elsewhere leaves the cursor on its line's text.
    if (view !== 'code') {
      const text = lines[on];
      const now = after.split('\n');
      if (lines.filter((l) => l === text).length === 1 && now.filter((l) => l === text).length === 1) {
        const head = field.state.doc.lineAt(field.state.selection.main.head);
        assert.equal(head.text, text, `${view}:\n${before}\n${after}`);
        assert.equal(field.state.selection.main.head - head.from, column);
        kept++;
      }
    }
    codes.push(after);
    done[view]++;
    // As many as the history keeps: back to the very beginning, and forth.
    if (codes.length === HISTORY_LIMIT + 1) backAndForth();
  }
  assert.ok(done.drawing > 60 && done.list > 60 && done.code > 60, JSON.stringify(done));
  assert.ok(kept > 60, `${kept}`);
  // And from the end, as far back as it keeps.
  backAndForth();

  function backAndForth() {
    const from = codes.length - 1 - HISTORY_LIMIT;
    for (let i = codes.length - 2; i >= from; i--) {
      session.undo();
      assert.equal(field.state.doc.toString(), codes[i]);
      assert.equal(session.get().read, codes[i]);
    }
    assert.equal(session.get().editing.history.past.length, 0);
    for (let i = from + 1; i < codes.length; i++) {
      session.redo();
      assert.equal(field.state.doc.toString(), codes[i]);
      assert.equal(session.get().read, codes[i]);
    }
    assert.equal(session.get().editing.history.future.length, 0);
  }
});
