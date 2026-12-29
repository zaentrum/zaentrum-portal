// The view list (R.C46): the order of the flow, what each step calls, its
// problems and its remark.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { isKey, keyOf } from './automations.ts';
import { parse } from './flow/read.ts';
import type { Definition } from './flow/form.ts';
import { allOf, listOf, marksOf, remarksOf, shown } from './flowList.ts';

const definition = (code: string): Definition => {
  const read = parse(code);
  assert.ok(!read.fault, code);
  return read.definition;
};

const FLOW = `flow: 1
title: x

starts:
  - id: nightly
    kind: schedule
    cron: 0 3 * * *
    next: first

steps:
  - id: last
    kind: end
    outcome: failed
    reason: no-answer

  - id: each-one
    kind: each
    in: "{first.rows}"
    first: inner
    next: last
    steps:
      # inside
      - id: inner
        kind: wait
        for: 15m

  - id: first
    kind: choose
    title: which
    value: "{first.floor.state}"
    cases:
      - name: below
        is: [below]
        next: each-one
    otherwise: last

  - id: alone
    kind: action
    command: catalog failed
`;

test('the steps stand in the order of the flow, numbered, a frame’s in it', () => {
  const list = listOf(definition(FLOW));
  assert.deepEqual(
    allOf(list).map((e) => [e.id, e.number, e.calls]),
    [
      ['nightly', undefined, ['every day, 03:00']],
      ['first', 1, ['first.floor.state']],
      ['each-one', 2, ['first.rows']],
      ['inner', 3, ['15 minutes']],
      ['last', 4, ['failed', 'no answer']],
      // Nothing leads to it: it comes last.
      ['alone', 5, ['catalog failed']],
    ],
  );
  assert.equal(list[1].title, 'which');
  assert.deepEqual(
    list[1].exits.map((x) => [x.name, x.to]),
    [['below', 'each-one'], ['otherwise', 'last']],
  );
  assert.deepEqual(list[2].steps?.map((e) => e.id), ['inner']);
});

test('a way back is followed once', () => {
  const list = listOf(definition('flow: 1\ntitle: x\n\nstarts:\n  - id: go\n    kind: hand\n    next: a\n\nsteps:\n  - id: a\n    kind: action\n    next: b\n\n  - id: b\n    kind: action\n    next: a\n'));
  assert.deepEqual(list.map((e) => e.id), ['go', 'a', 'b']);
});

const ids = (code: string) => allOf(listOf(definition(code))).map((e) => e.id);

test('a step that several branches lead to is numbered after the last of them', () => {
  const code = `flow: 1
title: x

starts:
  - id: go
    kind: hand
    next: ask

steps:
  - id: ask
    kind: choose
    value: "{go.by}"
    cases:
      - name: one
        is: [one]
        next: join
      - name: two
        is: [two]
        next: two
    otherwise: three

  - id: join
    kind: action
    next: after

  - id: after
    kind: action

  - id: two
    kind: action
    next: join

  - id: three
    kind: action
    next: join
`;
  assert.deepEqual(ids(code), ['go', 'ask', 'two', 'three', 'join', 'after']);
});

test('two starts that meet: what each leads to stands before what both lead to', () => {
  const code = 'flow: 1\ntitle: x\n\nstarts:\n  - id: go\n    kind: hand\n    next: a\n\n  - id: night\n    kind: schedule\n    next: b\n\nsteps:\n  - id: a\n    kind: action\n    next: c\n\n  - id: c\n    kind: action\n\n  - id: b\n    kind: action\n    next: c\n';
  assert.deepEqual(ids(code), ['go', 'night', 'a', 'b', 'c']);
});

test('a frame’s steps stand in the order from its first', () => {
  const code = 'flow: 1\ntitle: x\n\nstarts:\n  - id: go\n    kind: hand\n    next: rows\n\nsteps:\n  - id: rows\n    kind: each\n    in: "{go.rows}"\n    first: one\n    steps:\n      - id: two\n        kind: action\n\n      - id: one\n        kind: action\n        next: two\n';
  assert.deepEqual(ids(code), ['go', 'rows', 'one', 'two']);
});

test('a value alone in braces is shown without them', () => {
  assert.equal(shown('{read.floor.state}'), 'read.floor.state');
  assert.equal(shown('{item}'), 'item');
  assert.equal(shown('at {a.b} and {c.d}'), 'at {a.b} and {c.d}');
  assert.equal(shown(['{a.b}', 3]), 'a.b, 3');
  assert.equal(shown(undefined), '');
});

test('problems stand at their step by its title and the field’s word', () => {
  const d = definition(FLOW);
  assert.deepEqual(
    marksOf(d, [
      { path: 'steps/first/value', code: 'later' },
      { path: 'starts/nightly/cron', code: 'form' },
      { path: 'steps/alone', code: 'not-reached' },
      { path: 'starts', code: 'no-start' },
      { path: 'steps/each-one/steps/inner/for', code: 'a-code-of-tomorrow' },
    ]),
    [
      { of: 'which', id: 'first', field: 'value', word: 'value from: later step', hint: false },
      { of: 'nightly', id: 'nightly', field: 'written form', word: 'value: not allowed', hint: false },
      { of: 'alone', id: 'alone', field: '', word: 'not reached', hint: true },
      { of: '', id: '', field: 'starts', word: 'start: missing', hint: false },
      { of: 'inner', id: 'inner', field: 'after', word: 'a-code-of-tomorrow', hint: false },
    ],
  );
});

test('a choice without a case is missing by its own word, any other missing thing by the value’s', () => {
  const d = definition(FLOW);
  const word = (path: string) => marksOf(d, [{ path, code: 'missing' }])[0].word;
  assert.equal(word('steps/first/cases'), 'case: missing');
  assert.equal(word('steps/each-one/steps/inner/cases'), 'case: missing');
  assert.equal(word('steps/first/value'), 'value: missing');
  assert.equal(word('steps/first/cases/one/is'), 'value: missing');
  assert.equal(word('steps/first/show/cases'), 'value: missing');
  assert.equal(word('parameters/cases'), 'value: missing');
});

test('a step with a remark is marked, in a frame too', () => {
  assert.deepEqual([...remarksOf(definition(FLOW))], ['inner']);
});

test('a name is made from a title as it is typed', () => {
  assert.equal(keyOf('My sweep'), 'my-sweep');
  assert.equal(keyOf('  Night: Re-encode!  '), 'night-re-encode');
  assert.equal(keyOf('Über Nacht räumen'), 'uber-nacht-raumen');
  assert.equal(keyOf('重新'), '');
  const long = keyOf(`${'a'.repeat(31)} b and more`);
  assert.equal(long, 'a'.repeat(31));
  assert.ok(isKey(long));
  assert.equal(isKey('a-'), false);
  assert.equal(isKey('A'), false);
  assert.equal(isKey(''), false);
  assert.equal(isKey('a'.repeat(33)), false);
});
