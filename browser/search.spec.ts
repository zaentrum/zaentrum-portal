// H.C11, the search across spaces, in a real browser: the shell and its home
// page as the harness draws them against recorded answers. The admin has
// three spaces: apps (chino), manage (catalog, catalog admin) and settings
// (the seven consoles). Someone who is not an admin has apps alone.
import { expect, test, type Page } from './test';

async function open(page: Page, { at = '/', me = '' } = {}) {
  await page.goto(`/?view=shell&at=${encodeURIComponent(at)}${me ? `&me=${me}` : ''}`);
}

// The search's field: a search box where the page answers it, a combo box
// where the bar lists what it finds.
const search = (page: Page) => page.getByRole('searchbox', { name: 'search apps' }).or(page.getByRole('combobox', { name: 'search apps' }));
const spaces = (page: Page) => page.getByRole('navigation', { name: 'spaces' });
const tile = (page: Page, name: string) =>
  page
    .getByRole('main')
    .locator('[data-nc-tile]')
    .filter({ has: page.getByText(name, { exact: true }) });
const groups = (page: Page) => page.getByRole('main').getByRole('heading', { level: 2 });
// What a screen reader is told when the results change: the home page's live
// region.
const told = (page: Page) => page.getByRole('main').locator('[aria-live="polite"]');
// The tiles a person sees, by name.
const tileNames = (page: Page) => page.getByRole('main').locator('.nc-tile:visible .nc-tile__title');

async function spaceShown(page: Page, name: string) {
  await expect(page.getByRole('heading', { level: 1 })).toHaveText(name);
  await expect(spaces(page).getByRole('link', { name, exact: true })).toHaveAttribute('aria-current', 'page');
}

