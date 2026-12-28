// node --test: no code that is read takes reading and checking past 2 seconds,
// however it is made (the worst of server/internal/flow/cost_test.go), and a
// flow of 200 steps is read, checked and written in under 50 ms.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { check } from './check.ts';
import { parse } from './read.ts';
import { write } from './write.ts';

const inst = JSON.parse(readFileSync(new URL('../../../server/internal/flow/testdata/shared/texts.json', import.meta.url), 'utf8')).installation;
const head = 'flow: 1\ntitle: x\nstarts:\n  - id: go\n    kind: hand\n    next: a\nsteps:\n';
const times = <T>(n: number, f: (i: number) => T) => Array.from({ length: n }, (_, i) => f(i));

function long(total: number): string {
  let out = `${head}  - id: a\n    kind: parallel\n    branches:\n      - name: ${'n'.repeat(total / 2)}\n        steps:\n`;
  for (let i = 0; out.length < total - 200; i++) out += `        - id: b${i}\n          no: x\n`;
  return out;
}
const circle = (parts: number, values: number) =>
  `${head}  - id: a\n    kind: each\n    in: "{a.item${'.x'.repeat(parts)}}"\n    first: b\n`
  + `    steps:\n      - id: b\n        kind: tell\n        show:\n          v: "${'{item}'.repeat(values)}"\n`;
const step = (rest: string) => `${head}  - id: a\n${rest}`;
const round = (n: number, of: (i: number) => string) =>
  head.replace('next: a', 'next: s0') + times(n, (i) => `  - id: s${i}\n${of(i)}    next: s${(i + 1) % n}\n`).join('');
const many = '{a}'.repeat(84000);
const calls = times(80, () => 'catalog retry').join(', ');

const worst: Record<string, string> = {
  'long name 64 KB': long(64 << 10),
  'long name 256 KB': long((256 << 10) - 1),
  'an each of itself, 40,000 values': circle(1, 40000),
  'an each of itself, 3,000 parts': circle(3000, 1),
  'an each of itself, 1,000 parts': circle(1000, 100),
  'values under a long name': step(`    kind: tell\n    show:\n      ${'k'.repeat(100000)}: "${'{x}'.repeat(48000)}"\n`),
  '84,000 values shown': step(`    kind: tell\n    show:\n      v: "${many}"\n`),
  '84,000 values in an action’s input': step(`    kind: action\n    command: portal people\n    with:\n      k: "${many}"\n`),
  '84,000 values in a flow’s input': step(`    kind: flow\n    flow: own.b\n    with:\n      empty: "${many}"\n`),
  '84,000 values in a reason': step(`    kind: answer\n    outcome: now\n    reason: "${many}"\n`).replace('kind: hand', 'kind: point\n    point: catalog.before-encode'),
  'a list of 36,000 values': step(`    kind: action\n    command: portal people\n    with:\n      k: [${times(36000, () => '"{a}"').join(', ')}]\n`),
  '190 steps of 340 values': round(190, () => `    kind: flow\n    flow: own.b\n    with:\n      empty: "${'{a}{s0}'.repeat(170)}"\n`),
  '190 scripts of 80 calls': round(190, () => `    kind: script\n    calls: [${calls}]\n    code: x\n`),
  '199 models asking one another': round(199, (i) => `    kind: model\n    question: "{s${(i + 1) % 199}}"\n    answer:\n      - name: k\n        type: text\n`)
    + `  - id: a\n    kind: tell\n    show:\n      v: "${'{s0}{s198}'.repeat(20000)}"\n`,
  'a source past the size, 4 MB of it': head + '  - id: a\n'.repeat(400000),
  // What a regular expression would take the square of.
  'runs of spaces': head + `  - id: a${' '.repeat(100000)}x # ${' '.repeat(100000)}y\n`,
  'a quote never closed': `flow: 1\ntitle: "${'\\\\'.repeat(100000)}\n`,
  'quotes in quotes': `flow: 1\ntitle: '${"''".repeat(100000)}x\n`,
  'braces never closed': step(`    kind: tell\n    show:\n      v: "${'{a.'.repeat(60000)}"\n`),
};

test('the worst codes are read and checked in 2 seconds each', () => {
  for (const [name, src] of Object.entries(worst)) {
    const begun = performance.now();
    const got = parse(src);
    if (got.definition) check(got.definition, inst);
    const took = performance.now() - begun;
    assert.ok(took < 2000, `${name}: ${took.toFixed(0)} ms`);
  }
});

test('200 steps are read, checked and written in under 50 ms', () => {
  const src = head.replace('next: a', 'next: s0') + times(200, (i) =>
    `  - id: s${i}\n    kind: action\n    title: step number ${i}\n    command: catalog retry\n    with:\n      id: "{s0.id}"\n`
    + (i < 199 ? `    next: s${i + 1}\n` : '')).join('');
  const run = () => {
    const begun = performance.now();
    const got = parse(src);
    const problems = check(got.definition!, inst);
    write(got.definition!);
    assert.ok(!problems.some((p) => p.code === 'too-large'));
    return performance.now() - begun;
  };
  // The first run compiles; the median of five says what it costs.
  const took = times(5, run).sort((a, b) => a - b)[2];
  assert.ok(took < 50, `${took.toFixed(1)} ms`);
});
