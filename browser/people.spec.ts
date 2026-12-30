// P.C3: the people console as the chapter "People and what they may do" has
// it (section The person's page): the view people, a worklist whose row opens
// a person's page; that page's account, rights and security tabs; add person;
// the questions before what can't be undone; and the states. Against the
// harness's mock, one of its own for each test; a test that changes someone
// adds that person first and leaves the seeded ones as they are.
import type { Locator } from '@playwright/test';
import { NOT_HELD_YET, type LimitName } from '../src/lib/people';
import { externalWords } from '../src/lib/peopleWords';
import { expect, outlasting, test, type APIRequestContext, type Page } from './test';

// Interception stays on from the first page to the last: a route that takes
// every request and lets it pass. A test that added its first route, or took
// away its last, while a page was still reading would switch interception on or
// off under that request, which can then stay unanswered for good.
test.beforeEach(async ({ page }) => {
  await page.route('**/api/**', (route) => route.fallback());
});

const console_ = '/?view=shell&at=%2Fpeople';
const at = (id: string, more = '') => `/?view=shell&at=%2Fpeople%2F${id}${more}`;

const grid = (page: Page) => page.getByRole('grid', { name: 'people' });
const row = (page: Page, name: string) => grid(page).getByRole('row').filter({ has: page.getByRole('rowheader').getByText(name, { exact: true }) });
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const dialog = (page: Page) => page.getByRole('dialog');
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const toast = (page: Page, text: string) => page.getByRole('region', { name: 'notifications' }).getByText(text, { exact: true });
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true });
const field = (page: Page, label: string) => page.getByRole('tabpanel').getByLabel(label, { exact: true });
const save = (page: Page) => button(page, 'save changes');
const unsaved = (page: Page) => page.getByRole('tabpanel').getByText('unsaved changes', { exact: true });

async function add(request: APIRequestContext, mock: string, username: string, displayName: string, rest: { role?: string; maxRating?: number; [right: string]: unknown } = {}) {
  const { role = 'user', maxRating, ...rights } = rest;
  const made = await request.post(`${mock}/api/portal/people`, { data: { username, displayName, role, maxRating } });
  expect(made.status()).toBe(201);
  const id: string = (await made.json()).person.id;
  if (Object.keys(rights).length > 0) expect((await request.patch(`${mock}/api/portal/people/${id}`, { data: rights })).ok()).toBe(true);
  return id;
}

async function noSidewaysScroll(page: Page) {
  const wide = await page.evaluate(() => {
    const boxes = [document.documentElement, ...document.querySelectorAll<HTMLElement>('.nc-applayout__content')];
    const found = boxes.filter((b) => b.scrollWidth > b.clientWidth + 1).map((b) => `${b.tagName}.${b.className} ${b.scrollWidth} > ${b.clientWidth}`);
    if (found.length === 0) return found;
    // What sticks out, at either side.
    const out = [...document.querySelectorAll<HTMLElement>('.nc-applayout__content *')].filter((e) => {
      const box = e.getBoundingClientRect();
      return box.width > 0 && (box.right > window.innerWidth + 1 || box.left < -1);
    });
    return [...found, ...out.slice(0, 8).map((e) => `  ${e.tagName}.${e.getAttribute('class')} "${(e.textContent ?? '').slice(0, 30)}"`)];
  });
  // Soft: every page that runs sideways is named, not the first alone.
  expect.soft(wide, `${new URL(page.url()).search} ${await page.evaluate(() => document.documentElement.dir || 'ltr')}`).toEqual([]);
}

// Which limits the console offers is one list (src/lib/people.ts,
// NOT_HELD_YET). The harness offers every limit with &limits=all and the age cap
// alone with &limits=age, so that both states of each are tested whatever the
// list holds.
const all = '&limits=all';
const age = '&limits=age';
const LIMIT_FIELDS: Record<LimitName, (page: Page) => Locator> = {
  libraries: (page) => page.getByRole('group', { name: 'Libraries' }),
  maxRating: (page) => field(page, 'Rating cap'),
  downloads: (page) => field(page, 'Downloads'),
  maxHeight: (page) => field(page, 'Highest quality'),
  maxStreams: (page) => field(page, 'Streams at once'),
};

// What Mia, who has every limit, is said to have of each.
const MIA: Record<LimitName, string> = { libraries: '2 libraries', maxRating: 'up to 12', downloads: 'no downloads', maxHeight: 'High (1080p)', maxStreams: '2 streams' };
const held = (words: Record<LimitName, string>) => Object.entries(words).flatMap(([limit, word]) => (NOT_HELD_YET.includes(limit as LimitName) ? [] : [word]));

test('P.C3 the console offers the limits the platform holds people to, and no other', async ({ page }) => {
  await page.goto(at('p-4', '%3Ftab%3Drights'));
  await expect(field(page, 'Rating cap')).toBeVisible();
  for (const [limit, control] of Object.entries(LIMIT_FIELDS)) await expect(control(page), limit).toHaveCount(NOT_HELD_YET.includes(limit as LimitName) ? 0 : 1);

  await page.goto(console_);
  await expect(row(page, 'Mia').getByRole('gridcell').nth(2)).toHaveText(held(MIA).join(' · ') || 'none');

  await page.goto(`${console_}&people=external`);
  await expect(page.locator('.ppl-claims li')).toHaveText(held(externalWords.claims));
});

test('P.C3 a limit nothing holds a person to has no field, no words and no claim, and a save leaves it', async ({ page, request, mock }) => {
  const others = { libraries: ['kids'], downloads: false, maxHeight: 720, maxStreams: 1 };
  const id = await add(request, mock, 'hal', 'Hal', { maxRating: 12, ...others });
  const sent: unknown[] = [];
  page.on('request', (r) => r.method() === 'PATCH' && sent.push(r.postDataJSON()));

  await page.goto(`${at(id, '%3Ftab%3Drights')}${age}`);
  await expect(field(page, 'Rating cap')).toHaveValue('12');
  for (const [limit, control] of Object.entries(LIMIT_FIELDS)) await expect(control(page), limit).toHaveCount(limit === 'maxRating' ? 1 : 0);
  await field(page, 'Rating cap').fill('6');
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  await expect(unsaved(page)).toHaveCount(0);
  await tab(page, 'account').click();
  await field(page, 'Name').fill('Hal Nine');
  await save(page).click();
  await expect(h1(page)).toHaveText('Hal Nine');
  await expect(unsaved(page)).toHaveCount(0);
  expect(sent).toEqual([{ maxRating: 6 }, { displayName: 'Hal Nine' }]);

  await page.getByRole('navigation', { name: 'views' }).getByRole('link', { name: 'people' }).click();
  await expect(row(page, 'Hal Nine').getByRole('gridcell').nth(2)).toHaveText('up to 6');
  // What the account had of the others it still has.
  const doc = await (await request.get(`${mock}/api/portal/people`)).json();
  expect(doc.people.find((p: { id: string }) => p.id === id)).toMatchObject({ ...others, maxRating: 6 });

  await page.goto(`${console_}&people=external${age}`);
  await expect(page.locator('.ppl-claims li')).toHaveText(['max_rating, an age']);
});

test('P.C3 the view people is a worklist in the console’s own navigation, with its six columns', async ({ page }) => {
  await page.goto(`${console_}${all}`);
  await expect(h1(page)).toHaveText('people');
  await expect(page).toHaveTitle('people · zaentrum');
  // Its navigation lists the views that have a page.
  const views = page.getByRole('navigation', { name: 'views' }).getByRole('link');
  await expect(views).toHaveText(['people']);
  await expect(views.first()).toHaveAttribute('aria-current', 'page');
  await expect(views.first()).toHaveAttribute('href', '/portal/people');

  await expect(grid(page).getByRole('columnheader')).toHaveText(['name', 'username', 'role', 'limits', 'status', 'invite']);
  await expect(button(page, 'add person')).toBeVisible();

  const mia = row(page, 'Mia');
  await expect(mia.getByRole('gridcell')).toHaveText(['mia', 'user', /^2 libraries · up to 12 · no downloads · High \(1080p\) · 2 streams$/, /enabled/, /invited/]);
  await expect(mia.getByRole('rowheader')).toContainText('mia@example.org');
  await expect(row(page, 'Anna').getByRole('rowheader')).toContainText('you');
  await expect(row(page, 'Anna').getByRole('gridcell')).toHaveText(['harness', 'admin', 'none', /enabled/, '—']);
  await expect(row(page, 'Zaentrum Administrator').getByRole('gridcell').nth(1)).toContainText('identity provider');
  await expect(row(page, 'Gast').getByRole('gridcell')).toHaveText(['gast', 'user', 'none', /disabled/, /link revoked/]);

  // The invite's hint is there on focus, by the keyboard too.
  await expect(mia.getByRole('gridcell').nth(4)).toContainText('invited');
  await expect(page.getByRole('tooltip').filter({ hasText: 'The link works for' })).toBeHidden();
  await mia.locator('[tabindex]').filter({ hasText: 'invited' }).last().focus();
  await expect(mia.getByRole('tooltip')).toBeVisible();
  await expect(mia.getByRole('tooltip')).toHaveText('The link works for 6 more days.');

  // The rows have no buttons of their own.
  await expect(grid(page).locator('tbody').getByRole('button')).toHaveCount(0);
});

test('P.C3 in the table an address stays whole and, right to left, the limits read as written', async ({ page }) => {
  // A window where all six columns are just shown, and are short of room.
  await page.setViewportSize({ width: 1040, height: 720 });
  await page.goto(`${console_}${all}`);
  const address = row(page, 'Zaentrum Administrator').getByText('administrator@example.org', { exact: true });
  await expect(address).toBeVisible();
  await noSidewaysScroll(page);
  // Not broken inside a word to make its column narrow.
  const lines = () =>
    address.evaluate((e) => {
      const range = document.createRange();
      range.selectNodeContents(e);
      return range.getClientRects().length;
    });
  await expect.poll(lines).toBe(1);

  // Right to left, what a user is limited to reads in its own direction: the
  // number stays before the word it counts.
  await page.evaluate(() => (document.documentElement.dir = 'rtl'));
  const numberFirst = () =>
    row(page, 'Mia')
      .getByRole('gridcell')
      .filter({ hasText: '2 libraries' })
      .evaluate((cell) => {
        const walk = document.createTreeWalker(cell, NodeFilter.SHOW_TEXT);
        let text = walk.nextNode();
        while (text && !text.textContent!.startsWith('2 libraries')) text = walk.nextNode();
        const boxOf = (from: number) => {
          const range = document.createRange();
          range.setStart(text!, from);
          range.setEnd(text!, from + 1);
          return range.getBoundingClientRect();
        };
        // The 2 and the l after its space, on one line.
        const [number, word] = [boxOf(0), boxOf(2)];
        return Math.abs(number.top - word.top) < 2 && number.left < word.left;
      });
  await expect.poll(numberFirst).toBe(true);
});

test('P.C3 a row opens the person’s page, by a press and by the keyboard, and the view leads back', async ({ page }) => {
  await page.goto(console_);
  await row(page, 'Leo').getByRole('gridcell').first().click();
  await expect(h1(page)).toHaveText('Leo');
  await expect(page).toHaveTitle('Leo · zaentrum');
  await expect(tab(page, 'account')).toHaveAttribute('aria-selected', 'true');

  await page.getByRole('navigation', { name: 'views' }).getByRole('link', { name: 'people' }).click();
  await expect(h1(page)).toHaveText('people');
  await row(page, 'Leo').focus();
  await page.keyboard.press('Enter');
  await expect(h1(page)).toHaveText('Leo');
});

