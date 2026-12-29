// H.C6: the settings space holds its tiles in the design system's tile
// groups, platform and diagnostics, from a portal-api that answers the space
// and from one from before it, which leaves the page to draw it. No other
// space and no search result is split, and a group with no tile, as addons
// is where no addon has a setup tile (H.C17), is not drawn.
import { expect, test, type Page } from './test';

const PLATFORM = ['registry', 'people', 'operator', 'mail', 'alerts', 'backups', 'storage'];
const DIAGNOSTICS = ['logs', 'events', 'database', 'export'];

const main = (page: Page) => page.getByRole('main');
const groupNames = (page: Page) => main(page).getByRole('heading', { level: 2 });
const tilesIn = (page: Page, group: string) => main(page).getByRole('region', { name: group, exact: true }).locator('.nc-tile:visible .nc-tile__title');
const tileNames = (page: Page) => main(page).locator('.nc-tile:visible .nc-tile__title');
const field = (page: Page) => page.getByRole('combobox', { name: 'search apps' }).or(page.getByRole('searchbox', { name: 'search apps' }));
const focused = (page: Page) => page.evaluate(() => document.activeElement?.querySelector('.nc-tile__title')?.textContent);

for (const [server, query] of [
  ['a portal-api that answers settings', ''],
  ['a portal-api from before', '&settings=old'],
] as const) {
  test(`H.C6 with ${server}, settings has the groups platform and diagnostics, each with its consoles`, async ({ page }) => {
    await page.goto(`/?view=shell&at=%2Fspaces%2Fsettings${query}`);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('settings');
    // A portal-api from before answers no addon's setup tile (H.C17).
    const addons = query ? [] : ['Example'];
    await expect(groupNames(page)).toHaveText(['platform', 'diagnostics', ...(query ? [] : ['addons'])]);
    // Nor does it have automations.
    const platform = query ? PLATFORM : [...PLATFORM, 'automations'];
    await expect(tilesIn(page, 'platform')).toHaveText(platform);
    await expect(tilesIn(page, 'diagnostics')).toHaveText(DIAGNOSTICS);
    await expect(tileNames(page)).toHaveText([...platform, ...DIAGNOSTICS, ...addons]);

    // The tiles stay one stop: the arrow keys go on from group to group.
    await main(page).locator('[data-nc-tile]').nth(platform.length - 1).focus();
    await page.keyboard.press('ArrowRight');
    expect(await focused(page)).toBe('logs');
  });
}

test('H.C6 the other spaces have no group, and the search keeps settings one group under its name', async ({ page }) => {
  await page.goto('/?view=shell&at=%2Fspaces%2Fmanage');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('manage');
  await expect(tileNames(page)).toHaveText(['catalog', 'catalog admin']);
  await expect(groupNames(page)).toHaveCount(0);

  // “data” finds backups, of platform, and database, of diagnostics.
  await field(page).fill('data');
  await expect(groupNames(page)).toHaveText(['settings']);
  await expect(tilesIn(page, 'settings')).toHaveText(['backups', 'database']);
});

test('H.C6 the tiles of a registry space keyed settings stand after the groups, in neither of them', async ({ page, request, mock }) => {
  const space = { key: 'settings', title: 'my settings', order: 5, audience: [] };
  const tile = {
    key: 'hc6.mine', appKey: 'example', spaceKey: 'settings', title: 'mine', description: '', icon: '', target: '#/queue',
    order: 10, badge: '', badgeTone: '', status: '', external: false, open: 'inline', enabled: true, audience: [],
  };
  expect((await request.post(`${mock}/api/portal/spaces`, { data: space })).ok()).toBe(true);
  expect((await request.post(`${mock}/api/portal/tiles`, { data: tile })).ok()).toBe(true);
  for (const query of ['', '&settings=old']) {
    await page.goto(`/?view=shell&at=%2Fspaces%2Fsettings${query}`);
    const addons = query ? [] : ['Example'];
    await expect(groupNames(page)).toHaveText(['platform', 'diagnostics', ...(query ? [] : ['addons'])]);
    const platform = query ? PLATFORM : [...PLATFORM, 'automations'];
    await expect(tilesIn(page, 'platform')).toHaveText(platform);
    await expect(tilesIn(page, 'diagnostics')).toHaveText(DIAGNOSTICS);
    await expect(tileNames(page)).toHaveText([...platform, ...DIAGNOSTICS, ...addons, 'mine']);
  }
});
