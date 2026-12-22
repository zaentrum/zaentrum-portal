// R.C15, what keeps a restore from happening twice or to the wrong backup: the
// restore's dialog, the answer to it that does not come, and the restoring
// page. In a real browser against the mock portal-api (harness/mock-backups.mjs);
// where a test says how the platform stands, it answers the page's requests
// itself.
import { platform, tick } from './asked';
import { expect, test, type APIRequestContext, type Page, type Route } from './test';

const PLATFORM = 'media.example.org';
const RESTORE = '**/api/portal/backups/*/restore';
const DISCOVERY = '**/auth/realms/zaentrum/.well-known/openid-configuration';

const open = (page: Page, query = '') => page.goto(`/?view=shell&at=%2Fbackups${query}`);
const title = (page: Page) => page.getByRole('heading', { level: 1 });
const rows = (page: Page) => page.getByRole('table').locator('tbody tr');
const restoreOf = (page: Page, row: number) => rows(page).nth(row).getByRole('button', { name: /^restore / });
const dialog = (page: Page) => page.getByRole('dialog');
const confirm = (page: Page) => dialog(page).getByRole('button', { name: 'restore', exact: true });
const name = (page: Page) => dialog(page).getByRole('textbox');
const refusal = (page: Page) => dialog(page).locator('.nc-strip');
const said = (page: Page) => page.locator('.bkp__said');
const signIn = (page: Page) => page.getByRole('button', { name: 'sign in' });
// Whether the keyboard is in the dialog.
const inDialog = (page: Page) => page.evaluate(() => !!document.activeElement?.closest('[role=dialog]'));

const documentOf = async (request: APIRequestContext, mock: string) => (await request.get(`${mock}/api/portal/backups`)).json();

const down = (route: Route) => route.fulfill({ status: 503, body: 'Service Unavailable' });
const unsigned = (route: Route) => route.fulfill({ status: 401, body: '' });
const says = (doc: unknown) => (route: Route) => route.fulfill({ json: doc });

async function fill(page: Page, row = 1) {
  await restoreOf(page, row).click();
  await name(page).fill(PLATFORM);
}

async function restore(page: Page, row = 1) {
  await fill(page, row);
  const taken = page.waitForResponse((res) => res.url().endsWith('/restore') && res.request().method() === 'POST');
  await confirm(page).click();
  const { request } = (await (await taken).json()) as { request: string };
  await expect(title(page)).toHaveText('restoring');
  return request;
}

// posts counts the restores asked for, and answers each as the test says:
// answer(n, route) for the n-th.
async function posts(page: Page, answer: (n: number, route: Route) => Promise<unknown>) {
  const sent = { count: 0 };
  await page.route(RESTORE, (route) => answer(++sent.count, route));
  return sent;
}

test.describe('R.C15 the restore’s dialog keeps to its backup', () => {
  test('R.C15 after a refusal the keyboard stays in the dialog', async ({ page }) => {
    await posts(page, (_n, route) => route.fulfill({ status: 409, json: { error: 'backups_running', message: 'A backup already runs.' } }));
    await open(page);
    await fill(page);
    await confirm(page).focus();
    await page.keyboard.press('Enter');
    await expect(refusal(page)).toBeVisible();
    expect(await inDialog(page)).toBe(true);
    for (let i = 0; i < 12; i++) {
      await page.keyboard.press('Tab');
      expect(await inDialog(page), `after ${i + 1} times Tab`).toBe(true);
    }
  });

  test('R.C15 the settings’ dialog keeps the keyboard after a refusal too', async ({ page }) => {
    await open(page);
    await page.getByRole('button', { name: 'settings' }).click();
    await dialog(page).getByLabel('keep').fill('400');
    await dialog(page).getByRole('button', { name: 'save' }).focus();
    await page.keyboard.press('Enter');
    await expect(dialog(page)).toContainText('A number from 1 to 365.');
    expect(await inDialog(page)).toBe(true);
  });

  test('R.C15 another backup’s dialog starts empty, whatever the last one held', async ({ page }) => {
    await posts(page, (_n, route) => route.fulfill({ status: 409, json: { error: 'backups_running', message: 'A backup already runs.' } }));
    await open(page);
    await restoreOf(page, 4).click();
    await dialog(page).getByRole('checkbox').check();
    await name(page).fill(PLATFORM);
    await confirm(page).click();
    await expect(refusal(page)).toBeVisible();
    const before = await dialog(page).locator('.nc-modal__title').textContent();
    // A screen reader reaches what is behind the dialog: its click opens the
    // other backup's.
    await restoreOf(page, 1).evaluate((button: HTMLButtonElement) => button.click());
    await expect(dialog(page).locator('.nc-modal__title')).not.toHaveText(before!);
    await expect(name(page)).toHaveValue('');
    await expect(refusal(page)).toHaveCount(0);
    await expect(confirm(page)).toBeDisabled();
  });
});

