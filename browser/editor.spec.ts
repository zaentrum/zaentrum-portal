// R.C46, the editor, in a real browser: the draft of one of the installation's
// own automations inside the shell as the harness draws it. The mock holds the
// draft with its revision as the server does (mock-automations.mjs); what it
// can't play is made of the request on its way, and said where it is done.
import { createRequire } from 'node:module';
import { expect, outlasting, test, type Page, type Route } from './test';

const main = (page: Page) => page.getByRole('main');
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const rows = (page: Page) => main(page).locator('button.flow-list__row');
const row = (page: Page, id: string) => main(page).locator(`button[data-flow-id="${id}"]`);
const ids = (page: Page) => rows(page).evaluateAll((all) => all.map((el) => el.getAttribute('data-flow-id')));
const state = (page: Page) => main(page).locator('.flow__heading .nc-status');
// A status of an error or a warning says so to a screen reader before its word.
const problems = (n: number | string) => new RegExp(`^error: problems ${n}$`);
const banner = (page: Page, text: string) => page.locator('.nc-strip').filter({ hasText: text });
const DRAFT = '**/api/portal/automations/*/draft*';
const SAVED = /^saved \d\d:\d\d$/;

const address = (name: string, query = '') => `/?view=shell&at=%2Fautomations%2F${name}%2Fedit&automations-on=1${query ? `&${query}` : ''}`;
const visit = (page: Page, name = 'own.sweep', query = '') => page.goto(address(name, query));
const view = (page: Page, name: 'drawing' | 'list') => page.getByRole('tab', { name, exact: true }).click();
// The editor on its view list, whose rows these tests read.
async function open(page: Page, name = 'own.sweep', query = '') {
  await visit(page, name, query);
  await view(page, 'list');
}

const FLOW = `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: look

steps:
  - id: look
    kind: action
    command: catalog failed
    next: again

  - id: again
    kind: action
    command: catalog retry all
`;

interface Held {
  revision: number;
  code: string;
}
const draft = async (page: Page, name = 'own.sweep'): Promise<Held> => (await page.request.get(`/api/portal/automations/${name}/draft`)).json();
// The draft as the mock holds it before the page is opened.
async function holds(page: Page, code: string, name = 'own.sweep') {
  const { revision } = await draft(page, name);
  const response = await page.request.put(`/api/portal/automations/${name}/draft`, { data: { code, revision } });
  expect(response.status()).toBe(200);
}

// Each request of a method to the draft.
function sent(page: Page, method = 'PUT') {
  const all: { code?: string; revision?: number }[] = [];
  page.on('request', (req) => {
    if (req.method() === method && /\/draft$/.test(new URL(req.url()).pathname)) all.push(req.postDataJSON() ?? {});
  });
  return all;
}

// takes routes the draft's saves to a handler, every other request on.
const saves = (page: Page, handler: (route: Route) => unknown) =>
  page.route(
    DRAFT,
    outlasting((route: Route) => (route.request().method() === 'PUT' ? handler(route) : route.fallback())),
  );

// A change of this page's: a step taken out from the keyboard.
async function takeOut(page: Page, id: string) {
  await row(page, id).focus();
  await page.keyboard.press('Delete');
  await expect(row(page, id)).toHaveCount(0);
}

test('R.C46 the editor opens the draft: its title, when it was saved, and the list', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await expect(h1(page)).toHaveAccessibleName('my sweep');
  await expect(state(page)).toHaveText(SAVED);
  await expect(rows(page)).toHaveCount(3);
  await expect(row(page, 'by-hand')).toContainText('by hand');
  await expect(row(page, 'look')).toContainText('action');
  await expect(row(page, 'look')).toContainText('catalog failed');
  // Every exit has its line: where it leads, by number and title, or nowhere.
  await expect(row(page, 'look').locator('.flow-list__exit')).toHaveText(['next2 again', /—$/, /—$/]);
  await expect(row(page, 'again').locator('.flow-list__exit')).toHaveText(['next—', /—$/, /—$/]);
  await expect(row(page, 'look').locator('.flow-list__number')).toHaveText('1');
  await expect(row(page, 'by-hand').locator('.flow-list__number')).toHaveText('');
  await expect(button(page, 'undo')).toBeDisabled();
  await expect(button(page, 'redo')).toBeDisabled();
  await row(page, 'again').click();
  await expect(row(page, 'again')).toHaveAttribute('aria-current', 'true');
  // What comes with another change has no place here yet.
  await expect(page.getByRole('tab')).toHaveText(['drawing', 'list', 'code', 'both']);
  for (const later of ['test', 'compare']) {
    await expect(main(page).getByRole('button', { name: later, exact: true })).toHaveCount(0);
    await expect(main(page).getByRole('tab', { name: later, exact: true })).toHaveCount(0);
  }
});

