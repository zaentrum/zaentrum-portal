// The operator console, a name and its value (#72): a switched-off or never
// started verification says which it is, and the groups' columns line up.
import { expect, test, type Page } from './test';

const at = (query = '') => `/?view=shell&at=%2Foperator${query}`;
const main = (page: Page) => page.getByRole('main');
const field = (page: Page, name: string) =>
  main(page).locator('.op__field', { has: page.getByText(name, { exact: true }) });

test('a request nothing started says since when, and nothing spins', async ({ page }) => {
  await page.goto(at('&verification=stalled'));
  await expect(field(page, 'next run')).toContainText('not started');
  await expect(field(page, 'requested')).toContainText('25 min ago');
  await expect(field(page, 'operator version')).toContainText('v0.4.1');
  const button = main(page).getByRole('button', { name: 'verify now' });
  await expect(button).toBeDisabled();
  await expect(button).not.toHaveAttribute('aria-busy', 'true');
});

test('a waiting request shows nothing the run before said', async ({ page }) => {
  await page.goto(at('&verification=stalled'));
  await expect(field(page, 'next run')).toBeVisible();
  await expect(main(page).getByText(/checks passed/)).toHaveCount(0);
});

test('verification switched off names its setting and no earlier result', async ({ page }) => {
  await page.goto(at('&verification=off'));
  await expect(field(page, 'result')).toContainText('off');
  await expect(field(page, 'spec.verification.enabled')).toContainText('false');
  await expect(main(page).getByText('passed', { exact: true })).toHaveCount(0);
  await expect(main(page).getByRole('button', { name: 'verify now' })).toHaveCount(0);
});

test('where the operator does not say how it was installed, the places to look are listed', async ({ page }) => {
  await page.goto(at('&controller=none'));
  for (const place of ['OLM install', 'manifest install', 'appliance']) {
    await expect(main(page).getByText(place, { exact: true })).toBeVisible();
  }
});

test('the group tables line their columns up', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.goto(at());
  const groups = main(page).locator('.op__group table');
  await expect(groups.nth(1)).toBeVisible();
  const columns = await groups.evaluateAll((tables) =>
    tables.map((t) => Array.from(t.querySelectorAll('thead th'), (th) => Math.round(th.getBoundingClientRect().x))),
  );
  expect(columns.length).toBeGreaterThan(1);
  for (const c of columns) expect(c).toEqual(columns[0]);
});

test('an unclaimed group says what it means on its heading', async ({ page }) => {
  await page.goto(at());
  await expect(main(page).getByRole('heading', { name: 'unclaimed' })).toHaveAttribute('title', 'no platform chart, no addon');
});
