// The colours of the code view: the reader's own parts of a line.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { paint } from './paint.ts';

// Each line with its coloured parts as "kind:text".
const parts = (code: string): string[][] => {
  const lines = code.split('\n');
  return paint(lines).map((spans, i) => spans.map((s) => `${s.as}:${lines[i].slice(s.from, s.to)}`));
};

test('R.C46 keys, texts in quotes and remarks are coloured where the reader takes them', () => {
  assert.deepEqual(
    parts(['# about it', 'flow: 1', 'title: "a # b"  # beside', 'steps:', "  - id: one", "    name: 'it''s'", '    value: run.id # and why'].join('\n')),
    [
      ['comment:# about it'],
      ['key:flow'],
      ['key:title', 'quoted:"a # b"', 'comment:# beside'],
      ['key:steps'],
      ['key:id'],
      ['key:name', "quoted:'it''s'"],
      ['key:value', 'comment:# and why'],
    ],
  );
});

test('R.C46 a list in [ ] has each of its texts, and a value under its dash its own', () => {
  assert.deepEqual(parts(['is: ["a, b", c, \'d\']', 'in:', '  - "x: y"', '  - plain', '"a: key": 2'].join('\n')), [
    ['key:is', 'quoted:"a, b"', "quoted:'d'"],
    ['key:in'],
    ['quoted:"x: y"'],
    [],
    ['key:"a: key"'],
  ]);
});

test('R.C46 the lines of a text written with "|" are that text, until a line stands no deeper than its field', () => {
  assert.deepEqual(parts(['steps:', '  - id: one', '    say: |', '      title: "no key"', '      # no remark', '', '        deeper: 1', '    next: two'].join('\n')), [
    ['key:steps'],
    ['key:id'],
    ['key:say'],
    [],
    [],
    [],
    [],
    ['key:next'],
  ]);
});

test('R.C46 a line the reader refuses has no colour, and the next one has', () => {
  assert.deepEqual(parts(['title: "open', 'title:\tx', 'next: two'].join('\n')), [[], [], ['key:next']]);
});
