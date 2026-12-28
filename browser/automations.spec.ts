// R.C38, the automations' pages, in a real browser: the pages inside the shell
// as the harness draws them, answered from the answers the server's tests hold
// (mock-automations.mjs). What no file holds is made of a file's answer on its
// way to the page, and says so where it is done.
import { expect, outlasting, test, type Page, type Route } from './test';

const open = (page: Page, at = '', query = '') =>
  page.goto(`/?view=shell&at=%2Fautomations${at ? `%2F${at}` : ''}&automations-on=1${query ? `&${query}` : ''}`);

const main = (page: Page) => page.getByRole('main');
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const card = (page: Page, name: string) => main(page).locator('section.automations__card').filter({ has: page.getByRole('heading', { level: 2, name, exact: true }) });
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const banner = (page: Page, text: string) => page.locator('.nc-strip').filter({ hasText: text });
const dialog = (page: Page) => page.getByRole('dialog');
const inDialog = (page: Page, name: string) => dialog(page).getByRole('button', { name, exact: true });
const state = (page: Page) => main(page).locator('.automations__heading .nc-status');
const row = (page: Page, name: string) => main(page).getByRole('row').filter({ has: page.getByText(name, { exact: true }) });
const fact = (page: Page, name: string) => card(page, 'automation').locator('dt', { hasText: new RegExp(`^${name}$`) }).locator('xpath=following-sibling::dd[1]');
const menu = async (page: Page, item: string) => {
  await main(page).getByRole('button', { name: /^automation: / }).click();
  await page.getByRole('menuitem', { name: item, exact: true }).click();
};

// What is sent to a route of the automations, as it is read.
function sent(page: Page): { method: string; path: string; body: unknown }[] {
  const all: { method: string; path: string; body: unknown }[] = [];
  page.on('request', (req) => {
    const url = new URL(req.url());
    if (req.method() !== 'GET' && url.pathname.startsWith('/api/portal/automations')) {
      all.push({ method: req.method(), path: url.pathname.slice('/api/portal/automations/'.length), body: req.postDataJSON() });
    }
  });
  return all;
}

// An answer of the mock's, changed on its way to the page.
const changed = (page: Page, url: string, change: (body: any) => void) =>
  page.route(
    url,
    outlasting(async (route: Route) => {
      if (route.request().method() !== 'GET') return route.fallback();
      const response = await route.fetch();
      const body = await response.json();
      change(body);
      await route.fulfill({ response, json: body });
    }),
  );
const questions = (name: string) => `**/api/portal/automations/${name}/changes*`;

test('R.C38 the tile stands where automations run, and opens the list', async ({ page }) => {
  await page.goto('/?view=shell&at=%2Fspaces%2Fsettings&automations-on=1');
  const tile = main(page).locator('[data-nc-tile]').filter({ has: page.getByText('automations', { exact: true }) });
  await expect(tile).toContainText('Flows, runs, decision points');
  await tile.click();
  await expect(h1(page)).toHaveAccessibleName('automations');
  await expect(page.locator('.nc-topbar__app-name')).toHaveText('automations');
  await expect(banner(page, 'automations off')).toHaveCount(0);
});

test('R.C38 where they are off there is no tile, and the address typed by hand says so', async ({ page }) => {
  const asked = page.waitForResponse((r) => new URL(r.url()).pathname === '/api/portal/automations');
  await page.goto('/?view=shell&at=%2Fspaces%2Fsettings');
  await asked;
  await expect(main(page).locator('[data-nc-tile]').filter({ has: page.getByText('storage', { exact: true }) })).toBeVisible();
  await expect(main(page).locator('[data-nc-tile]').filter({ has: page.getByText('automations', { exact: true }) })).toHaveCount(0);

  await page.goto('/?view=shell&at=%2Fautomations');
  await expect(h1(page)).toHaveAccessibleName('automations');
  await expect(banner(page, 'automations off')).toBeVisible();
  // The table stays, with its states.
  await expect(row(page, 'zaentrum.nightly-retry')).toContainText('waits for approval');
  await page.goto('/?view=shell&at=%2Fautomations%2Fown.sweep');
  await expect(banner(page, 'automations off')).toBeVisible();
});

