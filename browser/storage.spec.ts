// R.C21, the storage page, in a real browser: the page inside the shell as the
// harness draws it (mock-storage.mjs plays portal-api's routes).
import { expect, test, type Page, type Route } from './test';

const open = (page: Page, storage = '') => page.goto(`/?view=shell&at=%2Fstorage${storage ? `&storage=${storage}` : ''}`);

const main = (page: Page) => page.getByRole('main');
const part = (page: Page, name: string) => main(page).locator('section').filter({ has: page.getByRole('heading', { level: 2, name, exact: true }) });
const rows = (page: Page, name: string) => part(page, name).locator('tbody tr');
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const banner = (page: Page, text: string) => main(page).locator('.nc-strip').filter({ hasText: text });
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const h2s = (page: Page) => main(page).getByRole('heading', { level: 2 });
// What a row's cells say, without the labels a narrow page shows.
const values = (page: Page, name: string) =>
  rows(page, name).evaluateAll((trs) =>
    trs.map((tr) => [...tr.querySelectorAll('td')].map((td) => (td.querySelector('.storage__v') ?? td).textContent?.trim() ?? '')),
  );

const NOT_RUN = 'This platform is not run by the operator, so its volumes cannot be measured from here.';
const NO_CATALOG = "The catalog did not answer, so the library's figures are missing.";

// The reads the page makes, by their query.
function reads(page: Page): string[] {
  const sent: string[] = [];
  page.on('request', (req) => {
    const url = new URL(req.url());
    if (url.pathname === '/api/portal/storage') sent.push(url.search);
  });
  return sent;
}

test('R.C21 the settings space has the tile storage, and it opens the page', async ({ page }) => {
  await page.goto('/?view=shell&at=%2Fspaces%2Fsettings');
  const tile = main(page).locator('[data-nc-tile]').filter({ has: page.getByText('storage', { exact: true }) });
  await expect(tile).toContainText('Volumes, and what takes the room');
  await tile.click();
  await expect(h1(page)).toHaveAccessibleName('storage');
  await expect(page.locator('.nc-topbar__app-name')).toHaveText('storage');
});

test('R.C21 the page is an admin’s: the app sends anyone else home', async ({ page }) => {
  await page.goto('/?view=app&at=%2Fstorage');
  await expect(h1(page)).toHaveAccessibleName('storage');
  await page.goto('/?view=app&at=%2Fstorage&me=viewer');
  await expect(h1(page)).toHaveText('apps');
});

test('R.C21 four parts: the volumes a disk a row, the library, the databases and the largest titles', async ({ page }) => {
  await open(page);
  await expect(h2s(page)).toHaveText(['volumes', 'library', 'databases', 'largest titles']);
  expect(await values(page, 'volumes')).toEqual([
    ['one disk: library, databases, backups', '2 TB', '1.4 TB69 %', '612.4 GB', '5 minutes ago'],
    ['event broker', '10 GB', '1.8 GB18 %', '8.2 GB', '2 hours ago'],
  ]);
  await expect(rows(page, 'library')).toHaveCount(4);
  await expect(rows(page, 'library').nth(0)).toContainText('packages');
  await expect(rows(page, 'library').nth(0)).toContainText('412.6 GB');
  await expect(rows(page, 'library').nth(0)).toContainText('29 %');
  await expect(rows(page, 'library').nth(3)).toContainText('everything else');
  await expect(rows(page, 'library').nth(3)).toContainText('whatever else is on this disk.');
  expect(await values(page, 'databases')).toEqual([['catalog', '412 MB'], ['apps', '96 MB'], ['identity', '58 MB'], ['portal', '12 MB']]);
  await expect(part(page, 'library').getByText('partial')).toHaveCount(0);

  await expect(rows(page, 'largest titles')).toHaveCount(50);
  const first = rows(page, 'largest titles').first();
  await expect(first.getByRole('link', { name: 'Film 1', exact: true })).toHaveAttribute('href', '/katalog/item/title-1');
  expect((await values(page, 'largest titles'))[1]).toEqual(['Show 2', 'show', '36.6 GB', '55.8 GB', '92.4 GB']);
});

