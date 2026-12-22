// H.C17: an addon's setup in the settings space. One tile for each installed
// addon that declares setup sections, in the group addons, with the state the
// addon reports, opening its setup checklist at an address of its own.
import { expect, test, type Page, type Route } from './test';

const SETUP = '**/api/portal/apps/example/api/setup';
const SETTINGS = '/?view=shell&at=%2Fspaces%2Fsettings';
const main = (page: Page) => page.getByRole('main');
const addons = (page: Page) => main(page).getByRole('region', { name: 'addons', exact: true });
const tile = (page: Page) => addons(page).locator('.nc-tile');
// The toggle of an addon's row, named by the addon.
const toggle = (page: Page, addon: string) => page.getByRole('button', { name: `details: ${addon}`, exact: true });
const field = (page: Page) => page.getByRole('combobox', { name: 'search apps' }).or(page.getByRole('searchbox', { name: 'search apps' }));

const reports = (...states: string[]) => ({
  state: 'needs-setup',
  sections: ['sources', 'workers', 'policy'].map((key, i) => ({ key, state: states[i], summary: '' })),
});

for (const [states, words, count] of [
  [['ready', 'needs-setup', 'ready'], '1 section needs setup', '1'],
  [['needs-setup', 'degraded', 'ready'], '2 sections need setup', '2'],
] as const) {
  test(`H.C17 the addon's tile says “${words}” and counts them in a warning badge`, async ({ page }) => {
    await page.route(SETUP, (route) => route.fulfill({ json: reports(...states) }));
    await page.goto(SETTINGS);
    await expect(main(page).getByRole('heading', { level: 2 })).toHaveText(['platform', 'diagnostics', 'addons']);
    await expect(tile(page)).toHaveCount(1);
    await expect(tile(page).locator('.nc-tile__title')).toHaveText('Example');
    await expect(tile(page).getByText(words, { exact: true })).toBeVisible();
    await expect(tile(page).locator('.nc-tile__badge')).toHaveText(count);
    await expect(tile(page).locator('.nc-tile__badge')).toHaveClass(/nc-tile__badge--warning/);
  });
}

for (const [name, answer] of [
  ['every section is ready', { json: reports('ready', 'ready', 'ready') }],
  ['the addon does not answer', { status: 502, json: { error: 'app unreachable' } }],
] as const) {
  test(`H.C17 where ${name}, the tile has its name alone`, async ({ page }) => {
    let now: Parameters<Route['fulfill']>[0] = { json: reports('ready', 'needs-setup', 'ready') };
    await page.route(SETUP, (route) => route.fulfill(now));
    await page.goto(SETTINGS);
    await expect(tile(page).locator('.nc-tile__badge')).toHaveText('1');
    // Away and back, without a reload: the addon is asked again.
    const spaces = page.getByRole('navigation', { name: 'spaces' });
    await spaces.getByRole('link', { name: 'apps' }).click();
    await expect(addons(page)).toHaveCount(0);
    now = answer;
    await spaces.getByRole('link', { name: 'settings' }).click();
    await expect(tile(page).locator('.nc-tile__badge')).toHaveCount(0);
    await expect(tile(page)).toHaveText('Example');
  });
}

test('H.C17 the search finds the tile by what it says', async ({ page }) => {
  await page.goto(SETTINGS);
  await expect(tile(page).locator('.nc-tile__badge')).toHaveText('1');
  await field(page).fill('needs setup');
  await expect(main(page).locator('.nc-tile:visible .nc-tile__title')).toHaveText(['Example']);
});

test('H.C17 the tile opens the addon\'s setup checklist at its own address, where configure leads into the addon', async ({ page }) => {
  await page.goto(SETTINGS);
  await tile(page).click();
  await expect(toggle(page, 'Example')).toHaveAttribute('aria-expanded', 'true');
  await expect(toggle(page, 'legacy')).toHaveAttribute('aria-expanded', 'false');
  // The checklist itself is in view, not only the row it is in.
  await expect(main(page).getByText('what processes the queue')).toBeInViewport();
  await expect(main(page).getByRole('button', { name: 'configure' }).first()).toBeInViewport();
  await main(page).getByRole('button', { name: 'configure' }).first().click();
  await expect(main(page).getByText('the example console, hosted in the shell')).toBeVisible();
});

test('H.C17 the address alone opens the checklist, and the row can be closed', async ({ page }) => {
  await page.goto('/?view=shell&at=%2Fsettings%2Faddons%2Fexample');
  await expect(main(page).getByText('no worker is configured <b>yet</b>')).toBeVisible();
  await toggle(page, 'Example').click();
  await expect(main(page).getByText('no worker is configured <b>yet</b>')).toHaveCount(0);
});

for (const [who, query] of [
  ['someone who is no admin', '&me=viewer'],
  ['a portal-api from before settings', '&settings=old'],
] as const) {
  test(`H.C17 ${who} gets no setup tile, and no addon is asked`, async ({ page }) => {
    const asked: string[] = [];
    page.on('request', (r) => r.url().includes('/api/setup') && asked.push(r.url()));
    await page.goto(`/?view=shell${query}`);
    await expect(main(page).locator('.nc-tile').first()).toBeVisible();
    await field(page).fill('e');
    await expect(main(page).locator('.nc-tile__title').getByText('Example', { exact: true })).toHaveCount(0);
    expect(asked).toEqual([]);
  });
}

test('H.C17 on a phone the address shows the checklist with configure in view, nothing to scroll sideways', async ({ page }) => {
  await page.setViewportSize({ width: 360, height: 780 });
  await page.goto('/?view=shell&at=%2Fsettings%2Faddons%2Fexample');
  await expect(main(page).getByRole('button', { name: 'configure' }).first()).toBeInViewport({ ratio: 1 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
});

test('H.C17 someone who is no admin is taken home from a checklist\'s address, and no addon is asked', async ({ page }) => {
  const asked: string[] = [];
  page.on('request', (r) => r.url().includes('/api/setup') && asked.push(r.url()));
  await page.goto('/?view=app&at=%2Fsettings%2Faddons%2Fexample&me=viewer');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
  await expect(toggle(page, 'Example')).toHaveCount(0);
  expect(asked).toEqual([]);
});

test('H.C17 the address of an addon that isn\'t installed shows the list, every row closed', async ({ page }) => {
  await page.goto('/?view=shell&at=%2Fsettings%2Faddons%2Fnothing');
  await expect(toggle(page, 'Example')).toHaveAttribute('aria-expanded', 'false');
  await expect(toggle(page, 'legacy')).toHaveAttribute('aria-expanded', 'false');
  await expect(page.getByRole('button', { name: /^details: /, expanded: true })).toHaveCount(0);
});
