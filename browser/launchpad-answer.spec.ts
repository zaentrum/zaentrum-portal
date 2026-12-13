// P2: the launchpad's answer is held by the shell, and asked for again each
// time the home page opens and each time the search starts on another page,
// so a tile added while the shell is open shows without a reload. A space is
// judged unknown only from an answer asked for after the person arrived at
// its address, and a request that fails after an earlier answer keeps that
// answer, on the home page as in the search.
import { expect, test, type Page } from '@playwright/test';

const mock = `http://localhost:${Number(process.env.BROWSER_MOCK_PORT) || 8891}`;
const fresh = {
  key: 'p2.fresh',
  appKey: 'chino',
  spaceKey: 'apps',
  title: 'zz fresh',
  description: 'Added while the shell was open',
  icon: '',
  target: '',
  order: 90,
  badge: '',
  badgeTone: '',
  status: '',
  external: false,
  open: 'inline',
  enabled: true,
  audience: [],
};
// A space only the ops role sees, so the other tests' spaces stay as they are.
const extra = { key: 'extra', title: 'extra', order: 40, audience: ['ops'] };
const extraTile = { ...fresh, key: 'p2.extra', spaceKey: 'extra', title: 'zz extra', description: 'In the extra space' };

test.afterEach(async ({ request }) => {
  for (const path of [`tiles/${fresh.key}`, `tiles/${extraTile.key}`, `spaces/${extra.key}`]) await request.delete(`${mock}/api/portal/${path}`);
});

const field = (page: Page) => page.getByRole('combobox', { name: 'search apps' }).or(page.getByRole('searchbox', { name: 'search apps' }));
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });

test('P2 a tile added while the shell is open shows when the home page opens again, and the search on a console finds it', async ({ page, request }) => {
  await page.goto('/?view=shell');
  await expect(h1(page)).toHaveText('apps');
  await expect(page.getByText('zz fresh', { exact: true })).toHaveCount(0);

  // To a console inside the shell, then the tile is added.
  await page.getByRole('button', { name: /user menu$/ }).click();
  await page.getByRole('menuitem', { name: 'settings' }).click();
  await expect(h1(page)).toHaveText('settings');
  await page.getByRole('main').locator('[data-nc-tile]').filter({ has: page.getByText('operator', { exact: true }) }).click();
  await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
  expect((await request.post(`${mock}/api/portal/tiles`, { data: fresh })).ok()).toBe(true);

  // The search on the console asks again, and lists it.
  await field(page).fill('fresh');
  await expect(page.getByRole('listbox', { name: 'results' }).getByRole('option', { name: 'zz fresh' })).toBeVisible();
  await page.keyboard.press('Escape');

  // Home again: the first space holds it, without a reload.
  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await expect(h1(page)).toHaveText('apps');
  await expect(page.getByText('zz fresh', { exact: true })).toBeVisible();
});

async function addExtra(request: import('@playwright/test').APIRequestContext) {
  expect((await request.post(`${mock}/api/portal/spaces`, { data: extra })).ok()).toBe(true);
  expect((await request.post(`${mock}/api/portal/tiles`, { data: extraTile })).ok()).toBe(true);
}

async function followSpaceNotice(page: Page) {
  await page.getByRole('button', { name: /^Notices/ }).click();
  await page.getByText('A space of its own', { exact: true }).click();
}