test.describe('H.C11 on a computer', () => {
  test('H.C11 typing shows every space’s matching tiles under their spaces’ names, with no space current', async ({ page }) => {
    await open(page);
    await spaceShown(page, 'apps');
    await expect(search(page)).toHaveAttribute('placeholder', 'search apps…');

    await search(page).fill('log');
    // Figure 10: manage with catalog and catalog admin, settings with logs;
    // apps, with no match, steps aside.
    await expect(groups(page)).toHaveText(['manage', 'settings']);
    await expect(tileNames(page)).toHaveText(['catalog', 'catalog admin', 'logs']);
    await expect(page.getByRole('heading', { level: 1 })).toHaveCount(0);
    await expect(spaces(page).locator('[aria-current]')).toHaveCount(0);
    await expect(told(page)).toHaveText('3 apps match');

    // The tiles narrow as the person types, whatever the case.
    await search(page).fill('ADMIN');
    await expect(tileNames(page)).toHaveText(['catalog admin']);
    await expect(groups(page)).toHaveText(['manage']);
    await expect(told(page)).toHaveText('1 app matches');
    // A description matches as a name does.
    await search(page).fill('movies');
    await expect(groups(page)).toHaveText(['apps']);
    await expect(tileNames(page)).toHaveText(['chino']);
  });

  test('H.C11 clearing the words brings back the space it was typed in', async ({ page }) => {
    await open(page, { at: '/spaces/manage' });
    await spaceShown(page, 'manage');
    await search(page).fill('log');
    await expect(groups(page)).toHaveText(['manage', 'settings']);
    await search(page).fill('');
    await spaceShown(page, 'manage');
    await expect(tileNames(page)).toHaveText(['catalog', 'catalog admin']);
    await expect(groups(page)).toHaveCount(0);
    await expect(told(page)).toHaveText('');
    // Spaces alone are no words.
    await search(page).fill('   ');
    await spaceShown(page, 'manage');
  });

  test('H.C11 Esc clears the search and brings back the space, with the focus on its first tile', async ({ page }) => {
    await open(page, { at: '/spaces/manage' });
    await spaceShown(page, 'manage');
    await search(page).click();
    await page.keyboard.type('log');
    await expect(groups(page)).toHaveText(['manage', 'settings']);
    await page.keyboard.press('Escape');
    await expect(search(page)).toHaveValue('');
    await spaceShown(page, 'manage');
    await expect(tile(page, 'catalog')).toBeFocused();
  });

  test('H.C11 a space pressed in the bar clears the search and opens that space, the one it was typed in too', async ({ page }) => {
    await open(page);
    await spaceShown(page, 'apps');
    await search(page).fill('log');
    await spaces(page).getByRole('link', { name: 'settings', exact: true }).click();
    await expect(search(page)).toHaveValue('');
    await spaceShown(page, 'settings');

    await search(page).fill('cat');
    await expect(groups(page)).toHaveText(['manage']);
    await spaces(page).getByRole('link', { name: 'settings', exact: true }).click();
    await expect(search(page)).toHaveValue('');
    await spaceShown(page, 'settings');
  });

  test('H.C11 nothing found: the page says so under the bar, and the screen reader hears it', async ({ page }) => {
    await open(page);
    await spaceShown(page, 'apps');
    await search(page).fill('backup');
    await expect(page.getByText('No apps match “backup”. Try another word.', { exact: true })).toBeVisible();
    await expect(tileNames(page)).toHaveCount(0);
    await expect(groups(page)).toHaveCount(0);
    await expect(told(page)).toHaveText('0 apps match');
    // The design system's example adds that Esc clears it: a phone can't.
    await expect(page.getByText(/press Esc/)).toHaveCount(0);
    // The sentence stands under the spaces bar.
    const bar = await spaces(page).boundingBox();
    const sentence = await page.getByText('No apps match “backup”. Try another word.').boundingBox();
    expect(sentence!.y).toBeGreaterThan(bar!.y + bar!.height);
  });

  test('H.C11 the keyboard alone: / to the search, the matches as one stop with the arrow keys across groups, Enter opens', async ({ page }) => {
    await open(page);
    await spaceShown(page, 'apps');
    await page.keyboard.press('/');
    await expect(search(page)).toBeFocused();
    await page.keyboard.type('log');
    await expect(groups(page)).toHaveText(['manage', 'settings']);

    // Tab moves through the rest of the top bar, the spaces one at a time,
    // then to the tiles, which are one stop together.
    const stops: string[] = [];
    for (let i = 0; i < 8; i++) {
      await page.keyboard.press('Tab');
      const name = await page.evaluate(() => {
        const el = document.activeElement as HTMLElement | null;
        return el?.closest('.nc-tile') ? `tile ${el.querySelector('.nc-tile__title')?.textContent}` : (el?.getAttribute('aria-label') ?? el?.textContent ?? '').trim();
      });
      stops.push(name);
      if (name.startsWith('tile')) break;
    }
    expect(stops).toEqual(['Notices, 2 unread', 'Anna Urban, user menu', 'apps', 'manage', 'settings', 'tile catalog']);

    await page.keyboard.press('ArrowRight');
    await expect(tile(page, 'catalog admin')).toBeFocused();
    await page.keyboard.press('ArrowRight');
    await expect(tile(page, 'logs')).toBeFocused();
    // Enter opens the console; another page starts without words.
    await page.keyboard.press('Enter');
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('logs');
    await expect(search(page)).toHaveValue('');
  });

  test('H.C11 the / key leaves a person typing in another field alone', async ({ page }) => {
    await open(page);
    await spaceShown(page, 'apps');
    // The first-run checklist's field, above the first space's tiles.
    const field = page.getByRole('main').getByRole('textbox').first();
    await field.click();
    await page.keyboard.type('a/b');
    await expect(field).toHaveValue('a/b');
    await expect(search(page)).toHaveValue('');
  });

  test('H.C11 a screen reader’s names: the search, its landmark, the groups as headings named after their spaces', async ({ page }) => {
    await open(page);
    await spaceShown(page, 'apps');
    await expect(page.getByRole('search', { name: 'search apps' })).toBeVisible();
    await expect(search(page)).toBeVisible();
    await search(page).fill('log');
    for (const name of ['manage', 'settings']) {
      await expect(page.getByRole('main').getByRole('region', { name })).toBeVisible();
    }
    await expect(told(page)).toHaveText('3 apps match');
    await search(page).fill('logs');
    await expect(told(page)).toHaveText('1 app matches');
  });

  test('H.C11 someone with one space: no bar, the matches under that space’s name, and no tile they may not open', async ({ page }) => {
    await open(page, { me: 'viewer' });
    await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
    await expect(spaces(page)).toHaveCount(0);
    await search(page).fill('chino');
    await expect(groups(page)).toHaveText(['apps']);
    await expect(tileNames(page)).toHaveText(['chino']);
    // The catalog's tiles are for admins, the consoles too: neither is found.
    for (const words of ['catalog', 'logs', 'registry']) {
      await search(page).fill(words);
      await expect(page.getByText(`No apps match “${words}”. Try another word.`, { exact: true })).toBeVisible();
      await expect(tileNames(page)).toHaveCount(0);
    }
  });

  test('H.C11 with a console open, the bar lists the matching tiles under the field, and the console stays', async ({ page }) => {
    await open(page, { at: '/operator' });
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
    // The console's parts arrive one answer after another, so its words are no
    // measure of whether it stayed: the node it is drawn in is.
    await expect(page.getByRole('main').getByText('platform services', { exact: true })).toBeVisible();
    const console = (await page.locator('.op').elementHandle())!;
    await search(page).fill('log');
    const list = page.getByRole('listbox', { name: 'results' });
    await expect(list.getByRole('group')).toHaveText([/^manage/, /^settings/]);
    await expect(list.getByRole('option')).toHaveText(['catalog', 'catalog admin', 'logs']);
    await expect(page.getByRole('search').getByRole('status')).toHaveText('3 apps match');
    // The console is where it was, under the list.
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
    expect(await console.evaluate((op) => op.isConnected)).toBe(true);

    // Esc sends the list away and keeps the words; a second empties the field.
    await page.keyboard.press('Escape');
    await expect(list).toHaveCount(0);
    await expect(search(page)).toHaveValue('log');
    await page.keyboard.press('Escape');
    await expect(search(page)).toHaveValue('');

    // A result chosen with the keyboard opens its app.
    await search(page).fill('log');
    await page.keyboard.press('ArrowUp');
    await expect(list.getByRole('option', { name: 'logs' })).toHaveAttribute('aria-selected', 'true');
    await page.keyboard.press('Enter');
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('logs');
    await expect(search(page)).toHaveValue('');

    // Nothing found: the list says so in its line.
    await search(page).fill('backup');
    await expect(page.getByText('no results', { exact: true })).toBeVisible();
    await expect(page.getByRole('search').getByRole('status')).toHaveText('0 apps match');
  });
});