test('R.C46 a new automation: a title, a name made from it, then the editor with its starts', async ({ page }) => {
  await page.goto('/?view=shell&at=%2Fautomations&automations-on=1');
  await button(page, 'new').click();
  const dialog = page.getByRole('dialog');
  const title = dialog.getByRole('textbox', { name: 'title' });
  const name = dialog.getByRole('textbox', { name: 'name' });
  const make = dialog.getByRole('button', { name: 'new', exact: true });
  await expect(make).toBeDisabled();
  await title.fill('Sweep');
  await expect(name).toHaveValue('sweep');
  await make.click();
  await expect(dialog).toContainText('name: taken');
  await expect(name).toHaveAttribute('aria-invalid', 'true');
  // Typed, the name stays as it is typed.
  await name.fill('Night');
  await expect(dialog).toContainText('name: not allowed');
  await expect(make).toBeDisabled();
  await name.fill('night');
  await title.fill('Night sweep');
  await expect(name).toHaveValue('night');
  await expect(dialog).not.toContainText('name:');
  await make.click();

  await expect(h1(page)).toHaveAccessibleName('Night sweep');
  // With neither a start nor a step it is new, not wrong.
  await expect(state(page)).toHaveText(SAVED);
  await expect(main(page).getByRole('button', { name: /problems/ })).toHaveCount(0);
  // The empty drawing has the starts, as figure 9.
  const starts = main(page).getByRole('region', { name: 'start', exact: true });
  await expect(starts.getByRole('button')).toHaveText(['by hand', 'schedule', 'an automation', 'a failed run']);
  await starts.getByRole('button', { name: 'by hand' }).press('Enter');
  await expect(main(page).locator('[data-nc-card="hand"]')).toBeFocused();
  await view(page, 'list');
  await expect(rows(page)).toHaveCount(1);
  await expect(starts).toHaveCount(0);
  await expect(state(page)).toHaveText(/not saved$/);
  await expect(state(page)).toHaveText(problems('\\d'));
  await expect.poll(async () => (await draft(page, 'own.night')).code).toContain('kind: hand');
});

test('R.C46 a change is saved a second after it, with the revision it began from', async ({ page }) => {
  await holds(page, FLOW);
  await page.clock.install();
  const puts = sent(page);
  await open(page);
  await expect(rows(page)).toHaveCount(3);
  const { revision } = await draft(page);
  await takeOut(page, 'again');
  await expect(state(page)).toHaveText(/not saved$/);
  await page.clock.runFor(900);
  expect(puts).toHaveLength(0);
  await page.clock.runFor(200);
  await expect(state(page)).toHaveText(SAVED);
  expect(puts).toHaveLength(1);
  expect(puts[0].revision).toBe(revision);
  expect(puts[0].code).toBe((await draft(page)).code);
  expect(puts[0].code).not.toContain('again');
});

test('R.C46 undo and redo, by their buttons and by Ctrl or ⌘ with Z, and the focus after a delete', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await takeOut(page, 'look');
  await expect(row(page, 'again')).toBeFocused();
  await row(page, 'again').focus();
  await page.keyboard.press('Backspace');
  await expect(row(page, 'again')).toHaveCount(0);
  await expect(row(page, 'by-hand')).toBeFocused();
  await button(page, 'undo').click();
  await expect(rows(page)).toHaveCount(2);
  await page.keyboard.press('Control+z');
  await expect(rows(page)).toHaveCount(3);
  await expect(button(page, 'undo')).toBeDisabled();
  await expect.poll(async () => (await draft(page)).code).toBe(FLOW);
  await page.keyboard.press('Meta+Shift+z');
  await expect(rows(page)).toHaveCount(2);
  await button(page, 'redo').click();
  await expect(rows(page)).toHaveCount(1);
  await expect(button(page, 'redo')).toBeDisabled();
});

// The second admin, in a browser of their own on the same mock.
async function second(page: Page, browser: import('@playwright/test').Browser, baseURL: string, mock: string) {
  const context = await browser.newContext({ baseURL, extraHTTPHeaders: { 'x-mock-port': new URL(mock).port } });
  await context.addCookies([{ name: 'mock-who', value: 'second', url: baseURL }]);
  const other = await context.newPage();
  await open(other);
  return { other, context };
}

