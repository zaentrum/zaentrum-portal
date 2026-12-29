// R.C46, the editor's palette and forms, in a real browser: steps added and
// connected by press and by key, each kind's fields written as they are set,
// and a whole flow built from nothing.
import { readFileSync } from 'node:fs';
import { expect, test, type Page } from './test';

const main = (page: Page) => page.getByRole('main');
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const row = (page: Page, id: string) => main(page).locator(`button[data-flow-id="${id}"]`);
const form = (page: Page) => main(page).locator('aside.flow__form');
const palette = (page: Page) => main(page).locator('.flow-palette');
const press = (page: Page, name: string) => palette(page).getByRole('button', { name, exact: true }).click();
const search = (page: Page) => palette(page).getByRole('searchbox', { name: 'search steps' });
const text = (page: Page, name: string) => form(page).getByRole('textbox', { name, exact: true });
const choice = (page: Page, name: string) => form(page).getByRole('combobox', { name, exact: true });
const exit = (page: Page, name: string) => form(page).getByRole('group', { name: 'exits' }).getByRole('combobox', { name, exact: true });
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });

const view = (page: Page, name: 'drawing' | 'list') => page.getByRole('tab', { name, exact: true }).click();
// The editor on its view list, whose rows these tests read.
async function open(page: Page, name = 'own.sweep') {
  await page.goto(`/?view=shell&at=%2Fautomations%2F${name}%2Fedit&automations-on=1`);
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

const code = async (page: Page, name = 'own.sweep'): Promise<string> => (await (await page.request.get(`/api/portal/automations/${name}/draft`)).json()).code;
async function holds(page: Page, body: string, name = 'own.sweep') {
  const { revision } = await (await page.request.get(`/api/portal/automations/${name}/draft`)).json();
  expect((await page.request.put(`/api/portal/automations/${name}/draft`, { data: { code: body, revision } })).status()).toBe(200);
}
// Everything but the places, which the flow is drawn by.
const body = (c: string) => c.split('\nlayout:')[0].trimEnd();
const saved = (page: Page, name?: string) => expect.poll(() => code(page, name));

async function rename(page: Page, to: string) {
  await text(page, 'id').fill(to);
  await text(page, 'id').press('Enter');
  await expect(row(page, to)).toHaveAttribute('aria-current', 'true');
}

// The flow's last run, as portal-api answers one: what `again` answered names
// more than its command declares.
async function ranBefore(page: Page) {
  const run = { id: 'r1', version: 1, start: 'by-hand', startKind: 'hand', startedByLine: 'harness', began: '2026-03-01T02:00:00Z', state: 'done' };
  const answered = JSON.stringify({ message: 'ok', retried: 3 });
  const again = { path: 'again:1', step: 'again', visit: 1, kind: 'action', name: 'catalog retry all', command: 'catalog retry all', state: 'done', began: run.began, answer: { text: answered, size: answered.length, cut: false } };
  await page.route(/\/api\/portal\/automations\/own\.nightly-retry\/runs\?/, (route) => route.fulfill({ json: { runs: [run], total: 1 } }));
  await page.route(/\/api\/portal\/automation-runs\/r1/, (route) => route.fulfill({ json: { ...run, automation: 'own.nightly-retry', title: 'nightly retry', steps: [again], total: 1 } }));
}
// A value taken from the list of its field, by its step and path.
async function chosen(page: Page, field: string, value: string) {
  await form(page).getByRole('button', { name: `${field}: value` }).click();
  await form(page).locator('.flow-field__values').getByRole('button', { name: value, exact: true }).click();
}

test('R.C46 the flow “nightly retry”, built from nothing by mouse and keyboard alone, is that code but for its places', async ({ page }) => {
  await ranBefore(page);
  await page.goto('/?view=shell&at=%2Fautomations&automations-on=1');
  await button(page, 'new').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: 'title' }).fill('nightly retry');
  await dialog.getByRole('button', { name: 'new', exact: true }).click();
  await expect(h1(page)).toHaveAccessibleName('nightly retry');

  await view(page, 'list');
  await main(page).getByRole('region', { name: 'start', exact: true }).getByRole('button', { name: 'schedule' }).click();
  await rename(page, 'nightly');
  await form(page).getByLabel('at', { exact: true }).fill('03:00');
  await press(page, 'by hand');
  await rename(page, 'by-hand');

  await row(page, 'nightly').click();
  await press(page, 'failed');
  await rename(page, 'failed-steps');
  await row(page, 'by-hand').click();
  await exit(page, 'next').selectOption('failed-steps');

  await row(page, 'failed-steps').click();
  await press(page, 'choice');
  await rename(page, 'some');
  await chosen(page, 'value', 'failed-steps failedTotal');
  await form(page).getByRole('button', { name: 'cases: new' }).click();
  await text(page, 'name').fill('some');
  await text(page, 'name').press('Enter');
  await choice(page, 'some: value').selectOption('least');
  await text(page, 'at least').fill('1');

  await exit(page, 'some').selectOption('+');
  await expect(search(page)).toBeFocused();
  await press(page, 'retry all');
  await rename(page, 'again');

  await press(page, 'notice');
  await rename(page, 'told');
  await text(page, 'title').fill('tried again');
  for (const [name, value] of [
    ['failed steps', 'failed-steps failedTotal'],
    ['tried again', 'again retried'],
  ]) {
    await form(page).getByRole('button', { name: 'shows: new' }).click();
    const line = form(page).getByRole('group', { name: 'shows' }).getByRole('textbox', { name: 'name' }).last();
    await line.fill(name);
    await line.press('Enter');
    await chosen(page, name, value);
  }

  await row(page, 'some').click();
  await exit(page, 'otherwise').selectOption('+');
  await press(page, 'end');
  await rename(page, 'none');
  await choice(page, 'outcome').selectOption('done');

  await h1(page).getByRole('button').click();
  await text(page, 'remark').fill('Every night, what failed is tried again.');

  const nightly = readFileSync(new URL('./vectors/nightly.yaml', import.meta.url), 'utf8');
  await saved(page, 'own.nightly-retry').toContain('# Every night');
  await expect.poll(async () => body(await code(page, 'own.nightly-retry'))).toBe(body(nightly));
});

