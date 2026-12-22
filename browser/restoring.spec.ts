// R.C15: the sign-in service is down with the platform while it restores. The
// app as it is built (view=app), against the mock portal-api: what the shell
// does when a sign-in fails must leave the restoring page where it is.
import { platform as asking, tick } from './asked';
import { expect, test, type Page, type Route } from './test';

const title = (page: Page) => page.getByRole('heading', { level: 1 });
const rows = (page: Page) => page.getByRole('table').locator('tbody tr');
const open = async (page: Page) => {
  await page.goto('/?view=app&at=%2Fbackups');
  await expect(rows(page)).toHaveCount(6);
};
// The library's own renewal fails, and the page has rendered it: the failure is
// there by the next frame but one.
const renewalFails = (page: Page) =>
  page.evaluate(() => {
    window.harnessRenewFails!();
    return new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  });

test('R.C15 a sign-in that fails while it restores leaves the restoring page', async ({ page }) => {
  await open(page);
  await rows(page).nth(1).getByRole('button', { name: /^restore / }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox').fill('media.example.org');
  await dialog.getByRole('button', { name: 'restore', exact: true }).click();
  await expect(title(page)).toHaveText('restoring');
  await renewalFails(page);
  await expect(title(page)).toHaveText('restoring');
  await expect(page.getByText(/sign-in failed/)).toHaveCount(0);
});

test('R.C15 without a restore the same failure is said, as before, with sign in', async ({ page }) => {
  await open(page);
  await renewalFails(page);
  await expect(page.getByText('sign-in failed: Failed to fetch')).toBeVisible();
  await page.evaluate(() => (window.harnessSignIn = 'away'));
  const asked = page.waitForEvent('console', (m) => m.text().startsWith('harness: signinRedirect /'));
  await page.getByRole('button', { name: 'sign in' }).click();
  await asked;
});

const ME = '**/api/portal/me';
const DISCOVERY = '**/auth/realms/zaentrum/.well-known/openid-configuration';
const KEPT = 'zaentrum.restore';

// The document the mock answers, for a test that changes it, and the page
// asking with the answers the test gives.
async function platform(page: Page, mock: string) {
  const doc = await (await page.request.get(`${mock}/api/portal/backups`)).json();
  const state = await asking(page);
  await page.route(DISCOVERY, (route) => route.fulfill({ json: {} }));
  return { doc, state };
}

// restore asks for a restore of the second set, and answers the request's value.
async function restore(page: Page) {
  await rows(page).nth(1).getByRole('button', { name: /^restore / }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox').fill('media.example.org');
  const taken = page.waitForResponse((res) => res.url().endsWith('/restore') && res.request().method() === 'POST');
  await dialog.getByRole('button', { name: 'restore', exact: true }).click();
  const { request } = (await (await taken).json()) as { request: string };
  await expect(title(page)).toHaveText('restoring');
  return request;
}

const kept = (page: Page) => page.evaluate(() => ({ ...sessionStorage }));
const refusedOf = (doc: object, request: string) => ({ ...doc, restore: { request, result: 'Refused', reason: 'Refused', message: 'refused: nothing was changed' } });
const says = (doc: unknown) => (route: Route) => route.fulfill({ json: doc });
const unsigned = (route: Route) => route.fulfill({ status: 401, body: '' });

test('R.C15 a restore refused after a renewal failed signs in again, and no sign-in failure takes the page', async ({ page, mock }) => {
  await page.clock.install();
  const { doc, state } = await platform(page, mock);
  await open(page);
  const request = await restore(page);
  await renewalFails(page);
  // The person is on the sign-in page: the document is left standing.
  await page.evaluate(() => (window.harnessSignIn = 'away'));
  const said = page.waitForEvent('console', (m) => m.text() === 'harness: signinRedirect /portal/backups');
  state.stands = says(refusedOf(doc, request));
  await tick(page, state);
  await said;
  await expect(page.getByText(/sign-in failed/)).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'sign in' })).toBeVisible();
});

test('R.C15 a reload while the platform is down comes back to the restoring page', async ({ page, mock }) => {
  await page.clock.install();
  const { state } = await platform(page, mock);
  await open(page);
  const request = await restore(page);
  // The request's value alone is kept: no name typed, no token.
  expect(await kept(page)).toEqual({ [KEPT]: request });

  const down = (route: Route) => route.fulfill({ status: 503, body: '<html>unavailable</html>' });
  await page.route('**/api/portal/**', down);
  await page.reload();
  await expect(title(page)).toHaveText('restoring');
  await expect(page.getByText(/sign-in failed/)).toHaveCount(0);

  await page.unroute('**/api/portal/**', down);
  state.stands = unsigned;
  await tick(page, state);
  await expect(page.getByRole('button', { name: 'sign in' })).toBeVisible();
  // Over: a reload from here opens the page, not a restore.
  expect(await kept(page)).toEqual({});
});

