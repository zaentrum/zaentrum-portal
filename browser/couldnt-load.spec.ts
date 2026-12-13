// H.C15, couldn't load: say why. When the spaces couldn't load, the home page
// shows the design system's empty state of its error kind in the space's
// place, without the spaces bar: what couldn't load, the reason by the
// answer's status, try again, and the status under details. Signed out has
// no empty state, and an empty list of spaces is no error.
import { expect, test, type Page } from '@playwright/test';

const LAUNCHPAD = '**/api/portal/launchpad';
const title = (page: Page) => page.getByRole('heading', { name: "couldn't load your apps" });
const tryAgain = (page: Page) => page.getByRole('button', { name: 'try again' });
const details = (page: Page) => page.getByRole('button', { name: 'details' });

test('H.C15 an answer that failed: what couldn’t load and why in the space’s place, try again, and the status under details, closed at first', async ({ page }) => {
  await page.route(LAUNCHPAD, (route) => route.fulfill({ status: 500, body: 'portal-api ran into a problem' }));
  await page.goto('/?view=shell');
  await expect(title(page)).toBeVisible();
  await expect(page.getByText('The server ran into a problem.', { exact: true })).toBeVisible();
  await expect(tryAgain(page)).toBeVisible();
  // No spaces bar, no space, and not the server's own words.
  await expect(page.getByRole('navigation', { name: 'spaces' })).toHaveCount(0);
  await expect(page.getByRole('heading', { level: 1 })).toHaveCount(0);
  await expect(page.locator('[data-nc-tile]')).toHaveCount(0);
  await expect(page.getByText(/portal-api ran into a problem/)).toHaveCount(0);

  await expect(details(page)).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByText('HTTP 500 Internal Server Error', { exact: true })).toBeHidden();
  await details(page).click();
  await expect(page.getByText('HTTP 500 Internal Server Error', { exact: true })).toBeVisible();
});

for (const [cause, fail, reason, status] of [
  ['no answer', 'abort', "Can't reach the server.", null],
  ['a 503', 503, 'The server ran into a problem.', 'HTTP 503 Service Unavailable'],
  ['a 429', 429, 'The server is busy.', 'HTTP 429 Too Many Requests'],
  ['a 404', 404, "The server didn't accept the request. Check for an app update.", 'HTTP 404 Not Found'],
] as const) {
  test(`H.C15 the reason by cause: ${cause}`, async ({ page }) => {
    await page.route(LAUNCHPAD, (route) => (fail === 'abort' ? route.abort('failed') : route.fulfill({ status: fail, body: 'Can’t reach the server.' })));
    await page.goto('/?view=shell&at=%2Fspaces%2Fsettings');
    await expect(title(page)).toBeVisible();
    await expect(page.getByText(reason, { exact: true })).toBeVisible();
    if (status === null) {
      // Nothing came back to show: no details at all.
      await expect(details(page)).toHaveCount(0);
    } else {
      await details(page).click();
      await expect(page.getByText(status, { exact: true })).toBeVisible();
    }
  });
}

test('H.C15 try again asks once more and shows the loading state while it waits', async ({ page }) => {
  let failing = true;
  let release = () => {};
  const waiting = new Promise<void>((r) => (release = r));
  await page.route(LAUNCHPAD, async (route) => {
    if (failing) return route.fulfill({ status: 500 });
    await waiting;
    return route.fallback();
  });
  await page.goto('/?view=shell');
  await expect(title(page)).toBeVisible();

  failing = false;
  await tryAgain(page).click();
  await expect(title(page)).toHaveCount(0);
  await expect(page.locator('.lp-loading [role="status"]')).toHaveText('Loading your apps');
  release();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
  await expect(page.getByRole('navigation', { name: 'spaces' }).getByRole('link')).toHaveText(['apps', 'manage', 'settings']);
});

test('H.C15 try again has the focus when the state shows, and again after a try again that failed', async ({ page }) => {
  let release = () => {};
  let calls = 0;
  await page.route(LAUNCHPAD, async (route) => {
    calls += 1;
    if (calls > 1) await new Promise<void>((r) => (release = r));
    return route.fulfill({ status: 500 });
  });
  await page.goto('/?view=shell');
  await expect(title(page)).toBeVisible();
  await expect(tryAgain(page)).toBeFocused();

  await tryAgain(page).click();
  await expect(title(page)).toHaveCount(0);
  await expect.poll(() => calls).toBe(2);
  release();
  await expect(title(page)).toBeVisible();
  await expect(tryAgain(page)).toBeFocused();
});

test('H.C15 signed out: no empty state, the portal signs the person in again', async ({ page }) => {
  const said: string[] = [];
  page.on('console', (m) => said.push(m.text()));
  await page.route(LAUNCHPAD, (route) => route.fulfill({ status: 401 }));
  await page.goto('/?view=shell');
  await expect.poll(() => said).toContain('harness: signinRedirect');
  await expect(page.locator('.lp-loading [role="status"]')).toHaveText('Loading your apps');
  await expect(title(page)).toHaveCount(0);

  // A 401 again, right after the portal signed the person in again, is a
  // request the server doesn't accept.
  await page.reload();
  await expect(title(page)).toBeVisible();
  await expect(page.getByText("The server didn't accept the request. Check for an app update.", { exact: true })).toBeVisible();
  await details(page).click();
  await expect(page.getByText('HTTP 401 Unauthorized', { exact: true })).toBeVisible();
  expect(said.filter((s) => s === 'harness: signinRedirect')).toHaveLength(1);
});

test('H.C15 an empty list of spaces is not an error and does not read as one', async ({ page }) => {
  await page.route(LAUNCHPAD, (route) => route.fulfill({ status: 200, contentType: 'application/json', body: '{"spaces":[]}' }));
  const answered = page.waitForResponse((r) => r.url().endsWith('/api/portal/launchpad'));
  await page.goto('/?view=shell&me=ops');
  await answered;
  await expect(page.getByRole('banner')).toBeVisible();
  await expect(page.getByText(/couldn't load/)).toHaveCount(0);
  await expect(page.locator('.lp-loading')).toHaveCount(0);
});

test('H.C16 an account that may open no tile: no apps to open, why, and no button, under the top bar', async ({ page }) => {
  await page.route(LAUNCHPAD, (route) => route.fulfill({ status: 200, contentType: 'application/json', body: '{"spaces":[]}' }));
  await page.goto('/?view=shell&me=ops');
  await expect(page.getByRole('heading', { name: 'no apps to open' })).toBeVisible();
  await expect(page.getByText('An admin decides which apps each account can open.', { exact: true })).toBeVisible();
  await expect(page.getByRole('main').getByRole('button')).toHaveCount(0);
  await expect(page.getByRole('navigation', { name: 'spaces' })).toHaveCount(0);
  await expect(page.getByRole('banner')).toBeVisible();
  const heading = await page.getByRole('heading', { name: 'no apps to open' }).boundingBox();
  const bar = await page.getByRole('banner').boundingBox();
  expect(heading!.y).toBeGreaterThan(bar!.y + bar!.height);
});