test.describe('H.C11 after the review', () => {
  test('H.C11 only Esc brings the focus to the first tile: emptying the field with the keyboard leaves it in the field', async ({ page }) => {
    await open(page, { at: '/spaces/manage' });
    await spaceShown(page, 'manage');
    await search(page).click();
    await page.keyboard.type('log');
    await expect(groups(page)).toHaveText(['manage', 'settings']);
    for (let i = 0; i < 3; i++) await page.keyboard.press('Backspace');
    await spaceShown(page, 'manage');
    await expect(search(page)).toBeFocused();
  });

  test('H.C11 coming back from a console after an Esc leaves the focus on the product’s name', async ({ page }) => {
    await open(page, { at: '/spaces/settings' });
    await spaceShown(page, 'settings');
    await search(page).click();
    await page.keyboard.type('reg');
    await expect(groups(page)).toHaveText(['settings']);
    await page.keyboard.press('Escape');
    await expect(tile(page, 'registry')).toBeFocused();
    // To a console, and home again by the product's name.
    await tile(page, 'operator').click();
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
    const home = page.getByRole('link', { name: 'zaentrum, home' });
    await home.click();
    await spaceShown(page, 'apps');
    await expect(tileNames(page)).toHaveText(['chino']);
    await expect(home).toBeFocused();
    await expect(tile(page, 'chino')).not.toBeFocused();
  });

  test('H.C11 the first-run checklist steps aside while the search holds words', async ({ page }) => {
    await open(page);
    await spaceShown(page, 'apps');
    const checklistField = page.getByRole('main').getByRole('textbox');
    await expect(checklistField.first()).toBeVisible();
    await search(page).fill('chino');
    await expect(groups(page)).toHaveText(['apps']);
    await expect(checklistField).toHaveCount(0);
    await search(page).fill('');
    await expect(checklistField.first()).toBeVisible();
  });

  test('H.C11 the line about the admin role through another client steps aside while the search holds words', async ({ page }) => {
    await open(page, { me: 'elsewhere' });
    const line = page.getByText(/you hold the zaentrum-admin role/);
    await expect(line).toBeVisible();
    await search(page).fill('chino');
    await expect(groups(page)).toHaveText(['apps']);
    await expect(line).toHaveCount(0);
    await search(page).fill('');
    await expect(line).toBeVisible();
  });

  test('H.C11 on the home page the bar lists nothing under the field: the page answers', async ({ page }) => {
    await open(page);
    await spaceShown(page, 'apps');
    await search(page).fill('log');
    await expect(groups(page)).toHaveText(['manage', 'settings']);
    await expect(page.getByRole('listbox')).toHaveCount(0);
    await expect(page.getByRole('combobox', { name: 'search apps' })).toHaveCount(0);
    await expect(page.getByRole('searchbox', { name: 'search apps' })).toBeVisible();
  });

  test('H.C11 on the home page the bar lists nothing under the field, also after a search on a console page loaded the spaces', async ({ page }) => {
    await open(page, { at: '/operator' });
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
    await search(page).fill('log');
    await expect(page.getByRole('listbox', { name: 'results' }).getByRole('option')).toHaveText(['catalog', 'catalog admin', 'logs']);
    await search(page).fill('');
    await page.getByRole('link', { name: 'zaentrum, home' }).click();
    await spaceShown(page, 'apps');
    await search(page).fill('log');
    await expect(groups(page)).toHaveText(['manage', 'settings']);
    await expect(page.getByRole('listbox')).toHaveCount(0);
    await expect(page.getByRole('combobox', { name: 'search apps' })).toHaveCount(0);
    await expect(page.getByRole('searchbox', { name: 'search apps' })).toBeVisible();
  });

  test('H.C11 on a console page, spaces alone list nothing, and Esc leaves the focus in the field', async ({ page }) => {
    await open(page, { at: '/operator' });
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
    await search(page).fill('log');
    const list = page.getByRole('listbox', { name: 'results' });
    await expect(list.getByRole('option')).toHaveText(['catalog', 'catalog admin', 'logs']);
    await search(page).fill('   ');
    await expect(list).toHaveCount(0);
    await expect(page.getByRole('banner').getByRole('option')).toHaveCount(0);
    await expect(page.getByText('no results', { exact: true })).toHaveCount(0);

    await search(page).fill('log');
    await expect(list.getByRole('option')).toHaveCount(3);
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    await expect(search(page)).toHaveValue('');
    await expect(search(page)).toBeFocused();
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
  });
});

