// The addons tab, a name and its value (#72): an address lands on the setup
// checklist, an action says only what it did, and an open row keeps its keys.
import { expect, test, type Page } from './test';

const ADDRESS = '/?view=shell&at=%2Fsettings%2Faddons%2Fexample';
const SETTINGS = '/?view=shell&at=%2Fsettings';
const main = (page: Page) => page.getByRole('main');
const creates = (page: Page) => main(page).locator('[aria-label="creates"]');

for (const [width, height] of [
  [360, 780],
  [390, 844],
  [412, 915],
  [320, 640],
]) {
  test(`H.C17 at ${width}×${height} an addon's address lands on its setup checklist`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    await page.goto(ADDRESS);
    await expect(main(page).getByText('what processes the queue')).toBeAttached();
    // The row still grows after it is first drawn: look once it has.
    await page.waitForTimeout(1500);
    const head = main(page).locator('[data-setup] .set__checklist-head');
    await expect(head).toBeInViewport({ ratio: 1 });
    expect((await head.boundingBox())!.y).toBeLessThan(height / 3);
    await expect(main(page).getByRole('button', { name: 'configure' }).first()).toBeInViewport({ ratio: 1 });
  });
}

for (const action of ['remove', 'upgrade', 'values']) {
  test(`what an install created goes when ${action} is opened on another addon`, async ({ page }) => {
    await page.goto(SETTINGS);
    await page.getByPlaceholder('http://example').fill('http://example');
    await page.getByRole('button', { name: 'install', exact: true }).click();
    await expect(creates(page)).toHaveCount(1);
    await page.getByRole('row', { name: /Sample/ }).getByRole('button', { name: action, exact: true }).click();
    const dialog = page.getByRole('dialog');
    await expect(dialog).toBeVisible();
    await expect(creates(page)).toHaveCount(0);
    if (action !== 'remove') return;
    await dialog.getByRole('button', { name: /^remove/ }).click();
    await expect(main(page).getByText('removed sample', { exact: true })).toBeVisible();
    await expect(creates(page)).toHaveCount(0);
    await expect(main(page).getByText('adds to the apps', { exact: true })).toHaveCount(0);
  });
}

test('End and Home on a row of an addon’s components stay among them', async ({ page }) => {
  await page.goto(SETTINGS);
  await page.getByRole('button', { name: 'details: Example', exact: true }).click();
  const rows = main(page).locator('table[aria-label="containers"] tbody tr');
  await rows.first().focus();
  await page.keyboard.press('End');
  await expect(rows.last()).toBeFocused();
  await page.keyboard.press('Home');
  await expect(rows.first()).toBeFocused();
  // Past the last of them there is nowhere to go.
  await page.keyboard.press('PageDown');
  await expect(rows.last()).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(rows.last()).toBeFocused();
});
