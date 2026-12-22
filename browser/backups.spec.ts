// R.C15, the backups page, in a real browser: the harness's shell and app
// against the mock portal-api (harness/mock-backups.mjs). Where a test says how
// the platform stands while it restores, it answers the page's requests itself.
import { platform, tick } from './asked';
import { expect, test, type APIRequestContext, type Page, type Route } from './test';

const PLATFORM = 'media.example.org';
const DISCOVERY = '**/auth/realms/zaentrum/.well-known/openid-configuration';
const RESTORE = '**/api/portal/backups/*/restore';

const open = (page: Page, query = '', view = 'shell') => page.goto(`/?view=${view}&at=%2Fbackups${query}`);
const title = (page: Page) => page.getByRole('heading', { level: 1 });
const main = (page: Page) => page.getByRole('main');
const rows = (page: Page) => page.getByRole('table').locator('tbody tr');
const restoreOf = (page: Page, row: number) => rows(page).nth(row).getByRole('button', { name: /^restore / });
const dialog = (page: Page) => page.getByRole('dialog');
const confirm = (page: Page) => dialog(page).getByRole('button', { name: 'restore', exact: true });
const name = (page: Page) => dialog(page).getByRole('textbox');
const summary = (page: Page) => page.locator('.bkp__summary dd');
// The design system's banner.
const banner = (page: Page) => main(page).locator('.nc-strip');

// The document as the mock answers it, for a test that changes it.
const documentOf = async (request: APIRequestContext, mock: string) => (await request.get(`${mock}/api/portal/backups`)).json();

const down = (route: Route) => route.fulfill({ status: 503, body: 'Service Unavailable' });
const gone = (route: Route) => route.abort();
const unsigned = (route: Route) => route.fulfill({ status: 401, body: '' });
const says = (doc: unknown) => (route: Route) => route.fulfill({ json: doc });

// restore asks for a restore of the set at row, and answers the value the
// request was taken with.
async function restore(page: Page, row = 1) {
  await restoreOf(page, row).click();
  await name(page).fill(PLATFORM);
  const taken = page.waitForResponse((res) => res.url().endsWith('/restore') && res.request().method() === 'POST');
  await confirm(page).click();
  const { request } = (await (await taken).json()) as { request: string };
  await expect(title(page)).toHaveText('restoring');
  return request;
}

