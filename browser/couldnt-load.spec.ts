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

test('H.C15 the state takes the focus from nothing else: what the person went to while the page asked keeps it', async ({ page }) => {
  let release = () => {};
  const waiting = new Promise<void>((r) => (release = r));
  await page.route(LAUNCHPAD, async (route) => {
    await waiting;
    return route.fulfill({ status: 500 });
  });
  await page.goto('/?view=shell');
  const home = page.getByRole('link', { name: 'zaentrum, home' });
  await home.focus();
  release();
  await expect(title(page)).toBeVisible();
  await expect(home).toBeFocused();
});

// The console's lines: the harness says when the page signs in again and
// where it comes back to; a script here says when the couldn't-load state is
// drawn, so the order of the two shows whether it was drawn first.
async function listen(page: Page) {
  const said: string[] = [];
  page.on('console', (m) => said.push(m.text()));
  await page.addInitScript(() => {
    new MutationObserver(() => {
      const drawn = [...document.querySelectorAll('h2')].some((h) => h.textContent === "couldn't load your apps");
      if (drawn && !(window as unknown as { told?: boolean }).told) {
        (window as unknown as { told?: boolean }).told = true;
        console.log('test: couldn’t-load drawn');
      }
    }).observe(document, { childList: true, subtree: true });
  });
  return said;
}
const signedIn = (said: string[]) => said.filter((s) => s.startsWith('harness: signinRedirect'));

test('H.C15 signed out: no empty state, the portal signs the person in again and comes back to the address it left', async ({ page }) => {
  const said = await listen(page);
  await page.route(LAUNCHPAD, (route) => route.fulfill({ status: 401 }));
  const address = '/?view=shell&at=%2Fspaces%2Fmanage';
  await page.goto(address);
  await expect.poll(() => signedIn(said)).toEqual([`harness: signinRedirect ${address}`]);
  // Back at the address it left; there a 401 again, right after signing in
  // again, is a request the server doesn't accept.
  await expect(title(page)).toBeVisible();
  expect(new URL(page.url()).pathname + new URL(page.url()).search).toBe(address);
  await expect(page.getByText("The server didn't accept the request. Check for an app update.", { exact: true })).toBeVisible();
  await details(page).click();
  await expect(page.getByText('HTTP 401 Unauthorized', { exact: true })).toBeVisible();
  expect(signedIn(said)).toHaveLength(1);
  // Before signing in again, the state wasn't drawn.
  expect(said.indexOf('test: couldn’t-load drawn')).toBeGreaterThan(said.indexOf(`harness: signinRedirect ${address}`));
});

test('H.C15 the next good answer ends the sign-in again: a later 401 signs the person in again, not a request refused', async ({ page }) => {
  const said = await listen(page);
  let status = 401;
  await page.route(LAUNCHPAD, (route) => (status === 200 ? route.fallback() : route.fulfill({ status })));
  await page.goto('/?view=shell');
  await expect.poll(() => signedIn(said)).toHaveLength(1);
  await expect(title(page)).toBeVisible();

  // A good answer, then a 401 again.
  status = 200;
  await tryAgain(page).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
  status = 401;
  await page.reload();
  await expect.poll(() => signedIn(said)).toHaveLength(2);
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

test.describe('H.C15 nothing else with the state', () => {
  test('H.C15 with nothing loaded, the first-run checklist isn’t drawn above the state', async ({ page }) => {
    // The checklist asks for its own record while the page loads; it is
    // judged once every one of those requests has its answer.
    let open = 0;
    const isSetup = (u: string) => new URL(u).pathname.startsWith('/api/portal/setup');
    page.on('request', (r) => isSetup(r.url()) && (open += 1));
    page.on('requestfinished', (r) => isSetup(r.url()) && (open -= 1));
    page.on('requestfailed', (r) => isSetup(r.url()) && (open -= 1));
    await page.route(LAUNCHPAD, (route) => route.fulfill({ status: 500 }));
    await page.goto('/?view=shell');
    await expect(title(page)).toBeVisible();
    const again = page.waitForResponse((r) => r.url().endsWith('/api/portal/launchpad'));
    await tryAgain(page).click();
    await again;
    await expect(title(page)).toBeVisible();
    await expect.poll(() => open).toBe(0);
    await expect(page.getByLabel('Set Up Your Server', { exact: true })).toHaveCount(0);
  });

  test('H.C15 the loading blocks aren’t drawn together with the state', async ({ page }) => {
    await page.route(LAUNCHPAD, (route) => route.fulfill({ status: 500 }));
    await page.goto('/?view=shell');
    await expect(title(page)).toBeVisible();
    await expect(page.locator('.lp-loading')).toHaveCount(0);
  });

  test('H.C16 no apps to open never shows while the page is still loading', async ({ page }) => {
    let release = () => {};
    const waiting = new Promise<void>((r) => (release = r));
    await page.route(LAUNCHPAD, async (route) => {
      await waiting;
      return route.fulfill({ status: 200, contentType: 'application/json', body: '{"spaces":[]}' });
    });
    await page.goto('/?view=shell&me=ops');
    await expect(page.locator('.lp-loading [role="status"]')).toHaveText('Loading your apps');
    await expect(page.getByRole('heading', { name: 'no apps to open' })).toHaveCount(0);
    release();
    await expect(page.getByRole('heading', { name: 'no apps to open' })).toBeVisible();
    await expect(page.locator('.lp-loading')).toHaveCount(0);
  });
});
