import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

// A screen shows a fact as a name and its value: two facts are never joined
// into one line with a middle dot (#72). This reads the source and fails where
// one comes back.

const src = fileURLToPath(new URL('..', import.meta.url));

// The lines that may hold one, each with why.
const ALLOWED: [file: string, line: string][] = [
  // The browser tab's title, which is a title and not a cell.
  ['lib/spaces.ts', '${space.toLowerCase()} · ${product}'],
  ['people/PeopleConsole.tsx', 'document.title ='],
  // A search field's placeholder.
  ['debug/KafkaConsole.tsx', 'placeholder='],
  // Worded so by the specification (portal/people.md, the limits column, and
  // portal/operations.md, the backups summary), which changes first.
  ['lib/peopleWords.ts', 'join:'],
  ['lib/backups.ts', "].join(' · ');"],
  ['lib/backups.ts', 'claim.freeBytes === null'],
];

const JOINER = /·|•|&middot;|&bull;|\\u00b7|\\u2022/i;

// code is a source file's lines without their comments.
function code(text: string): string[] {
  return text
    .replace(/\/\*[\s\S]*?\*\//g, (c) => c.replace(/[^\n]/g, ''))
    .split('\n')
    .map((line) => line.replace(/(^|\s)\/\/.*$/, ''));
}

const files = (readdirSync(src, { recursive: true }) as string[])
  .map((f) => f.replaceAll('\\', '/'))
  .filter((f) => /\.tsx?$/.test(f) && !/\.test\.ts$/.test(f));

test('no line of the source joins two facts', () => {
  assert.ok(files.length > 40, 'the source was read');
  const found: string[] = [];
  for (const file of files) {
    code(readFileSync(`${src}/${file}`, 'utf8')).forEach((line, i) => {
      if (!JOINER.test(line)) return;
      if (ALLOWED.some(([f, part]) => f === file && line.includes(part))) return;
      found.push(`${file}:${i + 1} ${line.trim()}`);
    });
  }
  assert.deepEqual(found, []);
});

test('every line allowed to hold one still does', () => {
  for (const [file, part] of ALLOWED) {
    const lines = code(readFileSync(`${src}/${file}`, 'utf8'));
    assert.ok(lines.some((l) => l.includes(part) && JOINER.test(l)), `${file}: ${part}`);
  }
});
