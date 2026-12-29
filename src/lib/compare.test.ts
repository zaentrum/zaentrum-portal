import assert from 'node:assert/strict';
import { test } from 'node:test';
import { MOST_FILE, differences, fileName, fileText, withoutLayout } from './compare.ts';
import { parse } from './flow/read.ts';

const flow = (code: string) => {
  const read = parse(code);
  assert.ok('definition' in read, 'the code is read');
  return read.definition;
};

const OLDER = `flow: 1
title: mine

starts:
  - id: by-hand
    kind: hand
    next: look

steps:
  - id: look
    kind: action
    command: catalog failed
    next: each-one

  - id: each-one
    kind: each
    in: "{look.items}"
    first: again
    steps:
      - id: again
        kind: action
        command: catalog retry all
    next: told

  - id: told
    kind: tell
    title: tried again
    show:
      "failed": "{look.failedTotal}"

layout:
  by-hand: [0, 0]
  look: [216, 0]
  each-one: [432, 0]
  again: [8, 56]
  told: [864, 0]
`;

test('R.C53 code is compared without layout', () => {
  assert.equal(withoutLayout(OLDER), OLDER.slice(0, OLDER.indexOf('\nlayout:')));
  // A step moved on the drawing, and nothing else: nothing differs.
  assert.equal(withoutLayout(OLDER), withoutLayout(OLDER.replace('told: [864, 0]', 'told: [900, 40]')));
  assert.equal(withoutLayout(OLDER), withoutLayout(OLDER.replace(/\n/g, '\r\n')));
  // What stands behind the places stays.
  assert.equal(withoutLayout('flow: 1\nlayout:\n  a: [0, 0]\ntitle: x\n'), 'flow: 1\ntitle: x\n');
  // Spaces at the end of a line are the line's: in a text of "|" they differ.
  assert.equal(withoutLayout('code: |\n  a  \n  b\t\n'), 'code: |\n  a  \n  b\t\n');
  assert.equal(withoutLayout(''), '');
});

test('R.C53 the steps of the later flow are new or changed, and those gone are listed with their exits', () => {
  const later = OLDER.replace('command: catalog retry all', 'command: catalog retry one')
    .replace('    next: told\n', '    next: waited\n')
    .replace(/  - id: told\n(    .*\n|      .*\n)+/, '  - id: waited\n    kind: wait\n    for: 1h\n')
    .replace('  told: [864, 0]\n', '');
  const d = differences(flow(OLDER), flow(later));
  // The frame is changed by its own exit; the step in it by its command.
  assert.deepEqual([...d.marks].sort(), [
    ['again', 'changed'],
    ['each-one', 'changed'],
    ['waited', 'new'],
  ]);
  const nowhere = [{ name: 'next', to: '' }, { name: 'failed', to: '' }];
  assert.deepEqual(d.gone, [{ id: 'told', start: false, kind: 'tell', title: 'tried again', exits: nowhere }]);
  // The other way round, what was gone is new, and where its exits led is said.
  const back = differences(flow(later), flow(OLDER));
  assert.equal(back.marks.get('told'), 'new');
  assert.deepEqual(back.gone.map((g) => [g.id, g.kind]), [['waited', 'wait']]);
});

test('R.C53 a step that goes into a frame is changed, its frame is not', () => {
  const later = OLDER.replace('    next: each-one\n', '    next: each-one\n\n  - id: note\n    kind: tell\n    title: n\n');
  const inside = OLDER.replace('        command: catalog retry all\n', '        command: catalog retry all\n      - id: note\n        kind: tell\n        title: n\n');
  const d = differences(flow(later), flow(inside));
  assert.deepEqual([...d.marks], [['note', 'changed']]);
  assert.deepEqual(d.gone, []);
});

test('R.C53 a gone step names where each exit led', () => {
  const later = OLDER.replace(/  - id: look\n(    .*\n)+\n/, '').replace('    next: look\n', '    next: each-one\n');
  const d = differences(flow(OLDER), flow(later));
  const exits = [{ name: 'next', to: 'each-one' }, { name: 'late', to: '' }, { name: 'failed', to: '' }];
  assert.deepEqual(d.gone, [{ id: 'look', start: false, kind: 'action', title: '', exits }]);
});

test('R.C53 a file is taken as text, one of 1 MiB at most', () => {
  assert.equal(fileName('own.mine'), 'own.mine.yaml');
  assert.deepEqual(fileText(new TextEncoder().encode('flow: 1\ntitle: grün\n')), { code: 'flow: 1\ntitle: grün\n' });
  assert.deepEqual(fileText(new Uint8Array([0x66, 0xff, 0x00])), { refused: 'unreadable' });
  assert.deepEqual(fileText(new Uint8Array([0x66, 0x00])), { refused: 'unreadable' });
  assert.deepEqual(fileText(new Uint8Array(MOST_FILE + 1).fill(0x61)), { refused: 'too-large' });
  assert.equal('code' in fileText(new Uint8Array(MOST_FILE).fill(0x61)), true);
});