test('R.C38 the app loads the pages when one is opened, for an admin alone', async ({ page }) => {
  await page.goto('/?view=app&at=%2Fautomations%2Fown.sweep');
  await expect(main(page).locator('.automations__heading .automations__name')).toHaveText('own.sweep');
  await page.goto('/?view=app&at=%2Fautomations&me=viewer');
  await expect(h1(page)).toHaveText('apps');
});

test('R.C38 the list: each with its title, full name, from, version and state, and the one left out', async ({ page }) => {
  await open(page);
  await expect(row(page, 'zaentrum.nightly-retry')).toContainText('platform');
  await expect(row(page, 'example.sweep')).toContainText('Example');
  await expect(row(page, 'own.sweep')).toContainText('draft');
  const left = row(page, 'zaentrum.closed');
  await expect(left).toContainText('left out');
  await expect(left.getByRole('link')).toHaveCount(0);
  await expect(left.getByText('line 12: automations: not open')).toBeHidden();
  await left.getByText('details', { exact: true }).click();
  await expect(left.getByText('line 12: automations: not open')).toBeVisible();
  await expect(page).toHaveURL(/automations(&|$|%2F)?/);
  await expect(h1(page)).toHaveAccessibleName('automations');

  await row(page, 'own.sweep').getByRole('link').click();
  await expect(main(page).locator('.automations__heading .automations__name')).toHaveText('own.sweep');
});

test('R.C38 the list: who paused each, and a newer version that waits', async ({ page }) => {
  await open(page, '', 'automations=paused');
  await expect(row(page, 'zaentrum.set').first()).toContainText('new 2');
  const mine = row(page, 'own.mine');
  await expect(mine).toContainText('admin');
  await expect(mine).toContainText('zaentrum.set');
  await expect(mine).toContainText('restore');
});

test('R.C38 the list on a phone: from, version and state stand under the title', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page);
  const first = row(page, 'zaentrum.nightly-retry');
  await expect(first).toContainText('waits for approval');
  await expect(main(page).getByRole('columnheader', { name: 'state' })).toHaveCount(0);
  // The table is as wide as its frame.
  await expect
    .poll(() =>
      page.locator('.automations__worklist').evaluate((frame) => {
        const table = frame.querySelector('table')!;
        const row = table.querySelector('tbody tr')!;
        const px = (el: Element) => Math.round(el.getBoundingClientRect().width);
        const gap = px(frame) - px(row);
        return gap <= 2 ? 'whole' : `frame ${px(frame)} table ${px(table)} ${getComputedStyle(table).display} row ${px(row)} ${[...row.children].map(px).join('+')} head ${[...table.querySelectorAll('thead th')].map((th) => `${th.textContent}:${px(th)}`).join(' ')}`;
      }),
    )
    .toBe('whole');
  await first.getByRole('link').click();
  await expect(state(page)).toHaveText(/waits for approval/);
});

test('R.C38 the list: none, no answer, and nothing for 0.4 seconds while loading', async ({ page }) => {
  await open(page, '', 'automations=none');
  await expect(main(page).getByRole('heading', { name: 'no automations' })).toBeVisible();

  await open(page, '', 'automations=down');
  await expect(main(page).getByRole('heading', { name: "couldn't load the automations" })).toBeVisible();
  await expect(main(page).getByText('bad gateway')).toBeHidden();
  await button(page, 'details').click();
  await expect(main(page).getByText('bad gateway')).toBeVisible();
  const again = page.waitForRequest((r) => new URL(r.url()).pathname === '/api/portal/automations');
  await button(page, 'try again').click();
  await again;

  await page.clock.install();
  await open(page, '', 'automations=slow');
  await expect(h1(page)).toHaveAccessibleName('automations');
  await expect(main(page).locator('.automations__block')).toHaveCount(0);
  await page.clock.runFor(500);
  await expect(main(page).locator('.automations__block')).toHaveCount(1);
});

