// H.C2: while an app the shell hosts is open, the bar names it with the word
// of its tile, from the launchpad's answer. The example addon's app has one
// tile, "example queue", in the ops space, which the ops role sees.
import { expect, test, type Page } from '@playwright/test';

const appName = (page: Page) => page.getByRole('banner').locator('.nc-topbar__app-name');

test('H.C2 the bar names a hosted app with its tile’s word', async ({ page }) => {
  await page.goto('/?view=shell&me=ops&at=%2Fapp%2Fexample');
  await expect(appName(page)).toHaveText('example queue');
  await expect(page.getByRole('banner')).toContainText('zaentrum/example queue');
  // Home again: no app is open.
  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
  await expect(appName(page)).toHaveCount(0);
});

test('H.C2 an app no tile of the person’s opens has no name in the bar', async ({ page }) => {
  // The admin doesn't see the ops space, and so has no tile for the example
  // app; nor has anyone a tile for an app that isn't there. The bar is read
  // once the shell has drawn the answer: the search lists from it.
  for (const [me, key, found] of [
    ['', 'example', 'chino'],
    ['ops', 'nowhere', 'example queue'],
    ['ops', 'exam', 'example queue'],
    ['ops', 'Example', 'example queue'],
    ['ops', 'example2', 'example queue'],
  ]) {
    await page.goto(`/?view=shell${me ? `&me=${me}` : ''}&at=%2Fapp%2F${key}`);
    await page.getByRole('combobox', { name: 'search apps' }).or(page.getByRole('searchbox', { name: 'search apps' })).fill(found.split(' ')[0]);
    await expect(page.getByRole('listbox', { name: 'results' }).getByRole('option', { name: found, exact: true })).toBeVisible();
    await expect(appName(page), `${me || 'admin'} at /app/${key}`).toHaveCount(0);
  }
});