test('R.C15 after a reload who asked is asked for until portal-api says, and a refused restore comes back to the page', async ({ page, mock }) => {
  await page.clock.install();
  const { doc, state } = await platform(page, mock);
  await open(page);
  const request = await restore(page);
  const down = (route: Route) => route.fulfill({ status: 503, body: 'Service Unavailable' });
  await page.route('**/api/portal/**', down);
  await page.reload();
  await expect(title(page)).toHaveText('restoring');
  await page.unroute('**/api/portal/**', down);
  state.stands = says(refusedOf(doc, request));
  await tick(page, state);
  await page.clock.runFor(10_000);
  await expect(rows(page)).toHaveCount(6);
});

// The identity as the portal-api says it from now on, asked for again by a
// sign-in that was renewed.
async function renewedAs(page: Page, status: number) {
  await page.route(ME, (route) => route.fulfill({ status, body: '' }));
  const asked = page.waitForResponse(ME);
  await page.evaluate(() => window.harnessRenews!());
  await asked;
}

for (const [status, still] of [
  [401, true],
  [503, true],
  [403, false],
] as const) {
  test(`R.C15 a ${status} from /me while it restores ${still ? 'keeps' : 'drops'} the admin who asked`, async ({ page, mock }) => {
    await page.clock.install();
    const { doc, state } = await platform(page, mock);
    await open(page);
    const request = await restore(page);
    await renewedAs(page, status);
    let again = 0;
    page.on('request', (r) => {
      if (r.url().endsWith('/api/portal/me')) again++;
    });
    // What is known is not asked for again: a later failure, once the restore
    // is over, would take the page from them.
    state.stands = says({ ...doc, restore: { request, result: 'Running' } });
    await tick(page, state);
    await tick(page, state);
    expect(again).toBe(0);
    // Refused, so the page comes back to whoever may have it.
    state.stands = says(refusedOf(doc, request));
    await tick(page, state);
    if (still) await expect(rows(page)).toHaveCount(6);
    else {
      await expect(title(page).filter({ hasText: 'backups' })).toHaveCount(0);
      await expect(rows(page)).toHaveCount(0);
    }
  });
}

const DOWN_TEXT = 'The platform is down while its databases are set back. This takes a few minutes.';
const KEEP_TEXT = 'Keep this page open, or come back later.';
const ENDED_TEXT = 'The restore has ended. Sign in to see how it went.';
const failed = (page: Page) => page.getByText(/sign-in failed/);
// Shown on the restoring page: a screen reader's region says it too.
const shown = (page: Page, text: string) => page.locator('.bkp--restoring').getByText(text);
const signIn = (page: Page) => page.getByRole('button', { name: 'sign in' });
const down = (route: Route) => route.fulfill({ status: 503, body: 'Service Unavailable' });

// loaded is the backups page loaded again while a restore is followed, with no
// sign-in it can use and the platform down.
async function loaded(page: Page, query: string) {
  await page.addInitScript((key) => {
    if (sessionStorage.getItem('test.loaded')) return;
    sessionStorage.setItem('test.loaded', '1');
    sessionStorage.setItem(key, '2026-11-20T00-00-05Z#mine');
  }, KEPT);
  await page.route('**/api/portal/**', down);
  await page.goto(`/?view=app&at=%2Fbackups&${query}`);
}