test('R.C46 two admins: another’s save is taken where nothing of one’s own is unsaved', async ({ page, browser, baseURL, mock }) => {
  await holds(page, FLOW);
  await page.clock.install();
  await open(page);
  await takeOut(page, 'again');
  await page.clock.runFor(1100);
  await expect(state(page)).toHaveText(SAVED);
  await row(page, 'look').click();

  const { other, context } = await second(page, browser, baseURL!, mock);
  await takeOut(other, 'by-hand');
  await expect(state(other)).not.toHaveText('not saved');
  await expect.poll(async () => (await draft(page)).code).not.toContain('by-hand');

  await page.clock.runFor(5000);
  await expect.poll(() => ids(page)).toEqual(['look']);
  await expect(page.locator('.nc-strip')).toHaveCount(0);
  // The selection stays, and undo never takes back another's change.
  await expect(row(page, 'look')).toHaveAttribute('aria-current', 'true');
  await expect(button(page, 'undo')).toBeDisabled();
  await context.close();
});

for (const choice of ['take theirs', 'keep mine']) {
  test(`R.C46 two admins: saved over meanwhile, and ${choice}`, async ({ page, browser, baseURL, mock }) => {
    await holds(page, FLOW);
    await page.clock.install();
    const puts = sent(page);
    await open(page);
    const { other, context } = await second(page, browser, baseURL!, mock);
    await takeOut(other, 'by-hand');
    await expect.poll(async () => (await draft(page)).code).not.toContain('by-hand');

    await takeOut(page, 'again');
    await page.clock.runFor(1100);
    const asks = banner(page, 'changed by second');
    await expect(asks).toBeVisible();
    await expect(state(page)).toHaveText('not saved');
    await page.clock.runFor(30_000);
    expect(puts).toHaveLength(1);
    expect((await draft(page)).code).toContain('again');

    await asks.getByRole('button', { name: choice }).click();
    await expect(asks).toHaveCount(0);
    if (choice === 'take theirs') {
      await expect.poll(() => ids(page)).toEqual(['look', 'again']);
      await expect(button(page, 'undo')).toBeDisabled();
      expect(puts).toHaveLength(1);
    } else {
      await expect.poll(async () => (await draft(page)).code).toContain('by-hand');
      expect((await draft(page)).code).not.toContain('again');
      await expect.poll(() => ids(page)).toEqual(['by-hand', 'look']);
    }
    await expect(state(page)).toHaveText(/(saved \d\d:\d\d|problems \d)$/);
    await context.close();
  });
}

test('R.C46 a server silent for 20 seconds: past 10 the banner, and what was changed stays', async ({ page }) => {
  await holds(page, FLOW);
  await page.clock.install();
  // The request is held and answered later.
  const held: Route[] = [];
  let silent = true;
  await saves(page, (route) => (silent ? void held.push(route) : route.continue()));
  await open(page);
  await takeOut(page, 'again');
  await page.clock.runFor(1100);
  await expect.poll(() => held.length).toBe(1);
  await page.clock.runFor(9000);
  await expect(banner(page, 'draft: not saved')).toHaveCount(0);
  await page.clock.runFor(1500);
  await expect(banner(page, 'draft: not saved')).toBeVisible();
  await page.clock.runFor(9000);
  await expect(state(page)).toHaveText('not saved');
  await expect(rows(page)).toHaveCount(2);
  expect(held).toHaveLength(1);
  silent = false;
  await held[0].continue();
  await expect(state(page)).toHaveText(SAVED);
  await expect(banner(page, 'draft: not saved')).toHaveCount(0);
  expect((await draft(page)).code).not.toContain('again');
});

test('R.C46 the server’s fault: it is tried again by itself and on try again, and nothing is lost', async ({ page }) => {
  await holds(page, FLOW);
  await page.clock.install();
  let faults = 0;
  let down = true;
  await saves(page, (route) => {
    if (!down) return route.continue();
    faults++;
    return route.fulfill({ status: 500, body: 'it broke' });
  });
  await open(page);
  await takeOut(page, 'again');
  await page.clock.runFor(1100);
  await expect.poll(() => faults).toBe(1);
  await page.clock.runFor(2100);
  await expect.poll(() => faults).toBe(2);
  await page.clock.runFor(10_000);
  const late = banner(page, 'draft: not saved');
  await expect(late).toBeVisible();
  await expect(rows(page)).toHaveCount(2);
  down = false;
  await late.getByRole('button', { name: 'try again' }).click();
  await expect(late).toHaveCount(0);
  await expect(state(page)).toHaveText(SAVED);
  expect((await draft(page)).code).not.toContain('again');
});