test('P.C3 the filter bar searches name, username and email, and narrows by role and status', async ({ page }) => {
  await page.goto(console_);
  const search = page.getByRole('searchbox', { name: 'search people…' });
  const names = grid(page).getByRole('rowheader');
  await search.fill('mia@example');
  await expect(names).toHaveCount(1);
  await expect(names).toContainText(['Mia']);
  await search.fill('nobody at all');
  await expect(grid(page)).toHaveCount(0);
  await expect(page.getByRole('heading', { name: 'no people match' })).toBeVisible();
  await expect(page.getByText('Change the search or the filters.', { exact: true })).toBeVisible();

  await search.fill('');
  await page.getByRole('combobox', { name: 'status' }).selectOption({ label: 'disabled' });
  await expect(row(page, 'Gast')).toHaveCount(1);
  await expect(row(page, 'Leo')).toHaveCount(0);
  await page.getByRole('combobox', { name: 'role' }).selectOption({ label: 'admin' });
  await expect(page.getByRole('heading', { name: 'no people match' })).toBeVisible();
  await button(page, 'clear all').click();
  await expect(row(page, 'Leo')).toHaveCount(1);
});

test('P.C3 add person asks name, username, role and cap, runs at once, and opens their page with the link', async ({ page }) => {
  await page.goto(console_);
  await button(page, 'add person').click();
  const form = dialog(page);
  await expect(form.getByRole('heading', { name: 'add person' })).toBeVisible();
  await expect(form.getByLabel('Name', { exact: true })).toBeFocused();
  await expect(form.getByRole('combobox', { name: 'Role' }).locator('option')).toHaveText(['user: watches', 'admin: runs the server and its people']);
  await expect(form.getByText('An age from 0 to 21. Titles rated above it are hidden, in every app. Empty: no cap.', { exact: true })).toBeVisible();

  // Nothing is sent while a field is not one that is taken.
  await form.getByRole('button', { name: 'add person' }).click();
  await expect(form.getByLabel('Name', { exact: true })).toHaveAttribute('aria-invalid', 'true');
  await expect(form.getByLabel('Username', { exact: true })).toHaveAttribute('aria-invalid', 'true');

  // What the server refuses is said in the dialog, which stays as typed.
  await form.getByLabel('Name', { exact: true }).fill('Nora');
  await form.getByLabel('Username', { exact: true }).fill('mia');
  await form.getByLabel('Rating cap', { exact: true }).fill('12');
  await form.getByRole('button', { name: 'add person' }).click();
  await expect(form.getByRole('alert')).toContainText('That username is taken: choose another.');
  await expect(form.getByLabel('Name', { exact: true })).toHaveValue('Nora');

  await form.getByLabel('Username', { exact: true }).fill('nora');
  await form.getByLabel('Username', { exact: true }).press('Enter');
  await expect(toast(page, 'Nora added')).toBeVisible();
  const link = dialog(page);
  // As it is seen: the title is lowercased, and the name in it is not.
  await expect(link.getByRole('heading', { name: 'invite link for Nora' })).toHaveText('invite link for Nora', { useInnerText: true });
  await expect(link.getByText('Send Nora this link. With it they choose their own password, then sign in on any app with their username.', { exact: true })).toBeVisible();
  await expect(link.getByText(/^Works once, for 7 days, until .+\. It is shown only now; a new one replaces it\.$/)).toBeVisible();
  await expect(link.getByRole('textbox')).toHaveValue(/\/portal\/invite\//);
  // The focus is in the dialog, and stays.
  expect(await link.evaluate((d) => d.contains(document.activeElement))).toBe(true);
  await link.getByRole('button', { name: 'done' }).click();
  await expect(h1(page)).toHaveText('Nora');
  // The button that opened the dialogs is gone: the focus is on the page's heading.
  await expect(h1(page)).toBeFocused();
  await expect(page.locator('.ppl-head__facts')).toContainText('nora');
});

test('P.C3 the account form: unsaved changes, cancel, and a save that asks nothing', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada');
  await page.goto(at(id));
  await expect(h1(page)).toHaveText('Ada');
  await expect(field(page, 'Username')).toHaveValue('ada');
  await expect(field(page, 'Username')).toHaveAttribute('readonly', '');
  await expect(field(page, 'Role').locator('option')).toHaveText(['user', 'admin']);
  await expect(unsaved(page)).toHaveCount(0);

  // Save can always be pressed, and says where there is nothing to save.
  await save(page).click();
  await expect(toast(page, 'No changes to save')).toBeVisible();
  await expect(dialog(page)).toHaveCount(0);

  await field(page, 'Name').fill('Ada King');
  await expect(unsaved(page)).toBeVisible();
  await button(page, 'cancel').click();
  await expect(field(page, 'Name')).toHaveValue('Ada');
  await expect(unsaved(page)).toHaveCount(0);

  await field(page, 'Name').fill('Ada King');
  // What is typed on a tab is there after a look at another.
  await tab(page, 'rights').click();
  await tab(page, 'account').click();
  await expect(field(page, 'Name')).toHaveValue('Ada King');
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  await expect(dialog(page)).toHaveCount(0);
  await expect(h1(page)).toHaveText('Ada King');
  await expect(unsaved(page)).toHaveCount(0);
});

test('P.C3 the rights form sets the five limits, the libraries with the pointer, and the list says them', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ben', 'Ben');
  await page.goto(`${at(id, '%3Ftab%3Drights')}${all}`);
  await expect(tab(page, 'rights')).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByText('None chosen: every library, and each one added later.', { exact: true })).toBeVisible();
  await expect(
    page.getByText('A change applies to what this account starts next, within 5 minutes. A title that is playing plays on; stop it under watching now.', { exact: true }),
  ).toBeVisible();
  await expect(page.getByRole('tabpanel')).not.toContainText('An age from 0 to 21');

  const libraries = page.getByRole('group', { name: 'Libraries' });
  await expect(libraries.getByRole('button').first()).toContainText('every library');
  await libraries.getByRole('button').first().click();
  // A press on an option's words ticks it.
  await page.getByText('Kids', { exact: true }).click();
  await page.getByText('Shows', { exact: true }).click();
  await expect(page.getByRole('checkbox', { name: 'Kids' })).toBeChecked();
  await page.keyboard.press('Escape');

  await field(page, 'Rating cap').fill('30');
  await save(page).click();
  await expect(field(page, 'Rating cap')).toHaveAttribute('aria-invalid', 'true');
  await field(page, 'Rating cap').fill('12');
  await expect(field(page, 'Downloads')).toBeChecked();
  await field(page, 'Downloads').click();
  await field(page, 'Highest quality').selectOption({ label: 'High (1080p)' });
  await field(page, 'Streams at once').selectOption({ label: '2' });
  await expect(unsaved(page)).toBeVisible();

  const sent = page.waitForRequest((r) => r.method() === 'PATCH');
  await save(page).click();
  expect((await sent).postDataJSON()).toEqual({ libraries: ['kids', 'shows'], maxRating: 12, downloads: false, maxHeight: 1080, maxStreams: 2, ifLibraries: null });
  await expect(toast(page, 'Changes saved')).toBeVisible();
  await expect(unsaved(page)).toHaveCount(0);

  await page.getByRole('navigation', { name: 'views' }).getByRole('link', { name: 'people' }).click();
  await expect(row(page, 'Ben').getByRole('gridcell').nth(2)).toHaveText('2 libraries · up to 12 · no downloads · High (1080p) · 2 streams');
});

test('P.C3 an admin has no limits: the five fields are off under a banner', async ({ page }) => {
  await page.goto(`${at('p-3', '%3Ftab%3Drights')}${all}`);
  // A banner reads its state's name before the sentence.
  await expect(page.getByText('An admin has no limits. Make this account a user to set some.')).toBeVisible();
  for (const label of ['Rating cap', 'Downloads', 'Highest quality', 'Streams at once']) await expect(field(page, label)).toBeDisabled();
  await expect(page.getByRole('group', { name: 'Libraries' }).getByRole('button').first()).toBeDisabled();
  await save(page).click();
  await expect(toast(page, 'No changes to save')).toBeVisible();
});

test('P.C3 libraries are not shown while the catalog has one, or none yet', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'cleo', 'Cleo');
  for (const some of ['one', 'empty']) {
    await page.goto(`${at(id, '%3Ftab%3Drights')}&libraries=${some}`);
    await expect(field(page, 'Rating cap')).toBeVisible();
    await expect(librariesField(page)).toHaveCount(0);
  }
});

const librariesField = (page: Page) => page.getByRole('group', { name: 'Libraries' });
// What the field says is chosen, and opens it.
const librariesTrigger = (page: Page) => librariesField(page).getByRole('button').first();
const choose = async (page: Page, ...names: string[]) => {
  await librariesTrigger(page).click();
  for (const name of names) await librariesField(page).getByRole('checkbox', { name, exact: true }).click();
  await page.keyboard.press('Escape');
};
// The line of the ids the catalog does not name.
const notInCatalog = (page: Page) => page.locator('.ppl-unknown');
// The catalog's answer changes under an open page.
const catalogNow = (page: Page, mode: string) => page.evaluate((m) => void (document.cookie = `mock-libraries=${m}; path=/; SameSite=Lax`), mode);
const librariesOfAccount = async (request: APIRequestContext, mock: string, id: string) =>
  ((await (await request.get(`${mock}/api/portal/people`)).json()).people.find((p: { id: string }) => p.id === id) as { libraries: string[] | null }).libraries;
// An account that holds ids as the catalog had them: with more, attic too.
const holding = async (request: APIRequestContext, mock: string, username: string, displayName: string, libraries: string[]) => {
  const id = await add(request, mock, username, displayName);
  expect((await request.patch(`${mock}/api/portal/people/${id}`, { data: { libraries }, headers: { cookie: 'mock-libraries=more' } })).ok()).toBe(true);
  return id;
};

test('P.C5 libraries are offered: chosen and saved, said in the list, and none chosen is every library', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada');
  await page.goto(at(id, '%3Ftab%3Drights'));
  await expect(librariesTrigger(page)).toContainText('every library');
  const sent = patches(page);
  await choose(page, 'Kids');
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  await expect(unsaved(page)).toHaveCount(0);
  expect(sent).toEqual([{ libraries: ['kids'], ifLibraries: null }]);
  await views(page).click();
  await expect(row(page, 'Ada').getByRole('gridcell').nth(2)).toHaveText('1 library');

  await openRow(page, 'Ada');
  await tab(page, 'rights').click();
  sent.length = 0;
  await choose(page, 'Kids');
  await expect(librariesTrigger(page)).toContainText('every library');
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  // Every library is no list at all, never an empty one.
  await expect.poll(() => sent).toEqual([{ libraries: null, ifLibraries: ['kids'] }]);
  // The first save's toast may still stand: the account is read until this one
  // is answered.
  await expect.poll(() => librariesOfAccount(request, mock, id)).toBeNull();
});

test('P.C5 a list an account holds is shown and can be taken off with one library, or none yet', async ({ page, request, mock }) => {
  for (const [some, username, unknown] of [
    ['one', 'ben', false],
    ['empty', 'cleo', true],
  ] as const) {
    const id = await holding(request, mock, username, username, ['movies']);
    await page.goto(`${at(id, '%3Ftab%3Drights')}&libraries=${some}`);
    await expect(librariesTrigger(page)).toContainText(unknown ? 'movies' : 'Movies');
    await expect(notInCatalog(page)).toHaveCount(unknown ? 1 : 0);
    const sent = patches(page);
    await choose(page, unknown ? 'movies' : 'Movies');
    // The field stays where it was while the change is not saved.
    await expect(librariesTrigger(page)).toContainText('every library');
    await save(page).click();
    await expect(toast(page, 'Changes saved')).toBeVisible();
    await expect.poll(() => sent).toEqual([{ libraries: null, ifLibraries: ['movies'] }]);
    await expect.poll(() => librariesOfAccount(request, mock, id)).toBeNull();
  }
});

