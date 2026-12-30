// The code view's text: what another view's change writes into it, the step a
// line belongs to, what is folded, and the signs that can't be seen.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { changesBetween, entryAt, layoutFold, normalized, titleOfCode, unseen, type Splice } from './codeText.ts';
import { parse } from './flow/read.ts';

// The splices applied to the old text, from its end.
const applied = (old: string, changes: Splice[]): string => [...changes].reverse().reduce((s, c) => s.slice(0, c.from) + c.insert + s.slice(c.to), old);

test('R.C53 the title a file says is one line, and none where the code has a fault', () => {
  assert.equal(titleOfCode('flow: 1\ntitle: "a b" # c\n'), 'a b');
  assert.equal(titleOfCode('flow: 1\ntitle: |\n  a\n  b\n'), 'a b');
  assert.equal(titleOfCode('flow: 1\n'), '');
  assert.equal(titleOfCode('flow: 1\ntitle: 5\n'), '');
  assert.equal(titleOfCode('- title: a\n'), '');
});

test('R.C46 a change writes only what differs, and makes the other text', () => {
  const old = 'flow: 1\ntitle: a\n\nsteps:\n  - id: one\n    next: two\n  - id: two\n';
  const next = 'flow: 1\ntitle: b\n\nsteps:\n  - id: one\n    next: two\n  - id: two\n    name: last\n';
  const changes = changesBetween(old, next);
  assert.equal(applied(old, changes), next);
  assert.deepEqual(
    changes.map((c) => [old.slice(c.from, c.to), c.insert]),
    [
      ['a', 'b'],
      ['', '    name: last\n'],
    ],
  );
  assert.deepEqual(changesBetween(old, old), []);
});

test('R.C46 any two texts: the splices stand apart, in order, and make the second of the first', () => {
  let seed = 7;
  const below = (n: number) => (seed = (seed * 48271) % 2147483647) % n;
  const text = () => Array.from({ length: below(30) }, () => ['a', 'b: 1', '  c', '', '  - d', 'e # f'][below(6)]).join('\n') + (below(2) ? '\n' : '');
  for (let i = 0; i < 2000; i++) {
    const old = text();
    const next = text();
    const changes = changesBetween(old, next);
    let at = 0;
    for (const c of changes) {
      assert.ok(c.from >= at && c.to >= c.from, JSON.stringify([old, next, changes]));
      at = c.to;
    }
    assert.equal(applied(old, changes), next, JSON.stringify([old, next]));
  }
});

test('R.C46 past the most it walks, the middle is written as one', () => {
  const old = Array.from({ length: 2000 }, (_, i) => `a${i}\n`).join('');
  const next = Array.from({ length: 2000 }, (_, i) => `b${i}\n`).join('');
  const changes = changesBetween(old, next);
  assert.equal(changes.length, 1);
  assert.equal(applied(old, changes), next);
});

test('R.C46 every line of the text ends with one line feed', () => {
  assert.equal(normalized('a\r\nb\rc\n'), 'a\nb\nc\n');
});

const FLOW = `flow: 1
title: t

starts:
  - id: by-hand
    kind: hand
    next: one

steps:
  # the first
  - id: one
    kind: wait
    for: 5m

  - id: two
    kind: wait
    for: 5m

layout:
  one: [0, 0]
  # below
  two: [0, 100]
`;

test('R.C46 the start or step a line belongs to', () => {
  const read = parse(FLOW);
  assert.ok(!read.fault, JSON.stringify(read.fault));
  const at = (line: number) => entryAt(FLOW, read.lines, line);
  assert.equal(at(1), '');
  assert.equal(at(5), 'by-hand');
  assert.equal(at(7), 'by-hand');
  // An empty line belongs to what stands before, a remark to what stands after.
  assert.equal(at(8), 'by-hand');
  assert.equal(at(10), 'one');
  assert.equal(at(13), 'one');
  assert.equal(at(14), 'one');
  assert.equal(at(17), 'two');
  assert.equal(at(19), '');
});

test('R.C46 layout is folded from behind its colon to the end of its last line', () => {
  const fold = layoutFold(FLOW)!;
  assert.equal(FLOW.slice(0, fold.from).endsWith('\nlayout:'), true);
  assert.equal(FLOW.slice(fold.to), '\n');
  assert.deepEqual([fold.first, fold.last], [19, 22]);
  assert.equal(layoutFold('flow: 1\n'), null);
  assert.equal(layoutFold('layout:\n'), null);
  assert.equal(layoutFold('title: "layout:"\nsteps:\n  layout:\n    a: 1\n'), null);
  // It ends where the next field of the flow begins, a blank line or not.
  const before = 'layout:\n  a: [0, 0]\n\ntitle: x\n  # not one of its lines\n';
  const short = layoutFold(before)!;
  assert.equal(before.slice(short.from, short.to), '\n  a: [0, 0]');
  assert.deepEqual([short.first, short.last], [1, 2]);
});

test('R.C46 signs that can’t be seen are shown; the plain space, the tab and the line break aren’t signs', () => {
  const found = (s: string) => s.match(unseen())?.length ?? 0;
  assert.equal(found(' \t\n'), 0);
  assert.equal(found('a\u00a0b\u200bc\u202ed\u2028e\u0007f'), 5);
  // A format sign the platform's own table doesn't name is one too.
  assert.equal(found('a\u06ddb'), 1);
  assert.equal(found('é 中 😀 –'), 0);
});
