// The problems as the browser lists them (R.C46), held to the server's: over
// the answers portal-api's own tests hold (server/internal/api/testdata), both
// lists are the same. The palette's answers are its tests' too.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { parse } from './flow/read.ts';
import { installationOf, problemsOf, type Palette } from './palette.ts';
import { problemWord } from './automationsWords.ts';
import type { DraftDoc } from './draft.ts';

const held = <T>(path: string): T => (JSON.parse(readFileSync(new URL(`../../${path}.json`, import.meta.url), 'utf8')) as { body: T }).body;
const answer = <T>(name: string): T => held<T>(`server/internal/api/testdata/automations/${name}`);
const steps = (name: string) => answer<Palette>(name);

const palette = steps('steps');
// The palette of an instance whose catalog does not answer.
const silent: Palette = { ...palette, services: palette.services.filter((s) => s.service !== 'catalog'), noAnswer: ['catalog'] };

const listed = (code: string, of: Palette | null) => {
  const read = parse(code);
  assert.ok(!read.fault);
  return problemsOf(read.definition, read.lines, of);
};

test('over the server’s answers the browser’s problems are the server’s', () => {
  const drafts: [string, Palette][] = [
    ['draft', palette],
    ['draft-saved', palette],
    ['draft-drawn', palette],
    ['draft-made-empty', palette],
    ['draft-command-gone', palette],
    ['draft-kind-not-yet', palette],
    ['draft-no-answer', silent],
  ];
  let problems = 0;
  for (const [name, of] of drafts) {
    const doc = answer<DraftDoc>(name);
    assert.deepEqual(listed(doc.code!, of), doc.problems, name);
    problems += doc.problems.length;
  }
  assert.equal(problems, 5);
});

// A script's code is read on the server alone.
test('a code that can’t be read is a problem of the server’s answer alone', () => {
  const doc = answer<DraftDoc>('draft-code');
  assert.deepEqual(doc.problems.map((p) => [p.step, p.path, problemWord(p.code, p.path)]), [['s1', 'steps/s1/code', 'code: not readable']]);
  assert.deepEqual(listed(doc.code!, palette).filter((p) => p.step === 's1'), []);
});

// The palette says nothing of a command that is not open to automations: the
// browser cannot tell it from one that is gone, until the save answers.
test('a command that is not open is not offered in the browser, not open on the server', () => {
  const doc = answer<DraftDoc>('draft-command-closed');
  assert.deepEqual(doc.problems.map((p) => p.code), ['not-open']);
  const without: Palette = { ...palette, services: palette.services.map((s) => ({ ...s, commands: s.commands.filter((c) => c.name !== 'catalog rules') })) };
  assert.deepEqual(listed(doc.code!, without), [{ ...doc.problems[0], code: 'not-offered' }]);
});

test('a command of a service that did not answer is never called not offered', () => {
  const code = 'flow: 1\ntitle: x\n\nstarts:\n  - id: go\n    kind: hand\n    next: a\n\nsteps:\n  - id: a\n    kind: action\n    command: catalog gone\n    next: b\n\n  - id: b\n    kind: action\n    command: portal gone\n';
  assert.deepEqual(
    listed(code, silent).map((p) => [p.step, p.code]),
    [['a', 'no-answer'], ['b', 'not-offered']],
  );
});

test('the installation the palette tells: inputs, what changes, and the kinds that run', () => {
  const of = installationOf(palette);
  assert.deepEqual(of.commands['catalog retry'], { inputs: { id: true, step: true }, changes: true, letsGo: false, data: ['title'] });
  assert.equal(of.commands['catalog unhold'].letsGo, true);
  assert.deepEqual(of.points, {});
  assert.deepEqual(of.notYet, {
    starts: ['measured', 'point', 'flow', 'failed'],
    steps: ['flow', 'model', 'answer'],
  });
});

test('a command the palette leaves out is closed, and nothing is held to its inputs', () => {
  const left = steps('steps-left-out');
  const of = installationOf(left);
  assert.deepEqual(of.commands['catalog purge'], { inputs: null, closed: 'not-open' });
  assert.deepEqual(of.commands['catalog sweep originals'], { inputs: null, closed: 'not-a-read' });
  const code = 'flow: 1\ntitle: x\n\nstarts:\n  - id: go\n    kind: hand\n    next: a\n\nsteps:\n  - id: a\n    kind: action\n    command: catalog purge\n    with:\n      id: x\n';
  assert.deepEqual(listed(code, left).map((p) => p.code), ['not-open']);
});

test('without a palette nothing is held to an installation', () => {
  assert.deepEqual(listed(answer<DraftDoc>('draft-command-gone').code!, null), []);
  assert.deepEqual(listed(answer<DraftDoc>('draft-made-empty').code!, null).map((p) => p.code), ['no-start', 'no-steps']);
});