test('R.C38 an automation’s page: what it is, may do, its steps and its versions', async ({ page }) => {
  await open(page, 'zaentrum.set', 'automations=paused');
  await expect(main(page).locator('.automations__heading .automations__name')).toHaveText('zaentrum.set');
  await expect(state(page)).toHaveText(/on/);
  await expect(fact(page, 'from')).toHaveText('platform');
  await expect(fact(page, 'version')).toHaveText('1new 2');
  await expect(card(page, 'parameters').locator('dt')).toHaveCount(7);
  await expect(card(page, 'may do').getByRole('row').nth(1)).toContainText('catalog');
  await expect(card(page, 'flow')).toContainText('steps');
  await expect(card(page, 'versions').locator('dt')).toHaveText(['2', '1']);
  await expect(card(page, 'sent to a model')).toContainText('none');
  // Nothing of what comes later is shown, not as off either.
  for (const later of ['run now', 'runs', 'edit', 'compare', 'new', 'import', 'export', 'open', 'publish']) {
    await expect(main(page).getByRole('button', { name: later, exact: true })).toHaveCount(0);
  }
  await expect(main(page).getByRole('tab')).toHaveCount(0);
  await expect(main(page).getByRole('switch')).toHaveCount(0);
});

test('R.C38 an automation’s page: its starts, one removed, one that can’t be read, and none there', async ({ page }) => {
  await open(page, 'zaentrum.nightly-retry');
  await expect(fact(page, 'starts').locator('li')).toHaveText(['every day, 03:00', 'by hand']);
  await expect(card(page, 'flow').locator('dd')).toHaveText('5');

  await open(page, 'example.sweep', 'automations=removed');
  await expect(state(page)).toHaveText(/removed/);
  await expect(main(page).locator('.automations__actions button')).toHaveCount(0);
  await expect(button(page, 'change')).toHaveCount(0);

  // No file holds one that can't be read: a fault on the file's answer.
  await changed(page, '**/api/portal/automations', (body) => {
    Object.assign(body.automations[0], { fault: { line: 3, code: 'tab' } });
  });
  await open(page);
  await expect(row(page, 'zaentrum.nightly-retry')).toContainText('line 3: tab: not allowed');
  await changed(page,'**/api/portal/automations/zaentrum.nightly-retry', (body) => {
    Object.assign(body, { fault: { line: 3, code: 'tab' }, definition: null, mayDo: null });
  });
  await open(page, 'zaentrum.nightly-retry');
  await expect(state(page)).toHaveText(/waits for approval/);
  await expect(fact(page, 'line 3')).toContainText('tab: not allowed');
  await expect(button(page, 'approve')).toHaveCount(0);

  await open(page, 'own.gone');
  await expect(main(page).getByRole('heading', { name: "couldn't load the automation" })).toBeVisible();
});

test('R.C30 approve: the question says what it may do, and a yes sends what was shown', async ({ page }) => {
  const all = sent(page);
  await open(page, 'zaentrum.set', 'automations=loaded');
  await button(page, 'approve').click();
  await expect(dialog(page).getByRole('heading').first()).toContainText('approve ');
  await expect(dialog(page).locator('.automations__name').first()).toHaveText('zaentrum.set');
  // Nothing was approved before: every field is a line, and each is new.
  const lines = dialog(page).getByRole('table', { name: 'changes' }).locator('tbody tr');
  await expect(lines).toHaveCount(39);
  await inDialog(page, 'approve').click();
  await expect(dialog(page)).toHaveCount(0);
  await expect(state(page)).toHaveText(/on/);
  await expect(button(page, 'approve')).toHaveCount(0);
  expect(all).toEqual([
    {
      method: 'POST',
      path: 'zaentrum.set/approve',
      body: { version: 1, hash: expect.stringMatching(/^200104c2/), declared: expect.stringMatching(/^10ddad40/) },
    },
  ]);
  await expect(h1(page)).toBeFocused();
});

test('R.C30 a newer version: each change with its old and its new value, and its path', async ({ page }) => {
  await open(page, 'zaentrum.set', 'automations=paused');
  await button(page, 'approve').click();
  const line = dialog(page).getByRole('table', { name: 'changes' }).locator('tbody tr');
  await expect(line).toHaveCount(1);
  await expect(line).toContainText('steps/only/command');
  await expect(line).toContainText('catalog failed');
  await expect(line).toContainText('catalog retry all');
  await expect(dialog(page).getByRole('table', { name: 'actions' }).locator('tbody tr')).toContainText('new');
});

