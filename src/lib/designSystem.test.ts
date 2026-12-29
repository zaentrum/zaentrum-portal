// node --test (type stripping, Node >= 22.18): H.C1, the design system the
// portal builds on, the parts it takes from it, and the labels it writes for
// its fields. Excluded from the app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { readFileSync, readdirSync } from 'node:fs';
import { createRequire } from 'node:module';
import { pathToFileURL } from 'node:url';
import { createElement } from 'react';
import { renderToStaticMarkup } from 'react-dom/server';

const VERSION = '0.11.11';
const NAME = '@nalet/design-system';
const TARBALL = `vendor/nalet-design-system-${VERSION}.tgz`;

const root = new URL('../../', import.meta.url);
const read = (path: string) => readFileSync(new URL(path, root), 'utf8');
const require = createRequire(import.meta.url);

// The portal's own source: every .ts and .tsx under src/, tests left out.
function sources(dir = 'src/'): string[] {
  return readdirSync(new URL(dir, root), { withFileTypes: true }).flatMap((e) => {
    if (e.isDirectory()) return sources(`${dir}${e.name}/`);
    return /\.tsx?$/.test(e.name) && !e.name.endsWith('.test.ts') ? [`${dir}${e.name}`] : [];
  });
}

// What the source imports from the design system: the parts, and the types.
function imported(): { parts: Set<string>; types: Set<string> } {
  const parts = new Set<string>();
  const types = new Set<string>();
  for (const file of sources()) {
    for (const m of read(file).matchAll(/import\s+(type\s+)?\{([^}]*)\}\s+from\s+'@nalet\/design-system'/g)) {
      for (const raw of m[2].split(',').map((n) => n.trim()).filter(Boolean)) {
        const isType = !!m[1] || raw.startsWith('type ');
        (isType ? types : parts).add(raw.replace(/^type\s+/, ''));
      }
    }
  }
  return { parts, types };
}

test(`H.C1 the portal builds on design system ${VERSION}, from the tarball in vendor/`, () => {
  const pkg = JSON.parse(read('package.json'));
  assert.equal(pkg.dependencies[NAME], `file:${TARBALL}`);
  // One version in vendor/: the Dockerfile copies the whole folder.
  const vendored = readdirSync(new URL('vendor/', root)).filter((name) => name.endsWith('.tgz'));
  assert.deepEqual(vendored, [TARBALL.slice('vendor/'.length)]);

  // The lock file holds the tarball's own digest: npm ci on a fresh runner
  // refuses any other, where a local cache would install the copy it has.
  const locked = JSON.parse(read('package-lock.json')).packages[`node_modules/${NAME}`];
  assert.equal(locked.version, VERSION);
  assert.equal(locked.resolved, `file:${TARBALL}`);
  const digest = createHash('sha512').update(readFileSync(new URL(TARBALL, root))).digest('base64');
  assert.equal(locked.integrity, `sha512-${digest}`);

  // And what an import resolves to is that version.
  assert.equal(require(`${NAME}/package.json`).version, VERSION);
});

test('H.C1 every part the portal takes from the design system is that version’s', async () => {
  const ds: Record<string, unknown> = await import('@nalet/design-system');
  const { parts, types } = imported();
  // The search reads an import on one line, one over several, and a type's.
  assert.ok(parts.has('Button') && parts.has('Tabs') && types.has('TableColumn'), 'the source’s imports were not found');
  for (const part of parts) assert.ok(ds[part] !== undefined, `${part} is not a part of ${NAME} ${VERSION}`);
  const manifest = require.resolve(`${NAME}/package.json`);
  const declared = readFileSync(new URL(require(manifest).types, pathToFileURL(manifest)), 'utf8');
  for (const type of types) assert.match(declared, new RegExp(`export type \\{[^}]*\\b${type}\\b`), `${type} is not a type of ${NAME} ${VERSION}`);

  // The names 0.5.0 dropped are in no import.
  for (const gone of ['ObjectStatus', 'MessageStrip', 'IllustratedMessage']) {
    assert.equal(ds[gone], undefined);
    assert.ok(!parts.has(gone) && !types.has(gone));
  }

  // The parts are that version's own: its loader is a still frame with a snake
  // running round it, and a badge's text has an element of its own.
  const { Spinner, Badge } = await import('@nalet/design-system');
  assert.match(renderToStaticMarkup(createElement(Spinner)), /class="nc-spinner__snake"/);
  assert.match(renderToStaticMarkup(createElement(Badge, null, 'ready')), /<span class="nc-badge__label">ready<\/span>/);
});