test('R.C21 show more adds the next titles, asked for without the sums, and ends with the last', async ({ page }) => {
  const sent = reads(page);
  await open(page);
  await expect(rows(page, 'largest titles')).toHaveCount(50);
  await button(page, 'show more').click();
  await expect(rows(page, 'largest titles')).toHaveCount(61);
  await expect(button(page, 'show more')).toHaveCount(0);
  expect(sent.at(-1)).toBe('?offset=50&limit=50');
  // The button is gone: the focus is on the first title it added.
  await expect(rows(page, 'largest titles').nth(50).getByRole('link')).toBeFocused();
});

test('R.C21 files without their size make the sums partial, and the page says how many', async ({ page }) => {
  await open(page, 'partial');
  const partial = part(page, 'library').locator('.storage__partial > div');
  await expect(partial).toHaveText([/^sums\s*partial$/, /^without a size\s*17$/]);
});

test('R.C21 a disk above the threshold is critical', async ({ page }) => {
  await open(page, 'full');
  const status = rows(page, 'volumes').first().locator('.nc-status');
  await expect(status).toContainText('95 %');
  await expect(status).toContainText('critical');
});

test('R.C21 a catalog that does not answer leaves the volumes and the databases, with a banner for the library', async ({ page }) => {
  await open(page, 'nocatalog');
  await expect(banner(page, NO_CATALOG)).toBeVisible();
  await expect(h2s(page)).toHaveText(['volumes', 'databases']);
  await expect(rows(page, 'volumes')).toHaveCount(2);
  const sent = reads(page);
  await banner(page, NO_CATALOG).getByRole('button', { name: 'try again' }).click();
  await expect.poll(() => sent).toEqual(['']);
  await expect(banner(page, NO_CATALOG).getByRole('button', { name: 'try again' })).toBeFocused();
});

test('R.C21 before the first measuring each volume has its claim’s size and “not measured”', async ({ page }) => {
  await open(page, 'unmeasured');
  await expect(rows(page, 'volumes')).toHaveCount(4);
  expect(await values(page, 'volumes')).toEqual([
    ['library', '2 TB', '', '', 'not measured'],
    ['databases', '20 GB', '', '', 'not measured'],
    ['backups', '50 GB', '', '', 'not measured'],
    ['event broker', '10 GB', '', '', 'not measured'],
  ]);
  await expect(rows(page, 'library').nth(3)).toContainText('not measured');
  await expect(part(page, 'databases')).toHaveCount(0);
  await expect(button(page, 'measure now')).toBeEnabled();
});

test('R.C21 measure now turns to a loader until the operator has answered, then everything is read again', async ({ page }) => {
  await open(page);
  await expect(rows(page, 'volumes')).toHaveCount(2);
  const sent = reads(page);
  await button(page, 'measure now').click();
  const measure = part(page, 'volumes').locator('.storage__measure');
  await expect(measure).toHaveAttribute('aria-busy', 'true');
  await expect(measure).not.toHaveAttribute('aria-busy', 'true', { timeout: 15_000 });
  expect(sent).toEqual(['?library=no', '?library=no', '']);
  await expect(measure).toBeFocused();
});

test('R.C21 a measuring that is never answered is waited for 2 minutes', async ({ page }) => {
  await page.clock.install();
  const sent = reads(page);
  await open(page, 'slow');
  // The 2 minutes run from the answer to the request: once the page asks after
  // it, they have begun.
  const polled = page.waitForRequest((req) => req.url().endsWith('/api/portal/storage?library=no'));
  await button(page, 'measure now').click();
  const measure = part(page, 'volumes').locator('.storage__measure');
  await expect(measure).toHaveAttribute('aria-busy', 'true');
  await polled;
  await page.clock.runFor('01:50');
  await expect(measure).toHaveAttribute('aria-busy', 'true');
  await page.clock.runFor('00:20');
  await expect(measure).not.toHaveAttribute('aria-busy', 'true');
  expect(sent.at(-1)).toBe('');
  const made = sent.length;
  await page.clock.runFor('00:30');
  expect(sent.length).toBe(made);
});

