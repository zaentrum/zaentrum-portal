// node --test: the icon a tile's stored name draws (chapter 19.3.1: any name
// the portal doesn't know, or none, is the puzzle, as in the apps).
// icons.tsx is TSX, which node doesn't strip, so vite loads it, as the build
// does. Excluded from the app's tsc program.
import { after, test } from 'node:test';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';
import { createServer } from 'vite';

const vite = await createServer({
  configFile: false,
  root: fileURLToPath(new URL('../..', import.meta.url)),
  appType: 'custom',
  logLevel: 'error',
  server: { middlewareMode: true, hmr: false, watch: null },
  optimizeDeps: { noDiscovery: true, include: [] },
  esbuild: { jsx: 'automatic' },
});
after(() => vite.close());
const { resolveIcon, ICON_CHOICES } = await vite.ssrLoadModule('/src/lib/icons.tsx');
const drawn = (name: string | undefined): string => resolveIcon(name).displayName;

test('a name the portal doesn’t know, or none, is the puzzle', () => {
  for (const name of [undefined, '', 'no-such-icon', 'glyph:no-such', 'glyph:', 'toString', 'glyph:constructor']) {
    assert.equal(drawn(name), 'Puzzle', String(name));
  }
});

test('a known name draws its own icon', () => {
  assert.equal(drawn('library'), 'Library');
  assert.equal(drawn('layout-grid'), 'LayoutGrid');
  assert.equal(drawn('scroll-text'), 'ScrollText');
  assert.equal(drawn('mail'), 'Mail');
  assert.equal(drawn('bell'), 'Bell');
  assert.equal(drawn('hard-drive'), 'HardDrive');
  assert.equal(drawn('puzzle'), 'Puzzle');
  // A product's mark is no puzzle, and each is its own.
  const marks = ICON_CHOICES.filter((n: string) => n.startsWith('glyph:')).map((n: string) => resolveIcon(n));
  assert.equal(marks.length, 4);
  assert.equal(new Set(marks).size, 4);
  assert.ok(marks.every((m: { displayName?: string }) => m.displayName !== 'Puzzle'));
});