test.describe('R.C15 the page', () => {
  test('R.C15 the summary, and the sets newest first with what stands under a date', async ({ page }) => {
    await open(page);
    await expect(title(page)).toHaveText('backups');
    await expect(page.locator('.nc-topbar__app-name')).toHaveText('backups');
    await expect(page.locator('.bkp__summary dt')).toHaveText(['last backup', 'where', 'schedule', 'kept']);
    await expect(summary(page)).toHaveText([/ · 1\.2 GB$/, 'claim backups · 50 GB, 41.6 GB free', "every day at 00:00, the cluster's time", 'the newest 7']);
    await expect(page.getByRole('table').locator('thead th')).toHaveText(['made', 'size', 'version', 'state', 'restore']);
    await expect(rows(page)).toHaveCount(6);
    await expect(rows(page).nth(0).locator('td')).toHaveText([/^\d{1,2} \w+ \d{4}, \d{2}:\d{2}$/, '1.2 GB', 'v0.6.0', 'whole', 'restore']);
    await expect(rows(page).nth(2)).toContainText('from another platform');
    await expect(rows(page).nth(3)).toContainText('v0.7.0');
    await expect(rows(page).nth(4)).toContainText('version unknown');
    await expect(rows(page).nth(5)).toContainText('310 MB');
    await expect(rows(page).nth(5)).toContainText('incomplete');
    await expect(restoreOf(page, 5)).toBeDisabled();
    await expect(restoreOf(page, 0)).toBeEnabled();
    await expect(page.getByRole('heading', { level: 2 })).toHaveText('the last restore');
    await expect(page.locator('.bkp__last p')).toHaveText('none');
    await expect(banner(page)).toHaveCount(0);
  });

  test('R.C15 on a computer no field of the summary breaks', async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 800 });
    await open(page);
    await expect(summary(page)).toHaveCount(4);
    const lines = await summary(page).evaluateAll((values) =>
      values.map((value) => {
        const text = document.createRange();
        text.selectNodeContents(value);
        return new Set([...text.getClientRects()].map((part) => Math.round(part.top))).size;
      }),
    );
    expect(lines).toEqual([1, 1, 1, 1]);
  });

  test('R.C15 no backup yet: an empty state that says when the first one runs, and how to move in', async ({ page }) => {
    await open(page, '&backups=none');
    await expect(page.getByText('no backups yet', { exact: true })).toBeVisible();
    await expect(
      page.getByText(
        "The first backup runs at 00:00, the cluster's time. Moving from another machine? Copy its backups into this claim, then look again.",
        { exact: true },
      ),
    ).toBeVisible();
    await expect(summary(page).first()).toHaveText('none yet');
    await expect(page.getByRole('table')).toHaveCount(0);
  });

  test('R.C15 databases without a volume of their own are not said to be switched off', async ({ page }) => {
    await open(page, '&backups=no-volume');
    await expect(banner(page)).toHaveCount(1);
    await expect(banner(page)).toContainText('The databases are not on a volume of their own yet. Backups start once they are.');
    await expect(page.getByRole('button', { name: 'turn on' })).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'back up now' })).toBeDisabled();
    // Nothing says a first backup is coming at some time.
    await expect(page.getByText('Moving from another machine? Copy its backups into this claim, then look again.', { exact: true })).toBeVisible();
    await expect(main(page)).not.toContainText('The first backup runs');
  });

  test('R.C15 a failed backup, an old one, one disk and backups off are said above the table', async ({ page }) => {
    await open(page, '&backups=failed');
    await expect(banner(page)).toContainText('The last backup failed: pg_dump: error: could not write to the backups claim: no space left on device. The newest good one is from ');

    await open(page, '&backups=old');
    await expect(banner(page)).toContainText(/No backup for \d+ days\. The newest is from /);

    await open(page, '&backups=disk');
    await expect(banner(page)).toContainText('The backups are on the same disk as the databases: a dead disk takes both. Keep them on other storage.');
    await expect(page.getByRole('link', { name: 'how' })).toHaveAttribute('href', 'https://github.com/zaentrum/zaentrum/blob/main/docs/self-hosting.md#persistence');

    await open(page, '&backups=off');
    await expect(banner(page)).toContainText('Backups are off. No new backup is made.');
    await expect(page.getByRole('button', { name: 'back up now' })).toBeDisabled();
    const written = page.waitForRequest((req) => req.method() === 'PATCH');
    await page.getByRole('button', { name: 'turn on' }).click();
    expect((await written).postDataJSON()).toEqual({ enabled: true });
    await expect(banner(page)).toHaveCount(0);
    await expect(page.getByRole('button', { name: 'back up now' })).toBeEnabled();
  });

  test('R.C15 a backup that runs says so, and no other can be asked for', async ({ page }) => {
    await open(page, '&backups=running');
    await expect(summary(page).first()).toHaveText('a backup runs');
    await expect(page.getByRole('button', { name: 'back up now' })).toBeDisabled();
  });

  test('R.C15 databases outside the platform, and a platform the operator does not run', async ({ page }) => {
    await open(page, '&backups=external');
    await expect(page.getByText("not the platform's to back up", { exact: true })).toBeVisible();
    await expect(page.getByText('The databases run outside the platform. Back them up where they run.', { exact: true })).toBeVisible();
    await expect(main(page).getByRole('button')).toHaveCount(0);

    await open(page, '&backups=unmanaged');
    await expect(banner(page)).toContainText('This platform is not run by the operator, so its backups cannot be read from here.');
    await expect(main(page).getByRole('button')).toHaveCount(0);
  });

  test('R.C15 what could not be read is said with its reason, and try again asks again', async ({ page }) => {
    const state = await platform(page);
    await open(page, '&backups=forbidden');
    await expect(page.getByText("couldn't load the backups", { exact: true })).toBeVisible();
    await expect(main(page)).toContainText("The portal is not allowed to read the platform's settings. Update the operator, which gives the portal that right.");
    await expect(main(page)).toContainText('cannot list resource', { ignoreCase: true });
    const before = state.asked;
    state.stands = says({ available: false, reason: 'external-databases' });
    await page.getByRole('button', { name: 'try again' }).click();
    await expect(page.getByText('The databases run outside the platform. Back them up where they run.', { exact: true })).toBeVisible();
    expect(state.asked).toBe(before + 1);
  });

  test('R.C15 nothing for 0.4 seconds, then grey blocks', async ({ page }) => {
    await page.clock.install();
    const state = await platform(page);
    state.stands = () => new Promise(() => {});
    await page.clock.pauseAt(Date.now() + 1000);
    await open(page);
    await expect(title(page)).toHaveText('backups');
    await page.clock.runFor(100);
    await expect(page.locator('.bkp__block')).toHaveCount(0);
    await page.clock.runFor(400);
    await expect(page.locator('.bkp__block')).toHaveCount(7);
    await expect(main(page).getByRole('status').filter({ hasText: 'loading the backups' })).toHaveCount(1);
  });

  test('R.C15 the last restore that failed shows the operator’s message whole', async ({ page, request, mock }) => {
    const doc = await (await request.get(`${mock}/api/portal/backups`, { headers: { cookie: 'mock-backups=restore-failed' } })).json();
    const message = doc.restore.message as string;
    expect(message.length).toBeGreaterThan(300);
    await open(page, '&backups=restore-failed');
    await expect(page.locator('.bkp__last .nc-strip')).toContainText(`failed: ${message}. Restore again.`);
    await expect(page.locator('.bkp__last .nc-strip__text')).toBeVisible();
  });

  test('R.C15 a refused restore says why, and the operator’s words stand under details', async ({ page }) => {
    await open(page, '&backups=restore-refused');
    const banner = page.locator('.bkp__last .nc-strip');
    await expect(banner).toContainText("was refused: The backups' claim could not be read. Nothing was changed.");
    const said = banner.getByText('the backup zaentrum-backup-x2k9p runs');
    await expect(said).toBeHidden();
    await banner.getByRole('button', { name: 'details' }).click();
    await expect(said).toBeVisible();
  });

  test('R.C15 someone who is not an admin does not get the page, and it asks nothing', async ({ page }) => {
    let asked = 0;
    page.on('request', (req) => req.url().includes('/api/portal/backups') && asked++);
    await open(page, '&me=viewer', 'app');
    await expect(title(page)).toHaveText('apps');
    expect(asked).toBe(0);

    await open(page, '', 'app');
    await expect(title(page)).toHaveText('backups');
  });

  test('R.C15 on a phone each set is a card, and the page and the dialog stay within the width', async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await open(page);
    const cards = main(page).getByRole('listitem');
    await expect(cards).toHaveCount(6);
    await expect(page.getByRole('table')).toHaveCount(0);
    await expect(cards.nth(2)).toContainText('from another platform');
    await expect(cards.nth(2).locator('dt')).toHaveText(['size', 'version', 'state']);
    await expect(cards.nth(2).locator('dd')).toHaveText(['1.2 GB', 'v0.6.0', 'whole']);
    // A version that isn't known is left out, and said under the date.
    await expect(cards.nth(4).locator('dt')).toHaveText(['size', 'state']);
    await expect(cards.nth(4)).toContainText('version unknown');
    const wide = () => page.evaluate(() => [...document.querySelectorAll('.bkp, .bkp *, .nc-modal, .nc-modal *')].filter((el) => el.getBoundingClientRect().right > window.innerWidth + 0.5).map((el) => `${el.tagName}.${el.className}`));
    expect(await wide()).toEqual([]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
    await cards.nth(2).getByRole('button', { name: /^restore / }).click();
    await expect(dialog(page)).toBeVisible();
    expect(await wide()).toEqual([]);
  });
});