test('R.C21 a measuring that is refused says why, and measure now stays', async ({ page }) => {
  await open(page, 'refused');
  await button(page, 'measure now').click();
  const said = banner(page, 'The portal is not allowed to have the volumes measured.');
  await expect(said).toBeVisible();
  await expect(button(page, 'measure now')).toBeFocused();
  await said.getByText('details').click();
  await expect(said).toContainText('zaentrums is forbidden');
});

test('R.C21 a measuring that failed keeps the figures, under a banner with the operator’s reason', async ({ page }) => {
  await open(page, 'failed');
  const said = banner(page, 'The volumes could not be measured.');
  await expect(said).toBeVisible();
  await expect(said.getByText('no node could run it')).toBeHidden();
  await said.getByText('details').click();
  await expect(said).toContainText('no node could run it');
  await expect(rows(page, 'volumes')).toHaveCount(2);
});

test('R.C21 no title yet: the library at zero, and an empty state for the largest titles', async ({ page }) => {
  await open(page, 'empty');
  await expect(rows(page, 'library').first()).toContainText('0 MB');
  await expect(part(page, 'largest titles')).toContainText('no titles yet');
  await expect(part(page, 'largest titles')).toContainText('Scan the library to add some.');
  await expect(part(page, 'largest titles').locator('table')).toHaveCount(0);
});

test('R.C21 a platform the operator does not run has the library and the largest titles alone', async ({ page }) => {
  await open(page, 'unmanaged');
  await expect(banner(page, NOT_RUN)).toBeVisible();
  await expect(h2s(page)).toHaveText(['library', 'largest titles']);
  await expect(rows(page, 'library')).toHaveCount(3);
  await expect(button(page, 'measure now')).toHaveCount(0);
});

test('R.C21 couldn’t load: the reason, details and try again', async ({ page }) => {
  await open(page, 'down');
  await expect(main(page)).toContainText("couldn't load storage");
  await expect(main(page)).toContainText('The call to the cluster failed.');
  await main(page).getByText('details').click();
  await expect(main(page)).toContainText('the harness plays it');
  await page.route('**/api/portal/storage', (route: Route) =>
    route.fulfill({
      json: {
        available: true, volumes: [], databases: [], request: '', measuringError: '', volumeFullPercent: 90,
        library: { packagesBytes: 0, originalsBytes: 0, extrasBytes: 0, titles: 0, unsized: 0 }, largest: [], otherBytes: null,
      },
    }),
  );
  await button(page, 'try again').click();
  // The empty state's title is a heading too.
  await expect(h2s(page)).toHaveText(['volumes', 'library', 'largest titles', 'no titles yet']);
});

test('R.C21 loading: nothing for 0.4 seconds, then grey blocks', async ({ page }) => {
  // The clock stands still, and goes on only as far as it is told to: on a busy
  // machine the page takes longer than the quiet time to be looked at.
  await page.clock.install({ time: 0 });
  await page.clock.pauseAt(1000);
  // An answer that does not come.
  await page.route('**/api/portal/storage', () => {});
  await open(page);
  await expect(h1(page)).toHaveAccessibleName('storage');
  await page.clock.runFor(300);
  await expect(main(page).locator('.storage__block')).toHaveCount(0);
  await page.clock.runFor(200);
  await expect(main(page).locator('.storage__block')).toHaveCount(4);
});

