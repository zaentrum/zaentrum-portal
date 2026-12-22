// R.C15: the sign-in service is down with the platform while it restores. The
// app as it is built (view=app), against the mock portal-api: what the shell
// does when a sign-in fails must leave the restoring page where it is.
import { expect, test, type Page } from './test';

const title = (page: Page) => page.getByRole('heading', { level: 1 });
const rows = (page: Page) => page.getByRole('table').locator('tbody tr');
const open = async (page: Page) => {
  await page.goto('/?view=app&at=%2Fbackups');
  await expect(rows(page)).toHaveCount(6);
};
// The library's own renewal fails, and the page has rendered it: the failure is
// there by the next frame but one.
const renewalFails = (page: Page) =>
  page.evaluate(() => {
    window.harnessRenewFails!();
    return new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(resolve)));
  });

test('R.C15 a sign-in that fails while it restores leaves the restoring page', async ({ page }) => {
  await open(page);
  await rows(page).nth(1).getByRole('button', { name: /^restore / }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox').fill('media.example.org');
  await dialog.getByRole('button', { name: 'restore', exact: true }).click();
  await expect(title(page)).toHaveText('restoring');
  await renewalFails(page);
  await expect(title(page)).toHaveText('restoring');
  await expect(page.getByText(/sign-in failed/)).toHaveCount(0);
});

test('R.C15 without a restore the same failure is said, as before', async ({ page }) => {
  await open(page);
  await renewalFails(page);
  await expect(page.getByText('sign-in failed: Failed to fetch')).toBeVisible();
});
