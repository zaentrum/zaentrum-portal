// P2: the launchpad's answer is held by the shell, and asked for again each
// time the home page opens and each time the search starts on another page,
// so a tile added while the shell is open shows without a reload.
import { expect, test } from '@playwright/test';

const mock = `http://localhost:${Number(process.env.BROWSER_MOCK_PORT) || 8891}`;
const fresh = {
  key: 'p2.fresh',
  appKey: 'chino',
  spaceKey: 'apps',
  title: 'zz fresh',
  description: 'Added while the shell was open',
  icon: '',
  target: '',
  order: 90,
  badge: '',
  badgeTone: '',
  status: '',
  external: false,
  open: 'inline',
  enabled: true,
  audience: [],
};

test.afterEach(async ({ request }) => {
  await request.delete(`${mock}/api/portal/tiles/${fresh.key}`);
});

test('P2 a tile added while the shell is open shows when the home page opens again, and the search on a console finds it', async ({ page, request }) => {
  await page.goto('/?view=shell');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
  await expect(page.getByText('zz fresh', { exact: true })).toHaveCount(0);

  // To a console inside the shell, then the tile is added.
  await page.getByRole('button', { name: /user menu$/ }).click();
  await page.getByRole('menuitem', { name: 'settings' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('settings');
  await page.getByRole('main').getByRole('button', { name: /^operator/ }).click();
  await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
  expect((await request.post(`${mock}/api/portal/tiles`, { data: fresh })).ok()).toBe(true);

  // The search on the console asks again, and lists it.
  await page.getByRole('combobox', { name: 'search apps' }).or(page.getByRole('searchbox', { name: 'search apps' })).fill('fresh');
  await expect(page.getByRole('listbox', { name: 'results' }).getByRole('option', { name: 'zz fresh' })).toBeVisible();
  await page.keyboard.press('Escape');

  // Home again: the first space holds it, without a reload.
  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
  await expect(page.getByText('zz fresh', { exact: true })).toBeVisible();
});
