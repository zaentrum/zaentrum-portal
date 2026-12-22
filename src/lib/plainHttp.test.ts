// node --test (type stripping, Node >= 22.18). Excluded from the app's tsc program.
//
// The app on plain http (docs/platform, home, the web apps; N.C4). The same
// tests are in zaentrum/chino-web and zaentrum/katalog-manager-ui
// (src/lib/plainHttp.test.ts); only those of this app's own files differ.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createHash, randomBytes, webcrypto } from 'node:crypto';
import { readdirSync, readFileSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { sha256 } from './sha256.ts';
import { CANT_SIGN_IN, isHomeAddress, newId, provideSha256, signInRefused } from './plainHttp.ts';

const SRC = join(import.meta.dirname, '..');
const hex = (bytes: Uint8Array | ArrayBuffer) => Buffer.from(bytes as Uint8Array).toString('hex');
const utf8 = (text: string) => new TextEncoder().encode(text);

test("SHA-256 gives the standard's example values", () => {
  // FIPS 180-2, appendix B and its change notice; the empty message from
  // NIST's test vectors.
  const vectors: [string, string][] = [
    ['', 'e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855'],
    ['abc', 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad'],
    ['abcdbcdecdefdefgefghfghighijhijkijkljklmklmnlmnomnopnopq', '248d6a61d20638b8e5c026930c3e6039a33ce45964ff2167f6ecedd419db06c1'],
    [
      'abcdefghbcdefghicdefghijdefghijkefghijklfghijklmghijklmnhijklmnoijklmnopjklmnopqklmnopqrlmnopqrsmnopqrstnopqrstu',
      'cf5b16a778af8380036ce59e7b0492370b249b11e8f07a51afac45037afee9d1',
    ],
    ['a'.repeat(1_000_000), 'cdc76e5c9914fb9281a1c7e284d73e67f1809a48a497200e046d39ccc7112cd0'],
  ];
  for (const [message, digest] of vectors) assert.equal(hex(sha256(utf8(message))), digest, `${message.length} bytes`);
});

test('SHA-256 agrees with the platform at every length across the block and padding boundaries', () => {
  for (let length = 0; length <= 260; length++) {
    const data = randomBytes(length);
    assert.equal(hex(sha256(data)), createHash('sha256').update(data).digest('hex'), `${length} bytes`);
  }
});

/** A page's `crypto` without `subtle`, as a browser has it on plain http. */
const insecure = () => ({}) as { subtle?: SubtleCrypto };

test('plain http without crypto.subtle is given digest SHA-256, and nothing else', async () => {
  const crypto = insecure();
  assert.equal(provideSha256({ protocol: 'http:' }, crypto), true);
  const subtle = crypto.subtle!;
  assert.deepEqual(Object.keys(subtle), ['digest']);
  // As the sign-in library calls it.
  const data = utf8('dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk');
  const hashed = await subtle.digest('SHA-256', data);
  assert.ok(hashed instanceof ArrayBuffer);
  // RFC 7636, appendix B: the check value of this verifier.
  assert.equal(Buffer.from(hashed).toString('base64url'), 'E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM');
  // A view into a longer buffer is hashed as the view alone, a buffer whole,
  // and the algorithm may be named as WebCrypto takes it.
  const long = utf8('xxabcxx');
  for (const input of [long.subarray(2, 5), utf8('abc').buffer, new DataView(long.buffer, 2, 3)]) {
    assert.equal(hex(await subtle.digest({ name: 'sha-256' }, input)), hex(await webcrypto.subtle.digest('SHA-256', utf8('abc'))));
  }
  await assert.rejects(subtle.digest('SHA-1', data), { name: 'NotSupportedError' });
  await assert.rejects(subtle.digest('SHA-512', data), { name: 'NotSupportedError' });
});

test("https is never given one, and a browser's own is never replaced", () => {
  for (const protocol of ['https:', 'file:']) {
    const crypto = insecure();
    assert.equal(provideSha256({ protocol }, crypto), false, protocol);
    assert.equal(crypto.subtle, undefined, protocol);
  }
  for (const protocol of ['http:', 'https:']) {
    const own = webcrypto.subtle;
    const crypto = { subtle: own };
    assert.equal(provideSha256({ protocol }, crypto), false, protocol);
    assert.equal(crypto.subtle, own, protocol);
  }
});

test('given a second time, by another console in the same document, the first one stays', () => {
  const crypto = insecure();
  assert.equal(provideSha256({ protocol: 'http:' }, crypto), true);
  const first = crypto.subtle;
  assert.equal(provideSha256({ protocol: 'http:' }, crypto), false);
  assert.equal(crypto.subtle, first);
});

test("a digest asked without an algorithm is a rejected promise, as the browser's own", async () => {
  const crypto = insecure();
  provideSha256({ protocol: 'http:' }, crypto);
  for (const algorithm of [undefined, {}]) {
    // Called outside assert.rejects: a throw at once fails the test here.
    const given = crypto.subtle!.digest(algorithm as unknown as string, utf8('abc'));
    await assert.rejects(given, { name: 'TypeError' });
  }
});

test("an identifier is the browser's where it offers one, else made of its random values in the same form", () => {
  const own = '00000000-0000-4000-8000-000000000000';
  assert.equal(newId({ getRandomValues: () => assert.fail('asked for random values'), randomUUID: () => own }), own);

  const filled = (byte: number) => ({ getRandomValues: <T extends ArrayBufferView | null>(a: T) => ((a as unknown as Uint8Array).fill(byte), a) });
  assert.equal(newId(filled(0x00)), '00000000-0000-4000-8000-000000000000');
  assert.equal(newId(filled(0xff)), 'ffffffff-ffff-4fff-bfff-ffffffffffff');
  const plain = { getRandomValues: webcrypto.getRandomValues.bind(webcrypto) as Crypto['getRandomValues'] };
  const ids = new Set(Array.from({ length: 100 }, () => newId(plain)));
  assert.equal(ids.size, 100);
  for (const id of ids) assert.match(id, /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
});

test('a home address, as the chapter lists them', () => {
  const home = [
    '10.0.0.0',
    '10.255.255.255',
    '172.16.0.0',
    '172.31.255.255',
    '192.168.0.1',
    '169.254.0.1',
    '127.0.0.1', '127.9.9.9', 'localhost', 'chino.localhost', 'zaentrum.local', 'ZAENTRUM.LOCAL', 'zaentrum.local.',
    '[::1]', '[fe80::1]', '[febf::1]', '[fc00::1]', '[fd12:3456::9]',
  ];
  const elsewhere = [
    '8.8.8.8', '203.0.113.7', '100.64.0.1', '100.127.255.255', '172.15.0.1', '172.32.0.1', '192.169.0.1',
    '169.253.0.1', '11.0.0.1', '0.0.0.0', 'media.example.org', 'zaentrum', 'zaentrum.lan', 'zaentrum.home.arpa',
    'local.example.org', 'notlocal', 'zaentrum.local.example.org', 'localhost.example.org', '192.168.0.1.example.org',
    '10.example.org', '[2001:db8::1]', '[fec0::1]', '[fbff::1]', '[fe00::1]', '[::]', '[::2]', '[::ffff:c0a8:1]',
    '[fc::1]',
  ];
  for (const host of home) assert.equal(isHomeAddress(host), true, host);
  for (const host of elsewhere) assert.equal(isHomeAddress(host), false, host);
});

test('a sign-in is refused on plain http at no home address, and nowhere else', () => {
  assert.equal(signInRefused({ protocol: 'http:', hostname: 'media.example.org' }), true);
  assert.equal(signInRefused({ protocol: 'http:', hostname: '203.0.113.7' }), true);
  assert.equal(signInRefused({ protocol: 'http:', hostname: '192.168.0.1' }), false);
  assert.equal(signInRefused({ protocol: 'https:', hostname: 'media.example.org' }), false);
});

test("N.C4 the page that refuses says the chapter's words", () => {
  assert.deepEqual(CANT_SIGN_IN, { title: "can't sign in here", reason: 'no https at this address' });
  const page = readFileSync(join(SRC, 'CantSignIn.tsx'), 'utf8');
  // The design system's empty state of its error kind, at its large size.
  assert.match(page, /<EmptyState illustration="error" size="lg" title=\{CANT_SIGN_IN\.title\} description=\{CANT_SIGN_IN\.reason\} \/>/);
  assert.doesNotMatch(page, /<button|<Button|<a |actions=/);
});

test('N.C4 the start-up gives SHA-256 first, and refuses before it asks the server or mounts the sign-in', () => {
  const main = readFileSync(join(SRC, 'main.tsx'), 'utf8');
  const at = (line: RegExp) => {
    const found = main.search(line);
    assert.notEqual(found, -1, String(line));
    return found;
  };
  const start = main.slice(at(/^provideSha256\(\);$/m));
  assert.match(start, /if \(signInRefused\(window\.location\)\) \{[^}]*<CantSignIn \/>[^}]*\} else \{[\s\S]*initAuth\(\)/);
  assert.equal(main.match(/initAuth\(\)/g)?.length, 1);
});

test('no screen calls crypto.randomUUID(), which a page on plain http lacks', () => {
  function sources(dir: string): string[] {
    return readdirSync(dir).flatMap((name) => {
      const path = join(dir, name);
      if (statSync(path).isDirectory()) return sources(path);
      return /\.tsx?$/.test(name) && !/\.test\.ts$/.test(name) ? [path] : [];
    });
  }
  const callers = sources(SRC)
    .filter((file) => !file.endsWith(join('lib', 'plainHttp.ts')))
    .filter((file) => /\brandomUUID\s*\(/.test(readFileSync(file, 'utf8')))
    .map((file) => file.slice(SRC.length + 1));
  assert.deepEqual(callers, []);
});