test.describe('R.C15 a backup, the claim and the settings', () => {
  test('R.C15 back up now sends one request, and says what was made', async ({ page }) => {
    let posts = 0;
    page.on('request', (req) => req.method() === 'POST' && req.url().endsWith('/api/portal/backups') && posts++);
    await open(page);
    const button = page.getByRole('button', { name: 'back up now' });
    await button.evaluate((el: HTMLButtonElement) => {
      el.click();
      el.click();
    });
    await expect(button).toBeDisabled();
    await expect(page.getByText('A backup was made: 1.3 GB.', { exact: true })).toBeVisible({ timeout: 15_000 });
    await expect(summary(page).first()).toHaveText(/ · 1\.3 GB$/);
    await expect(rows(page)).toHaveCount(7);
    await expect(button).toBeEnabled();
    expect(posts).toBe(1);
  });

  test('R.C15 look again reads the claim, and gives up after 2 minutes', async ({ page }) => {
    await page.clock.install();
    await open(page);
    const button = page.getByRole('button', { name: 'look again' });
    await page.route('**/api/portal/backups/look', (route) => route.fulfill({ status: 202, json: { request: 'never-answered' } }));
    await button.click();
    await expect(button).toBeDisabled();
    await page.clock.runFor(60_000);
    await expect(button).toBeDisabled();
    await page.clock.runFor(61_000);
    await expect(button).toBeEnabled();

    await page.unroute('**/api/portal/backups/look');
    await button.click();
    await expect(button).toBeDisabled();
    await expect(async () => {
      await page.clock.runFor(3_000);
      await expect(button).toBeEnabled({ timeout: 200 });
    }).toPass({ timeout: 10_000 });
  });

  test('R.C15 the settings write what was changed, and a refusal stands under its field', async ({ page }) => {
    const written: unknown[] = [];
    page.on('request', (req) => req.method() === 'PATCH' && written.push(req.postDataJSON()));
    await open(page);
    await page.getByRole('button', { name: 'settings', exact: true }).click();
    await expect(dialog(page)).toContainText('backup settings');
    await expect(dialog(page)).toContainText('back up on a schedule');
    const save = dialog(page).getByRole('button', { name: 'save' });
    const often = dialog(page).getByRole('combobox');
    await expect(save).toBeDisabled();
    await expect(often.locator('option')).toHaveText(['every day', 'every 12 hours', 'every 6 hours', 'every week', 'another schedule']);
    await expect(often).toHaveValue('daily');

    await often.selectOption('other');
    const schedule = dialog(page).getByLabel('schedule', { exact: true });
    await expect(dialog(page)).toContainText("A cron schedule, in the cluster's time zone.");
    await schedule.fill(' ');
    await save.click();
    await expect(dialog(page)).toContainText('This is not a cron schedule.');
    expect(written).toEqual([]);

    await schedule.fill('30 2 * * *');
    await dialog(page).getByRole('spinbutton').fill('400');
    await save.click();
    await expect(dialog(page)).toContainText('A number from 1 to 365.');
    await dialog(page).getByRole('spinbutton').fill('14');
    await save.click();
    await expect(dialog(page)).toHaveCount(0);
    await expect(summary(page)).toHaveText([/GB$/, /^claim backups/, "30 2 * * *, the cluster's time", 'the newest 14']);
    expect(written).toEqual([
      { schedule: '30 2 * * *', retention: 400 },
      { schedule: '30 2 * * *', retention: 14 },
    ]);
  });
});