test('R.C46 the palette: its groups, a search, a step after the selected one, and Enter', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await expect(palette(page).getByRole('group')).toHaveCount(5);
  await expect(palette(page).getByRole('group', { name: 'Example' }).getByRole('button')).toHaveText(['items', 'sweep']);
  await expect(palette(page).getByRole('button', { name: 'failed', exact: true })).toHaveAttribute('title', 'the titles that failed');

  await search(page).fill('retries every');
  await expect(palette(page).getByRole('button')).toHaveText(['retry all']);
  await search(page).fill('storage');
  await row(page, 'look').click();
  await search(page).press('Enter');
  await expect(search(page)).toHaveValue('');
  await expect(row(page, 'storage')).toHaveAttribute('aria-current', 'true');
  await expect(row(page, 'storage')).toBeFocused();
  await expect(text(page, 'id')).toHaveValue('storage');
  // Its next leads on already: the step is connected to the first exit that leads nowhere.
  await saved(page).toMatch(/command: catalog failed\n {4}next: again\n {4}late: storage/);
});

test('R.C46 A on a step asks for the next, Escape goes back, “new step” connects the exit', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await row(page, 'again').focus();
  await page.keyboard.press('a');
  await expect(search(page)).toBeFocused();
  await page.keyboard.type('items');
  await page.keyboard.press('Escape');
  await expect(search(page)).toHaveValue('');
  await expect(search(page)).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(row(page, 'again')).toBeFocused();

  await page.keyboard.press('a');
  await page.keyboard.type('items');
  await page.keyboard.press('Enter');
  await expect(row(page, 'items')).toBeFocused();
  await saved(page).toMatch(/command: catalog retry all\n {4}next: items/);

  // The exit that fails, to a step of its own.
  await row(page, 'look').click();
  await exit(page, 'failed').selectOption('+');
  await expect(search(page)).toBeFocused();
  await page.keyboard.type('end');
  await page.keyboard.press('Enter');
  await saved(page).toContain('failed: end');

  // “—” takes the connection out again.
  await row(page, 'look').click();
  await exit(page, 'failed').selectOption('');
  await saved(page).not.toContain('failed: end');
});

test('R.C46 a form closes at Escape and at a press beside the step; the focus goes back', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await expect(form(page)).toHaveCount(0);
  await row(page, 'look').click();
  await expect(form(page)).toBeVisible();
  await text(page, 'title').press('Escape');
  await expect(form(page)).toHaveCount(0);
  await expect(row(page, 'look')).toBeFocused();

  await h1(page).getByRole('button').click();
  await expect(text(page, 'title')).toHaveValue('my sweep');
  await form(page).getByRole('button', { name: 'close' }).click();
  await expect(form(page)).toHaveCount(0);

  await row(page, 'look').click();
  await main(page).locator('.flow__list').click({ position: { x: 5, y: 400 } });
  await expect(form(page)).toHaveCount(0);
});

test('R.C46 a title typed is one step of undo, and an id taken is said and changes nothing', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await row(page, 'look').click();
  await text(page, 'title').pressSequentially('what failed');
  await saved(page).toContain('title: what failed');
  await button(page, 'undo').click();
  await saved(page).toBe(FLOW);
  await expect(text(page, 'title')).toHaveValue('');
  await expect(button(page, 'undo')).toBeDisabled();

  await text(page, 'id').fill('again');
  await text(page, 'id').press('Enter');
  await expect(form(page)).toContainText('name: taken');
  await expect(row(page, 'look')).toHaveCount(1);
  await text(page, 'id').fill('seen');
  await text(page, 'id').press('Tab');
  await expect(row(page, 'seen')).toHaveAttribute('aria-current', 'true');
  await saved(page).toContain('next: seen');
  await saved(page).not.toContain('look');
});

