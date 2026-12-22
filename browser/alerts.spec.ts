// R.C9, the alerts, in a real browser: the page and the bell inside the shell
// as the harness draws them (mock-alerts.mjs plays portal-api's routes).
import { expect, test, type Page } from './test';

const open = (page: Page, alerts = '', at = '/alerts', more = '') =>
  page.goto(`/?view=shell&at=${encodeURIComponent(at)}${alerts && `&alerts=${alerts}`}${more}`);

const main = (page: Page) => page.getByRole('main');
const part = (page: Page, name: string) => main(page).locator('section').filter({ has: page.getByRole('heading', { level: 2, name, exact: true }) });
const rows = (page: Page, name: string) => part(page, name).locator('tbody tr');
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const banners = (page: Page) => main(page).locator('.nc-strip');
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const field = (page: Page, name: string) => main(page).getByRole('textbox', { name, exact: true });
// What a row's cells say, without the labels a narrow page shows.
const values = (page: Page, name: string) =>
  rows(page, name).evaluateAll((trs) =>
    trs.map((tr) => [...tr.querySelectorAll('td')].map((td) => (td.querySelector('.alerts__v') ?? td).textContent?.trim() ?? '')),
  );
// The alerts the page lists, and the filter above them.
const listed = (page: Page) => rows(page, 'alerts');
const filter = (page: Page) => part(page, 'alerts').getByRole('combobox', { name: 'state', exact: true });

// What the page asks of the alerts' routes.
function asked(page: Page) {
  const sent: string[] = [];
  page.on('request', (req) => {
    const { pathname } = new URL(req.url());
    if (pathname.startsWith('/api/portal/alerts')) sent.push(`${req.method()} ${pathname.slice('/api/portal'.length)} ${req.postData() ?? ''}`.trim());
  });
  return sent;
}

const signInAs = (page: Page, sub: string) =>
  page.evaluate((who) => (window as unknown as { harnessSignInAs: (sub: string) => void }).harnessSignInAs(who), sub);

// ─── the page ───────────────────────────────────────────────────────────────

test('R.C9 the settings space has the tile alerts, and it opens the page', async ({ page }) => {
  await open(page, '', '/spaces/settings');
  const tile = main(page).locator('[data-nc-tile]').filter({ has: page.getByText('alerts', { exact: true }) });
  await expect(tile).toContainText('What is watched, and what is wrong');
  await tile.click();
  await expect(h1(page)).toHaveAccessibleName('alerts');
  await expect(page.locator('.nc-topbar__app-name')).toHaveText('alerts');
});

test('R.C9 the page is an admin’s: the app sends anyone else home', async ({ page }) => {
  await page.goto('/?view=app&at=%2Falerts');
  await expect(h1(page)).toHaveAccessibleName('alerts');
  await page.goto('/?view=app&at=%2Falerts&me=viewer');
  await expect(h1(page)).toHaveText('apps');
});

test('R.C9 what is watched: the five alerts, their thresholds and what the status says now', async ({ page }) => {
  await open(page);
  await expect(rows(page, 'what is watched')).toHaveCount(5);
  await expect(part(page, 'what is watched').getByRole('columnheader')).toHaveText(['alert', 'when', 'now']);
  expect(await values(page, 'what is watched')).toEqual([
    ['A part is not ready', 'forminutes', 'all 17 parts are ready'],
    ['A volume is almost full', 'at% full', 'the fullest is at 62 %'],
    ['The certificate ends soon', 'withindays', 'not watched: the platform serves no certificate of its own'],
    ['No good backup', 'fordays, or when the last one failed', 'the newest is from 22 December 2026, 00:00 UTC'],
    ['An update failed', 'when a rollout gives up, or the check after an update fails', 'v1.4.0 runs'],
  ]);
  await expect(field(page, 'A part is not ready')).toHaveValue('10');
  await expect(field(page, 'A volume is almost full')).toHaveValue('90');
  await expect(field(page, 'The certificate ends soon')).toHaveValue('14');
  await expect(field(page, 'No good backup')).toHaveValue('2');
});