test.describe('R.C15 the schedule’s time zone', () => {
  // The next run the mock reports, as the browser, in Tokyo, writes it.
  test.use({ timezoneId: 'Asia/Tokyo' });

  test('the schedule names its zone, and the next backup is in the browser’s', async ({ page, request, mock }) => {
    await open(page, '&backups=zone');
    await expect(page.locator('.bkp__summary dt')).toHaveText(['last backup', 'where', 'schedule', 'next backup', 'kept']);
    await expect(summary(page).nth(2)).toHaveText('every day at 00:00, Europe/Zurich');
    const { nextRun } = (await (await request.get(`${mock}/api/portal/backups`, { headers: { cookie: 'mock-backups=zone' } })).json()) as { nextRun: string };
    // 23:00 in UTC is 08:00 the next day in Tokyo.
    const day = new Date(Date.parse(nextRun) + 9 * 60 * 60_000);
    const month = day.toLocaleString('en-GB', { month: 'long', timeZone: 'UTC' });
    await expect(summary(page).nth(3)).toHaveText(`${day.getUTCDate()} ${month} ${day.getUTCFullYear()}, 08:00`);
  });

  test('a refused zone is said, with the operator’s words under details', async ({ page }) => {
    await open(page, '&backups=zone-refused');
    await expect(page.locator('.bkp__summary dt')).toHaveText(['last backup', 'where', 'schedule', 'kept', 'time zone']);
    await expect(summary(page).nth(2)).toHaveText("30 2 * * *, the cluster's time");
    const refused = summary(page).nth(4);
    await expect(refused).toContainText('refused');
    const said = refused.locator('.bkp__detail');
    await expect(said).toBeHidden();
    await refused.getByText('details').click();
    await expect(said).toContainText('spec.backup.timeZone "Europe/Zuerich" is not a name of the time zone database');
  });

  test('the schedule that runs, apart the one that waits, and the settings keep the one asked for', async ({ page }) => {
    await open(page, '&backups=zone-waits');
    await expect(page.locator('.bkp__summary dt')).toHaveText(['last backup', 'where', 'schedule', 'next backup', 'kept', 'waiting schedule', 'time zone']);
    await expect(summary(page).nth(2)).toHaveText('every day at 00:00, Europe/Zurich');
    await expect(summary(page).nth(5)).toHaveText('30 2 * * *');
    await expect(summary(page).nth(6)).toContainText('refused');
    await page.getByRole('button', { name: 'settings', exact: true }).click();
    await expect(dialog(page).getByRole('combobox')).toHaveValue('other');
    await expect(dialog(page).getByLabel('schedule', { exact: true })).toHaveValue('30 2 * * *');
  });

  test('a schedule that names its zone, an interval, and the first backup to come', async ({ page }) => {
    await open(page, '&backups=zone-own');
    await expect(summary(page).nth(2)).toHaveText('30 2 * * *, Asia/Tokyo');
    await page.getByRole('button', { name: 'settings', exact: true }).click();
    await expect(dialog(page)).toContainText('A cron schedule, in Asia/Tokyo.');
    await open(page, '&backups=every');
    await expect(summary(page).nth(2)).toHaveText('@every 5h');
    // No backup yet: when the first runs is said once, as next backup.
    await open(page, '&backups=zone-none');
    await expect(page.locator('.bkp__summary dt').nth(3)).toHaveText('next backup');
    await expect(main(page)).toContainText('Moving from another machine?');
    await expect(main(page)).not.toContainText('The first backup runs');
  });

  test('saving a schedule sends no time zone, and the page keeps saying it', async ({ page }) => {
    const written: unknown[] = [];
    page.on('request', (req) => req.method() === 'PATCH' && written.push(req.postDataJSON()));
    await open(page, '&backups=zone');
    await page.getByRole('button', { name: 'settings', exact: true }).click();
    await dialog(page).getByRole('combobox').selectOption('other');
    await expect(dialog(page)).toContainText('A cron schedule, in Europe/Zurich.');
    await dialog(page).getByLabel('schedule', { exact: true }).fill('30 2 * * *');
    await dialog(page).getByRole('button', { name: 'save' }).click();
    await expect(dialog(page)).toHaveCount(0);
    await expect(summary(page).nth(2)).toHaveText('30 2 * * *, Europe/Zurich');
    expect(written).toEqual([{ schedule: '30 2 * * *' }]);
  });
});