// Another user signs in without the page loading anew.
const signInAs = (page: Page, sub: string) =>
  page.evaluate((who) => (window as unknown as { harnessSignInAs: (sub: string) => void }).harnessSignInAs(who), sub);

test('R.C21 another user starts from an empty page, and an answer for the one before is not shown to them', async ({ page }) => {
  await open(page);
  await expect(rows(page, 'largest titles')).toHaveCount(50);
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  let answered = 0;
  // A further page for the first user, and the next user's first read, are
  // answered late.
  for (const url of [/\/api\/portal\/storage\?offset=50&limit=50$/, /\/api\/portal\/storage$/]) {
    await page.route(url, async (route) => {
      await held;
      await route.continue();
      answered++;
    });
  }
  await button(page, 'show more').click();
  await signInAs(page, 'another');
  await expect(main(page).locator('.storage__part')).toHaveCount(0);
  release();
  await expect.poll(() => answered).toBeGreaterThanOrEqual(2);
  await expect(rows(page, 'largest titles')).toHaveCount(50);
  await expect(button(page, 'show more')).toBeEnabled();
});

test('R.C21 a renewed sign-in alone does not read the page again', async ({ page }) => {
  await open(page);
  await expect(rows(page, 'largest titles')).toHaveCount(50);
  const sent = reads(page);
  // The same person with a new token. show more's read comes after whatever
  // the renewal asked for.
  await signInAs(page, 'harness');
  await button(page, 'show more').click();
  await expect(rows(page, 'largest titles')).toHaveCount(61);
  expect(sent).toEqual(['?offset=50&limit=50']);
});

test('R.C21 a later read the catalog does not answer keeps the library and the titles under the banner', async ({ page }) => {
  await open(page, 'partial');
  await button(page, 'show more').click();
  await expect(rows(page, 'largest titles')).toHaveCount(61);
  await page.route('**/api/portal/storage', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    await route.fulfill({ response: res, json: { ...body, library: null, largest: [], otherBytes: null, libraryError: NO_CATALOG } });
  });
  // Once measured, everything is read again.
  await button(page, 'measure now').click();
  await expect(banner(page, NO_CATALOG)).toBeVisible({ timeout: 15_000 });
  await expect(h2s(page)).toHaveText(['volumes', 'library', 'databases', 'largest titles']);
  await expect(rows(page, 'library')).toHaveCount(4);
  await expect(rows(page, 'library').nth(3)).not.toContainText('not measured');
  await expect(part(page, 'library').getByText('partial')).toBeVisible();
  await expect(rows(page, 'largest titles')).toHaveCount(61);
});

test('R.C21 a further page that is refused says why and keeps the titles', async ({ page }) => {
  await open(page);
  await expect(rows(page, 'largest titles')).toHaveCount(50);
  await page.route(/\/api\/portal\/storage\?offset=50&limit=50$/, (route) =>
    route.fulfill({ status: 502, json: { error: 'storage_catalog_unanswered', message: NO_CATALOG } }),
  );
  await button(page, 'show more').click();
  await expect(banner(page, NO_CATALOG)).toBeVisible();
  await expect(rows(page, 'largest titles')).toHaveCount(50);
  await expect(button(page, 'show more')).toBeEnabled();
  await expect(button(page, 'show more')).toBeFocused();
});

