// node --test: the restore the page follows (R.C15), and which failed sign-ins
// leave the restoring page where it is. Excluded from the app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { follow, following, keptWhileRestoring, restoreEnded, stopFollowing } from './restoring.ts';

test('a failed renewal or sign-in leaves the app where it is only while a restore is followed', () => {
  const renewal = { isAuthenticated: true, error: { source: 'renewSilent' } };
  const redirect = { isAuthenticated: true, error: { source: 'signinRedirect' } };
  assert.equal(keptWhileRestoring(renewal), false);

  follow('2026-11-14T00-00-05Z#a');
  assert.deepEqual(following(), { request: '2026-11-14T00-00-05Z#a', ended: false });
  assert.equal(keptWhileRestoring(renewal), true);
  assert.equal(keptWhileRestoring(redirect), true);
  // Nobody is signed in, or another failure: the app's own screen.
  assert.equal(keptWhileRestoring({ ...renewal, isAuthenticated: false }), false);
  assert.equal(keptWhileRestoring({ isAuthenticated: true, error: { source: 'signinCallback' } }), false);
  assert.equal(keptWhileRestoring({ isAuthenticated: true }), false);

  assert.equal(restoreEnded()?.ended, true);
  assert.equal(keptWhileRestoring(renewal), true);

  stopFollowing();
  assert.equal(following(), null);
  assert.equal(restoreEnded(), null);
  assert.equal(keptWhileRestoring(renewal), false);
});