test.describe('R.C15 the restore dialog', () => {
  test('R.C15 restore is off until the platform’s name is typed, to the letter', async ({ page }) => {
    let posts = 0;
    page.on('request', (req) => req.method() === 'POST' && posts++);
    await open(page);
    await restoreOf(page, 1).click();
    await expect(dialog(page)).toContainText(/restore from \d{1,2} \w+ \d{4}, \d{2}:\d{2}\?/);
    // A date keeps its case where the design system lowercases a title.
    await expect(dialog(page).locator('.nc-modal__title')).toHaveCSS('text-transform', 'none');
    await expect(dialog(page).locator('.bkp__lines p')).toHaveText([
      'The platform goes down for a few minutes.',
      "Its databases are set back to this backup: the accounts, the watch history, the lists, the catalog and the portal's settings as they were then. Everything written since is lost.",
      "The library's files are not set back.",
      'Whoever signed in after this backup was made signs in again.',
    ]);
    await expect(dialog(page)).toContainText(`type the platform's name, ${PLATFORM}, to restore`);
    await expect(name(page)).toBeFocused();
    await expect(confirm(page)).toBeDisabled();
    for (const typed of ['media.example', 'Media.example.org', `${PLATFORM} `]) {
      await name(page).fill(typed);
      await expect(confirm(page)).toBeDisabled();
      await name(page).press('Enter');
    }
    await name(page).fill(PLATFORM);
    await expect(confirm(page)).toBeEnabled();
    await dialog(page).getByRole('button', { name: 'cancel' }).click();
    await expect(dialog(page)).toHaveCount(0);
    expect(posts).toBe(0);

    // Opened again, it starts empty.
    await restoreOf(page, 1).click();
    await expect(name(page)).toHaveValue('');
  });

  test('R.C15 a double press sends one request', async ({ page }) => {
    let posts = 0;
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route(RESTORE, async (route) => {
      posts++;
      await held;
      await route.fallback();
    });
    await open(page);
    await restoreOf(page, 1).click();
    await name(page).fill(PLATFORM);
    await confirm(page).evaluate((el: HTMLButtonElement) => {
      el.click();
      el.click();
    });
    await name(page).press('Enter');
    await name(page).press('Enter');
    await expect(dialog(page).getByRole('button', { name: 'cancel' })).toBeDisabled();
    await page.keyboard.press('Escape');
    await expect(dialog(page)).toBeVisible();
    // The press reads before it sends.
    await expect.poll(() => posts).toBe(1);
    release();
    await expect(title(page)).toHaveText('restoring');
    expect(posts).toBe(1);
  });

  test('R.C15 a refusal is said in the dialog, and the restore can be asked again', async ({ page }) => {
    let posts = 0;
    await page.route(RESTORE, (route) =>
      ++posts === 1
        ? route.fulfill({ status: 409, json: { error: 'backups_running', message: 'A backup already runs.', detail: 'Job zaentrum-backup-7qd2x is active' } })
        : route.fallback(),
    );
    await open(page);
    await restoreOf(page, 1).click();
    await name(page).fill(PLATFORM);
    await confirm(page).click();
    await expect(dialog(page).locator('.nc-strip')).toContainText('A backup already runs.');
    await expect(dialog(page).locator('.nc-strip')).toContainText('zaentrum-backup-7qd2x');
    await expect(name(page)).toHaveValue(PLATFORM);
    await confirm(page).click();
    await expect(title(page)).toHaveText('restoring');
    expect(posts).toBe(2);
  });

  test('R.C15 a backup of a newer version offers no restore', async ({ page }) => {
    await open(page);
    await restoreOf(page, 3).click();
    await expect(dialog(page)).toContainText('This backup was made by v0.7.0, which is newer than this platform (v0.6.0). Update the platform first.');
    await expect(name(page)).toHaveCount(0);
    await expect(confirm(page)).toHaveCount(0);
    await expect(dialog(page).getByRole('button', { name: 'cancel' })).toBeVisible();
  });

  test('R.C15 a backup whose version is unknown needs the box ticked, and another platform’s says so', async ({ page }) => {
    await open(page);
    await restoreOf(page, 4).click();
    const box = dialog(page).getByRole('checkbox', { name: 'Restore although its version is unknown.' });
    await name(page).fill(PLATFORM);
    await expect(confirm(page)).toBeDisabled();
    await box.check();
    await expect(confirm(page)).toBeEnabled();
    await dialog(page).getByRole('button', { name: 'cancel' }).click();

    await restoreOf(page, 2).click();
    await expect(dialog(page).locator('.bkp__lines p').last()).toHaveText('This backup is from another platform. Afterwards, sign in with an account of that platform.');
    await name(page).fill(PLATFORM);
    const sent = page.waitForRequest((req) => req.method() === 'POST' && req.url().endsWith('/restore'));
    await confirm(page).click();
    expect((await sent).postDataJSON()).toEqual({ confirm: PLATFORM, anyVersion: false, lastRestore: '' });
  });
});

