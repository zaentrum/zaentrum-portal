import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

// A screen shows a fact as a name and its value: two facts are never joined
// into one line with a middle dot or a dash (#72). This reads the source and
// fails where one comes back.

const src = fileURLToPath(new URL('..', import.meta.url));

// The lines that may hold one, each with why.
const ALLOWED: [file: string, line: string][] = [
  // The browser tab's title, which is a title and not a cell.
  ['lib/spaces.ts', '${space.toLowerCase()} · ${product}'],
  ['people/PeopleConsole.tsx', 'document.title ='],
  // A search field's placeholder.
  ['debug/KafkaConsole.tsx', 'placeholder='],
  // Worded so by the specification (portal/people.md, the limits column, and
  // portal/operations.md, the backups summary and a run's text that was cut),
  // which changes first.
  ['lib/automationsWords.ts', 'cut: (size: string)'],
  ['lib/peopleWords.ts', 'join:'],
  ['lib/backups.ts', "].join(' · ');"],
  ['lib/backups.ts', 'claim.freeBytes === null'],
  // A value from before, its step and its path: written so in the figures of
  // the editor (portal/operations.md).
  ['automations/editor/fields.tsx', '<span aria-hidden="true">·</span>'],
  // The outcome and the reason under an answer's and an end's title, as figure
  // 6 of portal/operations.md draws them.
  ['automations/editor/Drawing.tsx', "lines.join(' · ')"],
  // A loop's counts at its head, written so in the figure of a run's page
  // (portal/operations.md, R.C52).
  ['lib/runItems.ts', '`${done} · ${countText(of.failed)} ${words.run.state.failed}`'],
  // The same value from before on its card (figure 6).
  ['lib/from.ts', "[its.of, its.label].filter(Boolean).join(' · ')"],
  // A dash within a sentence of the setup steps and of the dialogs.
  ['invite/InvitePage.tsx', 'here, and on the TV and phone apps'],
  ['lib/setup.ts', 'Copy your files into'],
  ['lib/setup.ts', 'Scanning, started'],
  ['lib/setup.ts', 'The media pipeline is on, but'],
  ['settings/AddonChartWizard.tsx', 'is already installed from'],
  ['settings/ChartDialogs.tsx', 'nothing changes until you'],
  ['settings/ChartDialogs.tsx', 'kept secret inputs:'],
];

// escaped reads a line's escapes and entities as the characters they stand for,
// so that a joiner is found however it is written.
const ENTITIES: Record<string, number> = { middot: 0xb7, centerdot: 0xb7, bull: 0x2022, sdot: 0x22c5, mdash: 0x2014 };
const character = (hex: string | undefined, dec: string | undefined) =>
  String.fromCodePoint(hex ? parseInt(hex, 16) : Number(dec));
function escaped(line: string): string {
  return line
    .replace(/\\(?:x([0-9a-f]{2})|u\{([0-9a-f]{1,6})\}|u([0-9a-f]{4}))/gi, (_, a, b, c) => character(a ?? b ?? c, undefined))
    .replace(/&#(?:x([0-9a-f]+)|(\d+));/gi, (_, hex, dec) => character(hex, dec))
    .replace(/&([a-z]+);/gi, (all, name) => (name in ENTITIES ? String.fromCodePoint(ENTITIES[name]) : all));
}

const DOT = /[·•∙⋅‧]/;
// A dash joins where it is a string of its own with a space beside it, or
// stands between what the code puts in. A dash within a sentence, and the one
// that stands for a number nobody counted, join nothing.
const DASH = /['"`](?:\s+—\s*|—\s+)['"`]|(?:\}|<\/[\w.]*>) — | — (?:\$\{|\{|<[A-Za-z])|^\s*— /;
const joins = (line: string) => {
  const read = escaped(line);
  return DOT.test(read) || DASH.test(read);
};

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

test('a join is found however it is written', () => {
  const b = String.fromCharCode(92);
  const joined = [
    "].join(' — ')",
    '`${name} — ${state}`',
    '<b>{name}</b> — {state}',
    '{name} &mdash; {state}',
    `].join(' ${b}u2014 ')`,
    `].join(' ${b}xb7 ')`,
    `].join(' ${b}u00B7 ')`,
    `].join(' ${b}u{b7} ')`,
    `].join(' ${b}u2022 ')`,
    '{name} &#183; {state}',
    '{name} &#xb7; {state}',
    '{name} &middot; {state}',
  ];
  assert.deepEqual(joined.filter((line) => !joins(line)), []);
  const apart = ["running === null ? '—' : running", '`${from}–${to} of ${total}`', "'nothing changes — until you apply it'"];
  assert.deepEqual(apart.filter(joins), []);
});

test('no line of the source joins two facts', () => {
  assert.ok(files.length > 40, 'the source was read');
  const found: string[] = [];
  for (const file of files) {
    code(readFileSync(`${src}/${file}`, 'utf8')).forEach((line, i) => {
      if (!joins(line)) return;
      if (ALLOWED.some(([f, part]) => f === file && line.includes(part))) return;
      found.push(`${file}:${i + 1} ${line.trim()}`);
    });
  }
  assert.deepEqual(found, []);
});

test('every line allowed to hold one still does', () => {
  for (const [file, part] of ALLOWED) {
    const lines = code(readFileSync(`${src}/${file}`, 'utf8'));
    assert.ok(lines.some((l) => l.includes(part) && joins(l)), `${file}: ${part}`);
  }
});
