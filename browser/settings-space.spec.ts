// H.C4, the web's part: the settings space comes from the server's answer
// where portal-api holds it, and the page draws it itself where portal-api
// is from before (?settings=old). Either way an admin sees each console
// once, opens them inside the shell, and the search lists each once.
import { expect, test, type Page } from './test';

const CONSOLES = ['registry', 'people', 'operator', 'mail', 'alerts', 'backups', 'storage', 'logs', 'events', 'database', 'export'];
const tileNames = (page: Page) => page.getByRole('main').locator('.nc-tile:visible .nc-tile__title');
const tile = (page: Page, name: string) => page.getByRole('main').locator('[data-nc-tile]').filter({ has: page.getByText(name, { exact: true }) });
const field = (page: Page) => page.getByRole('combobox', { name: 'search apps' }).or(page.getByRole('searchbox', { name: 'search apps' }));

// The address a new tab is at, as the tab itself says: the browser can have
// loaded it while the test's side still holds about:blank.
const isAt = (tab: Page, path: string) => expect(async () => expect(await tab.evaluate(() => location.pathname)).toBe(path)).toPass({ timeout: 5000 });

for (const [server, query] of [
  ['a portal-api that answers settings', ''],
  ['a portal-api from before', '&settings=old'],
] as const) {
  test.describe(`H.C4 with ${server}`, () => {
    test('H.C4 an admin’s settings space holds the consoles once, each with its own icon, and opens them inside the shell', async ({ page }) => {
      await page.goto(`/?view=shell&at=%2Fspaces%2Fsettings${query}`);
      await expect(page.getByRole('heading', { level: 1 })).toHaveText('settings');
      // After them, where portal-api answers the space, the setup tile of the
      // mock's one addon with setup sections (H.C17).
      // A portal-api from before has no automations.
      const consoles = query ? CONSOLES : [...CONSOLES.slice(0, 7), 'automations', ...CONSOLES.slice(7), 'Example'];
      await expect(tileNames(page)).toHaveText(consoles);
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

test('H.C4 a press on a console’s tile with ctrl or cmd held opens it in a new tab and leaves the shell where it was', async ({ page, context }) => {
  await page.goto('/?view=shell&at=%2Fspaces%2Fsettings');
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('settings');
  // The browser is asked for its tabs, not the test's driver for a new page: a
  // tab that a press with a key opens loads without waiting for the driver, and
  // one that was quicker than it is never handed to the test.
  const browser = await context.browser()!.newBrowserCDPSession();
  const tabs = async () => {
    const { targetInfos } = await browser.send('Target.getTargets');
    // A tab that has not loaded anything yet has no address.
    return targetInfos.filter((t) => t.type === 'page').map((t) => (t.url ? new URL(t.url).pathname : '')).sort();
  };
  await tile(page, 'logs').click({ modifiers: ['ControlOrMeta'] });
  // The shell's own tab, at the harness's root, and the console's beside it.
  await expect.poll(tabs).toEqual(['/', '/portal/logs']);
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('settings');
  await expect(page.locator('.nc-topbar__app-name')).toHaveCount(0);
});

test.describe('H.C4 a tile set to open in a new tab', () => {
  // In the ops space, which the ops role alone sees.
  const newTab = {
    key: 'hc4.newtab', appKey: 'example', spaceKey: 'ops', title: 'zz new tab', description: '', icon: '', target: '#/queue',
    order: 90, badge: '', badgeTone: '', status: '', external: false, open: 'newtab', enabled: true, audience: [],
  };
  test.beforeEach(async ({ request, mock }) => {
    expect((await request.post(`${mock}/api/portal/tiles`, { data: newTab })).ok()).toBe(true);
  });

  test('H.C4 a tile set to open in a new tab that leads inside the shell opens a new tab, from the home page and from the search’s list', async ({ page, context }) => {
    await page.goto('/?view=shell&me=ops&at=%2Fspaces%2Fops');
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('ops');
    let opened = context.waitForEvent('page');
    await tile(page, 'zz new tab').click();
    let tab = await opened;
    await isAt(tab, '/portal/app/example');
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
    await isAt(tab, '/portal/app/example');
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('example queue');
  });
});