test('R.C46 a session ended meanwhile: the page asks before it is loaded anew, and what was changed is there and saved', async ({ page }) => {
  await holds(page, FLOW);
  await page.clock.install();
  let ended = true;
  await saves(page, (route) => (ended ? route.fulfill({ status: 401, body: 'unauthorized' }) : route.continue()));
  await open(page);
  await takeOut(page, 'again');
  await page.clock.runFor(1100);
  let asked = '';
  page.on('dialog', (d) => {
    asked = d.type();
    void d.accept();
  });
  // Loaded anew, as after the sign-in; the save is answered again.
  ended = false;
  await page.reload();
  expect(asked).toBe('beforeunload');
  await view(page, 'list');
  await expect.poll(() => ids(page)).toEqual(['by-hand', 'look']);
  await page.clock.runFor(1100);
  await expect(state(page)).toHaveText(SAVED);
  expect((await draft(page)).code).not.toContain('again');
  // Nothing of it is kept once it is saved: the page is left without a word.
  asked = '';
  await page.reload();
  expect(asked).toBe('');
});

test('R.C46 leaving for another page of the portal sends what is open at once, and asks nothing', async ({ page }) => {
  await holds(page, FLOW);
  await page.clock.install();
  await page.goto('/?view=shell&at=%2Fautomations%2Fown.sweep&automations-on=1');
  await button(page, 'edit').click();
  await view(page, 'list');
  const puts = sent(page);
  await takeOut(page, 'again');
  let asked = false;
  page.on('dialog', () => (asked = true));
  await page.evaluate(() => (window as unknown as { harnessGo: (by: number) => void }).harnessGo(-1));
  // Back on the automation's page, which names it in full.
  await expect(main(page).locator('code.automations__name')).toHaveText('own.sweep');
  await expect.poll(() => puts.length).toBe(1);
  await expect.poll(async () => (await draft(page)).code).not.toContain('again');
  expect(asked).toBe(false);
});

test('R.C46 problems: their number, each at its step and its field, and a press goes there', async ({ page }) => {
  await holds(page, `${FLOW}    next: gone\n\n  - id: gone\n    kind: action\n    title: old sweep\n    command: catalog gone\n\n  - id: alone\n    kind: end\n    outcome: done\n`);
  await open(page);
  await expect(state(page)).toHaveText(problems(1));
  await expect(row(page, 'gone').locator('.flow-list__mark')).toHaveText('commanderror: not offered');
  // A step nothing leads to is a hint: it is marked and not counted.
  await expect(row(page, 'alone').locator('.flow-list__mark')).toHaveText('warning: not reached');
  await expect(row(page, 'alone').locator('.flow-list__mark .nc-status')).toHaveClass(/warning/);
  const count = main(page).getByRole('button', { name: /problems 1$/ });
  await expect(count).toHaveAttribute('aria-expanded', 'false');
  await count.click();
  const list = main(page).getByRole('list', { name: 'problems' });
  await expect(list.getByRole('button')).toHaveText(['old sweepcommanderror: not offered', 'alonewarning: not reached']);
  await list.getByRole('button').first().click();
  await expect(row(page, 'gone')).toBeFocused();
  await expect(row(page, 'gone')).toHaveAttribute('aria-current', 'true');
  // The step is kept with its settings until it is taken out.
  expect((await draft(page)).code).toContain('command: catalog gone');
});

test('R.C46 an input a command no longer declares, and a kind the platform doesn’t run yet', async ({ page }) => {
  await holds(page, `${FLOW}    with:\n      former: kept\n    next: w\n\n  - id: w\n    kind: answer\n    outcome: x\n`);
  await open(page);
  await expect(row(page, 'again').locator('.flow-list__mark')).toContainText('input: unknown');
  await expect(row(page, 'w').locator('.flow-list__mark')).toContainText('not available yet');
  await takeOut(page, 'w');
  await expect.poll(async () => (await draft(page)).code).not.toContain('kind: answer');
  expect((await draft(page)).code).toContain('former: kept');
});

test('R.C46 a fault in the code: the line with what is wrong, and the list grey, taking no change', async ({ page }) => {
  await holds(page, FLOW);
  await holds(page, 'flow: 1\ntitle: my sweep\n\nstarts: nonsense\n');
  const puts = sent(page);
  await open(page);
  await expect(state(page)).toHaveText('error: fault');
  // It opens in the code; the list has the automation's own flow.
  await page.getByRole('tab', { name: 'list', exact: true }).click();
  await expect(banner(page, 'line 4: notation: not allowed')).toBeVisible();
  await expect(main(page).locator('.flow-list--grey')).toHaveCount(1);
  await expect(main(page).locator('div.flow-list__row')).toHaveCount(3);
  await expect(rows(page)).toHaveCount(0);
  await main(page).locator('div[data-flow-id="look"]').click();
  await page.keyboard.press('Delete');
  await expect(main(page).locator('div.flow-list__row')).toHaveCount(3);
  expect(puts).toHaveLength(0);
  // The narrow page says the same.
  await page.setViewportSize({ width: 767, height: 800 });
  await expect(state(page)).toHaveText('error: fault');
  await expect(banner(page, 'line 4: notation: not allowed')).toBeVisible();
  await expect(main(page).locator('.flow-list--grey div.flow-list__row')).toHaveCount(3);
});