test('R.C9 save sends the threshold that was changed alone, and says it is saved', async ({ page }) => {
  await open(page);
  await expect(button(page, 'save')).toBeDisabled();
  await field(page, 'A volume is almost full').fill('85');
  const sent = asked(page);
  await button(page, 'save').click();
  await expect(page.getByText('Saved.', { exact: true })).toBeVisible();
  await expect(field(page, 'A volume is almost full')).toHaveValue('85');
  await expect(button(page, 'save')).toBeDisabled();
  await expect(main(page).getByRole('heading', { level: 2, name: 'what is watched' })).toBeFocused();
  expect(sent[0]).toBe('PATCH /alerts/settings {"volumeFullPercent":85}');
});

test('R.C9 a number out of range is not sent: its field says the range and has the focus', async ({ page }) => {
  await open(page);
  await field(page, 'A volume is almost full').fill('40');
  const sent = asked(page);
  await button(page, 'save').click();
  await expect(main(page).getByText('A number from 50 to 99.')).toHaveCount(1);
  await expect(field(page, 'A volume is almost full')).toBeFocused();
  await expect(field(page, 'A volume is almost full')).toHaveAttribute('aria-invalid', 'true');
  expect(sent).toEqual([]);
  await field(page, 'A volume is almost full').fill('60');
  await expect(main(page).getByText('A number from 50 to 99.')).toHaveCount(0);
});

test('R.C9 a save that is refused says why once, and keeps what was typed', async ({ page }) => {
  await open(page, 'refused');
  await field(page, 'No good backup').fill('5');
  for (let time = 0; time < 2; time++) {
    await button(page, 'save').click();
    await expect(banners(page)).toHaveCount(1);
    await expect(button(page, 'save')).toBeFocused();
  }
  await expect(banners(page)).toContainText('The portal is not allowed to change the alert settings.');
  await expect(banners(page).getByText('zaentrums is forbidden')).toBeHidden();
  await banners(page).getByText('details').click();
  await expect(banners(page).getByText('zaentrums is forbidden')).toBeVisible();
  await expect(field(page, 'No good backup')).toHaveValue('5');
  await expect(page.getByText('Saved.', { exact: true })).toHaveCount(0);
});

test('R.C9 the list opens on the active alerts, and the filter adds those of the last 90 days', async ({ page }) => {
  await open(page, 'some');
  await expect(listed(page)).toHaveCount(2);
  await expect(part(page, 'alerts').getByRole('columnheader')).toHaveText(['state', 'alert', 'started', 'ended', 'mail']);
  await expect(listed(page).nth(0)).toContainText('active');
  await expect(listed(page).nth(0)).toContainText('A part is not ready: transcoder');
  await expect(listed(page).nth(0)).toContainText('transcoder has not been ready for more than 10 minutes. Open operator to see why.');
  await expect(listed(page).nth(1)).toContainText('sent to 1 of 2 addresses; could not be sent to the others: The mail server did not answer in time.');
  const state = filter(page);
  await state.selectOption({ label: 'last 90 days' });
  await expect(listed(page)).toHaveCount(5);
  expect((await values(page, 'alerts')).map((row) => row[0])).toEqual(['active', 'active', 'ended', 'ended', 'ended']);
  await state.selectOption({ label: 'active' });
  await expect(listed(page)).toHaveCount(2);
});

test('R.C9 without an active alert the list opens on the last 90 days, and active says that nothing is wrong', async ({ page }) => {
  await open(page, 'ended');
  await expect(listed(page)).toHaveCount(3);
  await filter(page).selectOption({ label: 'active' });
  await expect(part(page, 'alerts')).toContainText('nothing is wrong');
  await expect(part(page, 'alerts')).toContainText('No alert is active.');
  await expect(part(page, 'alerts').locator('table')).toHaveCount(0);
});

test('R.C9 a status that can’t be read keeps the alerts, and there is nothing to save', async ({ page }) => {
  await open(page, 'unread');
  await expect(listed(page)).toHaveCount(2);
  expect((await values(page, 'what is watched')).map((row) => row[2])).toEqual(Array(5).fill("couldn't load"));
  await expect(main(page).getByRole('textbox')).toHaveCount(0);
  await expect(button(page, 'save')).toHaveCount(0);
});

