// node --test (type stripping, Node >= 22.18): H.C15, couldn't load: say why.
// Which reason a failed answer gets, and what stands under details. What a
// person sees and does is in browser/couldnt-load.spec.ts. Excluded from the
// app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { causeOf, detailsOf, failureOf, reasonOf } from './couldntLoad.ts';

const answered = (status: number) => ({ status, unreachable: false });

test('H.C15 a request that got no answer: the server can’t be reached, and there are no details', () => {
  const f = failureOf(new TypeError('Failed to fetch'));
  assert.deepEqual(f, { status: null, unreachable: true });
  assert.equal(reasonOf(f), "Can't reach the server.");
  assert.equal(detailsOf(f), null);
});

test('H.C15 a 408 is the connection’s too, with its status under details', () => {
  assert.equal(reasonOf(answered(408)), "Can't reach the server.");
  assert.equal(detailsOf(answered(408)), 'HTTP 408 Request Timeout');
});

test('H.C15 a 5xx: the server ran into a problem', () => {
  for (const s of [500, 502, 503, 504, 599]) assert.equal(reasonOf(answered(s)), 'The server ran into a problem.', String(s));
  assert.equal(detailsOf(answered(500)), 'HTTP 500 Internal Server Error');
  assert.equal(detailsOf(answered(503)), 'HTTP 503 Service Unavailable');
  assert.equal(detailsOf(answered(599)), 'HTTP 599');
});

test('H.C15 a 429: the server is busy', () => {
  assert.equal(reasonOf(answered(429)), 'The server is busy.');
  assert.equal(detailsOf(answered(429)), 'HTTP 429 Too Many Requests');
});

test('H.C15 any other 4xx: the server didn’t accept the request, a list is never removed', () => {
  for (const s of [400, 403, 404, 410, 422]) {
    assert.equal(reasonOf(answered(s)), "The server didn't accept the request. Check for an app update.", String(s));
  }
  assert.equal(detailsOf(answered(404)), 'HTTP 404 Not Found');
});

test('H.C15 a 401 is signed out, which has no reason: the portal signs the person in again', () => {
  assert.equal(causeOf(answered(401)), 'signedOut');
  assert.equal(reasonOf(answered(401)), null);
});

test('H.C15 the cause comes from the status, never from the error’s text', () => {
  const e = Object.assign(new Error("Can't reach the server."), { status: 500 });
  assert.equal(reasonOf(failureOf(e)), 'The server ran into a problem.');
  // An answer that came without a status that says more, such as one that
  // isn't JSON, is the server's problem, not the connection's.
  assert.deepEqual(failureOf(new SyntaxError('Unexpected token')), { status: null, unreachable: false });
  assert.equal(reasonOf(failureOf(new SyntaxError('x'))), 'The server ran into a problem.');
});
