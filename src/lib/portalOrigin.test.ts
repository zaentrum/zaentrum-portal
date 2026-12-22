// node --test (type stripping, Node >= 22.18). Excluded from the app's tsc program.
//
// N.C4: the portal's web server sends a request for another host to the
// platform's origin where that origin's host is an IPv4 address. The start
// script decides it (docker-entrypoint.d/40-portal-origin.sh); this runs the
// script and reads what it writes for nginx. What nginx then answers is
// checked against the built image (scripts/check-image.sh).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';

const SCRIPT = join(import.meta.dirname, '..', '..', 'docker-entrypoint.d', '40-portal-origin.sh');

/** What the script writes for this PUBLIC_ORIGIN, over what a start before left. */
function written(origin: string | undefined): string {
  const dir = mkdtempSync(join(tmpdir(), 'portal-origin-'));
  try {
    const conf = join(dir, 'portal-origin.conf');
    writeFileSync(conf, 'left by the start before\n');
    const env: NodeJS.ProcessEnv = { PATH: process.env.PATH, PORTAL_ORIGIN_CONF: conf };
    if (origin !== undefined) env.PUBLIC_ORIGIN = origin;
    execFileSync('sh', [SCRIPT], { env, stdio: 'pipe' });
    return readFileSync(conf, 'utf8');
  } finally {
    rmSync(dir, { recursive: true, force: true });
  }
}

test('N.C4 an origin whose host is an IPv4 address: another host is sent to the same path there, /healthz is not', () => {
  for (const [origin, host, to] of [
    ['http://192.168.1.50', '192.168.1.50', 'http://192.168.1.50'],
    ['http://192.168.1.50/', '192.168.1.50', 'http://192.168.1.50'],
    ['https://10.0.0.7', '10.0.0.7', 'https://10.0.0.7'],
    ['http://192.168.7.20:8080', '192.168.7.20', 'http://192.168.7.20:8080'],
  ]) {
    assert.equal(
      written(origin),
      [
        'set $portal_elsewhere "";',
        `if ($host != "${host}") { set $portal_elsewhere 1; }`,
        'if ($uri = /healthz) { set $portal_elsewhere ""; }',
        `if ($portal_elsewhere) { return 302 ${to}$request_uri; }`,
        '',
      ].join('\n'),
      origin,
    );
  }
});

test('N.C4 a name, no origin, or anything that is not an origin: nothing is redirected', () => {
  for (const origin of [
    undefined,
    '',
    'http://media.example.org',
    'http://zaentrum.localhost',
    'http://192.168.1.50.example.org',
    'http://192.168.1.256',
    'http://192.168.001.050',
    'http://192.168.1',
    '192.168.1.50',
    'ftp://192.168.1.50',
    'http://192.168.1.50/portal',
    'http://192.168.1.50; return 200',
    'http://192.168.1.50\nreturn 200;',
    'http://[fd00::1]',
  ]) {
    assert.equal(written(origin), '', JSON.stringify(origin));
  }
});
