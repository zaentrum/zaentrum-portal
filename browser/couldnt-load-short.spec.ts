// H.C15, couldn't load: in a window too short for both, the state keeps its
// large size and leaves out its picture; an admin also gets a link to the
// platform's logs.
import { expect, test, type Page } from '@playwright/test';

const LAUNCHPAD = '**/api/portal/launchpad';
const title = (page: Page) => page.getByRole('heading', { name: "couldn't load your apps" });
const reason = (page: Page) => page.getByText('The server ran into a problem.', { exact: true });
const tryAgain = (page: Page) => page.getByRole('button', { name: 'try again' });
const logs = (page: Page) => page.getByRole('link', { name: 'logs', exact: true });
const picture = (page: Page) => page.locator('.lp-couldnt .nc-illu__art');

async function fails(page: Page, address = '/?view=shell') {
  await page.route(LAUNCHPAD, (route) => route.fulfill({ status: 500 }));
  await page.goto(address);
  await expect(title(page)).toBeVisible();
}

// The title, the reason and try again, whole inside the window as it stands.
async function inWindow(page: Page) {
  for (const part of [title(page), reason(page), tryAgain(page)]) await expect(part).toBeInViewport({ ratio: 1 });
  expect(await page.evaluate(() => window.scrollY)).toBe(0);
}
const scrolls = (page: Page) => page.evaluate(() => document.documentElement.scrollHeight - document.documentElement.clientHeight);
const titleSize = (page: Page) => title(page).evaluate((e) => getComputedStyle(e).fontSize);

for (const [name, size, shown] of [
  ['a computer', { width: 1280, height: 800 }, true],
  ['a phone held upright', { width: 360, height: 780 }, true],
  ['a phone held sideways', { width: 780, height: 360 }, false],
] as const) {
  test(`H.C15 ${name}: title, reason and try again in the window, the picture ${shown ? 'kept' : 'left out'}, the large size kept`, async ({ page }) => {
    await page.setViewportSize(size);
    await fails(page);
    if (shown) await expect(picture(page)).toBeVisible();
    else await expect(picture(page)).toBeHidden();
    await inWindow(page);
    await expect(page.locator('.lp-couldnt .nc-illu')).toHaveClass(/nc-illu--lg/);
    expect(await titleSize(page)).toBe('22px');
    if (shown) expect(await scrolls(page)).toBe(0);
  });
}

test('H.C15 the picture goes and comes with the window, and opening details leaves it', async ({ page }) => {
  await fails(page);
  await expect(picture(page)).toBeVisible();
  await page.setViewportSize({ width: 1280, height: 420 });
  await expect(picture(page)).toBeHidden();
  await page.setViewportSize({ width: 1280, height: 800 });
  await expect(picture(page)).toBeVisible();

  // The lowest window that still has the picture, with details closed: opening
  // them makes the page scroll, and the picture stays.
  const spare = await page.evaluate(() => {
    const box = document.querySelector('.lp-couldnt')!.getBoundingClientRect();
    return Math.floor(box.height - document.querySelector('.lp-couldnt > .nc-illu')!.getBoundingClientRect().height);
  });
  await page.setViewportSize({ width: 1280, height: 800 - spare });
  await expect(picture(page)).toBeVisible();
  await page.getByRole('button', { name: 'details' }).click();
  await expect(page.getByText('HTTP 500 Internal Server Error', { exact: true })).toBeVisible();
  // The page measures on the resize event, which comes with a next frame: it
  // is judged after that.
  const resized = page.evaluate(
    () => new Promise<void>((done) => window.addEventListener('resize', () => requestAnimationFrame(() => done()), { once: true })),
  );
  await page.setViewportSize({ width: 1279, height: 800 - spare });
  await resized;
  await expect(picture(page)).toBeVisible();
});

test('H.C15 twice the text size on a computer: the picture makes room, nothing scrolls', async ({ page }) => {
  await fails(page);
  await expect(picture(page)).toBeVisible();
  await page.addStyleTag({ content: 'html { font-size: 200% }' });
  await expect.poll(() => titleSize(page)).toBe('44px');
  await expect(picture(page)).toBeHidden();
  await inWindow(page);
  expect(await scrolls(page)).toBe(0);
});

test('H.C15 twice the text size on a phone held upright: title, reason and try again in the window', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 780 });
  await fails(page);
  await page.addStyleTag({ content: 'html { font-size: 200% }' });
  await expect.poll(() => titleSize(page)).toBe('44px');
  await inWindow(page);
});

// Held sideways at twice the text size the height does not take all of it:
// the picture is out, and the page scrolls to try again.
test('H.C15 twice the text size on a phone held sideways: no picture, the title in the window, try again a scroll away', async ({ page }) => {
  await page.setViewportSize({ width: 780, height: 360 });
  await fails(page);
  await page.addStyleTag({ content: 'html { font-size: 200% }' });
  await expect.poll(() => titleSize(page)).toBe('44px');
  await expect(picture(page)).toBeHidden();
  await expect(title(page)).toBeInViewport({ ratio: 1 });
  await tryAgain(page).scrollIntoViewIfNeeded();
  await expect(tryAgain(page)).toBeInViewport({ ratio: 1 });
});

test('H.C15 an admin gets the link to the logs beside try again, which keeps the focus', async ({ page }) => {
  await fails(page);
  await expect(logs(page)).toHaveAttribute('href', '/portal/logs');
  await expect(tryAgain(page)).toBeFocused();
  const [button, link] = [await tryAgain(page).boundingBox(), await logs(page).boundingBox()];
  expect(Math.abs(button!.y - link!.y)).toBeLessThan(2);
  expect(link!.x).toBeGreaterThan(button!.x + button!.width);
  // It opens inside the portal, where the logs page is.
  await logs(page).click();
  await expect(page.getByText("a page inside the shell: a notice's link opened it")).toBeVisible();
});

for (const [who, me] of [
  ['someone who is not an admin', 'viewer'],
  ['the admin role through another client', 'elsewhere'],
] as const) {
  test(`H.C15 no link to the logs for ${who}`, async ({ page }) => {
    const answered = page.waitForResponse((r) => r.url().endsWith('/api/portal/me'));
    await fails(page, `/?view=shell&me=${me}`);
    await answered;
    await expect(tryAgain(page)).toBeVisible();
    await expect(logs(page)).toHaveCount(0);
  });
}

test('H.C15 no link to the logs where the portal can’t say who is signed in', async ({ page }) => {
  await page.route('**/api/portal/me', (route) => route.fulfill({ status: 500 }));
  const answered = page.waitForResponse((r) => r.url().endsWith('/api/portal/me'));
  await fails(page);
  await answered;
  await expect(tryAgain(page)).toBeVisible();
  await expect(logs(page)).toHaveCount(0);
});

test('H.C16 no apps to open still fits a phone held sideways', async ({ page }) => {
  await page.setViewportSize({ width: 780, height: 360 });
  await page.route(LAUNCHPAD, (route) => route.fulfill({ status: 200, contentType: 'application/json', body: '{"spaces":[]}' }));
  await page.goto('/?view=shell&me=viewer');
  await expect(page.getByRole('heading', { name: 'no apps to open' })).toBeInViewport({ ratio: 1 });
  await expect(page.getByText('An admin decides which apps each account can open.', { exact: true })).toBeInViewport({ ratio: 1 });
});