test('P.C5 an id the catalog no longer names is shown, kept by a save, and can be taken out and put back', async ({ page, request, mock }) => {
  const id = await holding(request, mock, 'dora', 'Dora', ['attic', 'kids']);
  await page.goto(at(id, '%3Ftab%3Drights'));
  await expect(notInCatalog(page)).toHaveText(/not in the catalog\s*attic/);
  await expect(librariesTrigger(page)).toContainText('2 chosen');
  await expect(unsaved(page)).toHaveCount(0);

  const sent = patches(page);
  // A change of something else does not name the libraries.
  await field(page, 'Rating cap').fill('12');
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  expect(await librariesOfAccount(request, mock, id)).toEqual(['attic', 'kids']);
  // A change of the libraries carries it along.
  await choose(page, 'Shows');
  await save(page).click();
  await expect(unsaved(page)).toHaveCount(0);
  await expect.poll(() => sent).toEqual([{ maxRating: 12 }, { libraries: ['attic', 'kids', 'shows'], ifLibraries: ['attic', 'kids'] }]);
  await expect.poll(() => librariesOfAccount(request, mock, id)).toEqual(['attic', 'kids', 'shows']);

  // Taken out, it is still offered until that is saved.
  await choose(page, 'attic');
  await expect(notInCatalog(page)).toHaveCount(0);
  await expect(unsaved(page)).toBeVisible();
  await choose(page, 'attic');
  await expect(notInCatalog(page)).toHaveCount(1);
  await expect(unsaved(page)).toHaveCount(0);

  await page.setViewportSize({ width: 390, height: 844 });
  await noSidewaysScroll(page);
});

test('P.C5 a catalog that does not answer: the field is off, the rest saves, the libraries stay and nothing reads as saved', async ({ page, request, mock }) => {
  const id = await holding(request, mock, 'eli', 'Eli', ['kids']);
  await page.goto(at(id, '%3Ftab%3Drights'));
  await choose(page, 'Shows');
  await field(page, 'Rating cap').fill('12');

  // It stops answering while the page still has its list: nothing is written,
  // and the page reads what stands.
  await catalogNow(page, 'none');
  const sent = patches(page);
  await save(page).click();
  await expect(page.getByRole('tabpanel').getByRole('alert')).toContainText('The catalog did not say which libraries it has, so nothing was changed.');
  await expect(librariesTrigger(page)).toBeDisabled();
  await expect(librariesField(page).getByRole('status')).toContainText('not saved: the catalog did not answer');
  expect(await librariesOfAccount(request, mock, id)).toEqual(['kids']);

  // Sent again, the rest is saved; the libraries stay typed and not saved.
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  await expect(unsaved(page)).toBeVisible();
  await expect(librariesField(page).getByRole('status')).toContainText('not saved: the catalog did not answer');
  await expect(librariesTrigger(page)).toContainText('2 chosen');
  expect(sent).toEqual([{ libraries: ['kids', 'shows'], maxRating: 12, ifLibraries: ['kids'] }, { maxRating: 12 }]);
  expect(await librariesOfAccount(request, mock, id)).toEqual(['kids']);

  // Alone they are sent, and portal-api says why they were not kept.
  sent.length = 0;
  await save(page).click();
  await expect(page.getByRole('tabpanel').getByRole('alert')).toContainText('nothing was changed');
  await expect(unsaved(page)).toBeVisible();
  expect(sent).toEqual([{ libraries: ['kids', 'shows'], ifLibraries: ['kids'] }]);

  // try again, while it still does not answer and once it does.
  const ask = librariesField(page).getByRole('button', { name: 'try again', exact: true });
  await ask.click();
  await expect(ask).toBeFocused();
  await catalogNow(page, '');
  await ask.click();
  await expect(librariesTrigger(page)).toBeEnabled();
  await expect(librariesTrigger(page)).toBeFocused();
  await expect(librariesField(page).getByRole('status')).toHaveCount(0);
  sent.length = 0;
  await save(page).click();
  await expect(unsaved(page)).toHaveCount(0);
  await expect.poll(() => sent).toEqual([{ libraries: ['kids', 'shows'], ifLibraries: ['kids'] }]);
});

// A second admin, from somewhere else.
const elsewhere = async (request: APIRequestContext, mock: string, id: string, data: Record<string, unknown>) =>
  expect((await request.patch(`${mock}/api/portal/people/${id}`, { data })).ok()).toBe(true);
const refusedSave = (page: Page) => page.getByRole('tabpanel').getByRole('alert');

test('P.C5 a page older than another admin’s narrowing writes nothing, and lets what was typed go', async ({ page, request, mock }) => {
  const id = await holding(request, mock, 'hal', 'Hal', ['kids', 'movies', 'shows']);
  await page.goto(at(id, '%3Ftab%3Drights'));
  await expect(librariesTrigger(page)).toContainText('3 chosen');
  await elsewhere(request, mock, id, { libraries: ['kids'] });

  // The older page takes Shows off alone: sent, that would give Movies back.
  await choose(page, 'Shows');
  const sent = patches(page);
  await save(page).click();
  await expect(refusedSave(page)).toContainText('The libraries of Hal have changed. Nothing was saved.');
  expect(sent).toEqual([{ libraries: ['kids', 'movies'], ifLibraries: ['kids', 'movies', 'shows'] }]);
  await expect(librariesTrigger(page)).toContainText('Kids');
  await expect(unsaved(page)).toHaveCount(0);

  sent.length = 0;
  await save(page).click();
  await expect(toast(page, 'No changes to save')).toBeVisible();
  expect(sent).toEqual([]);
  expect(await librariesOfAccount(request, mock, id)).toEqual(['kids']);
});

test('P.C5 after a save refused for something else, libraries typed over an older list are not sent over what stands', async ({ page, request, mock }) => {
  const id = await holding(request, mock, 'ida', 'Ida', ['kids', 'movies', 'shows']);
  await page.goto(at(id, '%3Ftab%3Drights'));
  await choose(page, 'Shows');
  await field(page, 'Rating cap').fill('12');
  await elsewhere(request, mock, id, { libraries: ['kids'] });
  // The catalog stops answering, which is said before anything is compared.
  await catalogNow(page, 'none');
  await save(page).click();
  await expect(refusedSave(page)).toContainText('The catalog did not say which libraries it has');
  // The one library that stands, under its id while the catalog is silent.
  await expect(librariesTrigger(page)).toContainText('kids');
  await expect(field(page, 'Rating cap')).toHaveValue('12');

  await catalogNow(page, '');
  const sent = patches(page);
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  expect(sent).toEqual([{ maxRating: 12 }]);
  expect(await librariesOfAccount(request, mock, id)).toEqual(['kids']);
});

test('P.C5 libraries held back by a silent catalog are let go once the list has changed', async ({ page, request, mock }) => {
  const id = await holding(request, mock, 'jan', 'Jan', ['kids', 'movies', 'shows']);
  await page.goto(at(id, '%3Ftab%3Drights'));
  await choose(page, 'Shows');
  await field(page, 'Rating cap').fill('12');
  await catalogNow(page, 'none');
  await save(page).click();
  await expect(librariesField(page).getByRole('status')).toContainText('not saved: the catalog did not answer');
  await elsewhere(request, mock, id, { libraries: ['kids'] });

  // The rest is saved, and the answer shows the narrowed list.
  const sent = patches(page);
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  expect(sent).toEqual([{ maxRating: 12 }]);
  await expect(librariesTrigger(page)).toContainText('kids');
  await expect(librariesField(page).getByRole('status')).not.toContainText('not saved');
  await expect(unsaved(page)).toHaveCount(0);
  expect(await librariesOfAccount(request, mock, id)).toEqual(['kids']);
});

test('P.C5 every library, chosen before the catalog went silent, is saved and never said to be not saved', async ({ page, request, mock }) => {
  const id = await holding(request, mock, 'kim', 'Kim', ['kids']);
  await page.goto(at(id, '%3Ftab%3Drights'));
  await choose(page, 'Kids');
  await field(page, 'Rating cap').fill('12');
  // The page reads the people anew, and the catalog no longer answers.
  await catalogNow(page, 'none');
  await button(page, 'new invite link').click();
  await page.getByRole('dialog').getByRole('button', { name: 'make link', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'done', exact: true }).click();
  await expect(librariesTrigger(page)).toBeDisabled();
  await expect(librariesTrigger(page)).toContainText('every library');
  await expect(librariesField(page).getByRole('status')).toContainText('the catalog did not answer');
  await expect(librariesField(page).getByRole('status')).not.toContainText('not saved');

  const sent = patches(page);
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  expect(sent).toEqual([{ libraries: null, maxRating: 12, ifLibraries: ['kids'] }]);
  await expect(unsaved(page)).toHaveCount(0);
  expect(await librariesOfAccount(request, mock, id)).toBeNull();
});

test('P.C5 the field Libraries has its label above it like its neighbours, and takes their width', async ({ page, request, mock }) => {
  const id = await holding(request, mock, 'lea', 'Lea', ['kids', 'shows']);
  await page.goto(at(id, '%3Ftab%3Drights'));
  for (const [width, height, layout] of [
    [1280, 900, 'wide'],
    [390, 844, 'narrow'],
  ] as const) {
    await page.setViewportSize({ width, height });
    // The console's layout follows the window a render later: until then the
    // views still stand beside the content, as in the wider window.
    await expect(page.locator('.nc-applayout')).toHaveClass(new RegExp(`\\bnc-applayout--${layout}\\b`));
    const label = librariesField(page).locator('.nc-field__label');
    await expect(label).toHaveText('Libraries');
    // All of them in one step of the page, so that they are of one layout. The
    // neighbour is the box around the input, not the input inside its padding.
    const parts = [label, librariesTrigger(page), field(page, 'Rating cap').locator('xpath=..'), librariesTrigger(page).locator('.nc-multiselect__label')];
    const [above, trigger, neighbour, within] = await page.evaluate(
      (elements) => elements.map((element) => element!.getBoundingClientRect().toJSON() as DOMRect),
      await Promise.all(parts.map((part) => part.elementHandle())),
    );
    expect(above.y + above.height).toBeLessThanOrEqual(trigger.y);
    expect(Math.abs(trigger.x - neighbour.x)).toBeLessThanOrEqual(1);
    expect(Math.abs(trigger.width - neighbour.width)).toBeLessThanOrEqual(1);
    // The trigger keeps the label for a screen reader, and shows it once only.
    await expect(librariesTrigger(page)).toHaveAccessibleName(/libraries.*2 chosen/i);
    expect(within.width).toBeLessThanOrEqual(1);
    await noSidewaysScroll(page);
  }
});

test('P.C5 a catalog that does not answer from the start: every account’s libraries read as held, and the account tab saves', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'fay', 'Fay');
  await page.goto(`${at(id, '%3Ftab%3Drights')}&libraries=none`);
  await expect(librariesTrigger(page)).toContainText('every library');
  await expect(librariesTrigger(page)).toBeDisabled();
  await expect(librariesField(page).getByRole('status')).toHaveText(/the catalog did not answer$/);
  await expect(librariesField(page).getByRole('status')).not.toContainText('not saved');
  await expect(notInCatalog(page)).toHaveCount(0);
  await tab(page, 'account').click();
  await field(page, 'Name').fill('Fay Nine');
  await save(page).click();
  await expect(h1(page)).toHaveText('Fay Nine');
  await page.setViewportSize({ width: 390, height: 844 });
  await tab(page, 'rights').click();
  await noSidewaysScroll(page);
});

test('P.C5 libraries typed for a person who was made an admin meanwhile are not written', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'gil', 'Gil');
  await page.goto(at(id, '%3Ftab%3Drights'));
  await choose(page, 'Kids');
  expect((await request.patch(`${mock}/api/portal/people/${id}`, { data: { role: 'admin' } })).ok()).toBe(true);
  await save(page).click();
  await expect(page.getByRole('tabpanel').getByRole('alert')).toContainText('An admin has no limits: a limit is for a user.');
  await expect(librariesTrigger(page)).toBeDisabled();
  await expect(librariesTrigger(page)).toContainText('every library');
  await expect(unsaved(page)).toHaveCount(0);
  expect(await librariesOfAccount(request, mock, id)).toBeNull();
});