test('R.C46 a command’s inputs, each by its type: written as set, taken out as emptied', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await row(page, 'again').click();
  await press(page, 'rules');
  await expect(form(page)).toContainText('catalog rules');
  await expect(form(page)).toContainText('changes');
  await saved(page).toContain('command: catalog rules');
  await saved(page).not.toContain('with:');

  await choice(page, 'sort').selectOption('title');
  await form(page).getByRole('switch', { name: 'descending' }).click();
  await form(page).getByRole('checkbox', { name: 'over-size-cap' }).check();
  await text(page, 'first').fill('5');
  await text(page, 'limit').last().fill('2');
  await saved(page).toContain('sort: title');
  await saved(page).toContain('descending: true');
  await saved(page).toContain('over-size-cap');
  await saved(page).toContain('first: 5');

  await choice(page, 'sort').selectOption('');
  await form(page).getByRole('checkbox', { name: 'over-size-cap' }).uncheck();
  await text(page, 'first').fill('');
  await form(page).getByRole('button', { name: 'descending: remove' }).click();
  await saved(page).not.toMatch(/sort:|descending|over-size-cap|first:|with:/);
});

test('R.C46 a value from before: the list of what may stand there, and one put in', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await row(page, 'again').click();
  await form(page).getByRole('button', { name: 'step: value' }).click();
  const values = form(page).locator('.flow-field__values');
  await values.getByRole('button', { name: /look/ }).first().click();
  await saved(page).toMatch(/step: "?\{look\./);
  await expect(values).toHaveCount(0);
  await expect(form(page).locator('.flow-field .flow-named')).toContainText('look');
});

test('R.C46 the forms of a choice, a wait, a schedule, what a hand start takes and the flow’s parameters', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await row(page, 'again').click();
  await press(page, 'wait');
  await text(page, 'after').fill('10');
  await saved(page).toContain('for: 10m');
  await choice(page, 'until').selectOption('until');
  await text(page, 'time of day').fill('06:00');
  await saved(page).toMatch(/until: "?06:00/);
  await saved(page).not.toContain('for: 10m');

  await press(page, 'schedule');
  await choice(page, 'every').selectOption('week');
  await choice(page, 'on').selectOption('5');
  await form(page).getByLabel('at', { exact: true }).fill('23:30');
  await saved(page).toContain('cron: 30 23 * * 5');
  await choice(page, 'every').selectOption('month');
  await choice(page, 'on').selectOption('28');
  await saved(page).toContain('cron: 30 23 28 * *');
  await choice(page, 'every').selectOption('other');
  await text(page, 'written form').fill('*/5 * * * *');
  await saved(page).toContain('cron: "*/5 * * * *"');

  await row(page, 'by-hand').click();
  await form(page).getByRole('button', { name: 'takes: new' }).click();
  await text(page, 'label').fill('batch');
  await choice(page, 'type').selectOption('int');
  await text(page, 'default').fill('20');
  await saved(page).toMatch(/takes:[\s\S]*label: batch[\s\S]*type: int/);

  await h1(page).getByRole('button').click();
  await form(page).getByRole('switch', { name: 'fills the library' }).click();
  await text(page, 'runs at once').fill('3');
  await form(page).getByRole('button', { name: 'parameters: new' }).click();
  await saved(page).toContain('fills: true');
  await saved(page).toContain('at-once: 3');
  await saved(page).toContain('parameters:');
});

test('R.C46 where the flow would be narrower than 480 px beside it, the palette folds into “steps”', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 900 });
  await holds(page, FLOW);
  await open(page);
  // 768 less the palette's 13.5 rem leaves the flow 552 px: it stays.
  await expect(palette(page)).toBeVisible();
  await expect(button(page, 'steps')).toBeHidden();
  // Larger text takes the room.
  await page.addStyleTag({ content: 'html { font-size: 200% }' });
  await expect(palette(page)).toBeHidden();
  await button(page, 'steps').click();
  await expect(search(page)).toBeFocused();
  await press(page, 'items');
  await expect(palette(page)).toBeHidden();
  await expect(row(page, 'items')).toHaveAttribute('aria-current', 'true');
  // The form lies over the right side.
  await expect(form(page)).toHaveCSS('position', 'absolute');

  await page.setViewportSize({ width: 2560, height: 1440 });
  await expect(palette(page)).toBeVisible();
  await expect(button(page, 'steps')).toBeHidden();
  await expect(form(page)).toHaveCSS('position', 'relative');
});
