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
  // The admin doesn't see the ops space, and so has no tile for the app;
  // the bar is read once the answer has come.
  for (const [me, key] of [['', 'example'], ['ops', 'nowhere']]) {
    const answered = page.waitForResponse((r) => r.url().endsWith('/api/portal/launchpad') && r.ok());
    await page.goto(`/?view=shell${me ? `&me=${me}` : ''}&at=%2Fapp%2F${key}`);
    await answered;
    await expect(page.getByRole('link', { name: 'zaentrum, home' })).toBeVisible();
    await expect(appName(page)).toHaveCount(0);
  }
});