test('R.C9 an older operator: now says what is not watched', async ({ page }) => {
  await open(page, 'older');
  await expect(rows(page, 'what is watched').nth(0)).toContainText('not watched: update the operator, which says since when a part is not ready');
  await expect(rows(page, 'what is watched').nth(1)).toContainText('not watched: update the operator, which measures the volumes');
});

test('R.C9 a platform the operator does not run: the banner, and nothing watched', async ({ page }) => {
  await open(page, 'unmanaged');
  await expect(banners(page)).toHaveCount(1);
  await expect(banners(page)).toContainText('This platform is not run by the operator, so nothing watches it from here.');
  await expect(main(page).getByRole('textbox')).toHaveCount(0);
  await expect(button(page, 'save')).toHaveCount(0);
  await expect(main(page)).not.toContainText('nothing is wrong');
});

test('R.C9 couldn’t load: the reason, details and try again', async ({ page }) => {
  await open(page, 'down');
  await expect(main(page)).toContainText("couldn't load the alerts");
  await expect(main(page)).toContainText('The call to the cluster failed.');
  await main(page).getByText('details').click();
  await expect(main(page)).toContainText('the harness plays it');
  await button(page, 'try again').click();
  await expect(button(page, 'try again')).toBeFocused();
  await page.evaluate(() => (document.cookie = 'mock-alerts=some; path=/; SameSite=Lax'));
  await button(page, 'try again').click();
  await expect(listed(page)).toHaveCount(2);
  await expect(main(page).getByRole('heading', { level: 2, name: 'what is watched' })).toBeFocused();
});

test('R.C9 a page that couldn’t load reads again once the sign-in was renewed', async ({ page }) => {
  await open(page, 'down');
  await expect(button(page, 'try again')).toBeVisible();
  await page.evaluate(() => (document.cookie = 'mock-alerts=some; path=/; SameSite=Lax'));
  await signInAs(page, 'harness');
  await expect(listed(page)).toHaveCount(2);
});

test('R.C9 a renewed sign-in keeps what was typed, and another user starts from an empty page', async ({ page }) => {
  await open(page);
  await field(page, 'A part is not ready').fill('25');
  await signInAs(page, 'harness');
  await expect(field(page, 'A part is not ready')).toHaveValue('25');
  await signInAs(page, 'another');
  await expect(field(page, 'A part is not ready')).toHaveValue('10');
  await expect(button(page, 'save')).toBeDisabled();
});

test('R.C9 loading: nothing for 0.4 seconds, then grey blocks', async ({ page }) => {
  await page.clock.install();
  // An answer that does not come.
  await page.route('**/api/portal/alerts', () => {});
  await open(page);
  await expect(h1(page)).toHaveAccessibleName('alerts');
  await page.clock.runFor(300);
  await expect(main(page).locator('.alerts__block')).toHaveCount(0);
  await page.clock.runFor(200);
  await expect(main(page).locator('.alerts__block')).toHaveCount(2);
});

// Nothing reaches past the page's right edge, the table's own box included.
const overflow = (page: Page) =>
  page.evaluate(() => {
    const wide = document.documentElement.clientWidth;
    return [...document.querySelectorAll('.alerts *')]
      .filter((el) => !el.closest('thead') && !el.closest('.nc-sr-only') && !el.closest('select'))
      .filter((el) => el.getBoundingClientRect().right > wide + 0.5)
      .map((el) => `${el.tagName}.${el.className}`);
  });

for (const [name, width, style] of [
  ['320 px', 320, ''],
  ['320 px with the largest text', 320, 'html { font-size: 200% }'],
] as const) {
  test(`R.C9 at ${name} a row is a card, each fact with its label, and nothing is cut`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await open(page, 'some');
    await expect(listed(page)).toHaveCount(2);
    if (style) await page.addStyleTag({ content: style });
    for (const each of ['what is watched', 'alerts']) await expect(rows(page, each).first()).toHaveCSS('display', 'block');
    for (const label of ['state', 'started', 'mail']) await expect(listed(page).first().getByText(label, { exact: true })).toBeVisible();
    for (const label of ['when', 'now']) await expect(rows(page, 'what is watched').first().getByText(label, { exact: true })).toBeVisible();
    expect(await overflow(page)).toEqual([]);
  });
}

