// node --test: which sign-in failure the home page says itself (H.C15), and
// which stays the app's own screen. Excluded from the app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { saidByThePage } from './signIn.ts';

const asked = { source: 'signinRedirect', args: { state: { returnTo: '/portal/' } } };

test('H.C15 the sign-in the home page asked for, for someone signed in, is the page’s to say', () => {
  assert.equal(saidByThePage({ isAuthenticated: true, error: asked }), true);
});

test('every other failure stays the app’s screen', () => {
  // Nobody is signed in: there is no page to say it on.
  assert.equal(saidByThePage({ isAuthenticated: false, error: asked }), false);
  // A sign-in a hosted app asked for names no address to come back to.
  assert.equal(saidByThePage({ isAuthenticated: true, error: { source: 'signinRedirect' } }), false);
  for (const source of ['signinCallback', 'renewSilent', 'signoutRedirect', 'unknown']) {
    assert.equal(saidByThePage({ isAuthenticated: true, error: { ...asked, source } }), false, source);
  }
  assert.equal(saidByThePage({ isAuthenticated: true }), false);
  // The app's own sign-in, though it names where to come back to: its screen
  // says it, and offers to sign in.
  const own = { ...asked, args: { state: { returnTo: '/portal/', from: 'app' } } };
  assert.equal(saidByThePage({ isAuthenticated: true, error: own }), false);
});