test.describe('R.C15 a restore whose answer does not come is not asked for twice', () => {
  // The cluster took the request, and the page never learns it.
  const lost = async (route: Route) => {
    await route.fetch();
    await route.abort();
  };
  const badGateway = async (route: Route) => {
    await route.fetch();
    await route.fulfill({ status: 502, body: '<html>bad gateway</html>' });
  };
  // portal-api's own words for a write the cluster may have taken.
  const noAnswer = async (route: Route) => {
    await route.fetch();
    await route.fulfill({
      status: 502,
      json: { error: 'cluster_unexpected_answer', message: "The cluster didn't answer as expected." },
    });
  };

  for (const [how, answer] of [
    ['the answer is lost', lost],
    ['a 502 answers after the write', badGateway],
    ['portal-api says the cluster did not answer', noAnswer],
  ] as const) {
    test(`R.C15 ${how}: the page reads again and follows the restore`, async ({ page }) => {
      const sent = await posts(page, (_n, route) => answer(route));
      await open(page);
      await fill(page);
      await confirm(page).click();
      await expect(title(page)).toHaveText('restoring');
      await expect(dialog(page)).toHaveCount(0);
      expect(sent.count).toBe(1);
    });
  }

  test('R.C15 the first restore had already ended when the page reads again: it is followed, not asked for once more', async ({ page, request, mock }) => {
    await page.clock.install();
    const doc = await documentOf(request, mock);
    const state = await platform(page);
    await page.route(DISCOVERY, (route) => route.fulfill({ json: {} }));
    const set = doc.backups[1].name as string;
    const sent = await posts(page, async (_n, route) => {
      state.stands = says({ ...doc, restore: { request: `${set}#taken`, result: 'Succeeded' } });
      await route.abort();
    });
    await open(page);
    await fill(page);
    await confirm(page).click();
    await expect(title(page)).toHaveText('restoring');
    await tick(page, state);
    await expect(signIn(page)).toBeVisible();
    await expect(dialog(page)).toHaveCount(0);
    expect(sent.count).toBe(1);
  });

  test('R.C15 while nothing can be read, the name is typed again and the page asks first', async ({ page, request, mock }) => {
    await page.clock.install();
    const doc = await documentOf(request, mock);
    const state = await platform(page);
    const set = doc.backups[1].name as string;
    const sent = await posts(page, async (_n, route) => {
      state.stands = down;
      await route.abort();
    });
    await open(page);
    await fill(page);
    await confirm(page).click();
    await expect(refusal(page)).toContainText("Can't reach the server.");
    await expect(name(page)).toHaveValue('');
    await expect(confirm(page)).toBeDisabled();
    // Still nothing to read: nothing is sent.
    await name(page).fill(PLATFORM);
    await confirm(page).click();
    await expect(name(page)).toHaveValue('');
    expect(sent.count).toBe(1);
    // The platform has restored and is back: the next press reads that first.
    state.stands = says({ ...doc, restore: { request: `${set}#taken`, result: 'Succeeded' } });
    await name(page).fill(PLATFORM);
    await confirm(page).click();
    await expect(title(page)).toHaveText('restoring');
    expect(sent.count).toBe(1);
  });

  test('R.C15 the page reads on until it can, and follows the restore it finds', async ({ page, request, mock }) => {
    await page.clock.install();
    const doc = await documentOf(request, mock);
    const state = await platform(page);
    const set = doc.backups[1].name as string;
    await posts(page, async (_n, route) => {
      state.stands = down;
      await route.abort();
    });
    await open(page);
    await fill(page);
    await confirm(page).click();
    await expect(refusal(page)).toBeVisible();
    state.stands = says({ ...doc, restore: { request: `${set}#taken`, result: 'Running' } });
    await tick(page, state);
    await expect(title(page)).toHaveText('restoring');
  });

  test('R.C15 nothing was written: the name is typed again, and the restore is asked for', async ({ page }) => {
    const sent = await posts(page, (n, route) => (n === 1 ? route.abort() : route.fallback()));
    await open(page);
    await fill(page);
    await confirm(page).click();
    await expect(refusal(page)).toBeVisible();
    await expect(name(page)).toHaveValue('');
    await name(page).fill(PLATFORM);
    await confirm(page).click();
    await expect(title(page)).toHaveText('restoring');
    expect(sent.count).toBe(2);
  });

  test('R.C15 a named refusal keeps what was typed', async ({ page }) => {
    await posts(page, (_n, route) => route.fulfill({ status: 409, json: { error: 'backups_running', message: 'A backup already runs.' } }));
    await open(page);
    await fill(page);
    await confirm(page).click();
    await expect(refusal(page)).toBeVisible();
    await expect(name(page)).toHaveValue(PLATFORM);
    await expect(confirm(page)).toBeEnabled();
  });
});