for (const [how, query] of [
  ['a sign-in that has run out', 'session=expired'],
  ['no sign-in', 'session=none'],
] as const) {
  test(`R.C15 loaded again with ${how} and no sign-in service, the restoring page stays`, async ({ page }) => {
    await page.clock.install();
    const signIns: string[] = [];
    page.on('console', (m) => m.text().startsWith('harness: signin') && signIns.push(m.text()));
    await loaded(page, `${query}&signin=unreachable`);
    await expect(title(page)).toHaveText('restoring');
    await page.clock.runFor(1_000);
    await expect(title(page)).toHaveText('restoring');
    await expect(failed(page)).toHaveCount(0);
    // Nobody is sent to sign in while it restores.
    expect(signIns).toEqual([]);

    // portal-api is back and takes no sign-in of before; the sign-in service too.
    await page.unroute('**/api/portal/**', down);
    const state = await asking(page);
    await page.route(DISCOVERY, (route) => route.fulfill({ json: {} }));
    state.stands = down;
    await tick(page, state);
    await expect(shown(page, DOWN_TEXT)).toBeVisible();
    state.stands = unsigned;
    await tick(page, state);
    await expect(signIn(page)).toBeVisible();
    await expect(shown(page, ENDED_TEXT)).toBeVisible();
    // A renewal was tried first; it failed, and is not said as a failed sign-in.
    expect(signIns).toContain('harness: signinSilent');
    await expect(failed(page)).toHaveCount(0);
    // Signing in that fails leaves the page.
    await signIn(page).click();
    await page.clock.runFor(1_000);
    await expect(page.getByText("Can't reach the server.")).toBeVisible();
    await expect(failed(page)).toHaveCount(0);
  });
}

test('R.C15 loaded again with a sign-in that has run out while the restore waits, it is renewed and the restoring page stays', async ({ page, mock }) => {
  await page.clock.install();
  const doc = await (await page.request.get(`${mock}/api/portal/backups`)).json();
  const state = await asking(page);
  state.stands = unsigned;
  await page.addInitScript((key) => {
    window.harnessSilent = 'renews';
    sessionStorage.setItem(key, '2026-11-20T00-00-05Z#mine');
  }, KEPT);
  await page.goto('/?view=app&at=%2Fbackups&session=expired');
  await expect(title(page)).toHaveText('restoring');
  await tick(page, state);
  state.stands = says({ ...doc, restoreAsked: '2026-11-20T00-00-05Z#mine' });
  // Signed in again: the page stands in the shell, and still follows.
  await expect(page.getByRole('link', { name: /zaentrum/ }).first()).toBeVisible();
  await tick(page, state);
  await expect(title(page)).toHaveText('restoring');
  await expect(signIn(page)).toHaveCount(0);
  await expect(shown(page, ENDED_TEXT)).toHaveCount(0);
  await expect(shown(page, DOWN_TEXT)).toHaveCount(0);
});

test('R.C15 a token that ran out while the restore only waits is renewed, not taken for its end', async ({ page, mock }) => {
  await page.clock.install();
  const { doc, state } = await platform(page, mock);
  await open(page);
  const request = await restore(page);
  await page.evaluate(() => (window.harnessSilent = 'renews'));
  state.stands = unsigned;
  await tick(page, state);
  state.stands = says({ ...doc, restoreAsked: request });
  await tick(page, state);
  await expect(title(page)).toHaveText('restoring');
  await expect(signIn(page)).toHaveCount(0);
  await expect(shown(page, ENDED_TEXT)).toHaveCount(0);
});

test('R.C15 a sign-in that cannot be renewed, with the platform never seen away, offers sign in without saying it has ended', async ({ page, mock }) => {
  await page.clock.install();
  const { state } = await platform(page, mock);
  await open(page);
  await restore(page);
  state.stands = unsigned;
  await tick(page, state);
  await expect(signIn(page)).toBeVisible();
  await expect(shown(page, ENDED_TEXT)).toHaveCount(0);
  await expect(shown(page, DOWN_TEXT)).toHaveCount(0);
});

test('R.C15 while the restore only waits, the platform is not said to be down', async ({ page, mock }) => {
  await page.clock.install();
  const { doc, state } = await platform(page, mock);
  await open(page);
  const request = await restore(page);
  await expect(shown(page, KEEP_TEXT)).toBeVisible();
  state.stands = says({ ...doc, restoreAsked: request });
  await tick(page, state);
  await tick(page, state);
  await expect(title(page)).toHaveText('restoring');
  await expect(shown(page, DOWN_TEXT)).toHaveCount(0);
  await page.clock.runFor(500);
  await expect(page.locator('.bkp__said')).toHaveText(KEEP_TEXT);

  // The operator has taken it: it is down, and said to be.
  state.stands = says({ ...doc, restore: { request, result: 'Stopping' } });
  await tick(page, state);
  await expect(shown(page, DOWN_TEXT)).toBeVisible();
  await page.clock.runFor(500);
  await expect(page.locator('.bkp__said')).toHaveText(`${DOWN_TEXT} ${KEEP_TEXT}`);
});