test('R.C46 the palette not read whole names the service with no answer, and asks again', async ({ page }) => {
  await holds(page, `${FLOW}    next: theirs\n\n  - id: theirs\n    kind: action\n    command: example sweep\n`);
  await open(page, 'own.sweep', 'palette=unanswered');
  const silent = banner(page, 'example');
  await expect(silent).toContainText('example: no answer');
  await expect(row(page, 'theirs').locator('.flow-list__mark')).toContainText('no answer');
  await expect(main(page)).not.toContainText('not offered');
  const asked = page.waitForRequest((r) => new URL(r.url()).pathname === '/api/portal/automation-steps');
  await silent.getByRole('button', { name: 'try again' }).click();
  await asked;
});

test('R.C46 no palette at all: said, with try again, and no command is called unknown', async ({ page }) => {
  await holds(page, `${FLOW}    next: x\n\n  - id: x\n    kind: action\n    command: catalog gone\n`);
  let down = true;
  await page.route(
    '**/api/portal/automation-steps',
    outlasting((route: Route) => (down ? route.fulfill({ status: 502, body: 'bad gateway' }) : route.fallback())),
  );
  // The draft as saved before is what the page shows: its problems are the server's.
  await open(page);
  const failed = banner(page, 'steps: no answer');
  await expect(failed).toBeVisible();
  down = false;
  await failed.getByRole('button', { name: 'try again' }).click();
  await expect(failed).toHaveCount(0);
});

test('R.C46 loading is grey blocks, and a draft that can’t be read offers try again', async ({ page }) => {
  await page.clock.install();
  let answers = false;
  await page.route(
    DRAFT,
    outlasting((route: Route) => (answers ? route.fallback() : route.fulfill({ status: 502, body: 'bad gateway' }))),
  );
  await visit(page);
  await expect(main(page).getByRole('heading', { name: "couldn't load the automation" })).toBeVisible();
  answers = true;
  await button(page, 'try again').click();
  await view(page, 'list');
  await expect(rows(page)).toHaveCount(2);

  await page.route(
    DRAFT,
    outlasting(() => {}),
  );
  await visit(page);
  await expect(main(page).locator('.automations__block')).toHaveCount(0);
  await page.clock.runFor(500);
  await expect(main(page).locator('.automations__block')).toHaveCount(2);
});

test('R.C46 drop draft asks first, goes back to the version that runs, and begins the history anew', async ({ page }) => {
  await open(page, 'own.mine', 'automations=paused');
  await expect(rows(page).first()).toBeVisible();
  const before = await ids(page);
  await takeOut(page, before.at(-1)!);
  await expect(state(page)).not.toHaveText('not saved');
  await main(page).getByRole('button', { name: /^automation: / }).click();
  await page.getByRole('menuitem', { name: 'drop draft' }).click();
  const dialog = page.getByRole('dialog');
  // In a dialog the keys are its own: nothing is taken back.
  await dialog.getByRole('button', { name: 'cancel' }).focus();
  await page.keyboard.press('Control+z');
  await dialog.getByRole('button', { name: 'cancel' }).click();
  expect(await ids(page)).not.toEqual(before);

  await main(page).getByRole('button', { name: /^automation: / }).click();
  await page.getByRole('menuitem', { name: 'drop draft' }).click();
  await dialog.getByRole('button', { name: 'drop draft' }).click();
  await expect(dialog).toHaveCount(0);
  await expect.poll(() => ids(page)).toEqual(before);
  await expect(button(page, 'undo')).toBeDisabled();
  // There is no draft any more, so nothing to drop.
  await expect(main(page).getByRole('button', { name: /^automation: / })).toHaveCount(0);
});

test('R.C46 one never published has no version to go back to, and so no drop draft', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await takeOut(page, 'again');
  await expect(main(page).getByRole('button', { name: /^automation: / })).toHaveCount(0);
});

test('R.C46 the platform’s own is read, not edited', async ({ page }) => {
  const puts = sent(page);
  await open(page, 'zaentrum.nightly-retry');
  await expect(h1(page)).toHaveAccessibleName('nightly retry');
  await expect(rows(page)).toHaveCount(7);
  await expect(main(page).getByRole('button', { name: /^(remove|add|undo|redo|publish)\b/ })).toHaveCount(0);
  expect(puts).toHaveLength(0);
});

