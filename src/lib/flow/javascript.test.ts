// node --test: where JavaScript is not Go. Each of these would read or write
// other than the server if the plain way were taken.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { check } from './check.ts';
import { parse } from './read.ts';
import { write } from './write.ts';

const fault = (src: string) => parse(src).fault;
const read = (src: string) => {
  const got = parse(src);
  assert.ok(got.definition, JSON.stringify(got.fault));
  return got.definition;
};
const step = 'flow: 1\ntitle: x\nsteps:\n  - id: a\n    kind: action\n    command: portal people\n';

test('a number past 2^53 is refused, not rounded', () => {
  assert.equal(read('flow: 1\ntitle: 9007199254740991\n').title, 9007199254740991);
  // One that a double holds exactly is past the bound too.
  assert.deepStrictEqual(fault('flow: 1\ntitle: 9007199254740992\n'), { line: 2, code: 'number' });
  assert.deepStrictEqual(fault('flow: 1\ntitle: 9007199254740993\n'), { line: 2, code: 'number' });
  assert.deepStrictEqual(fault('flow: 1\ntitle: 1000000000000000000000\n'), { line: 2, code: 'number' });
});

test('a quoted text has its short escapes where there are some, as the server writes it', () => {
  assert.equal(write({ flow: 1, title: 'a\tb "c" \\ \u0007 \u{e0041}' }), 'flow: 1\ntitle: "a\\tb \\"c\\" \\\\ \\u0007 \\U000e0041"\n');
});

test('-0 is refused', () => {
  assert.deepStrictEqual(fault('flow: 1\ntitle: -0\n'), { line: 2, code: 'number' });
});

test('1.0 is not 1', () => {
  assert.deepStrictEqual(fault('flow: 1.0\n'), { line: 1, code: 'quote' });
});

test('half of a surrogate pair is refused, in an escape and as it stands', () => {
  assert.deepStrictEqual(fault('flow: 1\ntitle: "\\ud800"\n'), { line: 2, code: 'text' });
  assert.deepStrictEqual(fault('flow: 1\ntitle: a\ud800b\n'), { line: 2, code: 'text' });
  assert.equal(read('flow: 1\ntitle: "\\ud83d\\ude00"\n').title, '😀');
});

test('a text is as long as its code points', () => {
  const titled = (n: number) => check(read(`${step}`.replace('title: x', `title: "${'😀'.repeat(n)}"`))).filter((p) => p.path === 'title');
  assert.deepStrictEqual(titled(40), []);
  assert.deepStrictEqual(titled(41), [{ path: 'title', code: 'range' }]);
});

test('names are in the order of code points, not of UTF-16 units', () => {
  const d = read(`${step}    with:\n      "😀": 1\n      "\ufffd": 2\n      "9": 3\n      "10": 4\n`);
  assert.deepStrictEqual(write(d).split('\n').slice(-5, -1).map((l) => l.trim()), ['"10": 4', '"9": 3', '"\ufffd": 2', '"😀": 1']);
});

test('__proto__, constructor and toString are names like any other', () => {
  // A name begins with a letter, or stands in quotes.
  const src = `${step}    with:\n      "__proto__": 1\n      constructor: 2\n      toString: 3\n`;
  const d = read(src);
  const given = (d.steps as Record<string, unknown>[])[0].with as object;
  assert.deepStrictEqual(Object.keys(given), ['__proto__', 'constructor', 'toString']);
  assert.equal(Object.getPrototypeOf(given), Object.prototype);
  assert.deepStrictEqual(parse(write(d)).definition, d);
  const found = check(d, { commands: { 'portal people': {} } }).filter((p) => p.code === 'no-such-input');
  assert.deepStrictEqual(found.map((p) => p.path), [
    'steps/a/with/__proto__', 'steps/a/with/constructor', 'steps/a/with/toString',
  ]);
  assert.deepStrictEqual(fault('toString: 1\n'), { line: 1, code: 'unknown-key' });
  const codes = (src: string) => check(read(src), { commands: {} }).map((p) => p.code);
  assert.ok(codes(step.replace('portal people', 'constructor')).includes('form'));
  assert.ok(codes(step.replace('id: a', 'id: constructor')).includes('not-offered'));
});

test('a letter newer than the server’s tables stays in quotes', () => {
  const newer = '\u{1c89}'; // Unicode 16
  assert.equal(write({ flow: 1, title: `a${newer}` }), `flow: 1\ntitle: "a${newer}"\n`);
});
