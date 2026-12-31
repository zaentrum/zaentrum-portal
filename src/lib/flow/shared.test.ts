// node --test: the texts both readers are held to, the server's copy of them.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { type Installation, check, isHint, locate, stepOf } from './check.ts';
import { parse } from './read.ts';
import { write } from './write.ts';
import { SHAPE_JSON } from './shape.ts';
import { SIGNS_JSON } from './signs.ts';

const server = new URL('../../../server/internal/flow/', import.meta.url);
const file = (path: string) => readFileSync(new URL(path, server), 'utf8');
const shared = JSON.parse(file('testdata/shared/texts.json')) as {
  codes: { problem: string[]; hint: string[] };
  installation: Installation;
  read: { name: string; typed: string; written: string; as: unknown }[];
  refused: { name: string; line: number; code: string; typed: string }[];
  problems: { name: string; typed: string; notYet?: Installation['notYet']; problems: [number, string, string][] }[];
};

test('the table and the signs are the server’s, byte for byte', () => {
  assert.equal(SHAPE_JSON, file('shape.json'));
  assert.equal(SIGNS_JSON, file('signs.json'));
});

test('every shared text is read, written and read again as it says', () => {
  assert.ok(shared.read.length > 0);
  for (const c of shared.read) {
    const got = parse(c.typed);
    assert.deepStrictEqual(got.definition, c.as, c.name);
    assert.equal(write(got.definition!), c.written, c.name);
    assert.deepStrictEqual(parse(c.written).definition, got.definition, c.name);
  }
});

test('every shared text that is refused has its line and code', () => {
  assert.ok(shared.refused.length > 0);
  for (const c of shared.refused) assert.deepStrictEqual(parse(c.typed).fault, { line: c.line, code: c.code }, c.name);
});

test('every shared text with problems has them, at their lines, in order', () => {
  assert.ok(shared.problems.length > 0);
  for (const c of shared.problems) {
    const got = parse(c.typed);
    assert.ok(got.definition, c.name);
    const found = locate(check(got.definition, { ...shared.installation, notYet: c.notYet }), got.lines);
    assert.deepStrictEqual(found.map((f) => [f.line, f.path, f.code]), c.problems, c.name);
  }
});

// This repository's, not one of the shared texts.
test('a value written out for another automation is held to its input, as the server holds it', () => {
  const c = JSON.parse(file('testdata/written.json')) as { installation: Installation; typed: string; problems: [number, string, string][] };
  const got = parse(c.typed);
  assert.ok(got.definition);
  assert.deepStrictEqual(locate(check(got.definition, c.installation), got.lines).map((f) => [f.line, f.path, f.code]), c.problems);
});

test('the hints are the shared ones', () => {
  for (const code of shared.codes.problem) assert.equal(isHint(code), shared.codes.hint.includes(code), code);
});

test('the examples are written as they stand and have no problem', () => {
  for (const name of ['campaign', 'floor', 'nightly']) {
    const src = file(`testdata/shared/examples/${name}.yaml`);
    const got = parse(src);
    assert.equal(write(got.definition!), src, name);
    assert.deepStrictEqual(check(got.definition!), [], name);
  }
});

test('a problem names the innermost step it is in', () => {
  for (const [path, step] of [
    ['starts/go/cron', ''], ['steps', ''], ['steps/a/limit', 'a'], ['steps/a/steps/b/with/steps', 'b'],
    ['steps/a/branches/one/steps/c/show/x', 'c'], ['steps/a/branches/one/first', 'a'], ['steps/a/with/steps/x', 'a'],
    ['steps/a/steps/b/steps/d/next', 'd'], ['steps/branches/branches/x/steps/e/yes', 'e'],
  ]) assert.equal(stepOf(path), step, path);
});