test.describe('R.C15 a restore another admin has made meanwhile', () => {
  test('R.C15 every press reads first: it is shown, and nothing is sent', async ({ page, request, mock }) => {
    await page.clock.install();
    const doc = await documentOf(request, mock);
    const state = await platform(page);
    const bodies: unknown[] = [];
    await page.route(RESTORE, (route) => {
      bodies.push(route.request().postDataJSON());
      return route.fallback();
    });
    await open(page);
    await fill(page);
    // Theirs ran and ended while this page was idle.
    const theirs = `${doc.backups[3].name}#theirs`;
    state.stands = says({ ...doc, restore: { request: theirs, result: 'Succeeded', finishedAt: '2026-11-20T01:00:00Z' } });
    await confirm(page).click();
    await expect(refusal(page)).toContainText(/the last restore: Restored from .+, on .+\./);
    await expect(name(page)).toHaveValue('');
    await expect(confirm(page)).toBeDisabled();
    expect(bodies).toEqual([]);
    // Seen: the name typed again, it is asked for, naming the one seen.
    await name(page).fill(PLATFORM);
    await confirm(page).click();
    await expect(title(page)).toHaveText('restoring');
    expect(bodies).toEqual([{ confirm: PLATFORM, anyVersion: false, lastRestore: theirs }]);
  });

  test('R.C15 a press while nothing can be read sends nothing, and says so', async ({ page }) => {
    const state = await platform(page);
    const sent = await posts(page, (_n, route) => route.fallback());
    await open(page);
    await fill(page);
    state.stands = down;
    await confirm(page).click();
    await expect(refusal(page)).toBeVisible();
    await expect(name(page)).toHaveValue(PLATFORM);
    await expect(confirm(page)).toBeEnabled();
    expect(sent.count).toBe(0);
  });
});

test.describe('R.C15 the restoring page', () => {
  for (const [what, body] of [
    ['an empty body', ''],
    ['null', 'null'],
  ] as const) {
    test(`R.C15 a 200 with ${what} is read as still restoring`, async ({ page }) => {
      await page.clock.install();
      const state = await platform(page);
      await page.route(DISCOVERY, (route) => route.fulfill({ json: {} }));
      await open(page);
      await restore(page);
      state.stands = (route) => route.fulfill({ status: 200, contentType: 'application/json', body });
      await tick(page, state);
      await tick(page, state);
      await expect(title(page)).toHaveText('restoring');
      state.stands = unsigned;
      await tick(page, state);
      await expect(signIn(page)).toBeVisible();
    });
  }

  test('R.C15 after the platform was away, another restore that has ended says this one has', async ({ page, request, mock }) => {
    await page.clock.install();
    const doc = await documentOf(request, mock);
    const state = await platform(page);
    await page.route(DISCOVERY, (route) => route.fulfill({ json: {} }));
    await open(page);
    await restore(page);
    state.stands = down;
    await tick(page, state);
    state.stands = says({ ...doc, restore: { request: 'another#1', result: 'Succeeded' } });
    await tick(page, state);
    await expect(signIn(page)).toBeVisible();
  });

  for (const [what, restoreNow] of [
    ['a later restore has ended meanwhile', { request: 'another#1', result: 'Succeeded' }],
    ['the request is gone and there was none before', null],
  ] as const) {
    test(`R.C15 ${what}: the restoring page does not stay`, async ({ page, request, mock }) => {
      await page.clock.install();
      const doc = await documentOf(request, mock);
      const state = await platform(page);
      await open(page);
      await restore(page);
      // portal-api has answered all along: nothing was restored from here.
      state.stands = says({ ...doc, restore: restoreNow, restoreAsked: '' });
      await tick(page, state);
      await expect(title(page)).toHaveText('backups');
      await expect(rows(page)).toHaveCount(6);
    });
  }

  test('R.C15 the request is gone after the platform was away: the restore has ended', async ({ page, request, mock }) => {
    await page.clock.install();
    const doc = await documentOf(request, mock);
    const state = await platform(page);
    await page.route(DISCOVERY, (route) => route.fulfill({ json: {} }));
    await open(page);
    await restore(page);
    state.stands = down;
    await tick(page, state);
    state.stands = says({ ...doc, restore: null, restoreAsked: '' });
    await tick(page, state);
    await expect(signIn(page)).toBeVisible();
  });

  test('R.C15 the keyboard and a screen reader are told of both its states', async ({ page }) => {
    await page.clock.install();
    const state = await platform(page);
    await page.route(DISCOVERY, (route) => route.fulfill({ json: {} }));
    await open(page);
    // There before there is anything to say: a region that arrives with its
    // words is not read.
    await expect(said(page)).toHaveAttribute('role', 'status');
    await expect(said(page)).toHaveText('');
    await said(page).evaluate((el) => el.setAttribute('data-there', 'before'));
    await restore(page);
    await expect(title(page)).toBeFocused();
    await page.clock.runFor(500);
    await expect(said(page)).toHaveText('Keep this page open, or come back later.');
    state.stands = down;
    await tick(page, state);
    await page.clock.runFor(500);
    await expect(said(page)).toHaveText('The platform is down while its databases are set back. This takes a few minutes. Keep this page open, or come back later.');
    await expect(said(page)).toHaveAttribute('data-there', 'before');
    state.stands = unsigned;
    await tick(page, state);
    await expect(signIn(page)).toBeFocused();
    await page.clock.runFor(500);
    await expect(said(page)).toHaveText('The restore has ended. Sign in to see how it went.');
    await expect(said(page)).toHaveAttribute('data-there', 'before');
    // Said once.
    await expect(page.getByRole('main').getByRole('status').filter({ hasText: 'The restore has ended.' })).toHaveCount(1);
  });
});

