// H.C14: while the home page's answer is on the way, nothing for 0.4
// seconds, then grey blocks in the shape of a space's title and its tiles; a
// screen reader hears “Loading your apps” once. The test holds portal-api's
// answer until it lets it go.
import { expect, test, type Page, type Route } from '@playwright/test';

async function holdAnswer(page: Page) {
  let release: () => void = () => {};
  const released = new Promise<void>((resolve) => (release = resolve));
  await page.route('**/api/portal/launchpad', async (route: Route) => {
    await released;
    await route.continue();
  });
  return release;
}

const blocks = (page: Page) => page.locator('.lp-loading__blocks');
const status = (page: Page) => page.getByRole('main').getByRole('status');

test('H.C14 loading: nothing at first, then the blocks of a title and tiles, “Loading your apps” said once, and the space when the answer comes', async ({ page }) => {
  const release = await holdAnswer(page);
  const started = Date.now();
  await page.goto('/?view=shell');
  await expect(page.getByRole('link', { name: 'zaentrum, home' })).toBeVisible();
  // Nothing for 0.4 seconds: no spinner, no words, no blocks.
  if (Date.now() - started < 300) await expect(blocks(page)).toHaveCount(0);
  await expect(page.getByText(/loading your launchpad/)).toHaveCount(0);

  await expect(blocks(page)).toBeVisible();
  expect(Date.now() - started).toBeGreaterThanOrEqual(400);
  await expect(blocks(page).locator('.lp-loading__title')).toHaveCount(1);
  await expect(blocks(page).locator('.lp-loading__tile')).toHaveCount(3);
  await expect(status(page)).toHaveText('Loading your apps');
  // The blocks are no content for a screen reader, and no bar comes before the answer.
  await expect(blocks(page)).toHaveAttribute('aria-hidden', 'true');
  await expect(page.getByRole('navigation', { name: 'spaces' })).toHaveCount(0);

  release();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
  await expect(blocks(page)).toHaveCount(0);
  await expect(page.getByRole('navigation', { name: 'spaces' })).toBeVisible();
  await expect(page.getByText('Loading your apps')).toHaveCount(0);
});

test('H.C14 the blocks stand as the tiles do: one under the other on a phone held upright', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 780 });
  const release = await holdAnswer(page);
  await page.goto('/?view=shell');
  await expect(blocks(page)).toBeVisible();
  const tiles = await blocks(page).locator('.lp-loading__tile').evaluateAll((els) => els.map((el) => el.getBoundingClientRect().top));
  expect(tiles[1]).toBeGreaterThan(tiles[0]);
  expect(tiles[2]).toBeGreaterThan(tiles[1]);
  release();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
});
