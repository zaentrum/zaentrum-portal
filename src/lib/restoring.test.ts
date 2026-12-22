// node --test: the restore the page follows (R.C15), and which failed sign-ins
// leave the restoring page where it is. Excluded from the app's tsc program.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { KEPT, follow, following, keptWhileRestoring, noteFollowed, onFollowing, restoreEnded, stopFollowing } from './restoring.ts';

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
  // Loaded again, nothing is known of it but the request.
  assert.deepEqual((await reloaded('running')).following(), { request: '2026-11-14T00-00-05Z#a', ended: false, unsure: false, away: false, runs: false });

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
  const failed = (source: string, isAuthenticated = true) => ({ isAuthenticated, error: { source } });
  const sources = ['renewSilent', 'signinRedirect', 'signinSilent'];
  for (const source of sources) assert.equal(keptWhileRestoring(failed(source)), false, source);

  follow('2026-11-14T00-00-05Z#a');
  // Whether anybody is signed in or not: a page loaded again may hold no sign-in it can use.
  for (const source of sources) for (const signedIn of [true, false]) assert.equal(keptWhileRestoring(failed(source, signedIn)), true, source);
  // Another failure: the app's own screen.
  assert.equal(keptWhileRestoring(failed('signinCallback')), false);
  assert.equal(keptWhileRestoring({ isAuthenticated: true }), false);

  restoreEnded();
  assert.equal(following()?.ended, true);
  assert.equal(keptWhileRestoring(failed('renewSilent')), true);

  stopFollowing();
  assert.equal(following(), null);
  restoreEnded();
  assert.equal(following(), null);
  assert.equal(keptWhileRestoring(failed('renewSilent')), false);
});

test('what is learnt of the restore is kept with it: the platform was away, the restore runs', () => {
  noteFollowed({ away: true });
  assert.equal(following(), null);

  follow('2026-11-14T00-00-05Z#a');
  let told = 0;
  const stop = onFollowing(() => told++);
  noteFollowed({ runs: true });
  noteFollowed({ away: true });
  // Said twice, told once.
  noteFollowed({ away: true, runs: true });
  stop();
  assert.equal(told, 2);
  assert.deepEqual(following(), { request: '2026-11-14T00-00-05Z#a', ended: false, unsure: false, away: true, runs: true });
  // The storage holds the request alone, as before.
  assert.deepEqual([...tab], [[KEPT, '2026-11-14T00-00-05Z#a']]);

  restoreEnded(true);
  assert.deepEqual([following()?.ended, following()?.unsure], [true, true]);
  // Another restore starts with nothing known of it.
  follow('2026-11-14T00-00-05Z#b', true);
  assert.deepEqual(following(), { request: '2026-11-14T00-00-05Z#b', ended: false, unsure: false, away: false, runs: true });
  stopFollowing();
});