test.describe('H.C11 on a phone', () => {
  test.use({ viewport: { width: 360, height: 780 }, hasTouch: true });

  test('H.C11 the search is an icon that opens the field across the bar; Esc closes it and brings back the space', async ({ page }) => {
    await open(page, { at: '/spaces/settings' });
    await spaceShown(page, 'settings');
    await expect(search(page)).toHaveCount(0);
    await page.getByRole('button', { name: 'search apps' }).click();
    await expect(search(page)).toBeFocused();
    // Across the bar: the product's name, the bell and the avatar give way.
    await expect(page.getByRole('link', { name: 'zaentrum, home' })).toHaveCount(0);
    await page.keyboard.type('log');
    await expect(groups(page)).toHaveText(['manage', 'settings']);
    await expect(tileNames(page)).toHaveText(['catalog', 'catalog admin', 'logs']);
    await expect(told(page)).toHaveText('3 apps match');
    // The tiles stand one under the other across the width.
    const boxes = await Promise.all(['catalog', 'catalog admin'].map((name) => tile(page, name).boundingBox()));
    expect(boxes[1]!.y).toBeGreaterThan(boxes[0]!.y + boxes[0]!.height - 1);

    await page.keyboard.press('Escape');
    await expect(search(page)).toHaveCount(0);
    await spaceShown(page, 'settings');
    await expect(tile(page, 'registry')).toBeFocused();
  });

  test('H.C11 turning the phone keeps the words, and held sideways the search is still an icon', async ({ page }) => {
    await open(page);
    await spaceShown(page, 'apps');
    await page.getByRole('button', { name: 'search apps' }).click();
    await page.keyboard.type('log');
    await expect(tileNames(page)).toHaveText(['catalog', 'catalog admin', 'logs']);
    await page.setViewportSize({ width: 780, height: 360 });
    await expect(search(page)).toHaveValue('log');
    await expect(tileNames(page)).toHaveText(['catalog', 'catalog admin', 'logs']);

    await page.getByRole('button', { name: 'close search' }).click();
    await spaceShown(page, 'apps');
    await expect(search(page)).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'search apps' })).toBeVisible();
  });
});

