// T.C5: the typefaces are in the app's own bundle, and its page asks no other
// host for them (docs/platform, trust, "What the apps call"). The app is built
// as it ships and served under /portal/, every other host is blocked, and the
// browser is asked what it loaded. No server: the invite page, which needs no sign-in, says the
// link does not work.
import { expect, test } from '@playwright/test';
import { execFileSync } from 'node:child_process';
import { existsSync, mkdtempSync, readFileSync, rmSync, statSync } from 'node:fs';
import { createServer, type Server } from 'node:http';
import type { AddressInfo } from 'node:net';
import { tmpdir } from 'node:os';
import { extname, join } from 'node:path';

const BASE = '/portal/';

// The faces the page declares: the weights the app loads and no others.
const FACES = [
  'Inter 400 700',
  'JetBrains Mono 400 800',
];

// The weights the app loads.
const USED: [string, number][] = [
  ['Inter', 400],
  ['Inter', 500],
  ['Inter', 600],
  ['Inter', 700],
  ['JetBrains Mono', 400],
  ['JetBrains Mono', 500],
  ['JetBrains Mono', 600],
  ['JetBrains Mono', 700],
  ['JetBrains Mono', 800],
];

// Letters of latin and latin-ext, as names hold them.
const NAME = 'Ab Ąžőřğ';

const TYPES: Record<string, string> = {
  '.css': 'text/css',
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript',
  '.svg': 'image/svg+xml',
  '.txt': 'text/plain; charset=utf-8',
  '.woff2': 'font/woff2',
};

let dist = '';
let server: Server;
let origin = '';

test.beforeAll(async () => {
  test.setTimeout(180_000);
  dist = mkdtempSync(join(tmpdir(), 'tc5-'));
  execFileSync(process.execPath, ['node_modules/vite/bin/vite.js', 'build', '--outDir', dist, '--emptyOutDir', '--logLevel', 'error']);
  server = createServer((req, res) => {
    const path = new URL(req.url ?? '/', 'http://x').pathname;
    if (!path.startsWith(BASE)) return void res.writeHead(404).end();
    let file = join(dist, path.slice(BASE.length));
    if (!existsSync(file) || statSync(file).isDirectory()) {
      // An address of the app's own gets the page, a missing file nothing.
      if (extname(path)) return void res.writeHead(404).end();
      file = join(dist, 'index.html');
    }
    const ext = extname(file);
    res.writeHead(200, { 'content-type': TYPES[ext] ?? 'application/octet-stream' });
    res.end(readFileSync(file));
  });
  await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
  origin = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});

test.afterAll(() => {
  server?.close();
  if (dist) rmSync(dist, { recursive: true, force: true });
});


test('T.C5: the typefaces come from the app’s own bundle and no other host is asked', async ({ page }) => {
  const elsewhere: string[] = [];
  const fontFiles: string[] = [];
  await page.route('**/*', (route) => {
    const url = new URL(route.request().url());
    if (url.origin === origin || url.protocol === 'data:') return route.continue();
    elsewhere.push(url.host);
    return route.abort();
  });
  page.on('request', (request) => {
    if (request.resourceType() === 'font' && !request.url().startsWith('data:')) fontFiles.push(request.url());
  });

  await page.goto(`${origin}${BASE}invite/none`);
  await expect(page.getByText(/This invite link does not work/)).toBeVisible();

  // Every file of every face loads, and each family draws a name at each
  // weight the app uses it in.
  const faces = await page.evaluate(
    async ({ wanted, name }) => {
      const declared = [...document.fonts];
      await Promise.all(declared.map((face) => face.load().catch(() => undefined)));
      const drawn: string[] = [];
      for (const [family, weight] of wanted) {
        const used = await document.fonts.load(`${weight} 16px "${family}"`, name).catch(() => []);
        // Two faces: the latin file and the latin-ext one.
        if (used.length === 2 && used.every((face) => face.status === 'loaded')) drawn.push(`${family} ${weight}`);
      }
      return {
        declared: [...new Set(declared.map((face) => `${face.family.replaceAll('"', '')} ${face.weight}`))].sort(),
        failed: declared.filter((face) => face.status !== 'loaded').map((face) => `${face.family} ${face.weight}`),
        drawn,
      };
    },
    { wanted: USED, name: NAME },
  );
  expect(faces.declared).toEqual(FACES);
  expect(faces.failed).toEqual([]);
  expect(faces.drawn).toEqual(USED.map(([family, weight]) => `${family} ${weight}`));

  expect(fontFiles.length).toBeGreaterThan(0);
  expect(fontFiles.filter((url) => !url.startsWith(`${origin}${BASE}assets/`))).toEqual([]);
  expect(elsewhere).toEqual([]);

  // The fonts' licences ship with them.
  for (const file of ['Inter-OFL.txt', 'JetBrainsMono-OFL.txt']) {
    expect(readFileSync(join(dist, 'licenses', file), 'utf8')).toContain('SIL OPEN FONT LICENSE');
  }
});
