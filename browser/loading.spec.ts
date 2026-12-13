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

// stillClock gives the page a clock that stands still until the test moves it.
async function stillClock(page: Page) {
  const start = new Date('2026-12-13T09:00:00Z');
  await page.clock.install({ time: start });
  await page.clock.pauseAt(new Date(start.getTime() + 1000));
}

const blocks = (page: Page) => page.locator('.lp-loading__blocks');
// What the loading page says to a screen reader (the first-run checklist has a loader of its own).
const status = (page: Page) => page.locator('.lp-loading').getByRole('status');
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });

test('H.C14 loading: nothing and nothing said for 0.4 seconds, then the blocks of a title and tiles, “Loading your apps” said once, and the space when the answer comes', async ({ page }) => {
  // The page's clock is the test's: time moves only when the test moves it.
  await stillClock(page);
  const release = await holdAnswer(page);
  await page.goto('/?view=shell');
  await expect(page.getByRole('link', { name: 'zaentrum, home' })).toBeVisible();
  await expect(status(page)).toHaveCount(1);

  // Nothing for 0.4 seconds: no spinner, no words, no blocks, nothing said.
  await page.clock.runFor(399);
  await expect(blocks(page)).toHaveCount(0);
  await expect(status(page)).toHaveText('');
  await expect(page.getByText(/loading your launchpad/)).toHaveCount(0);

  // At 0.4 seconds the blocks, and the words, once.
  await page.clock.runFor(1);
  await expect(blocks(page)).toBeVisible();
  await expect(blocks(page).locator('.lp-loading__title')).toHaveCount(1);
  await expect(blocks(page).locator('.lp-loading__tile')).toHaveCount(3);
  await expect(status(page)).toHaveText('Loading your apps');
  await expect(page.getByRole('main').getByText('Loading your apps')).toHaveCount(1);
  // The blocks are no content for a screen reader, and no bar comes before the answer.
  await expect(blocks(page)).toHaveAttribute('aria-hidden', 'true');
  await expect(page.getByRole('navigation', { name: 'spaces' })).toHaveCount(0);
  // Still loading a while later: the words aren't said again.
  await page.clock.runFor(5000);
  await expect(status(page)).toHaveText('Loading your apps');

  release();
  await expect(h1(page)).toHaveText('apps');
  await expect(blocks(page)).toHaveCount(0);
  await expect(page.getByRole('navigation', { name: 'spaces' })).toBeVisible();
  await expect(page.getByText('Loading your apps')).toHaveCount(0);
});

test('H.C14 an answer within 0.4 seconds shows no blocks and says nothing', async ({ page }) => {
  await stillClock(page);
  const release = await holdAnswer(page);
  await page.goto('/?view=shell');
  await expect(status(page)).toHaveCount(1);
  await page.clock.runFor(300);
  release();
  await expect(h1(page)).toHaveText('apps');
  await page.clock.runFor(1000);
  await expect(blocks(page)).toHaveCount(0);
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