test('R.C21 show more under the catalog banner says its sentence once', async ({ page }) => {
  await open(page);
  await expect(rows(page, 'largest titles')).toHaveCount(50);
  await page.route('**/api/portal/storage', async (route) => {
    const res = await route.fetch();
    const body = await res.json();
    await route.fulfill({ response: res, json: { ...body, library: null, largest: [], otherBytes: null, libraryError: NO_CATALOG } });
  });
  // Once measured, everything is read again.
  await button(page, 'measure now').click();
  await expect(banner(page, NO_CATALOG)).toBeVisible({ timeout: 15_000 });

  let refusal = { error: 'storage_catalog_unanswered', message: NO_CATALOG };
  await page.route(/\/api\/portal\/storage\?offset=50&limit=50$/, (route) => route.fulfill({ status: 502, json: refusal }));
  const further = () => page.waitForResponse(/\/api\/portal\/storage\?offset=50&limit=50$/);
  let answered = further();
  await button(page, 'show more').click();
  await answered;
  await expect(button(page, 'show more')).toBeFocused();
  await expect(banner(page, NO_CATALOG)).toHaveCount(1);
  // Another refusal still says why, beside the catalog's banner.
  refusal = { error: 'platform_call_failed', message: 'The call to the cluster failed.' };
  answered = further();
  await button(page, 'show more').click();
  await answered;
  await expect(banner(page, refusal.message)).toHaveCount(1);
  await expect(banner(page, NO_CATALOG)).toHaveCount(1);
});

test('R.C21 the first load’s try again turns to a loader while it asks', async ({ page }) => {
  await open(page, 'down');
  await expect(main(page)).toContainText("couldn't load storage");
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route('**/api/portal/storage', async (route) => {
    await held;
    await route.continue();
  });
  await button(page, 'try again').click();
  // A loader stands in for the button's words.
  const again = main(page).locator('.nc-illu .nc-btn');
  await expect(again).toHaveAttribute('aria-busy', 'true');
  await expect(main(page)).toContainText('The call to the cluster failed.');
  release();
  await expect(again).not.toHaveAttribute('aria-busy', 'true');
  await expect(again).toBeFocused();
});

// Nothing reaches past the page's right edge, the table's own box included.
const overflow = (page: Page) =>
  page.evaluate(() => {
    const wide = document.documentElement.clientWidth;
    return [...document.querySelectorAll('.storage *')]
      .filter((el) => !el.closest('thead') && !el.closest('.nc-sr-only'))
      .filter((el) => el.getBoundingClientRect().right > wide + 0.5 || el.scrollWidth > el.clientWidth + 1 && getComputedStyle(el).overflowX !== 'visible')
      .map((el) => `${el.tagName}.${el.className}`);
  });

for (const [name, width, style] of [
  ['320 px', 320, ''],
  ['the largest text', 1280, 'html { font-size: 200% }'],
  ['320 px with the largest text', 320, 'html { font-size: 200% }'],
] as const) {
  test(`R.C21 at ${name} a row is a card, each fact with its label, and nothing is cut`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await open(page, 'partial');
    await expect(rows(page, 'largest titles')).toHaveCount(50);
    if (style) await page.addStyleTag({ content: style });
    for (const part of ['volumes', 'library', 'databases', 'largest titles']) await expect(rows(page, part).first()).toHaveCSS('display', 'block');
    const volume = rows(page, 'volumes').first();
    for (const label of ['volume', 'size', 'used', 'free', 'measured']) await expect(volume.getByText(label, { exact: true })).toBeVisible();
    await expect(rows(page, 'largest titles').first().getByText('original', { exact: true })).toBeVisible();
    // the labels line up: a number column's is no further right than the others
    for (const label of ['volume', 'size', 'measured']) await expect(volume.getByText(label, { exact: true })).toHaveCSS('text-align', 'left');
    const heading = page.getByRole('heading', { level: 1 });
    expect(await heading.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
    expect(await overflow(page)).toEqual([]);
  });
}

test('R.C21 on a wide page the tables are tables, with no labels in their cells', async ({ page }) => {
  await open(page);
  await expect(rows(page, 'volumes').first()).toHaveCSS('display', 'table-row');
  await expect(rows(page, 'volumes').first().getByText('size', { exact: true })).toBeHidden();
  await expect(part(page, 'volumes').getByRole('columnheader')).toHaveText(['volume', 'size', 'used', 'free', 'measured']);
  await expect(part(page, 'largest titles').getByRole('columnheader')).toHaveText(['title', 'kind', 'package', 'original', 'total']);
});
