// The app on plain http (docs/platform, home, home addresses and the web
// apps). A browser offers some things only to a secure context - https, or
// this device itself - and a home has neither a name nor a certificate. What
// the app needs of them it brings itself, only where the browser offers none;
// and at a host that is no home address it starts no sign-in at all. Pure:
// plainHttp.test.ts runs it under node --test.
//
// The same module, with the same tests, is in zaentrum/chino-web and
// zaentrum/katalog-manager-ui (src/lib/plainHttp.ts, sha256.ts,
// plainHttp.test.ts). The rule for home addresses is the same in each,
// letter for letter: a change to it goes to all three.

import { sha256 } from './sha256.ts';

/** What a page on plain http says at a host that is no home address. */
export const CANT_SIGN_IN = {
  title: "can't sign in here",
  reason: 'no https at this address',
} as const;

/**
 * Whether `hostname`, as a page's location has it (an IPv6 address in
 * brackets), is a home address: a private or link-local address, this device,
 * or a name ending in .local or .localhost. A name is read as it is written,
 * never by what it resolves to.
 */
export function isHomeAddress(hostname: string): boolean {
  const host = hostname.toLowerCase();
  if (host.startsWith('[')) {
    const address = host.slice(1, -1);
    if (address === '::1') return true;
    // The first of the eight groups; an address that begins "::" has 0 there.
    const first = parseInt(address.split(':')[0] || '0', 16);
    return (first & 0xffc0) === 0xfe80 || (first & 0xfe00) === 0xfc00;
  }
  const v4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(host);
  if (v4) {
    const [a, b, c, d] = v4.slice(1).map(Number);
    if ([a, b, c, d].some((n) => n > 255)) return false;
    return (
      a === 10 ||
      a === 127 ||
      (a === 172 && b >= 16 && b <= 31) ||
      (a === 192 && b === 168) ||
      (a === 169 && b === 254)
    );
  }
  const last = host.replace(/\.$/, '').split('.').pop();
  return last === 'local' || last === 'localhost';
}

/** Whether the page at `location` must start no sign-in: plain http at a
 *  host that is no home address. */
export function signInRefused(location: { protocol: string; hostname: string }): boolean {
  return location.protocol === 'http:' && !isHomeAddress(location.hostname);
}

// async: whatever is wrong with a call rejects its promise, as the browser's
// own digest does, and nothing is thrown at once.
async function digest(algorithm: AlgorithmIdentifier, data: BufferSource): Promise<ArrayBuffer> {
  const name = typeof algorithm === 'string' ? algorithm : algorithm.name;
  if (name.toUpperCase() !== 'SHA-256') {
    throw new DOMException('Only SHA-256 on plain http.', 'NotSupportedError');
  }
  const bytes = ArrayBuffer.isView(data)
    ? new Uint8Array(data.buffer, data.byteOffset, data.byteLength)
    : new Uint8Array(data);
  return sha256(bytes).buffer;
}

/**
 * Where a page on plain http has no `crypto.subtle`, gives it one that can do
 * `digest` with SHA-256 and nothing else: the sign-in library makes its check
 * value with it (PKCE). Called once, before the sign-in library runs
 * (main.tsx). A console the shell hosts runs in the same document and finds
 * it there; calling this again does nothing. A page on https is never given
 * one, and a browser's own is never replaced. Returns whether it gave one.
 */
export function provideSha256(
  location: { protocol: string } = window.location,
  crypto: { subtle?: unknown } = window.crypto,
): boolean {
  if (location.protocol !== 'http:' || crypto.subtle) return false;
  Object.defineProperty(crypto, 'subtle', { configurable: true, value: Object.freeze({ digest }) });
  return true;
}

/**
 * A new identifier, a UUID of version 4: the browser's `crypto.randomUUID()`,
 * and where a page has none (plain http), the same form made from
 * `crypto.getRandomValues()`, which every page has.
 */
export function newId(crypto: Pick<Crypto, 'getRandomValues'> & { randomUUID?: () => string } = globalThis.crypto): string {
  if (typeof crypto.randomUUID === 'function') return crypto.randomUUID();
  const bytes = crypto.getRandomValues(new Uint8Array(16));
  bytes[6] = (bytes[6] & 0x0f) | 0x40; // version 4
  bytes[8] = (bytes[8] & 0x3f) | 0x80; // variant 10
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('');
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`;
}