test('R.C46 below 768 pixels the list is to read: in the editor’s address and under flow', async ({ page }) => {
  await page.setViewportSize({ width: 767, height: 800 });
  await holds(page, FLOW.replace('title: my sweep', 'title: my sweep, drafted'));
  await visit(page);
  // The draft's title, as the editor shows it.
  await expect(main(page).getByRole('heading', { level: 1 })).toHaveAccessibleName('my sweep, drafted');
  await expect(main(page).locator('div.flow-list__row')).toHaveCount(3);
  await expect(rows(page)).toHaveCount(0);
  await expect(button(page, 'undo')).toHaveCount(0);

  await page.goto('/?view=shell&at=%2Fautomations%2Fown.sweep&automations-on=1');
  await expect(main(page).locator('div.flow-list__row')).toHaveCount(3);
  await expect(button(page, 'edit')).toHaveCount(0);
  await expect(button(page, 'open')).toHaveCount(0);
  await page.goto('/?view=shell&at=%2Fautomations&automations-on=1');
  await expect(main(page).getByRole('row').nth(1)).toBeVisible();
  await expect(button(page, 'new')).toHaveCount(0);

  // As wide as 768 pixels, it opens.
  await page.setViewportSize({ width: 768, height: 800 });
  await open(page);
  await expect(rows(page)).toHaveCount(3);
});

const go = (page: Page, by: number) => page.evaluate((n) => (window as unknown as { harnessGo: (by: number) => void }).harnessGo(n), by);
// Whether the browser would ask before the tab is closed.
const wouldAsk = (page: Page) =>
  page.evaluate(() => {
    const event = new Event('beforeunload', { cancelable: true });
    window.dispatchEvent(event);
    return event.defaultPrevented;
  });
// The draft's saves fail until the answer is turned back on; each one's sign-in.
async function failing(page: Page) {
  const server = { down: true, tokens: [] as string[] };
  await saves(page, (route) => {
    server.tokens.push(route.request().headers().authorization ?? '');
    return server.down ? route.fulfill({ status: 500, body: 'it broke' }) : route.continue();
  });
  return server;
}
// FLOW without its last step.
const SHORT = FLOW.slice(0, FLOW.indexOf('\n  - id: again')).replace('    next: again\n', '');

test('R.C46 left while saving fails: the draft goes on being saved from every page, the tab asks before it closes, and undo is there again', async ({ page }) => {
  await holds(page, FLOW);
  await page.clock.install();
  const server = await failing(page);
  await page.goto('/?view=shell&at=%2Fautomations%2Fown.sweep&automations-on=1');
  await button(page, 'edit').click();
  await view(page, 'list');
  await takeOut(page, 'again');
  await go(page, -1);
  await expect(main(page).locator('code.automations__name')).toHaveText('own.sweep');
  await expect.poll(() => server.tokens.length).toBeGreaterThan(0);
  expect(await wouldAsk(page)).toBe(true);
  // Every try goes with the sign-in's newest token.
  const first = server.tokens[0];
  await page.evaluate(() => (window as unknown as { harnessRenews: () => void }).harnessRenews());
  await page.clock.runFor(12_000);
  await expect.poll(() => server.tokens.at(-1)).toBe(`${first}+`);

  await button(page, 'edit').click();
  await view(page, 'list');
  await expect(rows(page)).toHaveCount(2);
  await expect(state(page)).toHaveText('not saved');
  await button(page, 'undo').click();
  await expect(rows(page)).toHaveCount(3);
  await button(page, 'redo').click();
  await go(page, -1);
  await expect(main(page).locator('code.automations__name')).toHaveText('own.sweep');
  server.down = false;
  await page.clock.runFor(12_000);
  await expect.poll(async () => (await draft(page)).code).not.toContain('again');
  await expect.poll(() => wouldAsk(page)).toBe(false);
});

test('R.C46 another signs in meanwhile: what the one before had not saved is gone, and nothing of it is sent', async ({ page }) => {
  await holds(page, FLOW);
  await page.clock.install();
  const server = await failing(page);
  await open(page);
  await takeOut(page, 'again');
  await page.clock.runFor(1100);
  await expect.poll(() => server.tokens.length).toBe(1);
  await page.evaluate(() => (window as unknown as { harnessSignInAs: (sub: string) => void }).harnessSignInAs('other'));
  // Another's editor starts on its drawing.
  await view(page, 'list');
  await expect(rows(page)).toHaveCount(3);
  await expect.poll(() => wouldAsk(page)).toBe(false);
  server.down = false;
  await page.clock.runFor(60_000);
  expect(server.tokens).toHaveLength(1);
  expect((await draft(page)).code).toContain('again');
});

