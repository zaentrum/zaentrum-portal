// R.C16: the setup checklist's line about moving from another machine, in the
// harness's shell against the mock portal-api.
import { expect, test } from './test';

test('R.C16 the checklist’s line about moving opens the backups page', async ({ page }) => {
  await page.goto('/?view=shell');
  await expect(page.getByText('Moving from another machine?', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'restore from a backup' }).click();
  await expect(page.locator('.nc-topbar__app-name')).toHaveText('backups');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('backups');
});
