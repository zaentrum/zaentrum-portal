// H.C4, the web's part: the settings space comes from the server's answer
// where portal-api holds it, and the page draws it itself where portal-api
// is from before (?settings=old). Either way an admin sees the seven
// consoles once, opens them inside the shell, and the search lists each once.
import { expect, test, type Page } from '@playwright/test';

const CONSOLES = ['registry', 'people', 'operator', 'logs', 'events', 'database', 'export'];
const tileNames = (page: Page) => page.getByRole('main').locator('.nc-tile:visible .nc-tile__title');
const tile = (page: Page, name: string) => page.getByRole('main').locator('[data-nc-tile]').filter({ has: page.getByText(name, { exact: true }) });
const field = (page: Page) => page.getByRole('combobox', { name: 'search apps' }).or(page.getByRole('searchbox', { name: 'search apps' }));

for (const [server, query] of [
  ['a portal-api that answers settings', ''],
  ['a portal-api from before', '&settings=old'],
] as const) {
  test.describe(`H.C4 with ${server}`, () => {
    test('H.C4 an admin’s settings space holds the seven consoles once, each with its own icon, and opens them inside the shell', async ({ page }) => {
      await page.goto(`/?view=shell&at=%2Fspaces%2Fsettings${query}`);
      await expect(page.getByRole('heading', { level: 1 })).toHaveText('settings');
      await expect(tileNames(page)).toHaveText(CONSOLES);
      await expect(page.getByRole('navigation', { name: 'spaces' }).getByRole('link')).toHaveText(['apps', 'manage', 'settings']);
      // No tile falls back to the grid icon of a name the page doesn't know.
      await expect(page.getByRole('main').locator('.nc-tile svg.lucide-layout-grid')).toHaveCount(0);

      // A console opens inside the shell, without a reload.
      await page.evaluate(() => ((window as unknown as { stayed: boolean }).stayed = true));
      await tile(page, 'logs').click();
      await expect(page.locator('.nc-topbar__app-name')).toHaveText('logs');
      expect(await page.evaluate(() => (window as unknown as { stayed?: boolean }).stayed)).toBe(true);
    });

    test('H.C4 the search lists each console once, on the home page and on a console page', async ({ page }) => {
      await page.goto(`/?view=shell${query}`);
      await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
      await field(page).fill('log');
      await expect(page.getByRole('main').getByRole('heading', { level: 2 })).toHaveText(['manage', 'settings']);
      await expect(tileNames(page)).toHaveText(['catalog', 'catalog admin', 'logs']);

      await page.goto(`/?view=shell&at=%2Foperator${query}`);
      await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
      await page.evaluate(() => ((window as unknown as { stayed: boolean }).stayed = true));
      await field(page).fill('log');
      const list = page.getByRole('listbox', { name: 'results' });
      await expect(list.getByRole('option')).toHaveText(['catalog', 'catalog admin', 'logs']);
      await list.getByRole('option', { name: 'logs' }).click();
      await expect(page.locator('.nc-topbar__app-name')).toHaveText('logs');
      expect(await page.evaluate(() => (window as unknown as { stayed?: boolean }).stayed)).toBe(true);
    });
  });
}

test('H.C4 someone who is not an admin has no settings space, whatever portal-api answers', async ({ page }) => {
  for (const query of ['', '&settings=old']) {
    await page.goto(`/?view=shell&me=ops${query}`);
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
    await expect(page.getByRole('navigation', { name: 'spaces' }).getByRole('link')).toHaveText(['apps', 'ops']);
    await field(page).fill('logs');
    await expect(page.getByText('No apps match “logs”. Try another word.', { exact: true })).toBeVisible();
  }
});

const mock = `http://localhost:${Number(process.env.BROWSER_MOCK_PORT) || 8891}`;

test('H.C4 a press on a console’s tile with ctrl or cmd held opens it in a new tab and leaves the shell where it was', async ({ page, context }) => {
  await page.goto('/?view=shell&at=%2Fspaces%2Fsettings');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('settings');
  const opened = context.waitForEvent('page');
  await tile(page, 'logs').click({ modifiers: ['ControlOrMeta'] });
  const tab = await opened;
  await tab.waitForLoadState();
  expect(new URL(tab.url()).pathname).toBe('/portal/logs');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('settings');
  await expect(page.locator('.nc-topbar__app-name')).toHaveCount(0);
});

test.describe('H.C4 a tile set to open in a new tab', () => {
  // In the ops space, which the ops role alone sees, so the admin's spaces
  // stay as the other tests expect them.
  const newTab = {
    key: 'hc4.newtab', appKey: 'example', spaceKey: 'ops', title: 'zz new tab', description: '', icon: '', target: '#/queue',
    order: 90, badge: '', badgeTone: '', status: '', external: false, open: 'newtab', enabled: true, audience: [],
  };
  test.beforeEach(async ({ request }) => {
    expect((await request.post(`${mock}/api/portal/tiles`, { data: newTab })).ok()).toBe(true);
  });
  test.afterEach(async ({ request }) => {
    await request.delete(`${mock}/api/portal/tiles/${newTab.key}`);
  });

  test('H.C4 a tile set to open in a new tab that leads inside the shell opens a new tab, from the home page and from the search’s list', async ({ page, context }) => {
    await page.goto('/?view=shell&me=ops&at=%2Fspaces%2Fops');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('ops');
    let opened = context.waitForEvent('page');
    await tile(page, 'zz new tab').click();
    let tab = await opened;
    await tab.waitForLoadState();
    expect(new URL(tab.url()).pathname).toBe('/portal/app/example');
    await tab.close();
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('ops');
    await expect(page.locator('.nc-topbar__app-name')).toHaveCount(0);

    // From the list under the field, on a page the shell hosts.
    await page.goto('/?view=shell&me=ops&at=%2Fapp%2Fexample');
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('example queue');
    await field(page).fill('new tab');
    opened = context.waitForEvent('page');
    await page.getByRole('listbox', { name: 'results' }).getByRole('option', { name: 'zz new tab' }).click();
    tab = await opened;
    await tab.waitForLoadState();
    expect(new URL(tab.url()).pathname).toBe('/portal/app/example');
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('example queue');
  });
});
