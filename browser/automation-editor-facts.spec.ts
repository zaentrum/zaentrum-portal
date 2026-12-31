// R.C49, the editor: a start by a fact, a wait for one and a question, in a real
// browser. The mock holds the draft as the server does; the facts on offer are
// the mock's own (mock-automations.mjs, ?facts=1).
import { createRequire } from 'node:module';
import { parse } from '../src/lib/flow/read';
import { expect, test, type Page } from './test';

const main = (page: Page) => page.getByRole('main');
const palette = (page: Page) => main(page).locator('.flow-palette');
const form = (page: Page) => main(page).locator('.flow-form');
const row = (page: Page, id: string) => main(page).locator(`button[data-flow-id="${id}"]`);
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true });
const dialog = (page: Page) => page.getByRole('dialog');
const item = (page: Page, name: RegExp) => palette(page).getByRole('button', { name });
const combo = (page: Page, name: string) => form(page).getByRole('combobox', { name, exact: true });
const textbox = (page: Page, name: string) => form(page).getByRole('textbox', { name, exact: true });

const address = (at: string, query = '') => `/?view=shell&at=${encodeURIComponent(at)}&automations-on=1&automations=publish-first&facts=1${query}`;
const code = async (page: Page): Promise<string> => (await (await page.request.get('/api/portal/automations/own.mine/draft')).json()).code;
const definition = async (page: Page) => {
  const { layout: _, ...rest } = parse(await code(page)).definition!;
  return rest;
};

async function open(page: Page, holds: string, query = '') {
  // The page is opened once so that the mock's cookies stand.
  await page.goto(address('/automations', query));
  const { revision } = await (await page.request.get('/api/portal/automations/own.mine/draft')).json();
  expect((await page.request.put('/api/portal/automations/own.mine/draft', { data: { code: holds, revision } })).status()).toBe(200);
  await page.goto(address('/automations/own.mine/edit', query));
  await tab(page, 'list').click();
}

const EMPTY = 'flow: 1\ntitle: my sweep\n\nstarts: []\n\nsteps: []\n';
const WRITTEN = `flow: 1
title: my sweep

starts:
  - id: fact
    kind: fact
    fact: catalog.original.settled
    where:
      outcome: kept
    next: failed

steps:
  - id: failed
    kind: action
    command: catalog failed
    next: ask

  - id: ask
    kind: ask
    show:
      what: go on
    yes: retry-all

  - id: retry-all
    kind: action
    command: catalog retry all
`;
const written = () => parse(WRITTEN).definition;

for (const by of ['mouse', 'keyboard'] as const) {
  test(`R.C49 a flow with a fact as its start and a question in it, by ${by} alone, published`, async ({ page }) => {
    const press = async (target: ReturnType<typeof item>) => {
      if (by === 'mouse') return target.click();
      await target.focus();
      await page.keyboard.press('Enter');
    };
    await open(page, EMPTY);
    await press(item(page, /^original settled\s*start$/));
    await expect(row(page, 'fact')).toHaveAttribute('aria-current', 'true');
    // The start's own form: its fact, and a line of where.
    await expect(combo(page, 'fact')).toHaveValue('catalog.original.settled');
    await press(form(page).getByRole('button', { name: 'where: new', exact: true }));
    await expect(combo(page, 'name')).toHaveValue('outcome');
    // A start takes fixed values alone.
    await expect(form(page).getByRole('button', { name: 'outcome: value' })).toHaveCount(0);
    const kept = form(page).getByRole('checkbox', { name: 'kept' });
    if (by === 'mouse') await kept.check();
    else {
      await kept.focus();
      await page.keyboard.press('Space');
    }
    await press(item(page, /^failed$/));
    await press(item(page, /^question$/));
    await press(form(page).getByRole('button', { name: 'shows: new', exact: true }));
    const name = form(page).getByRole('textbox', { name: 'name', exact: true });
    await name.fill('what');
    await name.press('Enter');
    await textbox(page, 'what').fill('go on');
    // Thirty days where nothing is written, and nothing is.
    await expect(textbox(page, 'limit')).toHaveValue('');
    await expect(textbox(page, 'limit')).toHaveAttribute('placeholder', '30');
    // yes, no and late, in rows of their own.
    for (const exit of ['yes', 'no', 'late']) await expect(combo(page, exit)).toBeVisible();
    await expect(combo(page, 'next')).toHaveCount(0);
    await press(item(page, /^retry all$/));
    await expect.poll(() => definition(page)).toEqual(written());
    await expect(main(page).locator('.flow__heading .nc-status')).toContainText('saved');
    await press(main(page).getByRole('button', { name: 'publish', exact: true }));
    // Off until what publishing asks about is read.
    const yes = dialog(page).getByRole('button', { name: 'publish', exact: true });
    await expect(yes).toBeEnabled();
    await press(yes);
    await expect(main(page).getByRole('button', { name: 'edit', exact: true })).toBeVisible();
  });
}

