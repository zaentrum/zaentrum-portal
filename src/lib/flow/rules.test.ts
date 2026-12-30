// node --test: rules of the reader and the check that no shared text holds.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { type Installation, check } from './check.ts';
import { parse } from './read.ts';

const read = (src: string) => {
  const got = parse(`flow: 1\ntitle: x\n${src}`);
  assert.ok(got.definition, JSON.stringify(got.fault));
  return got.definition;
};
const found = (src: string, code: string, inst: Installation | null = null) =>
  check(read(src), inst).filter((p) => p.code === code).map((p) => p.path);

test('a secret is one through the list an each walks', () => {
  const src = 'steps:\n  - id: a\n    kind: action\n    command: portal token\n    next: e\n'
    + '  - id: e\n    kind: each\n    in: "{a.list}"\n    first: t\n    steps:\n'
    + '      - id: t\n        kind: tell\n        show:\n          v: "{item.token}"\n          w: "{item.name}"\n';
  assert.deepStrictEqual(found(src, 'secret', { commands: { 'portal token': { secrets: ['list.token'] } } }), ['steps/e/steps/t/show/v']);
});

test('who answered an ask is a person’s name: it goes into no command, when goes', () => {
  const call = (id: string, value: string, next: string) =>
    `  - id: ${id}\n    kind: action\n    command: other do\n    with:\n      who: "${value}"\n    next: ${next}\n`;
  const src = 'steps:\n  - id: a\n    kind: ask\n    show:\n      n: x\n    yes: b\n' + call('b', '{a.by}', 'c') + call('c', '{a}', 'd') + call('d', '{a.at}', 's')
    + '  - id: s\n    kind: script\n    calls: [other do]\n    code: x\n    next: t\n  - id: t\n    kind: tell\n    show:\n      by: "{a.by}"\n';
  assert.deepStrictEqual(found(src, 'other-service', { commands: { 'other do': { data: [] } } }), ['steps/b/with/who', 'steps/c/with/who', 'steps/s/calls']);
});

test('the progress of a step reads that step’s own answer', () => {
  const src = 'steps:\n  - id: a\n    kind: action\n    command: portal token\n    progress:\n      done: "{a.done}"\n      of: "{a.total}"\n';
  assert.deepStrictEqual(found(src, 'later'), []);
});

test('decision points that start a flow count by point and by where they lead', () => {
  const starts = ([point, next]: string[], i: number) => `  - id: s${i}\n    kind: point\n    point: ${point}\n    next: ${next}\n`;
  const inst = { points: { 'catalog.p': ['now'], 'catalog.q': ['go-on'] } };
  // The first leads elsewhere with one of the two points, and b is led to by both.
  for (const [first, outcome] of [['catalog.p', 'go-on'], ['catalog.q', 'now']]) {
    const src = 'starts:\n' + [[first, 'a'], ['catalog.p', 'b'], ['catalog.q', 'b']].map(starts).join('')
      + `steps:\n  - id: a\n    kind: end\n    outcome: done\n  - id: b\n    kind: answer\n    outcome: ${outcome}\n`;
    assert.deepStrictEqual(found(src, 'no-outcome', inst), ['steps/b/outcome'], first);
  }
});

test('a place of the layout is in whole numbers', () => {
  assert.deepStrictEqual(parse('flow: 1\nlayout:\n  a: [1.5, 2]\n').fault, { line: 3, code: 'position' });
});