for (const who of ['someone', 'harness']) {
  test(`R.C46 a change the tab kept is taken up by whoever made it: kept by ${who}`, async ({ page }) => {
    await holds(page, FLOW);
    const { revision } = await draft(page);
    await page.addInitScript(([key, value]) => sessionStorage.setItem(key, value), [
      'portal.flow.own.sweep',
      JSON.stringify({ who, code: SHORT, revision }),
    ]);
    await open(page);
    await expect(rows(page)).toHaveCount(who === 'harness' ? 2 : 3);
  });
}

test('R.C46 a change kept over a draft that was dropped meanwhile: draft: changed', async ({ page }) => {
  await holds(page, FLOW);
  const { revision } = await draft(page);
  expect((await page.request.delete(`/api/portal/automations/own.sweep/draft?revision=${revision}`)).status()).toBe(200);
  await page.addInitScript(([key, value]) => sessionStorage.setItem(key, value), [
    'portal.flow.own.sweep',
    JSON.stringify({ who: 'harness', code: SHORT, revision }),
  ]);
  await open(page);
  const asks = banner(page, 'draft: changed');
  await expect(asks).toBeVisible();
  await expect(asks).not.toContainText('changed by');
  await expect(asks.getByRole('button')).toHaveText(['compare', 'take theirs', 'keep mine']);
  await expect(rows(page)).toHaveCount(2);
  await asks.getByRole('button', { name: 'take theirs' }).click();
  await expect(asks).toHaveCount(0);
  await expect(rows(page)).toHaveCount(0);
});

test('R.C46 narrower than 768 pixels the same draft is read as it stands, and wide again the editor has its undo', async ({ page }) => {
  await holds(page, FLOW);
  await page.clock.install();
  const server = await failing(page);
  await open(page);
  await takeOut(page, 'again');
  await page.clock.runFor(12_000);
  await row(page, 'look').click();
  await expect(main(page).locator('aside.flow__form')).toBeVisible();
  await page.setViewportSize({ width: 767, height: 800 });
  await expect(main(page).locator('div.flow-list__row')).toHaveCount(2);
  await expect(rows(page)).toHaveCount(0);
  await expect(button(page, 'undo')).toHaveCount(0);
  await expect(main(page).locator('aside.flow__form, .flow-palette, .flow__title, .flow__drawing')).toHaveCount(0);
  await expect(main(page).getByRole('tab')).toHaveCount(0);
  await expect(state(page)).toHaveText('not saved');
  const late = banner(page, 'draft: not saved');
  await expect(late).toBeVisible();
  await page.keyboard.press('Control+z');
  await expect(main(page).locator('div.flow-list__row')).toHaveCount(2);
  await page.setViewportSize({ width: 1280, height: 800 });
  await expect(button(page, 'undo')).toBeEnabled();
  await page.setViewportSize({ width: 767, height: 800 });
  server.down = false;
  await late.getByRole('button', { name: 'try again' }).click();
  await expect(state(page)).toHaveText(SAVED);
  await expect(late).toHaveCount(0);
});

test('R.C46 the draft is read as soon as the page is seen again', async ({ page }) => {
  await holds(page, FLOW);
  await page.clock.install({ time: new Date('2026-03-01T10:00:00Z') });
  await open(page);
  await expect(rows(page)).toHaveCount(3);
  // No time passes from here on, so no timer reads.
  await page.clock.pauseAt(new Date('2026-03-01T10:01:00Z'));
  await holds(page, SHORT);
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await expect(rows(page)).toHaveCount(2);
});

test('R.C46 what the server said of older code is not shown for newer: the check speaks at once', async ({ page }) => {
  await holds(page, FLOW);
  await saves(page, () => {});
  await open(page);
  await expect(row(page, 'again').locator('.flow-list__mark')).toHaveCount(0);
  await takeOut(page, 'look');
  await expect(row(page, 'again').locator('.flow-list__mark')).toHaveText('warning: not reached');
});

const MARKUP = '<img src=x onerror="window.broke=1">';
const LONG_ID = 'z'.repeat(40);
const LONG = `flow: 1
title: ${'Pellam'.repeat(14).slice(0, 80)}

starts:
  - id: by-hand
    kind: hand
    next: ${LONG_ID}

steps:
  - id: ${LONG_ID}
    kind: choose
    value: "${'9'.repeat(4000)}"
    cases:
      - name: ${'n'.repeat(40)}
        set: true
        next: marked
    otherwise: ${LONG_ID}

  - id: marked
    kind: action
    title: '${MARKUP}'
    command: catalog gone
`;