test('P.C3 a change that stopped part way shows what stands now and is sent again', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'dora', 'Dora', { maxRating: 12 });
  await page.goto(`${at(id)}&change=stops`);
  await expect(h1(page)).toHaveText('Dora');
  await field(page, 'Role').selectOption('admin');
  const sent: unknown[] = [];
  page.on('request', (r) => r.method() === 'PATCH' && sent.push(r.postDataJSON()));

  await save(page).click();
  await expect(page.getByRole('tabpanel').getByRole('alert')).toContainText('The change did not finish: Dora is an admin with limits now. Send the change again.');
  // What stands now is what the page shows: the role was granted.
  await expect(page.locator('.ppl-head__facts')).toContainText('admin');
  // What was typed stays, and is still to be sent.
  await expect(field(page, 'Role')).toHaveValue('admin');
  await expect(unsaved(page)).toBeVisible();

  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  await expect(page.getByRole('tabpanel').getByRole('alert')).toHaveCount(0);
  await expect(unsaved(page)).toHaveCount(0);
  expect(sent).toEqual([{ role: 'admin', maxRating: null, ifRole: 'user' }, { maxRating: null, ifRole: 'admin' }]);
});

// An admin who still holds what limited them: a promotion that stopped part
// way, which grants the role and takes none of the limits.
async function stoppedPromotion(request: APIRequestContext, mock: string, username: string, displayName: string, rights: Record<string, unknown>) {
  const id = await add(request, mock, username, displayName, rights);
  const none = { maxRating: null, libraries: null, downloads: true, maxHeight: null, maxStreams: null };
  const res = await request.patch(`${mock}/api/portal/people/${id}`, { data: { role: 'admin', ...none }, headers: { cookie: 'mock-change=stops' } });
  expect(res.status()).toBe(502);
  return id;
}

test('P.C3 an admin who still holds a limit: the list and the rights tab say what the account holds, and save clears it', async ({ page, request, mock }) => {
  await stoppedPromotion(request, mock, 'dora', 'Dora', { maxRating: 12, maxHeight: 720 });
  await page.goto(console_);
  await expect(row(page, 'Dora').getByRole('gridcell').nth(2)).toHaveText('up to 12 · Medium (720p)');
  await openRow(page, 'Dora');
  await tab(page, 'rights').click();
  await expect(field(page, 'Rating cap')).toHaveValue('12');
  await expect(field(page, 'Rating cap')).toBeDisabled();
  await expect(field(page, 'Highest quality')).toHaveValue('720');
  await expect(unsaved(page)).toHaveCount(0);
  const sent = patches(page);
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  await expect(field(page, 'Rating cap')).toHaveValue('');
  await expect(field(page, 'Highest quality')).toHaveValue('');
  expect(sent).toEqual([{ maxRating: null, maxHeight: null, ifRole: 'admin' }]);
  await views(page).click();
  await expect(row(page, 'Dora').getByRole('gridcell').nth(2)).toHaveText('none');
});

test('P.C3 save on the account tab clears an admin’s limit too; a demotion keeps it, and a limit that is not offered is left alone', async ({ page, request, mock }) => {
  const dora = await stoppedPromotion(request, mock, 'dora', 'Dora', { maxRating: 12, downloads: false });
  const eli = await stoppedPromotion(request, mock, 'eli', 'Eli', { maxRating: 6 });
  const fay = await stoppedPromotion(request, mock, 'fay', 'Fay', { downloads: false });
  const sent = patches(page);

  await page.goto(at(dora));
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  expect(sent).toEqual([{ maxRating: null, downloads: true, ifRole: 'admin' }]);

  sent.length = 0;
  await page.goto(at(eli));
  await field(page, 'Role').selectOption('user');
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  expect(sent).toEqual([{ role: 'user', ifRole: 'admin' }]);
  await tab(page, 'rights').click();
  await expect(field(page, 'Rating cap')).toHaveValue('6');

  // Nothing of Fay's is shown, so there is nothing to clear.
  sent.length = 0;
  await page.goto(at(fay));
  await save(page).click();
  await expect(toast(page, 'No changes to save')).toBeVisible();
  expect(sent).toEqual([]);
});

test('P.C3 switch off asks first, switch on runs at once', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'emil', 'Emil');
  await page.goto(at(id));
  await button(page, 'switch off').click();
  const question = dialog(page);
  await expect(question.getByRole('heading')).toHaveText('switch Emil off?', { useInnerText: true });
  await expect(question.getByRole('listitem')).toHaveText([
    'They cannot sign in any more; where they are signed in, the apps stop within five minutes.',
    'Their account, history and lists stay: switch them on again any time.',
    'Their open invite link stops working.',
  ]);
  await question.getByRole('button', { name: 'cancel' }).click();
  await expect(dialog(page)).toHaveCount(0);
  await expect(page.locator('.ppl-head__facts')).toContainText('enabled');

  await button(page, 'switch off').click();
  await dialog(page).getByRole('button', { name: 'switch off' }).click();
  await expect(toast(page, 'Emil switched off')).toBeVisible();
  await expect(page.locator('.ppl-head__facts')).toContainText('disabled');
  await expect(button(page, 'new invite link').first()).toBeDisabled();
  await expect(button(page, 'new invite link').first()).toHaveAccessibleDescription('disabled');

  await button(page, 'switch on').click();
  await expect(toast(page, 'Emil switched on')).toBeVisible();
  await expect(dialog(page)).toHaveCount(0);
  await expect(page.locator('.ppl-head__facts')).toContainText('enabled');
});

test('P.C3 new invite link asks first and shows the link, from the actions and from the security tab', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'fina', 'Fina');
  await page.goto(at(id, '%3Ftab%3Dsecurity'));
  await expect(page.getByRole('heading', { level: 2, name: 'password' })).toBeVisible();
  await expect(page.getByRole('region', { name: 'password', exact: true })).toContainText('not set');
  for (const from of [page.locator('.ppl-head__actions'), page.getByRole('tabpanel')]) {
    await from.getByRole('button', { name: 'new invite link' }).click();
    await expect(dialog(page).getByRole('heading')).toHaveText('new invite link for Fina?');
    await dialog(page).getByRole('button', { name: 'make link' }).click();
    await expect(dialog(page).getByRole('heading')).toHaveText('invite link for Fina');
    await expect(dialog(page).getByRole('textbox')).toHaveValue(/\/portal\/invite\//);
    expect(await dialog(page).evaluate((d) => d.contains(document.activeElement))).toBe(true);
    await dialog(page).getByRole('button', { name: 'done' }).click();
    await expect(dialog(page)).toHaveCount(0);
  }
});

test('P.C3 delete asks first, and leads back to the list', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'gus', 'Gus');
  await page.goto(at(id));
  await button(page, 'delete').click();
  await expect(dialog(page).getByRole('heading')).toHaveText('delete Gus?');
  await expect(dialog(page).getByRole('listitem').first()).toHaveText('The account gus goes: they cannot sign in any more.');
  await dialog(page).getByRole('button', { name: 'delete' }).click();
  await expect(toast(page, 'Gus deleted')).toBeVisible();
  await expect(h1(page)).toHaveText('people');
  await expect(h1(page)).toBeFocused();
  await expect(row(page, 'Gus')).toHaveCount(0);
  await expect(row(page, 'Leo')).toHaveCount(1);
});

// The reasons beside the actions that are off, as name and value, and no other.
async function offBecause(page: Page, ...facts: [string, string][]) {
  const off = page.locator('.ppl-head .ppl-off');
  await expect(off.getByRole('term')).toHaveText(facts.map(([name]) => name));
  await expect(off.getByRole('definition')).toHaveText(facts.map(([, value]) => value));
  for (const [name, value] of facts) {
    await expect(page.locator('.ppl-head__actions').getByRole('button', { name, exact: true })).toBeDisabled();
    await expect(page.locator('.ppl-head__actions').getByRole('button', { name, exact: true })).toHaveAccessibleDescription(value);
  }
}

// The new invite link of the security tab has its reason beside it, not the
// one at the top.
async function securityInviteOff(page: Page, reason: string) {
  await tab(page, 'security').click();
  const password = page.getByRole('region', { name: 'password', exact: true });
  const link = password.getByRole('button', { name: 'new invite link' });
  await expect(link).toBeDisabled();
  await expect(link).toHaveAccessibleDescription(reason);
  await expect(password.locator('.ppl-off').getByRole('term')).toHaveText(['new invite link']);
  await expect(password.locator('.ppl-off').getByRole('definition')).toHaveText([reason]);
  const described = (await link.getAttribute('aria-describedby'))!;
  expect(await password.locator(`[id="${described}"]`).count(), 'the reason is the one beside it').toBe(1);
}

const OWN = 'own account';
const IDP = 'administers the identity provider';

test('#116 one’s own page: the three actions are off, each with “own account”', async ({ page }) => {
  await page.goto(at('user-harness'));
  await expect(h1(page)).toHaveText('Anna');
  await offBecause(page, ['new invite link', OWN], ['switch off', OWN], ['delete', OWN]);
  await expect(field(page, 'Role')).toBeDisabled();
  await expect(field(page, 'Role')).toHaveAccessibleDescription(OWN);
  await expect(field(page, 'Name')).toBeEnabled();
  await securityInviteOff(page, OWN);
});

// Everyone but lukas a user: the list the page reads then has one admin, who
// is not the one signed in.
test('#116 the last admin’s switch off and delete are off with “last admin”, and a link can be sent', async ({ page, request, mock }) => {
  const doc = await (await request.get(`${mock}/api/portal/people`)).json();
  const lukas: string = doc.people.find((p: { username: string }) => p.username === 'lukas').id;
  await page.route(
    '**/api/portal/people',
    outlasting(async (route) => {
      const response = await route.fetch();
      const list = await response.json();
      const people = list.people.map((p: { id: string }) => ({ ...p, role: p.id === lukas ? 'admin' : 'user' }));
      await route.fulfill({ response, json: { ...list, people } });
    }),
  );
  await page.goto(at(lukas));
  await expect(h1(page)).toHaveText('Lukas');
  await offBecause(page, ['switch off', 'last admin'], ['delete', 'last admin']);
  await expect(button(page, 'new invite link')).toBeEnabled();
});

// The longest reason, on a phone and with the text twice as large.
for (const width of [390, 1280]) {
  for (const text of ['100%', '200%']) {
    test(`#116 the longest reason fits at ${width}px, text at ${text}`, async ({ page }) => {
      await page.setViewportSize({ width, height: 844 });
      await page.goto(at('user-owner', '%3Ftab%3Dsecurity'));
      await expect(page.getByRole('region', { name: 'password', exact: true }).locator('.ppl-off')).toBeVisible();
      await page.addStyleTag({ content: `html { font-size: ${text}; }` });
      const reasons = page.locator('.ppl-off').getByText(IDP, { exact: true });
      await expect(reasons).not.toHaveCount(0);
      for (const reason of await reasons.all()) {
        const box = (await reason.boundingBox())!;
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(width);
        expect(await reason.evaluate((e) => e.parentElement!.scrollWidth <= e.parentElement!.clientWidth + 1)).toBe(true);
      }
      await noSidewaysScroll(page);
    });
  }
}

test('P.C3 an account of the identity provider’s is shown and not changed, under a banner', async ({ page }) => {
  await page.goto(at('user-owner'));
  const banner = 'This account administers the identity provider itself. Change it in the identity provider\'s admin console.';
  await expect(page.getByText(banner)).toBeVisible();
  await offBecause(page, ['new invite link', IDP], ['switch off', IDP], ['delete', IDP]);
  for (const name of ['new invite link', 'switch off', 'delete']) await expect(button(page, name)).toBeDisabled();
  for (const label of ['Name', 'Username', 'Role']) await expect(field(page, label)).toBeDisabled();
});

test('P.C3 an account that is gone: this person isn’t here anymore, and back', async ({ page }) => {
  await page.goto(at('nobody-here'));
  await expect(page.getByRole('heading', { name: "this person isn't here anymore" })).toBeVisible();
  await button(page, 'back').click();
  await expect(h1(page)).toHaveText('people');
});