test('R.C30 a command declared otherwise: the command with what it declared and declares', async ({ page }) => {
  await open(page, 'own.mine', 'automations=copied');
  await expect(state(page)).toHaveText(/waits for approval/);
  await button(page, 'approve').click();
  const line = dialog(page).getByRole('table', { name: 'changes' }).locator('tbody tr');
  await expect(line).toContainText('catalog retry all');
  await expect(line.locator('td').nth(2)).not.toContainText('title facts');
  await expect(line.locator('td').nth(3)).toContainText('title facts');
});

test('R.C30 a person’s data, and where it leaves the installation: a tick before the yes', async ({ page }) => {
  // No file asks a model or names a person's data: the file's question with both.
  await changed(page, questions('zaentrum.set'), (body) => {
    body.person = true;
    body.outside = true;
    body.mayDo.sends = ['person', 'title'];
  });
  const all = sent(page);
  await open(page, 'zaentrum.set', 'automations=paused');
  await button(page, 'approve').click();
  await expect(dialog(page).getByRole('table', { name: 'sent to a model' }).locator('tbody tr')).toHaveText([/data about a person.*outside/, /title facts.*outside/]);
  const tick = dialog(page).getByRole('checkbox', { name: 'data about a person: send' });
  await expect(tick).not.toBeChecked();
  await expect(inDialog(page, 'approve')).toBeDisabled();
  await tick.check();
  await inDialog(page, 'approve').click();
  await expect(dialog(page)).toHaveCount(0);
  expect(all[0].body).toMatchObject({ version: 2, outside: true, person: true });
});

test('R.C30 a changed script stands old beside new, and a long value opens whole', async ({ page }) => {
  const long = `catalog ${'very '.repeat(30)}long`;
  // No file has a script or a long value: both added to the file's changes.
  await changed(page, questions('zaentrum.set'), (body) => {
    body.changes.push({ path: 'steps/only/code', kind: 'script', lines: [{ kind: 'stayed', text: 'const a = 1' }, { kind: 'went', text: 'old()' }, { kind: 'came', text: 'fresh()' }] });
    body.changes.push({ path: 'remark', kind: 'new', new: long });
  });
  await open(page, 'zaentrum.set', 'automations=paused');
  await button(page, 'approve').click();
  const [old, now] = [dialog(page).getByRole('list', { name: 'old' }), dialog(page).getByRole('list', { name: 'new' })];
  await expect(old.locator('li code')).toHaveText(['const a = 1', 'old()']);
  await expect(now.locator('li code')).toHaveText(['const a = 1', 'fresh()']);
  expect((await old.boundingBox())!.x).toBeLessThan((await now.boundingBox())!.x);
  await expect(dialog(page).getByText(long, { exact: true })).toBeHidden();
  await dialog(page).getByText('show more').click();
  await expect(dialog(page).getByText(long, { exact: true })).toBeVisible();
});

test('R.C30 what changed meanwhile: the question as it is now, and no yes until it is opened again', async ({ page }) => {
  let refuse = true;
  // The server's refusal, from its file, to the first yes alone.
  await page.route('**/api/portal/automations/zaentrum.set/approve', (route) => {
    if (!refuse) return route.fallback();
    refuse = false;
    return route.fulfill({ status: 409, json: { error: 'changed-meanwhile', values: { at: '', by: '' } } });
  });
  await open(page, 'zaentrum.set', 'automations=paused');
  await button(page, 'approve').click();
  const again = page.waitForRequest((r) => r.url().includes('/changes?version=2'));
  await inDialog(page, 'approve').click();
  await again;
  await expect(dialog(page).locator('.nc-strip').filter({ hasText: 'question: outdated' })).toBeVisible();
  await expect(dialog(page).getByRole('table', { name: 'changes' }).locator('tbody tr')).toHaveCount(1);
  await expect(inDialog(page, 'approve')).toBeDisabled();
  await inDialog(page, 'cancel').click();
  await button(page, 'approve').click();
  await inDialog(page, 'approve').click();
  await expect(dialog(page)).toHaveCount(0);
  await expect(state(page)).toHaveText(/on/);
});