test.describe('H.C11 right to left', () => {
  test.beforeEach(async ({ page }) => {
    await page.addInitScript(() => {
      document.addEventListener('DOMContentLoaded', () => (document.documentElement.dir = 'rtl'));
    });
  });

  test('H.C11 in a right-to-left page the search stands at the bar’s other end and finds the same tiles', async ({ page }) => {
    await open(page);
    await spaceShown(page, 'apps');
    const field = await search(page).boundingBox();
    const product = await page.getByRole('link', { name: 'zaentrum, home' }).boundingBox();
    // The start of the bar is on the right: the product's name there, the
    // search toward the left, before the bell.
    expect(product!.x).toBeGreaterThan(field!.x);
    await search(page).fill('log');
    await expect(groups(page)).toHaveText(['manage', 'settings']);
    await expect(tileNames(page)).toHaveText(['catalog', 'catalog admin', 'logs']);
    // A group's name stands at the right, over its tiles.
    const heading = await groups(page).first().boundingBox();
    const first = await tile(page, 'catalog').boundingBox();
    expect(heading!.x + heading!.width).toBeGreaterThan(first!.x + first!.width - 40);

    await search(page).fill('גיבוי');
    await expect(page.getByText('No apps match “גיבוי”. Try another word.', { exact: true })).toBeVisible();
  });
});

test.describe('H.C11 the words', () => {
  test('H.C11 the search’s words are in the design system’s style: its chrome in lowercase in the monospace face, its sentence in sentence case', async ({ page }) => {
    await open(page);
    await spaceShown(page, 'apps');
    await expect(search(page)).toHaveAttribute('placeholder', 'search apps…');
    await search(page).fill('log');
    // The groups are the design system's tile groups: the space's name as it
    // is in the bar, in lowercase, led by the chevron, in the monospace face.
    const legend = groups(page).first();
    await expect(legend).toHaveText('manage');
    await expect(legend.locator('svg')).toHaveCount(1);
    const face = (el: Element) => getComputedStyle(el).fontFamily;
    expect(await legend.evaluate(face)).toMatch(/mono/i);
    expect(await legend.evaluate((el) => getComputedStyle(el).textTransform)).not.toBe('uppercase');
    expect(await search(page).evaluate(face)).toMatch(/mono/i);
    // The sentence is the body's face, a sentence that starts with a capital.
    await search(page).fill('backup');
    const sentence = page.getByText('No apps match “backup”. Try another word.', { exact: true });
    await expect(sentence).toBeVisible();
    expect(await sentence.evaluate(face)).not.toMatch(/mono/i);
  });
});
