// R.C46: the editor is loaded with its page alone. The app is built as it ships
// and the files its first page loads are read: the entry, what it imports
// before it runs, and its stylesheets. They grow by 4.5 kB at most over what
// they were before the editor, the design system's upgrade counted in, and hold
// none of it; and what the portal shares with the addons' pages stays the same
// list.
import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readdirSync, readFileSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { gzipSync } from 'node:zlib';

// The first page as it was before the editor, gzipped, in bytes: these files
// of the build at 126d3e8, design system 0.11.7.
const BEFORE = 227_896;

let dist = '';

test.beforeAll(async () => {
  test.setTimeout(180_000);
  dist = mkdtempSync(join(tmpdir(), 'rc46-'));
  execFileSync(process.execPath, ['node_modules/vite/bin/vite.js', 'build', '--outDir', dist, '--emptyOutDir', '--logLevel', 'error']);
});

test.afterAll(() => {
  if (dist) rmSync(dist, { recursive: true, force: true });
});

const read = (name: string) => readFileSync(join(dist, 'assets', name), 'utf8');

function firstLoad(): string[] {
  const page = readFileSync(join(dist, 'index.html'), 'utf8');
  const named = [...page.matchAll(/(?:src|href)="\/portal\/assets\/([^"]+\.(?:js|css))"/g)].map((m) => m[1]);
  const all = new Set<string>();
  while (named.length) {
    const file = named.pop()!;
    if (all.has(file)) continue;
    all.add(file);
    // What a module imports before it runs; import("…") waits to be asked.
    if (file.endsWith('.js')) for (const m of read(file).matchAll(/(?:\bfrom|\bimport)\s*"\.\/([^"]+\.js)"/g)) named.push(m[1]);
  }
  return [...all].sort();
}

// Half a kB more than the editor's 4: since the comparison is loaded when it is
// opened, the parts the first page shares with it come as two files.
test('R.C46 the first load grows by 4.5 kB at most, and holds nothing of the editor', () => {
  const files = firstLoad();
  expect(files.length).toBeGreaterThan(2);
  const bytes = files.reduce((sum, f) => sum + gzipSync(read(f)).length, 0);
  console.log(`first load: ${bytes} bytes gzipped, ${bytes - BEFORE} more than before`);
  expect(bytes).toBeLessThanOrEqual(BEFORE + 4096 + 512);
  const text = files.map(read).join('\n');
  for (const its of ['automation-steps', 'flow-list', 'flow-problems', '.flow__head', 'react-flow', 'nc-canvas', 'cm-content']) expect(text).not.toContain(its);
});

test('R.C46 what the portal shares with the addons’ pages is react and react-dom', () => {
  const shared = readdirSync(join(dist, 'assets'))
    .flatMap((f) => /^__federation_shared_(.+)-[\w-]{8}\.js$/.exec(f)?.[1] ?? [])
    .sort();
  expect(shared).toEqual(['react', 'react-dom']);
});
