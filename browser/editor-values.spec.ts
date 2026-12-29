// R.C46, what the editor's forms show of values and times, in a real browser:
// the total of a command's pages among the values from before, the word of a
// choice without a case, and the next runs of a schedule. The mock holds the
// draft as the server does (mock-automations.mjs).
import { expect, outlasting, test, type Locator, type Page, type Route } from './test';

const main = (page: Page) => page.getByRole('main');
const row = (page: Page, id: string) => main(page).locator(`button[data-flow-id="${id}"]`);
const form = (page: Page) => main(page).locator('aside.flow__form');
const text = (page: Page, name: string) => form(page).getByRole('textbox', { name, exact: true });
const values = (page: Page) => form(page).locator('.flow-field__values');
const DRAFT = '**/api/portal/automations/*/draft*';

const visit = (page: Page, name = 'own.sweep') => page.goto(`/?view=shell&at=%2Fautomations%2F${name}%2Fedit&automations-on=1`);
// The editor on its view list, whose rows these tests read.
async function open(page: Page, name = 'own.sweep') {
  await visit(page, name);
  await page.getByRole('tab', { name: 'list', exact: true }).click();
}

const code = async (page: Page): Promise<string> => (await (await page.request.get('/api/portal/automations/own.sweep/draft')).json()).code;
async function holds(page: Page, body: string) {
  const { revision } = await (await page.request.get('/api/portal/automations/own.sweep/draft')).json();
  expect((await page.request.put('/api/portal/automations/own.sweep/draft', { data: { code: body, revision } })).status()).toBe(200);
}

const FLOW = `flow: 1
title: my sweep

starts:
  - id: nightly
    kind: schedule
    cron: 0 3 * * *
    next: failed-steps

steps:
  - id: failed-steps
    kind: action
    command: catalog failed
    next: some

  - id: some
    kind: choose
`;

test('R.C46 the total of a command’s pages is listed with the values, after what it shows, and chosen from the list', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await row(page, 'some').click();
  await form(page).getByRole('button', { name: 'value: value' }).click();
  const steps = values(page).getByRole('group', { name: 'steps' });
  await expect(steps.getByRole('button')).toHaveText(['failed-steps·failed', 'failed-steps·failedTotal']);
  await steps.getByRole('button', { name: 'failed-steps failedTotal' }).click();
  await expect(text(page, 'value')).toHaveValue('{failed-steps.failedTotal}');
  await expect.poll(() => code(page)).toContain('value: "{failed-steps.failedTotal}"');
});

// The letters a text is set in.
const letters = (of: Locator) =>
  of.evaluate((el) => {
    const s = getComputedStyle(el);
    return [s.fontFamily, s.fontSize, s.fontWeight, s.color].join(' | ');
  });

test('R.C46 a choice with neither a value nor a case names each once: in the form, the problems and the code', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await row(page, 'some').click();
  const value = form(page).getByText('value: missing');
  const cases = form(page).getByText('case: missing');
  await expect(value).toHaveCount(1);
  await expect(cases).toHaveCount(1);
  await expect(form(page).getByRole('group', { name: 'cases' }).getByText('case: missing')).toBeVisible();
  expect(await letters(cases)).toBe(await letters(value));

  await page.keyboard.press('Escape');
  await main(page).getByRole('button', { name: /problems 2$/ }).click();
  const found = main(page).getByRole('list', { name: 'problems' }).getByRole('listitem');
  await expect(found.filter({ hasText: 'case: missing' })).toHaveCount(1);
  await expect(found.filter({ hasText: 'value: missing' })).toHaveCount(1);

  await page.getByRole('tab', { name: 'code', exact: true }).click();
  const lines = main(page).locator('.flow-found');
  await expect(lines.getByRole('button').filter({ hasText: 'case: missing' })).toHaveCount(1);
  await expect(lines.getByRole('button').filter({ hasText: 'value: missing' })).toHaveCount(1);
});

// What stands under “next runs”: a term and its definition.
const next = (page: Page) => form(page).locator('dl').filter({ has: page.getByRole('term').filter({ hasText: /^next runs$/ }) }).getByRole('definition');
const days = (at: string) => [2, 3, 4].map((d) => `${d} March 2026, ${at}`);

test.describe('in a browser six hours behind the server', () => {
  test.use({ timezoneId: 'America/New_York' });

  test('R.C46 a schedule shows its next three runs by the server’s clock, and “—” while a change is not saved', async ({ page }) => {
    await holds(page, FLOW);
    await open(page);
    await row(page, 'nightly').click();
    await expect(next(page).locator('time')).toHaveText(days('03:00'));

    // The save is held: what was counted for the hour before is not shown.
    let release = () => {};
    const held = new Promise<void>((done) => (release = done));
    await page.route(
      DRAFT,
      outlasting(async (route: Route) => {
        if (route.request().method() === 'PUT') await held;
        await route.fallback();
      }),
    );
    await form(page).getByLabel('at', { exact: true }).fill('04:00');
    await expect(next(page)).toHaveText('—');
    release();
    await expect(next(page).locator('time')).toHaveText(days('04:00'));
  });
});

test('R.C46 next runs: “—” where the save fails and where the schedule has a problem, never the times before', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await row(page, 'nightly').click();
  await expect(next(page).locator('time')).toHaveText(days('03:00'));

  let down = true;
  await page.route(
    DRAFT,
    outlasting((route: Route) => (down && route.request().method() === 'PUT' ? route.fulfill({ status: 502, body: 'bad gateway' }) : route.fallback())),
  );
  const tried = page.waitForResponse((r) => r.request().method() === 'PUT' && r.status() === 502);
  await form(page).getByLabel('at', { exact: true }).fill('05:00');
  await tried;
  await expect(next(page)).toHaveText('—');
  down = false;
  await expect(next(page).locator('time')).toHaveText(days('05:00'));

  await form(page).getByRole('combobox', { name: 'every', exact: true }).selectOption('other');
  await text(page, 'written form').fill('61 3 * * *');
  await expect.poll(() => code(page)).toContain('cron: 61 3 * * *');
  await expect(main(page).locator('.flow__heading .nc-status')).toHaveText(/problems/);
  await expect(next(page)).toHaveText('—');
});

test('R.C46 read alone, a schedule has no row “next runs”: no draft is counted there', async ({ page }) => {
  await open(page, 'zaentrum.nightly-retry');
  await row(page, 'nightly').click();
  // The form stands, with what the schedule says, and nothing of the next runs.
  await expect(form(page).getByRole('term').filter({ hasText: /^written form$/ })).toBeVisible();
  await expect(form(page).getByRole('term').filter({ hasText: /^next runs$/ })).toHaveCount(0);
});

test('R.C46 next runs at 768 pixels with text at 200 %, right to left: each time whole, nothing beside the page', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 1000 });
  await holds(page, FLOW);
  await open(page);
  await page.evaluate(() => (document.documentElement.dir = 'rtl'));
  await page.addStyleTag({ content: 'html { font-size: 200% }' });
  await row(page, 'nightly').click();
  const times = next(page).locator('time');
  await expect(times).toHaveText(days('03:00'));
  // Read left to right within the line: the day before the month.
  await expect(times.first().locator('bdi')).toHaveAttribute('dir', 'ltr');
  for (const time of await times.all()) {
    await time.scrollIntoViewIfNeeded();
    await expect(time).toBeInViewport({ ratio: 1 });
  }
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(768);
});