test('R.C30 two admins: one approves meanwhile, and the other is told the question is over', async ({ page, context }) => {
  const other = await context.newPage();
  await open(page, 'zaentrum.set', 'automations=paused');
  await open(other, 'zaentrum.set', 'automations=paused');
  await button(page, 'approve').click();
  await button(other, 'approve').click();
  await expect(inDialog(page, 'approve')).toBeEnabled();
  await inDialog(other, 'approve').click();
  await expect(dialog(other)).toHaveCount(0);
  await inDialog(page, 'approve').click();
  await expect(dialog(page)).toHaveCount(0);
  await expect(banner(page, 'question: outdated')).toBeVisible();
  await expect(button(page, 'approve')).toHaveCount(0);
  await expect(fact(page, 'version')).toHaveText('2');
});

test('R.C31 pause and resume, and who paused it', async ({ page }) => {
  await open(page, 'zaentrum.set', 'automations=paused');
  await button(page, 'pause').click();
  await expect(state(page)).toHaveText(/paused/);
  await expect(fact(page, 'paused by')).toHaveText('admin');
  await expect(button(page, 'pause')).toHaveCount(0);
  await button(page, 'resume').click();
  await expect(state(page)).toHaveText(/on/);
  await expect(button(page, 'resume')).toHaveCount(0);
});

test('R.C31 withdraw approval asks first, and says what happens', async ({ page }) => {
  const all = sent(page);
  await open(page, 'zaentrum.set', 'automations=paused');
  await menu(page, 'withdraw approval');
  await expect(dialog(page).locator('.automations__body > .automations__name')).toHaveText('zaentrum.set');
  await expect(dialog(page).locator('dt')).toHaveText(['runs', 'open questions', 'holds', 'begun actions', 'retiring']);
  await expect(dialog(page).locator('dd')).toHaveText(['stopped', 'default or hold', 'stay', 'continue', 'stops']);
  await inDialog(page, 'cancel').click();
  expect(all).toEqual([]);
  await menu(page, 'withdraw approval');
  await inDialog(page, 'withdraw approval').click();
  await expect(dialog(page)).toHaveCount(0);
  await expect(state(page)).toHaveText(/waits for approval/);
});

test('R.C31 a refusal is said in the words there are, with its code under details', async ({ page }) => {
  await page.route('**/api/portal/automations/zaentrum.set/pause', (route) => route.fulfill({ status: 409, json: { error: 'something-new' } }));
  await open(page, 'zaentrum.set', 'automations=paused');
  await button(page, 'pause').click();
  await expect(banner(page, 'pause: failed')).toBeVisible();
  await expect(main(page).getByText('something-new')).toBeHidden();
  await banner(page, 'pause: failed').getByRole('button', { name: 'details' }).click();
  await expect(main(page).getByText('something-new')).toBeVisible();
});

test('R.C32 copy: a title and a name, a taken one said, then the copy’s page', async ({ page }) => {
  const all = sent(page);
  await open(page, 'zaentrum.set', 'automations=paused');
  await menu(page, 'copy');
  await expect(inDialog(page, 'copy')).toBeDisabled();
  await dialog(page).getByLabel('title').fill('my set');
  // The name a copy of the file's mock has already.
  await page.route('**/api/portal/automations/zaentrum.set/copy', (route) => route.fulfill({ status: 409, json: { error: 'name-taken' } }), { times: 1 });
  await dialog(page).getByLabel('name').fill('set');
  await inDialog(page, 'copy').click();
  await expect(dialog(page).locator('.nc-strip')).toContainText('name: taken');
  await inDialog(page, 'copy').click();
  await expect(main(page).locator('.automations__heading .automations__name')).toHaveText('own.set');
  await expect(state(page)).toHaveText(/draft/);
  await expect(fact(page, 'copied from')).toContainText('zaentrum.set');
  expect(all.at(-1)).toEqual({ method: 'POST', path: 'zaentrum.set/copy', body: { title: 'my set', key: 'set' } });
});

