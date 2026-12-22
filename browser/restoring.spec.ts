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

test('R.C15 without a restore the same failure is said, as before', async ({ page }) => {
  await open(page);
  await renewalFails(page);
  await expect(page.getByText('sign-in failed: Failed to fetch')).toBeVisible();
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

test('R.C15 once the restore has ended and the page is left, nothing of it stays', async ({ page, mock }) => {
  await page.clock.install();
  const { state } = await platform(page, mock);
  await open(page);
  await restore(page);
  state.stands = unsigned;
  await tick(page, state);
  await expect(page.getByRole('button', { name: 'sign in' })).toBeVisible();
  await page.getByRole('link', { name: /zaentrum/ }).first().click();
  await expect(title(page).filter({ hasText: 'backups' })).toHaveCount(0);
  // A renewal that fails now is said as at any other time.
  await renewalFails(page);
  await expect(page.getByText('sign-in failed: Failed to fetch')).toBeVisible();
});