// The dates are the browser's; the schedule's time of day is the cluster's,
// which the mock's is UTC, and is named so.
test.describe('R.C15 in a time zone that is not the cluster’s', () => {
  test.use({ timezoneId: 'Asia/Kolkata' });

  test('R.C15 a backup made at the cluster’s midnight reads 05:30, and the schedule says whose midnight it is', async ({ page }) => {
    await open(page);
    await expect(rows(page).nth(0).locator('td').first()).toHaveText(/, 05:30$/);
    await expect(summary(page).first()).toHaveText(/, 05:30 · 1\.2 GB$/);
    await expect(summary(page).nth(2)).toHaveText("every day at 00:00, the cluster's time");

    await open(page, '&backups=none');
    await expect(main(page)).toContainText("The first backup runs at 00:00, the cluster's time.");
  });

  test('R.C15 a schedule typed in the settings is written as it was typed', async ({ page }) => {
    await open(page);
    await page.getByRole('button', { name: 'settings' }).click();
    await dialog(page).getByLabel('how often').selectOption('other');
    await dialog(page).getByLabel('schedule', { exact: true }).fill('30 2 * * *');
    const written = page.waitForRequest((req) => req.method() === 'PATCH');
    await dialog(page).getByRole('button', { name: 'save' }).click();
    expect((await written).postDataJSON()).toEqual({ schedule: '30 2 * * *' });
    await expect(summary(page).nth(2)).toHaveText("30 2 * * *, the cluster's time");
  });
});

