// #10: a hosted console's stylesheet applies while its console is open, and
// is taken out when the person leaves it, so the shell's own pages look as
// they did before. The harness's stand-in console links the example addon's
// sheet as AppHost does; the sheet turns the home page's title red.
import { expect, test, type Page } from '@playwright/test';

const title = (page: Page) => page.getByRole('heading', { level: 1 });
const colour = (page: Page) => title(page).evaluate((el) => getComputedStyle(el).color);

test('#10 after a console was opened and left, none of its stylesheet applies to the shell’s home page', async ({ page }) => {
  // The home page as it looks before any console was opened.
  await page.goto('/?view=shell');
  await expect(title(page)).toHaveText('apps');
  const before = await colour(page);
  expect(before).not.toBe('rgb(255, 0, 0)');

  // The console, with its sheet applied.
  await page.goto('/?view=shell&at=%2Fapp%2Fexample');
  const hosted = page.getByText('the example console, hosted in the shell');
  await expect(hosted).toHaveCSS('color', 'rgb(255, 0, 0)');

  // Left for the home page: the title is the colour it was.
  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await expect(title(page)).toHaveText('apps');
  await expect(title(page)).toHaveCSS('color', before);

  // Opened again and left again: still once, and still gone.
  await page.goto('/?view=shell&at=%2Fapp%2Fexample');
  await expect(hosted).toHaveCSS('color', 'rgb(255, 0, 0)');
  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await expect(title(page)).toHaveCSS('color', before);
});

test('#10 at a larger text size too, the home page looks the same after a console was left', async ({ page }) => {
  await page.addInitScript(() => document.addEventListener('DOMContentLoaded', () => (document.documentElement.style.fontSize = '24px')));
  await page.goto('/?view=shell');
  await expect(title(page)).toHaveText('apps');
  const before = await title(page).evaluate((el) => [getComputedStyle(el).color, getComputedStyle(el).fontSize].join(' '));
  await page.goto('/?view=shell&at=%2Fapp%2Fexample');
  await expect(page.getByText('the example console, hosted in the shell')).toHaveCSS('color', 'rgb(255, 0, 0)');
  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await expect(title(page)).toHaveText('apps');
  await expect.poll(() => title(page).evaluate((el) => [getComputedStyle(el).color, getComputedStyle(el).fontSize].join(' '))).toBe(before);
});