test('P.C3 an outside identity provider: no table, where people live and the claims to map', async ({ page }) => {
  await page.goto(`${console_}&people=external${all}`);
  await expect(page.getByText('People sign in with your identity provider. Add them, change them and give them their roles there.', { exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'open identity provider' })).toHaveAttribute('href', 'https://sso.example.org/admin/household/console/');
  await expect(page.locator('.ppl-claims li')).toHaveText([
    'libraries, a list of library ids',
    'max_rating, an age',
    'downloads, false to switch them off',
    'max_height, 480, 720, 1080 or 2160',
    'max_streams, a whole number',
  ]);
  await expect(grid(page)).toHaveCount(0);
  await expect(button(page, 'add person')).toHaveCount(0);
  // There is no person's page there.
  await page.goto(`${at('p-4')}&people=external`);
  await expect(h1(page)).toHaveText('people');
});

test('P.C3 a people client without its secret: no table, portal-api’s sentence', async ({ page }) => {
  await page.goto(`${console_}&people=unavailable`);
  await expect(page.getByText(/it needs Secret zaentrum-people/)).toBeVisible();
  await expect(grid(page)).toHaveCount(0);
  await expect(button(page, 'add person')).toHaveCount(0);
});

test('P.C3 loading: nothing for 0.4 seconds, then grey blocks; couldn’t load: why, try again, the status', async ({ page }) => {
  let answer: () => void = () => {};
  const held = new Promise<void>((resolve) => (answer = resolve));
  let fails = true;
  await page.route('**/api/portal/people', async (route) => {
    await held;
    if (!fails) return route.fallback();
    return route.fulfill({ status: 500, body: 'something' });
  });
  // The clock stands still, and goes on only as far as it is told to: on a busy
  // machine the page takes longer than the quiet time to be looked at.
  await page.clock.install({ time: 0 });
  await page.clock.pauseAt(1000);
  await page.goto(console_);
  await expect(h1(page)).toHaveText('people');
  await page.clock.runFor(300);
  await expect(page.locator('.ppl-loading__blocks')).toHaveCount(0);
  await page.clock.runFor(200);
  await expect(page.locator('.ppl-loading__blocks')).toBeVisible();
  await expect(page.getByRole('status').filter({ hasText: 'Loading the people' })).toHaveCount(1);

  answer();
  await expect(page.getByRole('heading', { name: "couldn't load the people" })).toBeVisible();
  await expect(page.getByText('The server ran into a problem.', { exact: true })).toBeVisible();
  await button(page, 'details').click();
  await expect(page.getByText('HTTP 500 Internal Server Error', { exact: true })).toBeVisible();
  fails = false;
  await button(page, 'try again').click();
  await expect(row(page, 'Leo')).toHaveCount(1);
});

test('P.C3 on a phone each person is a card with the same facts, which opens their page', async ({ page }) => {
  for (const width of [390, 320]) {
    await page.setViewportSize({ width, height: 844 });
    await page.goto(`${console_}${all}`);
    const card = page.getByRole('list', { name: 'people' }).getByRole('listitem').filter({ has: page.getByRole('link', { name: 'Mia', exact: true }) });
    await expect(card.locator('dt')).toHaveText(['username', 'role', 'limits', 'status', 'invite']);
    await expect(card.locator('dd').nth(2)).toHaveText('2 libraries · up to 12 · no downloads · High (1080p) · 2 streams');
    await expect(grid(page)).toHaveCount(0);
    await noSidewaysScroll(page);
    // A press anywhere on the card opens the page.
    await card.click({ position: { x: 20, y: 80 } });
    await expect(h1(page)).toHaveText('Mia');
    for (const name of ['account', 'rights', 'security']) {
      await tab(page, name).click();
      await noSidewaysScroll(page);
    }
  }
});

const nameOf = (page: Page) => field(page, 'Name');
const panelAlert = (page: Page) => page.getByRole('tabpanel').getByRole('alert');
const views = (page: Page) => page.getByRole('navigation', { name: 'views' }).getByRole('link', { name: 'people' });
const openRow = (page: Page, name: string) => row(page, name).click();
const go = (page: Page, by: number) => page.evaluate((n) => (window as unknown as { harnessGo: (by: number) => void }).harnessGo(n), by);

// Every PATCH of a person, and what was sent.
function patches(page: Page) {
  const sent: unknown[] = [];
  page.on('request', (r) => r.method() === 'PATCH' && sent.push(r.postDataJSON()));
  return sent;
}

// Holds every PATCH until release() is called, then lets it through, or
// refuses it with the sentence given.
async function hold(page: Page, refusal?: string) {
  let release: () => void = () => {};
  const held = new Promise<void>((r) => (release = r));
  await page.route('**/api/portal/people/*', async (route) => {
    if (route.request().method() !== 'PATCH') return route.fallback();
    await held;
    if (refusal) return route.fulfill({ status: 409, contentType: 'text/plain', body: refusal });
    return route.fallback();
  });
  return () => release();
}

test('P.C3 a field touched and put back is not sent, and does not undo what another admin changed', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada');
  await page.goto(at(id));
  await field(page, 'Role').selectOption('admin');
  await field(page, 'Role').selectOption('user');
  await nameOf(page).fill('Adax');
  await nameOf(page).fill('Ada');
  await tab(page, 'rights').click();
  await field(page, 'Rating cap').fill('6');
  await field(page, 'Rating cap').fill('');
  await expect(unsaved(page)).toHaveCount(0);
  await tab(page, 'account').click();

  await request.patch(`${mock}/api/portal/people/${id}`, { data: { role: 'admin', displayName: 'Ada Other' } });
  // Anything that reads the list again: a new invite link does.
  await button(page, 'new invite link').click();
  await dialog(page).getByRole('button', { name: 'make link' }).click();
  await dialog(page).getByRole('button', { name: 'done' }).click();
  await expect(h1(page)).toHaveText('Ada Other');
  await expect(nameOf(page)).toHaveValue('Ada Other');
  await expect(field(page, 'Role')).toHaveValue('admin');
  await expect(unsaved(page)).toHaveCount(0);
  const sent = patches(page);
  await save(page).click();
  await expect(toast(page, 'No changes to save')).toBeVisible();
  expect(sent).toEqual([]);
});

test('P.C3 what is typed while a save runs is kept', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada');
  await page.goto(at(id));
  let release = await hold(page);
  await nameOf(page).fill('Ada King');
  await save(page).click();
  await nameOf(page).fill('Ada Lovelace');
  release();
  await expect(h1(page)).toHaveText('Ada King');
  await expect(toast(page, 'Changes saved')).toBeVisible();
  await expect(nameOf(page)).toHaveValue('Ada Lovelace');
  await expect(unsaved(page)).toBeVisible();

  // Typed back to what was there before the save: that is a change now.
  await page.unroute('**/api/portal/people/*');
  release = await hold(page);
  await nameOf(page).fill('Ada Byron');
  await save(page).click();
  await nameOf(page).fill('Ada King');
  release();
  await expect(h1(page)).toHaveText('Ada Byron');
  await expect(nameOf(page)).toHaveValue('Ada King');
  await expect(unsaved(page)).toBeVisible();

  await page.unroute('**/api/portal/people/*');
  release = await hold(page);
  await tab(page, 'rights').click();
  await field(page, 'Rating cap').fill('6');
  await save(page).click();
  await field(page, 'Rating cap').fill('12');
  const done = page.waitForResponse((r) => r.request().method() === 'PATCH');
  release();
  await done;
  await expect(field(page, 'Rating cap')).toHaveValue('12');
  await expect(unsaved(page)).toBeVisible();
});

test('P.C3 a save under way and a refusal are still there after a look at another tab', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada');
  for (const [form, other, type] of [
    ['account', 'rights', () => nameOf(page).fill('Ada King')],
    ['rights', 'account', () => field(page, 'Rating cap').fill('6')],
  ] as const) {
    await page.goto(at(id, form === 'rights' ? '%3Ftab%3Drights' : ''));
    const release = await hold(page, 'Refused for the test.');
    const sent = patches(page);
    await type();
    await save(page).click();
    await tab(page, other).click();
    await tab(page, form).click();
    // Still under way: pressing again sends nothing. A busy button has no
    // name, so it is found by what it is.
    await expect(page.getByRole('tabpanel').locator('button[type="submit"]'), form).toBeDisabled();
    await tab(page, other).click();
    release();
    await page.waitForLoadState('networkidle');
    await tab(page, form).click();
    await expect(panelAlert(page), form).toContainText('Refused for the test.');
    await expect(unsaved(page), form).toBeVisible();
    await tab(page, other).click();
    await tab(page, form).click();
    await expect(panelAlert(page), form).toContainText('Refused for the test.');
    expect(sent, form).toHaveLength(1);
    await page.unroute('**/api/portal/people/*');
  }
});

test('P.C3 what isn’t saved stays through the views and other pages, and a reload asks first', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada');
  await page.goto(at(id));
  await nameOf(page).fill('Ada King');
  await tab(page, 'rights').click();
  await field(page, 'Rating cap').fill('6');

  // The side navigation's view, and the person again.
  await views(page).click();
  await expect(h1(page)).toHaveText('people');
  await openRow(page, 'Ada');
  await expect(nameOf(page)).toHaveValue('Ada King');
  await expect(unsaved(page)).toBeVisible();

  // Another page of the portal, and back.
  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await expect(h1(page)).toHaveText('apps');
  await go(page, -1);
  await expect(nameOf(page)).toHaveValue('Ada King');
  await tab(page, 'rights').click();
  await expect(field(page, 'Rating cap')).toHaveValue('6');

  const asked: string[] = [];
  page.on('dialog', (d) => {
    asked.push(d.type());
    void d.dismiss();
  });
  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await page.evaluate(() => location.reload());
  await expect.poll(() => asked).toEqual(['beforeunload']);

  // With nothing to lose, a reload asks nothing.
  await go(page, -1);
  await button(page, 'cancel').click();
  await tab(page, 'account').click();
  await button(page, 'cancel').click();
  await page.reload();
  expect(asked).toEqual(['beforeunload']);
});

test('P.C3 what was typed over a value that has changed since is not shown again', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada');
  await page.goto(console_);
  await openRow(page, 'Ada');
  await nameOf(page).fill('Ada King');
  await tab(page, 'rights').click();
  await field(page, 'Rating cap').fill('6');

  // Away from the console, which reads the list anew when it comes back.
  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await expect(h1(page)).toHaveText('apps');
  await request.patch(`${mock}/api/portal/people/${id}`, { data: { displayName: 'Ada Other' } });
  await go(page, -1);
  await expect(h1(page)).toHaveText('Ada Other');
  // The name was typed over a value that is gone; the cap's is still there.
  await tab(page, 'account').click();
  await expect(nameOf(page)).toHaveValue('Ada Other');
  await expect(unsaved(page)).toHaveCount(0);
  await tab(page, 'rights').click();
  await expect(field(page, 'Rating cap')).toHaveValue('6');
  await expect(unsaved(page)).toBeVisible();
});

test('P.C3 after a save and after switching off or on, the focus is where it was; a person’s page takes it to their name', async ({ page, request, mock }) => {
  await add(request, mock, 'ada', 'Ada');
  await page.goto(console_);
  await row(page, 'Ada').click();
  await expect(h1(page)).toBeFocused();

  await nameOf(page).fill('Ada King');
  await save(page).focus();
  await page.keyboard.press('Enter');
  await expect(h1(page)).toHaveText('Ada King');
  await expect(save(page)).toBeFocused();

  await button(page, 'switch off').focus();
  await page.keyboard.press('Enter');
  await dialog(page).getByRole('button', { name: 'switch off' }).focus();
  await page.keyboard.press('Enter');
  await expect(dialog(page)).toHaveCount(0);
  await expect(button(page, 'switch on')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(button(page, 'switch off')).toBeFocused();

  await views(page).click();
  await button(page, 'add person').click();
  await dialog(page).getByLabel('Name', { exact: true }).fill('Bo');
  await dialog(page).getByLabel('Username', { exact: true }).fill('bobby');
  await dialog(page).getByRole('button', { name: 'add person' }).click();
  await dialog(page).getByRole('button', { name: 'done' }).click();
  await expect(h1(page)).toBeFocused();
});

test('P.C3 a save with a field that is not taken puts the focus on that field', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada');
  await page.goto(at(id));
  await nameOf(page).fill('');
  await save(page).click();
  await expect(nameOf(page)).toBeFocused();
  await tab(page, 'rights').click();
  await field(page, 'Rating cap').fill('99');
  await save(page).click();
  await expect(field(page, 'Rating cap')).toBeFocused();

  await page.goto(console_);
  await button(page, 'add person').click();
  const inDialog = (label: string) => dialog(page).getByLabel(label, { exact: true });
  const press = () => dialog(page).getByRole('button', { name: 'add person' }).click();
  await press();
  await expect(inDialog('Name')).toBeFocused();
  await inDialog('Name').fill('Bo');
  await press();
  await expect(inDialog('Username')).toBeFocused();
  await inDialog('Username').fill('bobby');
  await inDialog('Rating cap').fill('99');
  await press();
  await expect(inDialog('Rating cap')).toBeFocused();
});