// ─── the bell ───────────────────────────────────────────────────────────────

const bell = (page: Page) => page.getByRole('button', { name: /^Notices/ });
const panel = (page: Page) => page.locator('.nb__panel');
const inBell = (page: Page, list: 'alerts' | 'notices') => panel(page).getByRole('list', { name: list, exact: true }).getByRole('listitem');

test('R.C9 the bell shows an admin the alerts above the notices, and counts both', async ({ page }) => {
  await open(page, 'some', '/');
  await expect(bell(page)).toHaveAccessibleName('Notices, 4 unread');
  await bell(page).click();
  // The one that ended 30 days ago is not there.
  await expect(inBell(page, 'alerts').locator('.nb__ntitle')).toHaveText([
    'A part is not ready: transcoder',
    'A volume is almost full: library, databases and backups',
    'Ended: The last backup failed',
    'Ended: The certificate ends in 9 days',
  ]);
  await expect(inBell(page, 'alerts').first()).toContainText('transcoder has not been ready for more than 10 minutes.');
  await expect(inBell(page, 'notices').first()).toBeVisible();
  const [alerts, notices] = await Promise.all(['alerts', 'notices'].map((name) => panel(page).getByRole('list', { name, exact: true }).boundingBox()));
  expect(alerts!.y).toBeLessThan(notices!.y);
  // An alert is not deleted from the bell.
  await expect(inBell(page, 'alerts').getByRole('button')).toHaveCount(4);
});

test('R.C9 an alert in the bell opens the page that explains it, and is seen', async ({ page }) => {
  await open(page, 'some', '/');
  await bell(page).click();
  const sent = asked(page);
  await inBell(page, 'alerts').first().getByRole('button').click();
  await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
  await expect(bell(page)).toHaveAccessibleName('Notices, 3 unread');
  await expect.poll(() => sent[0]).toMatch(/^POST \/alerts\/a0000001-[0-9a-f-]+\/read$/);
  // It stays seen once the bell asks again.
  await bell(page).click();
  await expect(inBell(page, 'alerts').first()).not.toHaveClass(/nb__row--unread/);
  await expect(bell(page)).toHaveAccessibleName('Notices, 3 unread');
});

test('R.C9 marking all read sees the alerts too', async ({ page }) => {
  await open(page, 'some', '/');
  await bell(page).click();
  const sent = asked(page);
  await panel(page).getByRole('button', { name: /mark all/i }).click();
  await expect(bell(page)).toHaveAccessibleName('Notices');
  await expect.poll(() => sent).toContain('POST /alerts/read-all');
  await expect(panel(page).locator('.nb__row--unread')).toHaveCount(0);
});

test('R.C9 anyone else has no alerts in the bell, and none are asked for', async ({ page }) => {
  const sent = asked(page);
  await open(page, 'some', '/', '&me=viewer');
  await bell(page).click();
  await expect(inBell(page, 'notices').first()).toBeVisible();
  await expect(inBell(page, 'alerts')).toHaveCount(0);
  await expect(panel(page).locator('.nb__title')).toHaveText(['Notices']);
  expect(sent).toEqual([]);
});

test('R.C9 the bell says that it couldn’t load the alerts, and a portal-api without them says nothing', async ({ page }) => {
  await open(page, 'down', '/');
  await bell(page).click();
  await expect(panel(page)).toContainText("couldn't load the alerts");
  await expect(inBell(page, 'notices').first()).toBeVisible();
  await open(page, 'old', '/');
  const answered = page.waitForResponse('**/api/portal/alerts');
  await bell(page).click();
  await answered;
  await expect(inBell(page, 'notices').first()).toBeVisible();
  await expect(panel(page)).not.toContainText("couldn't load the alerts");
});