test.describe('R.C15 the restoring page', () => {
  test('R.C15 a page opened before the restore is taken up shows the restoring page', async ({ page, request, mock }) => {
    await page.clock.install();
    const doc = await documentOf(request, mock);
    const asked = `${doc.backups[1].name}#harness`;
    const state = await platform(page);
    await open(page, '&backups=restore-asked');
    await expect(title(page)).toHaveText('restoring');
    // Refused once it is taken up: the page comes back.
    state.stands = says({ ...doc, restore: { request: asked, result: 'Refused', reason: 'NotOnClaim', message: 'refused: nothing was changed' } });
    await tick(page, state);
    await expect(title(page)).toHaveText('backups');
  });

  test('R.C15 it stays while nothing answers, and offers sign in once portal-api and the sign-in service answer', async ({ page, request, mock }) => {
    await page.clock.install();
    const doc = await documentOf(request, mock);
    const state = await platform(page);
    // The sign-in service answers: portal-api alone is away.
    let signIn = 200;
    await page.route(DISCOVERY, (route) => route.fulfill({ status: signIn, json: {} }));
    await open(page);
    const request_ = await restore(page);
    await expect(main(page)).toContainText('Keep this page open, or come back later.');

    // Asked every 10 seconds, not sooner.
    let before = state.asked;
    await page.clock.runFor(8_000);
    expect(state.asked).toBe(before);

    // First, while the platform has not been away yet: the restore before this
    // one, which the status holds until the operator takes this one up.
    const waits = { ...doc, restoreAsked: request_ };
    for (const stands of [says({ ...waits, restore: { request: 'another#1', result: 'Succeeded' } }), down, gone, says({ ...waits, restore: null }), says({ available: false, reason: 'no-operator' })]) {
      state.stands = stands;
      await tick(page, state);
      await tick(page, state);
      await expect(title(page)).toHaveText('restoring');
    }
    // It has been away: it is said to be down from here on.
    await expect(main(page)).toContainText('The platform is down while its databases are set back. This takes a few minutes.');

    // portal-api answers again, but signing in would lead nowhere yet.
    signIn = 503;
    state.stands = unsigned;
    await tick(page, state);
    await tick(page, state);
    await expect(title(page)).toHaveText('restoring');
    signIn = 200;
    await tick(page, state);
    await expect(main(page)).toContainText('The restore has ended. Sign in to see how it went.');
    await expect(title(page)).toHaveText('backups');
    await expect(page.getByRole('button', { name: 'sign in' })).toBeVisible();

    // Nothing more is asked.
    before = state.asked;
    await page.clock.runFor(30_000);
    expect(state.asked).toBe(before);
    const said = page.waitForEvent('console', (m) => m.text() === 'harness: signinRedirect /portal/backups');
    await page.getByRole('button', { name: 'sign in' }).click();
    await said;
  });

  test('R.C15 an answer that says the restore ended offers sign in, and a sign-in that fails leaves the page', async ({ page, request, mock }) => {
    await page.clock.install();
    const doc = await documentOf(request, mock);
    const state = await platform(page);
    await open(page, '&signin=unreachable');
    const asked = await restore(page);
    state.stands = says({ ...doc, restore: { request: asked, result: 'Succeeded' } });
    await tick(page, state);
    const button = page.getByRole('button', { name: 'sign in' });
    await button.click();
    await page.clock.runFor(1_000);
    await expect(main(page)).toContainText("Can't reach the server.");
    await expect(main(page)).toContainText('The restore has ended. Sign in to see how it went.');
    await page.evaluate(() => (window.harnessSignIn = 'reachable'));
    const said = page.waitForEvent('console', (m) => m.text() === 'harness: signinRedirect /portal/backups');
    await button.click();
    await said;
  });

  test('R.C15 a restore found running on opening is followed, and a refused one comes back to the page', async ({ page, request, mock }) => {
    await page.clock.install();
    const doc = await documentOf(request, mock);
    const set = doc.backups[1].name as string;
    const state = await platform(page);
    state.stands = says({ ...doc, restore: { request: `${set}#elsewhere`, result: 'Running' } });
    await open(page);
    await expect(title(page)).toHaveText('restoring');
    state.stands = says({ ...doc, restore: { request: `${set}#elsewhere`, result: 'Refused', reason: 'NotOnClaim', message: 'refused: nothing was changed' } });
    await tick(page, state);
    await expect(title(page)).toHaveText('backups');
    await expect(rows(page)).toHaveCount(6);
    await expect(page.locator('.bkp__last .nc-strip')).toContainText("was refused: The backups' claim does not hold it. Nothing was changed.");
  });
});
