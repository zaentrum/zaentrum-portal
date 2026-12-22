// node --test: the restore the page follows (R.C15), and which failed sign-ins
// leave the restoring page where it is. Excluded from the app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { KEPT, follow, following, keptWhileRestoring, restoreEnded, stopFollowing } from './restoring.ts';

// The tab's storage, which outlives a reload.
const tab = new Map<string, string>();
Object.defineProperty(globalThis, 'sessionStorage', {
  configurable: true,
  value: {
    getItem: (key: string) => tab.get(key) ?? null,
    setItem: (key: string, value: string) => void tab.set(key, value),
    removeItem: (key: string) => void tab.delete(key),
  },
});

// The module as a page that is loaded anew has it.
const reloaded = (round: string): Promise<typeof import('./restoring.ts')> => import(`./restoring.ts?${round}`);

test('the request followed outlives a reload, and nothing does once the restore is over', async () => {
  follow('2026-11-14T00-00-05Z#a');
  // The request's value alone: no name typed, no token.
  assert.deepEqual([...tab], [[KEPT, '2026-11-14T00-00-05Z#a']]);
  assert.deepEqual((await reloaded('running')).following(), { request: '2026-11-14T00-00-05Z#a', ended: false });

  restoreEnded();
  assert.equal(tab.size, 0);
  assert.equal((await reloaded('ended')).following(), null);
  // The page that saw it end still says so.
  assert.equal(following()?.ended, true);

  follow('2026-11-14T00-00-05Z#b');
  stopFollowing();
  assert.equal(tab.size, 0);
});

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

  restoreEnded();
  assert.equal(following()?.ended, true);
  assert.equal(keptWhileRestoring(renewal), true);

  stopFollowing();
  assert.equal(following(), null);
  restoreEnded();
  assert.equal(following(), null);
  assert.equal(keptWhileRestoring(renewal), false);
});