test('P.C3 choosing the role admin empties the rights tab at once, and user brings back what is kept', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'mona', 'Mona', { maxRating: 12, downloads: false, maxStreams: 2 });
  await page.goto(`${at(id, '%3Ftab%3Drights')}${all}`);
  await field(page, 'Rating cap').fill('6');
  await tab(page, 'account').click();
  await field(page, 'Role').selectOption('admin');
  await tab(page, 'rights').click();
  await expect(field(page, 'Rating cap')).toHaveValue('');
  await expect(field(page, 'Downloads')).toBeChecked();
  await expect(field(page, 'Streams at once')).toHaveValue('');
  for (const label of ['Rating cap', 'Downloads', 'Highest quality', 'Streams at once']) await expect(field(page, label), label).toBeDisabled();
  await expect(page.getByRole('tabpanel').getByText('An admin has no limits. Make this account a user to set some.')).toBeVisible();
  await expect(unsaved(page)).toHaveCount(0);

  await tab(page, 'account').click();
  await field(page, 'Role').selectOption('user');
  await tab(page, 'rights').click();
  await expect(field(page, 'Rating cap')).toHaveValue('12');
  await expect(field(page, 'Rating cap')).toBeEnabled();
  await expect(field(page, 'Downloads')).not.toBeChecked();
  await expect(field(page, 'Streams at once')).toHaveValue('2');
  await expect(unsaved(page)).toHaveCount(0);
});

test('P.C3 a dialog closes when another page is opened, by back and forward too', async ({ page, request, mock }) => {
  await add(request, mock, 'ada', 'Ada');
  await page.goto(console_);
  await openRow(page, 'Ada');
  for (const [name, confirm] of [['switch off', ''], ['delete', ''], ['new invite link', ''], ['new invite link', 'make link']]) {
    await button(page, name).click();
    if (confirm) {
      await dialog(page).getByRole('button', { name: confirm }).click();
      await expect(dialog(page).getByRole('textbox')).toBeVisible();
    }
    await expect(dialog(page)).toBeVisible();
    await go(page, -1);
    await expect(h1(page)).toHaveText('people');
    await expect(dialog(page), `${name} ${confirm}`).toHaveCount(0);
    await go(page, 1);
    await expect(h1(page)).toHaveText('Ada');
    await expect(dialog(page), `${name} ${confirm}`).toHaveCount(0);
  }
  await go(page, -1);
  await button(page, 'add person').click();
  await go(page, 1);
  await expect(h1(page)).toHaveText('Ada');
  await expect(dialog(page)).toHaveCount(0);

  // The link of the add flow is shown on the page it leads to, and closes
  // with it.
  await go(page, -1);
  await button(page, 'add person').click();
  await dialog(page).getByLabel('Name', { exact: true }).fill('Bo');
  await dialog(page).getByLabel('Username', { exact: true }).fill('bobby');
  await dialog(page).getByRole('button', { name: 'add person' }).click();
  await expect(dialog(page).getByRole('textbox', { name: 'invite link for Bo' })).toBeVisible();
  await expect(h1(page)).toHaveText('Bo');
  await go(page, -1);
  await expect(dialog(page)).toHaveCount(0);
});

// What runs out of the open dialog: an element over its edge, or one whose own
// words are wider than it.
const sticksOut = (page: Page) =>
  page.evaluate(() => {
    const d = document.querySelector<HTMLElement>('[role="dialog"]')!;
    const box = d.getBoundingClientRect();
    const said = (e: Element) => `${e.tagName}.${e.getAttribute('class')} "${(e.textContent ?? '').slice(0, 24)}"`;
    const found = [d, ...d.querySelectorAll<HTMLElement>('*')]
      .filter((e) => e.tagName !== 'INPUT' && e.clientWidth > 0 && !e.closest('.nc-sr-only'))
      .filter((e) => {
        const b = e.getBoundingClientRect();
        return b.right > box.right + 1 || b.left < box.left - 1 || e.scrollWidth > e.clientWidth + 1;
      })
      .map(said);
    if (box.left < -1 || box.right > window.innerWidth + 1) found.push(`the dialog itself, ${Math.round(box.width)}px`);
    return found;
  });

// Every button of the open dialog can be brought on screen.
async function reachable(page: Page, what: string) {
  for (const b of await dialog(page).getByRole('button').all()) {
    await b.scrollIntoViewIfNeeded();
    await expect.soft(b, `${what}: ${await b.textContent()}`).toBeInViewport({ ratio: 0.9 });
  }
}

test('P.C3 at 320 px and the largest text a dialog’s title and buttons stay inside it', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'maximiliane.longname.example', 'Maximiliane-Antoinette Featherstonehaugh');
  await page.setViewportSize({ width: 320, height: 640 });
  const large = () => page.addStyleTag({ content: 'html { font-size: 200%; }' });
  await page.goto(console_);
  await large();
  await button(page, 'add person').click();
  await dialog(page).getByRole('button', { name: 'add person' }).click();
  expect.soft(await sticksOut(page), 'add person').toEqual([]);
  await reachable(page, 'add person');

  await page.goto(at(id));
  await large();
  for (const [name, confirm] of [['switch off', ''], ['delete', ''], ['new invite link', 'make link']]) {
    await button(page, name).click();
    expect.soft(await sticksOut(page), name).toEqual([]);
    await reachable(page, name);
    if (confirm) {
      await dialog(page).getByRole('button', { name: confirm }).click();
      await expect(dialog(page).getByRole('textbox')).toBeVisible();
      expect.soft(await sticksOut(page), 'the link').toEqual([]);
      await reachable(page, 'the link');
    }
    await page.keyboard.press('Escape');
    await expect(dialog(page)).toHaveCount(0);
  }
});

test('P.C3 at the largest text and right to left nothing runs sideways', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const pages = [
    console_,
    `${console_}&people=external`,
    at('p-4'),
    at('p-4', '%3Ftab%3Drights'),
    at('p-4', '%3Ftab%3Dsecurity'),
    at('p-3', '%3Ftab%3Drights'),
    at('user-harness'),
    at('user-owner'),
  ];
  for (const url of pages) {
    // With every limit: the most there is to fit.
    await page.goto(`${url}${all}`);
    await expect(page.getByRole('main').first()).toBeVisible();
    await page.addStyleTag({ content: 'html { font-size: 200%; }' });
    await noSidewaysScroll(page);
    await page.evaluate(() => (document.documentElement.dir = 'rtl'));
    await noSidewaysScroll(page);
  }
  // The smallest phone: the console's own content. The design system's top bar
  // is the shell's and is a few pixels wide of it here.
  await page.setViewportSize({ width: 320, height: 640 });
  for (const url of pages) {
    await page.goto(`${url}${all}`);
    await expect(h1(page).or(page.getByRole('main').first()).first()).toBeVisible();
    await page.addStyleTag({ content: 'html { font-size: 200%; }' });
    const content = page.locator('.nc-applayout__content');
    await expect(content).toBeVisible();
    // By where each thing ends: a part that scrolls inside itself hides what it
    // holds from the page's own width.
    const out = await content.evaluate((c) =>
      [...c.querySelectorAll<HTMLElement>('*')]
        .filter((e) => {
          const box = e.getBoundingClientRect();
          return box.width > 0 && !e.closest('.nc-sr-only') && (box.right > window.innerWidth + 1 || box.left < -1);
        })
        .slice(0, 6)
        .map((e) => `${e.tagName}.${e.getAttribute('class')} ${Math.round(e.getBoundingClientRect().right)}`),
    );
    expect.soft(out, url).toEqual([]);
  }
});

// ─── answers that come late ─────────────────────────────────────────────────

const home = (page: Page) => page.getByRole('link', { name: 'zaentrum, home' });
// Out to the home page and back, each step once the page before it stands.
const homeAndBack = async (page: Page) => {
  await home(page).click();
  await expect(h1(page)).toHaveText('apps');
  await go(page, -1);
  await expect(h1(page)).not.toHaveText('apps');
};

// Holds the requests of one method to one address until release() is called.
// release waits until the answers are in.
async function holdAt(page: Page, method: string, url: string, change?: (body: Record<string, unknown>) => Record<string, unknown>) {
  let release: () => void = () => {};
  const held = new Promise<void>((r) => (release = r));
  await page.route(url, async (route) => {
    if (route.request().method() !== method) return route.fallback();
    await held;
    if (!change) return route.fallback();
    const response = await route.fetch();
    return route.fulfill({ response, json: change(await response.json()) });
  });
  return async () => {
    const done = page.waitForResponse((r) => r.request().method() === method);
    release();
    await done;
    await page.waitForLoadState('networkidle');
  };
}

async function sendNewPerson(page: Page, name: string, username: string) {
  await button(page, 'add person').click();
  await dialog(page).getByLabel('Name', { exact: true }).fill(name);
  await dialog(page).getByLabel('Username', { exact: true }).fill(username);
  await dialog(page).getByRole('button', { name: 'add person' }).click();
}

test('P.C3 a change that lands after the console was left and opened again shows in the console that is open', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada');
  await page.goto(at(id));
  let release = await holdAt(page, 'PATCH', '**/api/portal/people/*');
  const leaveAndComeBack = async () => {
    await home(page).click();
    await expect(h1(page)).toHaveText('apps');
    await go(page, -1);
  };
  await nameOf(page).fill('Ada King');
  await save(page).click();
  await leaveAndComeBack();
  await expect(h1(page)).toHaveText('Ada');
  await expect(nameOf(page)).toHaveValue('Ada King');
  await release();
  await expect(h1(page)).toHaveText('Ada King');
  await expect(nameOf(page)).toHaveValue('Ada King');
  await expect(unsaved(page)).toHaveCount(0);

  // Switching on, the same.
  await page.unroute('**/api/portal/people/*');
  await button(page, 'switch off').click();
  await dialog(page).getByRole('button', { name: 'switch off' }).click();
  await expect(button(page, 'switch on')).toBeVisible();
  release = await holdAt(page, 'PATCH', '**/api/portal/people/*');
  await button(page, 'switch on').click();
  await leaveAndComeBack();
  await expect(button(page, 'switch on')).toBeVisible();
  await release();
  await expect(button(page, 'switch off')).toBeVisible();

  // And a change that stopped part way: what stands now, and why.
  await page.unroute('**/api/portal/people/*');
  const dora = await add(request, mock, 'dora', 'Dora', { maxRating: 12 });
  await page.goto(`${at(dora)}&change=stops`);
  release = await holdAt(page, 'PATCH', '**/api/portal/people/*');
  await field(page, 'Role').selectOption('admin');
  await save(page).click();
  await leaveAndComeBack();
  await release();
  await expect(page.locator('.ppl-head__facts')).toContainText('admin');
  await expect(panelAlert(page)).toContainText('Dora is an admin with limits now.');
});