test.describe('R.C15 dialogs', () => {
  test('R.C15 a click beside the dialog does not throw changed settings away', async ({ page }) => {
    await open(page);
    const beside = () => page.locator('.nc-modal__backdrop').click({ position: { x: 10, y: 10 } });
    await page.getByRole('button', { name: 'settings' }).click();
    await beside();
    await expect(dialog(page)).toHaveCount(0);
    await page.getByRole('button', { name: 'settings' }).click();
    await dialog(page).getByLabel('keep').fill('30');
    await beside();
    await expect(dialog(page).getByLabel('keep')).toHaveValue('30');
  });

  for (const which of ['restore', 'settings'] as const) {
    test(`R.C15 a restore started elsewhere closes the ${which} dialog`, async ({ page, request, mock }) => {
      await page.clock.install();
      const doc = await documentOf(request, mock);
      const state = await platform(page);
      // A reading that is not answered keeps the page asking.
      await page.route('**/api/portal/backups/look', (route) => route.fulfill({ status: 202, json: { request: 'never' } }));
      await open(page);
      await page.getByRole('button', { name: 'look again' }).click();
      if (which === 'restore') await restoreOf(page, 1).click();
      else await page.getByRole('button', { name: 'settings' }).click();
      await expect(dialog(page)).toHaveCount(1);
      state.stands = says({ ...doc, restore: { request: 'elsewhere#1', result: 'Running' } });
      await page.clock.runFor(3_000);
      await expect(title(page)).toHaveText('restoring');
      // Refused, it changed nothing: the page comes back without the dialog.
      state.stands = says({ ...doc, restore: { request: 'elsewhere#1', result: 'Refused', reason: 'Refused' } });
      await tick(page, state);
      await expect(title(page)).toHaveText('backups');
      await expect(dialog(page)).toHaveCount(0);
    });
  }

  test('R.C15 a restore refused because one runs shows the one that runs', async ({ page, request, mock }) => {
    const doc = await documentOf(request, mock);
    const state = await platform(page);
    await posts(page, async (_n, route) => {
      state.stands = says({ ...doc, restore: { request: 'elsewhere#1', result: 'Running' } });
      await route.fulfill({ status: 409, json: { error: 'restore_running', message: 'A restore already runs.' } });
    });
    await open(page);
    await fill(page);
    await confirm(page).click();
    await expect(title(page)).toHaveText('restoring');
    await expect(dialog(page)).toHaveCount(0);
  });

  test('R.C15 the dialog’s text grows with the person’s text size', async ({ page }) => {
    await open(page);
    await restoreOf(page, 1).click();
    const line = dialog(page).locator('.bkp__lines p').first();
    await expect(line).toHaveCSS('font-size', '14px');
    await page.evaluate(() => (document.documentElement.style.fontSize = '200%'));
    await expect(line).toHaveCSS('font-size', '28px');
  });
});