test('P2 a notice’s link to a space added since the answer was held opens that space, from a console', async ({ page, request }) => {
  await page.goto('/?view=shell&me=ops&notices=space');
  await expect(h1(page)).toHaveText('apps');
  // To another page inside the shell.
  await page.getByRole('button', { name: /^Notices/ }).click();
  await page.getByText('A page inside the shell', { exact: true }).click();
  await expect(page.getByText(/a page inside the shell: a notice's link opened it/)).toBeVisible();
  await expect(h1(page)).toHaveCount(0);
  await addExtra(request);
  await followSpaceNotice(page);
  await expect(h1(page)).toHaveText('extra');
  await expect(page.getByRole('navigation', { name: 'spaces' }).getByRole('link', { name: 'extra', exact: true })).toHaveAttribute('aria-current', 'page');
  await expect(page.getByText('zz extra', { exact: true })).toBeVisible();
});

test('P2 a notice’s link to a space added since the answer was held opens that space, from the home page', async ({ page, request }) => {
  await page.goto('/?view=shell&me=ops&notices=space');
  await expect(h1(page)).toHaveText('apps');
  await addExtra(request);
  await followSpaceNotice(page);
  await expect(h1(page)).toHaveText('extra');
  await expect(page.getByText('zz extra', { exact: true })).toBeVisible();
});

test('P2 a space that isn’t there, judged from a fresh answer, still opens the first space', async ({ page }) => {
  await page.goto('/?view=shell&me=ops&notices=space');
  await expect(h1(page)).toHaveText('apps');
  await followSpaceNotice(page);
  await expect(h1(page)).toHaveText('apps');
  await expect(page.getByRole('navigation', { name: 'spaces' }).getByRole('link', { name: 'apps', exact: true })).toHaveAttribute('aria-current', 'page');
});

test('P2 H.C15 a request that fails after an earlier answer keeps that answer: the home page shows why in H.C15’s words directly under the spaces bar, above the checklist, and the search lists it', async ({ page }) => {
  await page.goto('/?view=shell');
  await expect(h1(page)).toHaveText('apps');
  await page.route('**/api/portal/launchpad', (route) => route.fulfill({ status: 500, body: 'portal-api ran into a problem' }));
  const toOperator = async () => {
    await page.getByRole('button', { name: /user menu$/ }).click();
    await page.getByRole('menuitem', { name: 'settings' }).click();
    await page.getByRole('main').locator('[data-nc-tile]').filter({ has: page.getByText('operator', { exact: true }) }).click();
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
  };

  // To a console and home again: the home page asks again, fails, and shows
  // the same spaces and tiles with the line that says why above them.
  await toOperator();
  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await expect(page.getByText("couldn't load your apps. The server ran into a problem.", { exact: true })).toBeVisible();
  await expect(h1(page)).toHaveText('apps');
  await expect(page.getByRole('navigation', { name: 'spaces' }).getByRole('link')).toHaveText(['apps', 'manage', 'settings']);
  await expect(page.getByRole('main').getByText('chino', { exact: true })).toBeVisible();
  // The line is about every space: directly under the spaces bar, above the
  // first space's checklist and its title, in the page's order as on screen.
  const lineAt = page.getByText("couldn't load your apps. The server ran into a problem.", { exact: true });
  const checklist = page.getByLabel('Set Up Your Server', { exact: true });
  await expect(checklist).toBeVisible();
  // In the document's order too, as a screen reader reads it.
  const lineFirst = await lineAt.evaluate((line, list) => !!(line.compareDocumentPosition(list as Node) & Node.DOCUMENT_POSITION_FOLLOWING), await checklist.elementHandle());
  expect(lineFirst).toBe(true);
  const [bar, line, list, title] = await Promise.all([
    page.getByRole('navigation', { name: 'spaces' }).boundingBox(),
    lineAt.boundingBox(),
    checklist.boundingBox(),
    h1(page).boundingBox(),
  ]);
  expect(line!.y).toBeGreaterThanOrEqual(bar!.y + bar!.height);
  expect(line!.y + line!.height).toBeLessThanOrEqual(list!.y);
  expect(list!.y).toBeLessThan(title!.y);

  // With the failure drawn, on a console the search asks again, fails again,
  // and lists what it held.
  await toOperator();
  const failed = page.waitForResponse((r) => r.url().endsWith('/api/portal/launchpad') && r.status() === 500);
  await field(page).fill('chino');
  await failed;
  await expect(page.getByRole('listbox', { name: 'results' }).getByRole('option', { name: 'chino' })).toBeVisible();
});