test('R.C49 the palette: a start and a wait for each fact, found by label, name and service', async ({ page }) => {
  await open(page, EMPTY);
  await expect(item(page, /^a fact$/)).toHaveCount(0);
  const search = palette(page).getByRole('searchbox', { name: 'search steps' });
  for (const sought of ['package ready', 'package.ready', 'catalog']) {
    await search.fill(sought);
    await expect(item(page, /^package ready\s*start$/)).toBeVisible();
    await expect(item(page, /^package ready\s*wait$/)).toBeVisible();
  }
});

const WAITS = `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: w

steps:
  - id: w
    kind: wait
    fact: catalog.original.settled
    where:
      outcome: kept
      bytes: 5
    limit: 2h
    late: e
    next: e

  - id: e
    kind: end
    outcome: done
`;

test('R.C49 a wait goes between after, time of day and a fact, and keeps what each held', async ({ page }) => {
  await open(page, WAITS);
  await row(page, 'w').click();
  await combo(page, 'until').selectOption('for');
  await textbox(page, 'after').fill('5');
  // Only the chosen one is in the code.
  await expect.poll(() => code(page)).not.toContain('fact:');
  expect(await code(page)).not.toContain('late:');
  await combo(page, 'until').selectOption('until');
  await expect.poll(() => code(page)).not.toContain('for:');
  await combo(page, 'until').selectOption('fact');
  await expect.poll(() => code(page)).toContain('fact: catalog.original.settled');
  expect(await code(page)).toContain('outcome: kept');
  expect(await code(page)).toContain('limit: 2h');
  expect(await code(page)).toContain('late: e');
  await combo(page, 'until').selectOption('for');
  await expect(textbox(page, 'after')).toHaveValue('5');
});

test('R.C49 another fact keeps the lines whose field it has, and one undo brings the others back', async ({ page }) => {
  await open(page, WAITS);
  await row(page, 'w').click();
  // A wait takes values from before.
  await combo(page, 'fact').selectOption('catalog.package.ready');
  await expect.poll(() => code(page)).toContain('fact: catalog.package.ready');
  expect(await code(page)).not.toContain('outcome: kept');
  expect(await code(page)).not.toContain('where:');
  await main(page).getByRole('button', { name: 'undo', exact: true }).click();
  await expect.poll(() => code(page)).toContain('outcome: kept');
  expect(await code(page)).toContain('fact: catalog.original.settled');
  expect(await code(page)).toContain('bytes: 5');
});

test('R.C49 the list says the fact’s label, and how many fields a start is held to', async ({ page }) => {
  await open(page, WRITTEN);
  await expect(row(page, 'fact')).toContainText('original settled');
  await expect(row(page, 'fact')).toContainText('where 1');
});

test('R.C49 a fact no service offers stands by its name, not offered', async ({ page }) => {
  await open(page, WAITS.replace('catalog.original.settled', 'catalog.gone.thing'));
  await expect(row(page, 'w')).toContainText('catalog.gone.thing');
  await expect(row(page, 'w').locator('.flow-list__mark')).toContainText('not offered');
});