test('H.C1 a field’s label is shown as it is written, and none is written in title case', () => {
  // The design system sets a field's label in the body face and leaves its
  // letters alone; 0.3.0 lowercased it, so "Password Again" read "password
  // again".
  const styles = readFileSync(require.resolve(`${NAME}/styles.css`), 'utf8');
  const rule = /\.nc-field__label\{([^}]*)\}/.exec(styles);
  assert.ok(rule, 'the stylesheet has no rule for a field’s label');
  assert.doesNotMatch(rule[1], /text-transform/);

  // The labels the portal writes for the design system's Field.
  const labels: { file: string; label: string }[] = [];
  for (const file of sources()) {
    const text = read(file);
    if (!/import\s+\{[^}]*\bField\b[^}]*\}\s+from\s+'@nalet\/design-system'/.test(text)) continue;
    for (const m of text.matchAll(/<Field(?:Label)?\s[^>]*?\b(?:label|text)="([^"]+)"/g)) labels.push({ file, label: m[1] });
  }
  // The search reads a label on the field's own line and one on a line after
  // it. (The people console's labels come from its word list.)
  const found = labels.map((l) => l.label);
  for (const known of ['Password', 'add an addon by its address']) {
    assert.ok(found.includes(known), `the source’s field labels were not found: ${known}`);
  }
  // Title case: two words or more, each with a capital. A label in sentence
  // case, a lowercase one and one with an acronym ("Base URL") all pass.
  const titleCase = /^(?:[A-Z][a-z]+\s+)+[A-Z][a-z]+$/;
  assert.deepEqual(labels.filter((l) => titleCase.test(l.label)), []);
});

test('H.C1 the page loads the monospace face at every weight the design system sets', () => {
  // The design system ships no font files: the app bundles them. A weight it
  // doesn't declare is drawn with the nearest one it has, so 500 looks like
  // 400 and 600 like 700.
  const css = readFileSync(require.resolve(`${NAME}/styles.css`), 'utf8');
  const tokens = readFileSync(require.resolve(`${NAME}/tokens.css`), 'utf8');
  const monoVar = /--ff-mono\s*:/.test(tokens) ? 'var(--ff-mono)' : '';
  const set = new Set<string>();
  for (const [, block] of css.matchAll(/\{([^{}]*)\}/g)) {
    const family = /font-family:\s*([^;]+)/.exec(block)?.[1] ?? '';
    const weight = /font-weight:\s*(\d+)/.exec(block)?.[1];
    if (weight && (/JetBrains Mono/i.test(family) || (monoVar && family.includes(monoVar)))) set.add(weight);
  }
  assert.ok(set.size > 0, 'the stylesheet sets no monospace weight: this test reads it wrongly');

  // src/fonts.css declares them, each rule a weight or a range of weights.
  const loaded: [number, number][] = [...read('src/fonts.css').matchAll(/font-family:\s*'JetBrains Mono';[^}]*?font-weight:\s*(\d+)(?: (\d+))?;/g)]
    .map((m) => [Number(m[1]), Number(m[2] ?? m[1])]);
  assert.ok(loaded.length > 0, 'src/fonts.css declares JetBrains Mono');
  assert.deepEqual([...set].filter((weight) => !loaded.some(([from, to]) => Number(weight) >= from && Number(weight) <= to)).sort(), []);
});