test('R.C32 a copy’s first resume asks about the original, and says what stays paused', async ({ page }) => {
  const all = sent(page);
  await open(page, 'own.set', 'automations=copied');
  await button(page, 'resume').click();
  await expect(dialog(page).locator('.automations__body > .automations__name')).toHaveText('own.set');
  await expect(dialog(page).locator('dt')).toHaveText(['copy', 'original']);
  await expect(dialog(page)).toContainText('paused by the original');
  await expect(dialog(page)).toContainText('own.mine');
  await expect(dialog(page).getByRole('checkbox', { name: 'pause original' })).toBeChecked();
  await inDialog(page, 'resume').click();
  await expect(dialog(page)).toHaveCount(0);
  await expect(state(page)).toHaveText(/on/);
  await expect(banner(page, 'paused by the original')).toContainText('own.mine');
  expect(all.map((s) => s.body)).toEqual([null, { pauseOriginal: true }]);
});

test('R.C33 remove: the full name typed, then the list without it', async ({ page }) => {
  const all = sent(page);
  await open(page, 'own.sweep');
  await menu(page, 'remove');
  await expect(dialog(page)).toContainText('versions, draft, parameters');
  await dialog(page).getByLabel('name').fill('own.swee');
  await expect(inDialog(page, 'remove')).toBeDisabled();
  await dialog(page).getByLabel('name').press('Enter');
  expect(all).toEqual([]);
  await dialog(page).getByLabel('name').fill('own.sweep');
  await inDialog(page, 'remove').click();
  await expect(h1(page)).toHaveAccessibleName('automations');
  await expect(row(page, 'own.sweep')).toHaveCount(0);
  expect(all).toEqual([{ method: 'DELETE', path: 'own.sweep', body: null }]);
});

test('R.C27 parameters: a default, a range, and only what was changed is sent', async ({ page }) => {
  const all = sent(page);
  await open(page, 'zaentrum.set', 'automations=paused');
  await card(page, 'parameters').getByRole('button', { name: 'change' }).click();
  await expect(dialog(page).locator('.automations__body > .automations__name')).toHaveText('zaentrum.set');
  await expect(inDialog(page, 'save')).toBeDisabled();
  const batch = dialog(page).locator('input').first();
  await batch.fill('500');
  await expect(dialog(page)).toContainText('allowed: 1 to 200');
  await expect(inDialog(page, 'save')).toBeDisabled();
  // The server's refusal of a save, from its file.
  await page.route(
    '**/api/portal/automations/zaentrum.set/settings',
    (route) => route.fulfill({ status: 400, json: { error: 'value', values: { least: 1, most: 200, parameter: 'batch' } } }),
    { times: 1 },
  );
  await batch.fill('60');
  const answered = page.waitForResponse((r) => r.request().method() === 'PATCH');
  await inDialog(page, 'save').click();
  expect((await answered).status()).toBe(400);
  await expect(dialog(page).locator('.nc-strip')).toContainText("couldn't save the parameters");
  await inDialog(page, 'save').click();
  await expect(dialog(page)).toHaveCount(0);
  await expect(page.getByText('saved', { exact: true })).toBeVisible();
  await expect(card(page, 'parameters')).toContainText('60');
  expect(all.at(-1)).toEqual({ method: 'PATCH', path: 'zaentrum.set/settings', body: { parameters: { batch: 60 } } });
});