test('R.C49 a fact nobody sends: the start says its label and away, on the list and the page', async ({ page }) => {
  await open(page, WRITTEN);
  await page.goto(address('/automations', '&away=catalog.original.settled'));
  const away = main(page).locator('.automations__titled', { hasText: 'original settled' });
  await expect(away).toContainText('away');
  // The automation's own page: the same, and what the start is held to.
  await page.route('**/api/portal/automations/own.mine', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), definition: parse(WRITTEN).definition } });
  });
  await page.goto(address('/automations/own.mine', '&away=catalog.original.settled'));
  const start = main(page).locator('li', { hasText: 'original settled' });
  await expect(start).toContainText('away');
  await expect(start).toContainText('outcome: kept');
  // Not in the editor.
  await page.goto(address('/automations/own.mine/edit', '&away=catalog.original.settled'));
  await expect(tab(page, 'drawing')).toBeVisible();
  await expect(main(page)).not.toContainText('away');
});

test('R.C49 an older server: no facts, no question, and nothing of them', async ({ page }) => {
  await page.route('**/api/portal/automation-steps', async (route) => {
    const response = await route.fetch();
    const { facts: _, factsUnread: __, ...body } = await response.json();
    await route.fulfill({ response, json: { ...body, facts: [], starts: ['hand', 'schedule'], steps: ['action', 'choose', 'each', 'parallel', 'wait', 'tell', 'end'] } });
  });
  await open(page, EMPTY);
  await expect(item(page, /^by hand$/)).toBeVisible();
  await expect(item(page, /original settled|package ready|^question$|^a fact$/)).toHaveCount(0);
});

const axe = createRequire(import.meta.url).resolve('axe-core/axe.min.js');
async function violations(page: Page) {
  await page.addScriptTag({ path: axe });
  return page.evaluate(async () => {
    type Run = (of: unknown) => Promise<{ violations: { id: string; nodes: { html: string }[] }[] }>;
    const { run } = (window as unknown as { axe: { run: Run } }).axe;
    const found = await run({ exclude: ['.nc-usermenu__trigger'] });
    return found.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html.slice(0, 80)).join(' | ')}`);
  });
}
// Nothing of a form sticks out of the page.
const outside = (page: Page) =>
  page.evaluate(() => {
    const width = document.documentElement.clientWidth;
    return [...document.querySelectorAll('.flow-form, .flow-form *, .flow-list, .flow-list *')]
      .filter((el) => el.getBoundingClientRect().width > 1 && el.getBoundingClientRect().right > width + 0.5)
      .map((el) => `${el.tagName}.${el.getAttribute('class')}`);
  });

for (const [width, text] of [
  [390, 100],
  [320, 200],
  [768, 200],
  [1024, 100],
  [1280, 100],
  [1920, 100],
] as const) {
  test(`R.C49 the forms at ${width} pixels, text at ${text} %`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.goto(address('/automations'));
    const { revision } = await (await page.request.get('/api/portal/automations/own.mine/draft')).json();
    await page.request.put('/api/portal/automations/own.mine/draft', { data: { code: WAITS, revision } });
    await page.goto(address('/automations/own.mine/edit'));
    if (text !== 100) await page.addStyleTag({ content: `html { font-size: ${text}%; }` });
    // Where the window holds it the wait's form; narrower, the flow is read
    // alone, and its list says the fact.
    const read = main(page).getByRole('list', { name: 'flow' });
    await expect(tab(page, 'list').or(read).first()).toBeVisible();
    if (await tab(page, 'list').count()) {
      await tab(page, 'list').click();
      await row(page, 'w').click();
      await expect(combo(page, 'fact')).toHaveValue('catalog.original.settled');
      await expect(combo(page, 'until')).toHaveValue('fact');
    } else {
      await expect(read).toContainText('original settled');
    }
    if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/form-wait-${width}-${text}.png` });
    expect(await outside(page)).toEqual([]);
    expect(await violations(page)).toEqual([]);
  });
}