// Home by the top bar, and back to the backups page by its tile.
const leave = (page: Page) => page.getByRole('link', { name: /zaentrum/ }).first().click();
async function back(page: Page) {
  await page.getByRole('navigation', { name: 'spaces' }).getByRole('link', { name: 'settings' }).click();
  await page.getByRole('main').locator('[data-nc-tile]').filter({ has: page.getByText('backups', { exact: true }) }).click();
}

test('R.C15 left through the top bar while it restores, nothing of it is followed; the backups page finds it in the status again', async ({ page, mock }) => {
  await page.clock.install();
  const { doc, state } = await platform(page, mock);
  await open(page);
  const request = await restore(page);
  await leave(page);
  await expect(title(page)).toHaveText('apps');
  expect(await kept(page)).toEqual({});

  state.stands = says({ ...doc, restore: { request, result: 'Running' } });
  await back(page);
  await expect(title(page)).toHaveText('restoring');
  expect(await kept(page)).toEqual({ [KEPT]: request });

  // Left again: a renewal that fails is said as at any other time.
  await leave(page);
  await expect(title(page)).toHaveText('apps');
  await renewalFails(page);
  await expect(page.getByText('sign-in failed: Failed to fetch')).toBeVisible();
});

test('R.C15 a page loaded elsewhere than the backups page follows no restore', async ({ page }) => {
  await page.addInitScript((key) => sessionStorage.setItem(key, '2026-11-20T00-00-05Z#left'), KEPT);
  await page.goto('/?view=app&at=%2F');
  await expect(title(page)).toHaveText('apps');
  expect(await kept(page)).toEqual({});
  await renewalFails(page);
  await expect(page.getByText('sign-in failed: Failed to fetch')).toBeVisible();
});

// The sign-ins the page asks for, as the harness says them.
function signIns(page: Page) {
  const asked: string[] = [];
  page.on('console', (m) => m.text().startsWith('harness: signinRedirect') && asked.push(m.text()));
  return asked;
}

test('R.C15 once the restore has ended and the page is left, nothing of it stays', async ({ page, mock }) => {
  await page.clock.install();
  const { state } = await platform(page, mock);
  await open(page);
  await restore(page);
  state.stands = unsigned;
  await tick(page, state);
  await expect(page.getByRole('button', { name: 'sign in' })).toBeVisible();
  // The renewal that was tried has failed: leaving signs in.
  const asked = signIns(page);
  await page.evaluate(() => (window.harnessSignIn = 'away'));
  await leave(page);
  await expect.poll(() => asked.length).toBe(1);
  expect(await kept(page)).toEqual({});
  // A renewal that fails now is said as at any other time.
  await renewalFails(page);
  await expect(page.getByText('sign-in failed: Failed to fetch')).toBeVisible();
});

test('R.C15 left while it restores after a renewal failed, the sign-in starts', async ({ page }) => {
  await open(page);
  await restore(page);
  await renewalFails(page);
  const asked = signIns(page);
  await page.evaluate(() => (window.harnessSignIn = 'away'));
  await leave(page);
  await expect.poll(() => asked.length).toBe(1);
});

test('R.C15 where that sign-in fails, the screen that says so has sign in', async ({ page }) => {
  await page.clock.install();
  await open(page);
  await restore(page);
  await renewalFails(page);
  const asked = signIns(page);
  await page.evaluate(() => (window.harnessSignIn = 'unreachable'));
  await leave(page);
  await page.clock.runFor(1_000);
  await expect(page.getByText('sign-in failed: Failed to fetch')).toBeVisible();
  // Pressed while the service is still away, it stays; then it signs in.
  await signIn(page).click();
  await page.clock.runFor(1_000);
  await expect(page.getByText('sign-in failed: Failed to fetch')).toBeVisible();
  await page.evaluate(() => (window.harnessSignIn = 'away'));
  await signIn(page).click();
  await expect.poll(() => asked.length).toBe(3);
});

test('R.C15 a request withdrawn after a renewal failed offers sign in, and says no restore has ended', async ({ page, mock }) => {
  await page.clock.install();
  const { doc, state } = await platform(page, mock);
  await open(page);
  await restore(page);
  await renewalFails(page);
  await page.evaluate(() => (window.harnessSignIn = 'unreachable'));
  state.stands = says({ ...doc, restore: null, restoreAsked: '' });
  await tick(page, state);
  await page.clock.runFor(1_000);
  await expect(page.getByText("Can't reach the server.")).toBeVisible();
  await expect(signIn(page)).toBeVisible();
  await expect(shown(page, ENDED_TEXT)).toHaveCount(0);
  await expect(page.locator('.bkp__said')).toHaveText('');
});