test('P.C3 an answer that comes after its page was left leads nowhere, and a new person’s link waits on their page', async ({ page }) => {
  await page.goto(console_);
  await openRow(page, 'Mia');
  await views(page).click();
  const link = (name: string) => dialog(page).getByRole('textbox', { name: `invite link for ${name}` });
  const done = () => dialog(page).getByRole('button', { name: 'done' }).click();

  // Back to another page of the console while the person is being added.
  let release = await holdAt(page, 'POST', '**/api/portal/people');
  await sendNewPerson(page, 'Nora', 'nora');
  await go(page, -1);
  await expect(h1(page)).toHaveText('Mia');
  await expect(dialog(page)).toHaveCount(0);
  await release();
  await expect(h1(page)).toHaveText('Mia');
  await expect(dialog(page)).toHaveCount(0);
  await views(page).click();
  await openRow(page, 'Nora');
  await expect(link('Nora')).toHaveValue(/\/portal\/invite\//);
  await done();
  // Offered once.
  await views(page).click();
  await openRow(page, 'Nora');
  await expect(h1(page)).toHaveText('Nora');
  await expect(dialog(page)).toHaveCount(0);

  // Out of the console altogether.
  await page.goto(console_);
  await homeAndBack(page);
  await page.unroute('**/api/portal/people');
  release = await holdAt(page, 'POST', '**/api/portal/people');
  await sendNewPerson(page, 'Ole', 'ole');
  await go(page, 1);
  await expect(h1(page)).toHaveText('apps');
  await release();
  await expect(h1(page)).toHaveText('apps');
  await expect(dialog(page)).toHaveCount(0);
  await go(page, -1);
  await openRow(page, 'Ole');
  await expect(link('Ole')).toHaveValue(/\/portal\/invite\//);
});

test('P.C3 the words for a link that could not be made wait there too, and so does a new link that came late', async ({ page, request, mock }) => {
  await add(request, mock, 'fina', 'Fina');
  await page.goto(console_);
  await homeAndBack(page);
  let release = await holdAt(page, 'POST', '**/api/portal/people', (body) => ({ ...body, invite: null }));
  await sendNewPerson(page, 'Nora', 'nora');
  await go(page, 1);
  await release();
  await go(page, -1);
  await openRow(page, 'Nora');
  await expect(page.getByText('The person is added, but no invite link could be made: use new invite link.')).toBeVisible();
  await expect(dialog(page)).toHaveCount(0);

  await views(page).click();
  await openRow(page, 'Fina');
  release = await holdAt(page, 'POST', '**/api/portal/people/*/invite');
  await button(page, 'new invite link').click();
  await dialog(page).getByRole('button', { name: 'make link' }).click();
  await go(page, -1);
  await expect(h1(page)).toHaveText('people');
  await release();
  await expect(dialog(page)).toHaveCount(0);
  await openRow(page, 'Fina');
  await expect(dialog(page).getByRole('textbox', { name: 'invite link for Fina' })).toBeVisible();
});

test('P.C3 a delete that is answered after its page was left does not move the admin', async ({ page, request, mock }) => {
  await add(request, mock, 'gus', 'Gus');
  await page.goto(console_);
  await openRow(page, 'Mia');
  await views(page).click();
  await openRow(page, 'Gus');
  const release = await holdAt(page, 'DELETE', '**/api/portal/people/*');
  await button(page, 'delete').click();
  await dialog(page).getByRole('button', { name: 'delete' }).click();
  await go(page, -2);
  await expect(h1(page)).toHaveText('Mia');
  await release();
  await expect(toast(page, 'Gus deleted')).toBeVisible();
  await expect(h1(page)).toHaveText('Mia');
  await views(page).click();
  await expect(row(page, 'Gus')).toHaveCount(0);
});

// Whether the browser would ask before the page is loaded anew.
const reloadAsks = (page: Page) =>
  page.evaluate(() => {
    const e = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(e);
    return e.defaultPrevented;
  });

// A link of someone who is deleted opens nothing: no reload is asked about for
// it. It waits, for the console was left before it came.
test('P.C3 a link that waited for a person who is deleted waits no more', async ({ page, request, mock }) => {
  await add(request, mock, 'gus', 'Gus');
  await page.goto(console_);
  await openRow(page, 'Gus');
  await homeAndBack(page);
  const linkIn = await holdAt(page, 'POST', '**/api/portal/people/*/invite');
  const deleted = await holdAt(page, 'DELETE', '**/api/portal/people/*');
  await button(page, 'new invite link').click();
  await dialog(page).getByRole('button', { name: 'make link' }).click();
  await go(page, 1);
  await expect(h1(page)).toHaveText('apps');
  await go(page, -1);
  await button(page, 'delete').click();
  await dialog(page).getByRole('button', { name: 'delete' }).click();
  await go(page, 1);
  await expect(h1(page)).toHaveText('apps');
  // The page is idle only once the deletion is answered too.
  const link = linkIn();
  await expect.poll(() => reloadAsks(page), 'waiting').toBe(true);
  await deleted();
  await link;
  await expect.poll(() => reloadAsks(page), 'deleted').toBe(false);
});

test('P.C3 a link that waited for a person another admin deleted waits no more', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'gus', 'Gus');
  await page.goto(console_);
  await openRow(page, 'Gus');
  const linkIn = await holdAt(page, 'POST', '**/api/portal/people/*/invite');
  await button(page, 'new invite link').click();
  await dialog(page).getByRole('button', { name: 'make link' }).click();
  await go(page, -1);
  await linkIn();
  await expect.poll(() => reloadAsks(page), 'waiting').toBe(true);
  expect((await request.delete(`${mock}/api/portal/people/${id}`)).ok()).toBe(true);
  await openRow(page, 'Mia');
  await views(page).click();
  await expect(row(page, 'Gus')).toHaveCount(0);
  await expect.poll(() => reloadAsks(page), 'deleted').toBe(false);
});

// Added by a console that was left: the list that is open now has them only
// once it is read again, and may change before that.
test('P.C3 a link that waits for a person just added stays, though the list has them not yet', async ({ page }) => {
  await page.goto(console_);
  await homeAndBack(page);
  const added = await holdAt(page, 'POST', '**/api/portal/people');
  await sendNewPerson(page, 'Nora', 'nora');
  await go(page, 1);
  await expect(h1(page)).toHaveText('apps');
  await go(page, -1);
  await expect(row(page, 'Leo')).toBeVisible();
  const list = await holdAt(page, 'GET', '**/api/portal/people');
  // The page is idle only once the list is answered too.
  const link = added();
  await expect.poll(() => reloadAsks(page), 'waiting').toBe(true);

  await openRow(page, 'Leo');
  await button(page, 'switch off').click();
  await dialog(page).getByRole('button', { name: 'switch off' }).click();
  await expect(toast(page, 'Leo switched off')).toBeVisible();
  await expect(dialog(page)).toHaveCount(0);
  expect(await reloadAsks(page), 'the list has changed').toBe(true);
  await list();
  await link;
  await views(page).click();
  await openRow(page, 'Nora');
  await expect(dialog(page).getByRole('textbox', { name: 'invite link for Nora' })).toBeVisible();
});

// A list that could not be read is empty, and says nothing of who is gone.
test('P.C3 a link that waits stays while the list is unavailable', async ({ page, request, mock }) => {
  await add(request, mock, 'gus', 'Gus');
  await page.goto(console_);
  await openRow(page, 'Gus');
  const linkIn = await holdAt(page, 'POST', '**/api/portal/people/*/invite');
  await button(page, 'new invite link').click();
  await dialog(page).getByRole('button', { name: 'make link' }).click();
  await go(page, -1);
  await linkIn();
  await expect.poll(() => reloadAsks(page), 'waiting').toBe(true);

  const note = 'The People page is not set up.';
  await page.route('**/api/portal/people', (route) =>
    route.fulfill({ json: { mode: 'unavailable', note, people: [], libraries: null, deletesData: false, inviteDays: 7 } }),
  );
  await openRow(page, 'Mia');
  await views(page).click();
  await expect(page.getByText(note)).toBeVisible();
  expect(await reloadAsks(page), 'still waiting').toBe(true);

  await page.unroute('**/api/portal/people');
  await homeAndBack(page);
  await openRow(page, 'Gus');
  await expect(dialog(page).getByRole('textbox', { name: 'invite link for Gus' })).toBeVisible();
});

const signInAs = (page: Page, sub: string) =>
  page.evaluate((who) => (window as unknown as { harnessSignInAs: (sub: string) => void }).harnessSignInAs(who), sub);

test('P.C3 another user signs in without a reload: what was typed is let go, and a link that waited', async ({ page, request, mock }) => {
  await add(request, mock, 'ada', 'Ada');
  await page.goto('/?view=app&at=%2Fpeople');
  await openRow(page, 'Ada');
  await nameOf(page).fill('Ada King');
  await views(page).click();
  await homeAndBack(page);
  const release = await holdAt(page, 'POST', '**/api/portal/people');
  await sendNewPerson(page, 'Nora', 'nora');
  await go(page, 1);
  await expect(h1(page)).toHaveText('apps');
  await release();
  expect(await reloadAsks(page)).toBe(true);

  // The console is not shown: only the app can let it go.
  await signInAs(page, 'another-admin');
  await expect.poll(() => reloadAsks(page)).toBe(false);
  await signInAs(page, 'harness');
  await go(page, -1);
  await openRow(page, 'Nora');
  await expect(h1(page)).toHaveText('Nora');
  await expect(dialog(page)).toHaveCount(0);
  await views(page).click();
  await openRow(page, 'Ada');
  await expect(nameOf(page)).toHaveValue('Ada');
});

test('P.C3 a value typed over one the list has since read anew is let go, on the page and where the list is still being read as it opens', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada', { maxRating: 12 });
  const change = (data: Record<string, unknown>) => request.patch(`${mock}/api/portal/people/${id}`, { data });
  await page.goto(console_);
  await openRow(page, 'Ada');
  await nameOf(page).fill('Ada King');
  await tab(page, 'rights').click();
  await field(page, 'Rating cap').fill('6');
  await change({ displayName: 'Ada Other', maxRating: 16 });
  // Anything that reads the list again: a new invite link does.
  await button(page, 'new invite link').click();
  await dialog(page).getByRole('button', { name: 'make link' }).click();
  await dialog(page).getByRole('button', { name: 'done' }).click();
  await expect(h1(page)).toHaveText('Ada Other');
  await expect(field(page, 'Rating cap')).toHaveValue('16');
  await expect(unsaved(page)).toHaveCount(0);
  await tab(page, 'account').click();
  await expect(nameOf(page)).toHaveValue('Ada Other');
  await expect(unsaved(page)).toHaveCount(0);

  // Back on the list, and the person opened again before it is read.
  await nameOf(page).fill('Ada Queen');
  const release = await holdAt(page, 'GET', '**/api/portal/people');
  await views(page).click();
  await openRow(page, 'Ada Other');
  await expect(nameOf(page)).toHaveValue('Ada Queen');
  await change({ displayName: 'Ada Third' });
  await release();
  await expect(h1(page)).toHaveText('Ada Third');
  await expect(nameOf(page)).toHaveValue('Ada Third');
  await expect(unsaved(page)).toHaveCount(0);
});

test('P.C6 highest quality is offered: the field in the chapter’s words, the limits column, the claim, and save sends it', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada');
  await page.goto(at(id, '%3Ftab%3Drights'));
  const quality = field(page, 'Highest quality');
  await expect(quality.locator('option')).toHaveText(['no limit', 'Ultra (2160p)', 'High (1080p)', 'Medium (720p)', 'Low (480p)']);
  await expect(page.getByRole('tabpanel').getByText('Nothing sharper plays for this account, on any device.')).toBeVisible();
  const sent = patches(page);
  await quality.selectOption({ label: 'Medium (720p)' });
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  expect(sent).toEqual([{ maxHeight: 720 }]);
  // The other two are still held back.
  for (const limit of ['downloads', 'maxStreams'] as const) await expect(LIMIT_FIELDS[limit](page), limit).toHaveCount(0);
  await views(page).click();
  await expect(row(page, 'Ada').getByRole('gridcell').nth(2)).toHaveText('Medium (720p)');
  await page.goto(`${console_}&people=external`);
  await expect(page.locator('.ppl-claims li')).toHaveText(['libraries, a list of library ids', 'max_rating, an age', 'max_height, 480, 720, 1080 or 2160']);
});