test('R.C38 by keyboard alone: into an automation, approve, its menu, its parameters and remove', async ({ page }) => {
  const press = async (name: string) => {
    for (let i = 0; i < 60; i++) {
      await page.keyboard.press('Tab');
      if (await page.evaluate((n) => {
        const at = document.activeElement as HTMLElement & { labels?: NodeListOf<HTMLLabelElement> };
        return (at.getAttribute('aria-label') ?? at.labels?.[0]?.textContent ?? at.textContent ?? '').trim() === n;
      }, name)) return;
    }
    throw new Error(`no way to ${name} by Tab`);
  };
  await open(page, '', 'automations=paused');
  await page.getByRole('link', { name: 'mine', exact: true }).focus();
  await page.keyboard.press('Enter');
  await expect(main(page).locator('.automations__heading .automations__name')).toHaveText('own.mine');
  await expect(button(page, 'resume')).toBeVisible();

  await press('resume');
  await page.keyboard.press('Enter');
  await expect(state(page)).not.toHaveText(/paused/);
  await expect(h1(page)).toBeFocused();

  await press('automation: mine');
  await page.keyboard.press('Enter');
  const item = page.getByRole('menuitem', { name: 'remove', exact: true });
  for (let i = 0; i < 4 && !(await item.evaluate((el) => el === document.activeElement)); i++) await page.keyboard.press('ArrowDown');
  await page.keyboard.press('Enter');
  await press('name');
  await page.keyboard.type('own.mine');
  await page.keyboard.press('Enter');
  await expect(h1(page)).toHaveAccessibleName('automations');

  await page.getByRole('link', { name: 'set', exact: true }).focus();
  await page.keyboard.press('Enter');
  await expect(button(page, 'approve')).toBeVisible();
  await press('approve');
  await page.keyboard.press('Enter');
  await expect(inDialog(page, 'approve')).toBeEnabled();
  await press('approve');
  await page.keyboard.press('Enter');
  await expect(dialog(page)).toHaveCount(0);
  await expect(button(page, 'approve')).toHaveCount(0);

  await press('change');
  await page.keyboard.press('Enter');
  await expect(dialog(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
  await expect(card(page, 'parameters').getByRole('button', { name: 'change' })).toBeFocused();
});

// ─── no text runs over its box ───────────────────────────────────────────────

const TITLE = 'Pellam Bay nightly sweep of everything that waits in every one of its far rooms';
const NAME = `zaentrum.${'k'.repeat(32)}`;
const LONG_TITLE = `${TITLE}!`.padEnd(80, 'x').slice(0, 80);

// Every box of the page and of the dialog on it whose text leaves it.
const overflow = (page: Page) =>
  page.evaluate(() => {
    const wide = document.documentElement.clientWidth;
    return [...document.querySelectorAll<HTMLElement>('.automations *, .automations__dialog, .automations__dialog *, [role=menu] *')]
      .filter((el) => {
        const box = el.getBoundingClientRect();
        if (box.width <= 1 || el.closest('thead')) return false;
        const clips = getComputedStyle(el).overflowX;
        return box.right > wide + 0.5 || box.left < -0.5 || (el.scrollWidth > el.clientWidth + 1 && el.clientWidth > 0 && clips !== 'visible');
      })
      .map((el) => `${el.tagName}.${el.className} ${el.textContent?.slice(0, 20)}`);
  });

for (const width of [360, 768, 1536]) {
  test(`R.C38 at ${width} px no text runs over its box: a title of 80 letters, the longest name, 40 lines`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await changed(page, '**/api/portal/automations', (body) => {
      Object.assign(body.automations[0], { title: LONG_TITLE, name: NAME, pausedBy: [{ by: 'automation', name: NAME, at: '' }] });
    });
    await open(page, '', 'automations=loaded');
    await expect(row(page, NAME).first()).toBeVisible();
    // The table takes its narrow form a frame after it is drawn.
    await expect.poll(() => overflow(page)).toEqual([]);

    await changed(page, '**/api/portal/automations/zaentrum.set', (body) => {
      Object.assign(body, { title: LONG_TITLE, name: 'zaentrum.set', approvedBy: 'k'.repeat(60) });
      body.versions[0].by = 'k'.repeat(60);
    });
    await changed(page, questions('zaentrum.set'), (body) => {
      body.changes = body.changes.slice(0, 38).concat(
        { path: `steps/only/with/${'k'.repeat(32)}`, kind: 'changed', old: 'k'.repeat(120), new: ['k'.repeat(60)] },
        { path: 'steps/only/code', kind: 'script', lines: [{ kind: 'went', text: 'k'.repeat(120) }, { kind: 'came', text: 'k'.repeat(120) }] },
      );
    });
    await open(page, 'zaentrum.set', 'automations=loaded');
    await expect(h1(page)).toContainText('Pellam Bay');
    expect(await overflow(page)).toEqual([]);
    await button(page, 'approve').click();
    await expect(dialog(page).getByRole('table', { name: 'changes' }).locator('tbody tr')).toHaveCount(39);
    expect(await overflow(page)).toEqual([]);
    for (const summary of await dialog(page).locator('summary').all()) await summary.click();
    expect(await overflow(page)).toEqual([]);
    await inDialog(page, 'cancel').click();
    await menu(page, 'withdraw approval');
    expect(await overflow(page)).toEqual([]);
    await inDialog(page, 'cancel').click();
    await card(page, 'parameters').getByRole('button', { name: 'change' }).click();
    expect(await overflow(page)).toEqual([]);
  });
}