// Every box of the page whose text leaves it, or leaves the window.
const overflow = (page: Page) =>
  page.evaluate(() => {
    const wide = document.documentElement.clientWidth;
    const out = [...document.querySelectorAll<HTMLElement>('.automations, .automations *, .automations__dialog, .automations__dialog *, [role=menu] *')]
      .filter((el) => {
        const box = el.getBoundingClientRect();
        // The title in the editor's row is one line, cut: whole under the pointer.
        // Inside the drawing is what may scroll sideways.
        if (box.width <= 1 || el.closest('.flow--fill .flow__title') || el.parentElement?.closest('.flow__drawing')) return false;
        const clips = getComputedStyle(el).overflowX;
        return box.right > wide + 0.5 || box.left < -0.5 || (el.scrollWidth > el.clientWidth + 1 && el.clientWidth > 0 && clips === 'hidden');
      })
      .map((el) => `${el.tagName}.${el.getAttribute('class')} ${el.textContent?.slice(0, 20)}`);
    if (document.documentElement.scrollWidth > wide) out.push('the page scrolls sideways');
    return out;
  });

for (const width of [768, 1024, 1280, 1920]) {
  for (const text of ['100%', '200%']) {
    test(`R.C46 at ${width} px and ${text} text nothing is cut off: long titles, ids and values, markup as text`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await holds(page, LONG);
      await open(page);
      await page.addStyleTag({ content: `html { font-size: ${text} }` });
      await expect(rows(page)).toHaveCount(3);
      await expect(row(page, 'marked').locator('.flow-list__title')).toHaveText(MARKUP);
      await main(page).getByRole('button', { name: /problems \d+$/ }).click();
      await expect.poll(() => overflow(page)).toEqual([]);
      // Each form with its longest beside the flow.
      for (const id of [LONG_ID, 'marked', 'by-hand']) {
        await row(page, id).press('Enter');
        await expect(main(page).locator('aside.flow__form')).toBeVisible();
        await expect.poll(() => overflow(page)).toEqual([]);
        await page.keyboard.press('Escape');
      }
      await h1(page).getByRole('button').click();
      await expect.poll(() => overflow(page)).toEqual([]);
      await view(page, 'drawing');
      await expect(main(page).locator('.flow__drawing')).toBeVisible();
      await expect.poll(() => overflow(page)).toEqual([]);
      expect(await page.evaluate(() => (window as unknown as { broke?: number }).broke)).toBeUndefined();
    });
  }
}

test('R.C46 at 320 px and 200% text the list to read has nothing wider than the window', async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 700 });
  await holds(page, LONG);
  await visit(page);
  await page.addStyleTag({ content: 'html { font-size: 200% }' });
  await expect(main(page).locator('div.flow-list__row')).toHaveCount(3);
  await main(page).getByRole('button', { name: /problems \d+$/ }).click();
  await expect.poll(() => overflow(page)).toEqual([]);
});

const axe = createRequire(import.meta.url).resolve('axe-core/axe.min.js');
async function violations(page: Page) {
  await page.addScriptTag({ path: axe });
  return page.evaluate(async () => {
    type Run = (of: unknown) => Promise<{ violations: { id: string; nodes: { html: string }[] }[] }>;
    const { run } = (window as unknown as { axe: { run: Run } }).axe;
    // The shell's own user menu is the design system's, and is checked there.
    const found = await run({ exclude: ['.nc-usermenu__trigger'] });
    return found.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html.slice(0, 80)).join(' | ')}`);
  });
}

test('R.C46 the accessibility check finds nothing: the editor, its problems, its dialogs and the list read', async ({ page }) => {
  await holds(page, LONG);
  await open(page);
  await main(page).getByRole('button', { name: /problems \d+$/ }).click();
  expect(await violations(page)).toEqual([]);
  for (const id of [LONG_ID, 'marked', 'by-hand']) {
    await row(page, id).press('Enter');
    await expect(main(page).locator('aside.flow__form')).toBeVisible();
    expect(await violations(page)).toEqual([]);
    await page.keyboard.press('Escape');
  }
  await h1(page).getByRole('button').click();
  expect(await violations(page)).toEqual([]);

  await page.goto('/?view=shell&at=%2Fautomations&automations-on=1');
  await button(page, 'new').click();
  await page.getByRole('dialog').getByRole('textbox', { name: 'title' }).fill('Sweep');
  await page.getByRole('dialog').getByRole('button', { name: 'new', exact: true }).click();
  await expect(page.getByRole('dialog')).toContainText('name: taken');
  expect(await violations(page)).toEqual([]);

  await page.setViewportSize({ width: 390, height: 844 });
  await visit(page, 'zaentrum.nightly-retry');
  await expect(main(page).locator('div.flow-list__row')).toHaveCount(7);
  expect(await violations(page)).toEqual([]);
});