// ─── a page read before the person's role changed ───────────────────────────

const personNow = async (request: APIRequestContext, mock: string, id: string) =>
  (await (await request.get(`${mock}/api/portal/people`)).json()).people.find((p: { id: string }) => p.id === id);
// The save of the tab shown, whatever it is called while it waits.
const saveOfTab = (page: Page) => page.getByRole('tabpanel').locator('button[type="submit"]');

test('P.C3 a save from a page read before the person stopped being an admin takes no limit off', async ({ page, request, mock }) => {
  const changed = (name: string) => `The role of ${name} has changed. Nothing was saved.`;
  const dora = await stoppedPromotion(request, mock, 'dora', 'Dora', { maxRating: 12 });
  const eli = await stoppedPromotion(request, mock, 'eli', 'Eli', { maxRating: 6 });
  const demote = (id: string) => request.patch(`${mock}/api/portal/people/${id}`, { data: { role: 'user' } });
  const sent = patches(page);

  // Nothing typed, from the rights tab.
  await page.goto(at(dora, '%3Ftab%3Drights'));
  await expect(field(page, 'Rating cap')).toHaveValue('12');
  await demote(dora);
  await save(page).click();
  await expect(panelAlert(page)).toContainText(changed('Dora'));
  await expect(field(page, 'Rating cap')).toBeEnabled();
  await expect(field(page, 'Rating cap')).toHaveValue('12');
  expect(sent).toEqual([{ maxRating: null, ifRole: 'admin' }]);
  expect(await personNow(request, mock, dora)).toMatchObject({ role: 'user', maxRating: 12 });

  // A new name typed: it stays, and goes without the removal once the page is
  // read anew.
  sent.length = 0;
  await page.goto(at(eli));
  await expect(nameOf(page)).toHaveValue('Eli');
  await demote(eli);
  await nameOf(page).fill('Eli King');
  await save(page).click();
  await expect(panelAlert(page)).toContainText(changed('Eli'));
  await expect(nameOf(page)).toHaveValue('Eli King');
  await expect(unsaved(page)).toBeVisible();
  await expect(page.locator('.ppl-head__facts')).toContainText('user');
  expect(sent).toEqual([{ maxRating: null, displayName: 'Eli King', ifRole: 'admin' }]);
  expect(await personNow(request, mock, eli)).toMatchObject({ role: 'user', maxRating: 6, displayName: 'Eli' });
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  expect(sent[1]).toEqual({ displayName: 'Eli King' });
  expect(await personNow(request, mock, eli)).toMatchObject({ role: 'user', maxRating: 6, displayName: 'Eli King' });
});

// Dora, a user with a cap, whose promotion from this page stops part way: the
// page keeps the role admin as something still to send.
async function promotionStops(page: Page, request: APIRequestContext, mock: string) {
  const id = await add(request, mock, 'dora', 'Dora', { maxRating: 12 });
  await page.goto(`${at(id)}&change=stops`);
  await field(page, 'Role').selectOption('admin');
  await save(page).click();
  await expect(page.locator('.ppl-head__facts')).toContainText('admin');
  await expect(unsaved(page)).toBeVisible();
  return id;
}

test('P.C3 a role left to send by a change that stopped part way is not sent once the person has another', async ({ page, request, mock }) => {
  const id = await promotionStops(page, request, mock);
  // Elsewhere: made a user again.
  await request.patch(`${mock}/api/portal/people/${id}`, { data: { role: 'user' } });
  const sent = patches(page);
  await nameOf(page).fill('Dora King');
  await save(page).click();
  await expect(panelAlert(page)).toContainText('The role of Dora has changed. Nothing was saved.');
  await expect(field(page, 'Role')).toHaveValue('user');
  await expect(nameOf(page)).toHaveValue('Dora King');
  await save(page).click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  expect(sent).toEqual([{ displayName: 'Dora King', maxRating: null, ifRole: 'admin' }, { displayName: 'Dora King' }]);
  expect(await personNow(request, mock, id)).toMatchObject({ role: 'user', maxRating: 12, displayName: 'Dora King' });
});

test('P.C3 that role is let go too where a later read of the list overtakes the one after the refusal', async ({ page, request, mock }) => {
  const id = await promotionStops(page, request, mock);
  await request.patch(`${mock}/api/portal/people/${id}`, { data: { role: 'user' } });
  // The first read from here on is held on its way back.
  let release: () => void = () => {};
  const held = new Promise<void>((r) => (release = r));
  let reads = 0;
  await page.route('**/api/portal/people', async (route) => {
    if (route.request().method() !== 'GET') return route.fallback();
    const first = reads++ === 0;
    const response = await route.fetch();
    if (first) await held;
    return route.fulfill({ response });
  });
  await save(page).click();
  await expect(panelAlert(page)).toContainText('has changed');
  await button(page, 'new invite link').click();
  await dialog(page).getByRole('button', { name: 'make link' }).click();
  await dialog(page).getByRole('button', { name: 'done' }).click();
  await expect(page.locator('.ppl-head__facts')).toContainText('user');
  release();
  await expect(field(page, 'Role')).toHaveValue('user');
  await expect(unsaved(page)).toHaveCount(0);
});

test('P.C3 while the rights tab takes a limit off, the account tab takes none off without its condition', async ({ page, request, mock }) => {
  const id = await promotionStops(page, request, mock);
  const sent = patches(page);
  const release = await holdAt(page, 'PATCH', '**/api/portal/people/*');
  await tab(page, 'rights').click();
  await save(page).click();
  await tab(page, 'account').click();
  await expect(saveOfTab(page)).toBeDisabled();
  // A name typed meanwhile goes, alone.
  await nameOf(page).fill('Dora King');
  await saveOfTab(page).click();
  await expect.poll(() => sent.length).toBe(2);
  expect(sent).toEqual([{ maxRating: null, ifRole: 'admin' }, { displayName: 'Dora King' }]);
  await release();
});

test('P.C3 while a demotion is being saved, the rights tab takes nothing off', async ({ page, request, mock }) => {
  const id = await stoppedPromotion(request, mock, 'dora', 'Dora', { maxRating: 12 });
  const sent = patches(page);
  await page.goto(at(id));
  const release = await holdAt(page, 'PATCH', '**/api/portal/people/*');
  await field(page, 'Role').selectOption('user');
  await save(page).click();
  await tab(page, 'rights').click();
  await expect(saveOfTab(page)).toBeDisabled();
  await release();
  await expect(field(page, 'Rating cap')).toBeEnabled();
  await expect(saveOfTab(page)).toBeEnabled();
  expect(sent).toEqual([{ role: 'user', ifRole: 'admin' }]);
  expect(await personNow(request, mock, id)).toMatchObject({ role: 'user', maxRating: 12 });
});

test('P.C3 another user signs in without a reload: the console’s dialogs close, and what was asked is not shown to them', async ({ page, request, mock }) => {
  await add(request, mock, 'ada', 'Ada');
  await page.goto('/?view=app&at=%2Fpeople');
  const link = dialog(page).getByRole('textbox', { name: 'invite link for Ada' });
  const makeLink = async () => {
    await button(page, 'new invite link').first().click();
    await dialog(page).getByRole('button', { name: 'make link' }).click();
  };

  // A link that is open.
  await openRow(page, 'Ada');
  await makeLink();
  await expect(link).toBeVisible();
  await signInAs(page, 'second-admin');
  await expect(dialog(page)).toHaveCount(0);

  // A question.
  await button(page, 'delete').click();
  await expect(dialog(page)).toBeVisible();
  await signInAs(page, 'third-admin');
  await expect(dialog(page)).toHaveCount(0);

  // The add dialog, with what was typed.
  await views(page).click();
  await button(page, 'add person').click();
  await dialog(page).getByLabel('Name', { exact: true }).fill('Nora');
  await signInAs(page, 'fourth-admin');
  await expect(dialog(page)).toHaveCount(0);
  await button(page, 'add person').click();
  await expect(dialog(page).getByLabel('Name', { exact: true })).toHaveValue('');
  await page.keyboard.press('Escape');

  // A link asked for and not yet answered.
  await openRow(page, 'Ada');
  const release = await holdAt(page, 'POST', '**/api/portal/people/*/invite');
  await makeLink();
  await signInAs(page, 'fifth-admin');
  await expect(dialog(page)).toHaveCount(0);
  await release();
  await expect(dialog(page)).toHaveCount(0);
  await views(page).click();
  await openRow(page, 'Ada');
  await expect(h1(page)).toHaveText('Ada');
  await expect(dialog(page)).toHaveCount(0);
});

test('P.C3 an invite link that a newer one has replaced is not offered when its answer comes late', async ({ page, request, mock }) => {
  await add(request, mock, 'fina', 'Fina');
  await page.goto(console_);
  await openRow(page, 'Fina');
  // The first answer alone is held on its way back.
  let release: () => void = () => {};
  const held = new Promise<void>((r) => (release = r));
  let asked = 0;
  await page.route('**/api/portal/people/*/invite', async (route) => {
    const first = asked++ === 0;
    const response = await route.fetch();
    if (first) await held;
    return route.fulfill({ response });
  });
  const link = dialog(page).getByRole('textbox', { name: 'invite link for Fina' });
  const makeLink = async () => {
    await button(page, 'new invite link').click();
    await dialog(page).getByRole('button', { name: 'make link' }).click();
  };
  await makeLink();
  // The question is left behind, and asked again.
  await go(page, -1);
  await expect(dialog(page)).toHaveCount(0);
  await openRow(page, 'Fina');
  await makeLink();
  await expect(link).toBeVisible();
  await dialog(page).getByRole('button', { name: 'done' }).click();
  const late = page.waitForResponse((r) => r.url().endsWith('/invite'));
  release();
  await late;
  await page.waitForLoadState('networkidle');
  await expect(dialog(page)).toHaveCount(0);
  await views(page).click();
  await openRow(page, 'Fina');
  await expect(h1(page)).toHaveText('Fina');
  await expect(dialog(page)).toHaveCount(0);

  // The link an add answers with, the same.
  let send: () => void = () => {};
  const waiting = new Promise<void>((r) => (send = r));
  await page.route('**/api/portal/people', async (route) => {
    if (route.request().method() !== 'POST') return route.fallback();
    const response = await route.fetch();
    await waiting;
    return route.fulfill({ response });
  });
  await views(page).click();
  await sendNewPerson(page, 'Nora', 'nora');
  await go(page, -1);
  await expect(dialog(page)).toHaveCount(0);
  // Another link reads the list again, which has Nora before the add answers.
  await makeLink();
  await dialog(page).getByRole('button', { name: 'done' }).click();
  await views(page).click();
  await openRow(page, 'Nora');
  await button(page, 'new invite link').click();
  await dialog(page).getByRole('button', { name: 'make link' }).click();
  await dialog(page).getByRole('button', { name: 'done' }).click();
  const added = page.waitForResponse((r) => r.url().endsWith('/api/portal/people') && r.request().method() === 'POST');
  send();
  await added;
  await page.waitForLoadState('networkidle');
  await expect(dialog(page)).toHaveCount(0);
});

test('P.C3 what is being saved is not let go when the list is read meanwhile', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada');
  await page.goto(at(id));
  const release = await holdAt(page, 'PATCH', '**/api/portal/people/*');
  await nameOf(page).fill('Ada King');
  await save(page).click();
  await request.patch(`${mock}/api/portal/people/${id}`, { data: { displayName: 'Ada Other' } });
  // A new invite link reads the list again.
  await button(page, 'new invite link').click();
  await dialog(page).getByRole('button', { name: 'make link' }).click();
  await dialog(page).getByRole('button', { name: 'done' }).click();
  await expect(h1(page)).toHaveText('Ada Other');
  await expect(nameOf(page)).toHaveValue('Ada King');
  await release();
  await expect(h1(page)).toHaveText('Ada King');
  await expect(unsaved(page)).toHaveCount(0);
});
