// R.C50: a failed run run again from a step, in a real browser: the button and
// why it is off, what the form shows before the press, the press and its
// refusals. The answers are mock-again.mjs's, shaped as
// server/internal/api/automationagain.go writes them.
import { createRequire } from 'node:module';
import { expect, outlasting, test, type Locator, type Page, type Route } from './test';

test.use({ timezoneId: 'UTC' });

const id = (n: number) => String(n).padStart(32, '0');
const openRun = (page: Page, n: number, mode = '1', name = 'own.night') =>
  page.goto(`/?view=shell&at=${encodeURIComponent(`/automations/${name}/runs/${id(n)}`)}&automations-on=1&again=${mode}`);

const main = (page: Page) => page.getByRole('main');
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const dialog = (page: Page) => page.getByRole('dialog');
const again = (page: Page) => main(page).getByRole('button', { name: 'run again', exact: true });
const why = (page: Page) => main(page).locator('.automations__why');
const press = (page: Page) => dialog(page).getByRole('button', { name: 'run again', exact: true });
const tick = (page: Page) => dialog(page).getByRole('checkbox', { name: 'call again' });
const stepSelect = (page: Page) => dialog(page).getByRole('combobox', { name: 'step' });
const versionSelect = (page: Page) => dialog(page).getByRole('combobox', { name: 'version' });
const part = (page: Page, of: 'beside' | 'calls' | 'cleared' | 'inside' | 'missing') =>dialog(page).locator(`[data-again="${of}"]`);
// The rows of the calls, and a row's text: each value behind the label it has
// where there is no room for columns.
const calls = (page: Page) => part(page, 'calls').locator('tbody tr');
const called = (command: string, time: string, result: string) => `command${command}time${time}result${result}`;
const lacks = (step: string, name: string) => `step${step}name${name}valuemissing`;
const banner = (page: Page) => dialog(page).locator('.nc-strip');
// A fact's value by its name, within a part of the page.
const fact = (of: Locator, name: string) => of.locator('dt', { hasText: new RegExp(`^${name}$`) }).locator('xpath=following-sibling::dd[1]');

// What was asked of the run again, and what was sent.
function asked(page: Page) {
  const looks: string[] = [];
  const sent: unknown[] = [];
  page.on('request', (req) => {
    const url = new URL(req.url());
    if (!url.pathname.endsWith('/again')) return;
    if (req.method() === 'GET') looks.push(url.search);
    else sent.push(req.postDataJSON());
  });
  return { looks, sent };
}

// The form, opened and answered.
async function open(page: Page) {
  await again(page).click();
  await expect(press(page)).toBeVisible();
  await expect(stepSelect(page)).toBeVisible();
}

const options = (select: Locator) => select.locator('option').allTextContents();

// What has arrived is drawn.
const settled = (page: Page) => page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(done))));

test('R.C50 run again stands at the step that failed, and the form shows what it comes to before the press', async ({ page }) => {
  const { looks, sent } = asked(page);
  await openRun(page, 201);
  const card = main(page).locator('section.automations__card').filter({ has: page.locator('#automations-step') });
  await expect(card.getByRole('button', { name: 'run again' })).toBeVisible();
  await expect(again(page)).toHaveCount(1);
  await expect(again(page)).not.toHaveAttribute('aria-disabled', 'true');
  await expect(why(page)).toHaveCount(0);
  await open(page);
  // The version that runs now is set, as it differs from the run's.
  await expect(versionSelect(page)).toHaveValue('now');
  expect(await options(versionSelect(page))).toEqual(['1, old run', '2, current']);
  await expect(stepSelect(page)).toHaveValue('hold');
  expect(await options(stepSelect(page))).toEqual(['find titles', 'queue them', 'hold back']);
  await expect(calls(page)).toHaveText([called('catalog hold', '09:00', 'unknown')]);
  await expect(part(page, 'missing').locator('tbody tr')).toHaveText([lacks('hold back', 'label')]);
  // Without the tick nothing is pressed.
  await expect(tick(page)).not.toBeChecked();
  await expect(press(page)).toHaveAttribute('aria-disabled', 'true');
  await press(page).click({ force: true });
  expect(sent).toEqual([]);
  await tick(page).check();
  await expect(press(page)).not.toHaveAttribute('aria-disabled', 'true');
  await press(page).click();
  // The new run's page: it leads to the old one, says from which step, and its
  // kept steps say kept.
  const strip = main(page).locator('.automations__strip');
  await expect(fact(strip, 'step')).toHaveText('hold back');
  await expect(dialog(page)).toHaveCount(0);
  await expect(fact(strip, 'run')).toHaveText('own.night');
  await expect(fact(strip, 'step')).toHaveText('hold back');
  await expect(h1(page)).toBeFocused();
  expect(sent).toEqual([{ version: 'now', unknown: true, told: '201-hold-now-1-1' }]);
  expect(looks.at(-1)).toBe('?version=now');
  await main(page).getByRole('tab', { name: 'steps' }).click();
  await expect(main(page).locator('.automations__steps tbody tr[data-key] .nc-status')).toHaveText(['running', 'kept', 'kept']);
  await expect(again(page)).toHaveCount(0);
  // And the old one leads to the new one.
  await main(page).getByRole('tab', { name: 'drawing' }).click();
  await strip.getByRole('link', { name: 'run: own.night' }).click();
  await expect(again(page)).toHaveAttribute('aria-disabled', 'true');
  await expect(why(page)).toHaveText(/^run 1 March 2026, 09:00.*running$/);
  await again(page).click({ force: true });
  await expect(dialog(page)).toHaveCount(0);
  await why(page).getByRole('link').click();
  await expect(fact(strip, 'step')).toHaveText('hold back');
});

test('R.C50 from a step before, by the version the run had: a call that was done needs no tick', async ({ page }) => {
  const { looks, sent } = asked(page);
  await openRun(page, 202);
  await open(page);
  await expect(part(page, 'calls')).toHaveCount(0);
  await expect(part(page, 'missing')).toHaveCount(0);
  await expect(tick(page)).toHaveCount(0);
  await expect(press(page)).not.toHaveAttribute('aria-disabled', 'true');
  await stepSelect(page).selectOption('find');
  await expect(calls(page)).toHaveText([called('catalog queue', '09:00', 'done'), called('catalog hold', '09:00', 'done')]);
  await expect(tick(page)).toHaveCount(0);
  await expect(press(page)).not.toHaveAttribute('aria-disabled', 'true');
  expect(looks.at(-1)).toBe('?version=now&step=find');
  // By its own version that step is refused: the form stays and keeps both.
  await versionSelect(page).selectOption('its-own');
  await expect(banner(page)).toContainText('not approved');
  await expect(press(page)).toHaveAttribute('aria-disabled', 'true');
  await expect(part(page, 'calls')).toHaveCount(0);
  await expect(stepSelect(page)).toHaveValue('find');
  await expect(versionSelect(page)).toHaveValue('its-own');
  // And by the current one a step it doesn't have.
  await versionSelect(page).selectOption('now');
  await stepSelect(page).selectOption('queue');
  await expect(banner(page)).toContainText('step: unknown');
  await expect(stepSelect(page)).toHaveValue('queue');
  await versionSelect(page).selectOption('its-own');
  await expect(calls(page)).toHaveText([called('catalog queue', '09:00', 'done'), called('catalog hold', '09:00', 'done')]);
  await expect(banner(page)).toHaveCount(0);
  await press(page).click();
  await expect(main(page).locator('.automations__strip')).toContainText('queue them');
  expect(sent).toEqual([{ step: 'queue', version: 'its-own', unknown: true, told: '202-queue-its-own-2-0' }]);
});

test('R.C50 a run inside, a log that is cleared, values that are missing and a run beside stand as facts, and none of them stops the press', async ({ page }) => {
  const { sent } = asked(page);
  await openRun(page, 203);
  await open(page);
  // The run that goes on beside it, with a link and how it stands.
  const beside = part(page, 'beside');
  await expect(fact(beside, 'beside').getByRole('link')).toHaveText('1 March 2026, 09:00');
  await expect(fact(beside, 'beside').getByRole('link')).toHaveAttribute('href', new RegExp(`/automations/own.night/runs/${id(299)}$`));
  await expect(fact(beside, 'state')).toHaveText('running');
  // The call of the run that was inside, under its own automation.
  const group = part(page, 'calls').getByRole('group', { name: 'step: note' });
  await expect(fact(group, 'automation')).toHaveText('own.copy');
  await expect(calls(page)).toHaveText([called('catalog note', '09:00', 'unknown')]);
  const cleared = part(page, 'cleared');
  await expect(fact(cleared, 'run')).toHaveText('own.copy');
  await expect(fact(cleared, 'step')).toHaveText('hold back');
  await expect(fact(cleared, 'log')).toHaveText('cleared');
  await expect(fact(cleared, 'result')).toHaveText('unknown');
  await expect(part(page, 'missing').locator('tbody tr')).toHaveText([lacks('hold back', 'batch'), lacks('noteown.copy', 'item')]);
  await expect(press(page)).toHaveAttribute('aria-disabled', 'true');
  // The tick is of what is shown: another choice, and it is off again.
  await tick(page).check();
  await versionSelect(page).selectOption('its-own');
  await expect(tick(page)).not.toBeChecked();
  await versionSelect(page).selectOption('now');
  await expect(tick(page)).not.toBeChecked();
  await tick(page).check();
  await press(page).click();
  await expect(fact(main(page).locator('.automations__strip'), 'step')).toHaveText('hold back');
  expect(sent).toEqual([{ version: 'now', unknown: true, told: '203-hold-now-2-2' }]);
});

test('R.C50 many calls are counted and stand in groups by step, the first shown and the rest one press away', async ({ page }) => {
  await openRun(page, 204);
  await open(page);
  const list = part(page, 'calls');
  await expect(fact(list, 'calls').first()).toHaveText('41');
  const queue = list.getByRole('group', { name: 'step: queue them' });
  const hold = list.getByRole('group', { name: 'step: hold back' });
  await expect(fact(queue, 'calls')).toHaveText('40');
  await expect(fact(hold, 'calls')).toHaveText('1');
  const rows = queue.locator('tbody tr');
  const unknown = called('catalog queue', '09:00', 'unknown');
  const done = called('catalog queue', '09:00', 'done');
  // Those without an answer first.
  await expect(rows).toHaveText([unknown, unknown, unknown, done, done]);
  await expect(hold.locator('tbody tr')).toHaveCount(1);
  await expect(hold.getByRole('button', { name: 'show more' })).toHaveCount(0);
  await queue.getByRole('button', { name: 'show more' }).click();
  await expect(rows).toHaveCount(40);
  await expect(queue.getByRole('button', { name: 'show more' })).toHaveCount(0);
  await expect(queue).toBeFocused();
});

test('R.C50 inside a frame: where each item goes on, counted, the first shown', async ({ page }) => {
  await openRun(page, 214);
  await open(page);
  const inside = part(page, 'inside');
  await expect(fact(inside, 'inside')).toHaveText('7');
  const at = (step: string, item: string) => `step${step}item${item}`;
  const rows = inside.locator('tbody tr');
  await expect(rows).toHaveText([...['2', '3', '5', '7', '11'].map((item) => at('queue them', item))]);
  await inside.getByRole('button', { name: 'show more' }).click();
  await expect(rows).toHaveCount(7);
  // Of a frame inside a frame both numbers, from the outside in.
  await expect(rows.last().locator('.automations__titled > span')).toHaveText(['17', '4']);
  await expect(inside.getByRole('group', { name: 'inside' })).toBeFocused();
  // Of another step there is nothing inside to say.
  await stepSelect(page).selectOption('find');
  await expect(part(page, 'inside')).toHaveCount(0);
});

test('R.C50 run again is off with its reason where it can’t be, and isn’t there where there is none to offer', async ({ page }) => {
  for (const [n, name, reason] of [
    [205, 'own.night', 'log cleared'],
    [207, 'own.still', 'state paused'],
    [208, 'own.gone', 'state removed'],
    [209, 'own.draft', 'state waits for approval'],
  ] as const) {
    await openRun(page, n, '1', name);
    await expect(again(page)).toHaveAttribute('aria-disabled', 'true');
    await expect(why(page)).toHaveText(reason);
    // The reason is the button's description, and a press opens nothing.
    await expect(again(page)).toHaveAccessibleDescription(reason);
    await again(page).click({ force: true });
    await again(page).press('Enter');
    await expect(dialog(page)).toHaveCount(0);
  }
  // A run that was run again leads to the run that took its place.
  await openRun(page, 206);
  await expect(again(page)).toHaveAttribute('aria-disabled', 'true');
  await why(page).getByRole('link', { name: 'run: 1 March 2026, 09:00' }).click();
  await expect(fact(main(page).locator('.automations__strip'), 'step')).toHaveText('hold back');

  // Outside its steps: by the heading.
  await openRun(page, 211);
  await expect(main(page).locator('.automations__actions').getByRole('button', { name: 'run again' })).toBeVisible();
  await expect(again(page)).toHaveCount(1);
  // The same number for both versions: the run's own stands.
  await openRun(page, 212, '1', 'own.same');
  await open(page);
  await expect(versionSelect(page)).toHaveValue('its-own');
  expect(await options(versionSelect(page))).toEqual(['1, old run', '1, current']);

  // A run that didn't fail: nothing is asked.
  const { looks } = asked(page);
  await openRun(page, 210);
  await expect(h1(page)).toBeVisible();
  await expect(main(page).locator('.automations__heading .nc-status')).toContainText('done');
  await expect(again(page)).toHaveCount(0);
  expect(looks).toEqual([]);
  // An older server, and someone without administrator's rights: both have
  // answered, and there is no button.
  for (const mode of ['old', 'forbidden']) {
    const answered = [page.waitForResponse((r) => r.url().endsWith('/again')), page.waitForResponse((r) => r.url().endsWith('/automations/own.night'))];
    await openRun(page, 201, mode);
    for (const response of await Promise.all(answered)) await response.finished();
    await settled(page);
    await expect(main(page).locator('.automations__heading .nc-status')).toContainText('failed');
    await expect(again(page)).toHaveCount(0);
    await expect(why(page)).toHaveCount(0);
  }
});

test('R.C50 a run inside another is run again alone, and says of which it is', async ({ page }) => {
  await openRun(page, 213);
  await open(page);
  await expect(calls(page)).toHaveText([called('catalog hold', '09:00', 'unknown')]);
  await tick(page).check();
  await press(page).click();
  const strip = main(page).locator('.automations__strip');
  await expect(fact(strip, 'step')).toHaveText('hold back');
  await expect(fact(strip, 'run')).toHaveText('own.night');
});

test('R.C50 what was told is another by the press: the form stays with what holds now, the tick off and the focus where it was', async ({ page }) => {
  const { sent } = asked(page);
  await openRun(page, 201, 'changed');
  await open(page);
  await tick(page).check();
  await press(page).focus();
  await page.keyboard.press('Enter');
  await expect(banner(page)).toContainText('run again: changed');
  await expect(calls(page)).toHaveText([called('catalog hold', '09:00', 'unknown'), called('catalog find', '09:00', 'unknown')]);
  await expect(tick(page)).not.toBeChecked();
  await expect(press(page)).toHaveAttribute('aria-disabled', 'true');
  await expect(press(page)).toBeFocused();
  await expect(versionSelect(page)).toHaveValue('now');
  await tick(page).check();
  await press(page).click();
  await expect(fact(main(page).locator('.automations__strip'), 'step')).toHaveText('hold back');
  expect(sent).toEqual([
    { version: 'now', unknown: true, told: '201-hold-now-1-1' },
    { version: 'now', unknown: true, told: '201-hold-now-2-1' },
  ]);
});

test('R.C50 told that it wasn’t told: the same, with what was chosen', async ({ page }) => {
  await openRun(page, 202, 'not-told');
  await open(page);
  await stepSelect(page).selectOption('find');
  await expect(calls(page)).toHaveCount(2);
  await press(page).focus();
  await page.keyboard.press('Enter');
  await expect(banner(page)).toContainText('run again: changed');
  await expect(stepSelect(page)).toHaveValue('find');
  await expect(calls(page)).toHaveCount(2);
  await expect(press(page)).toBeFocused();
  await press(page).click();
  await expect(fact(main(page).locator('.automations__strip'), 'step')).toHaveText('find titles');
});

test('R.C50 every refusal of the press keeps the form and what was chosen', async ({ page }) => {
  await openRun(page, 202);
  await open(page);
  await stepSelect(page).selectOption('find');
  await expect(calls(page)).toHaveCount(2);
  let refusal = '';
  let values: Record<string, unknown> = {};
  await page.route('**/automation-runs/*/again', (route) =>
    route.request().method() === 'POST' ? route.fulfill({ status: 409, json: { error: refusal, values } }) : route.fallback(),
  );
  for (const [code, says, more] of [
    ['automations-off', 'automations off', {}],
    ['paused', 'paused', {}],
    ['removed', 'removed', {}],
    ['not-approved', 'not approved', { commands: ['catalog hold'] }],
    ['log-gone', 'log: cleared', {}],
    ['no-step', 'step: unknown', { step: 'find' }],
    ['over-limit', 'over its limit', {}],
    ['not-failed', 'run again: failed', { state: 'running' }],
  ] as const) {
    refusal = code;
    values = more;
    await press(page).click();
    await expect(banner(page)).toContainText(says);
    await expect(stepSelect(page)).toHaveValue('find');
    await expect(versionSelect(page)).toHaveValue('now');
    await expect(calls(page)).toHaveCount(2);
    await expect(press(page)).not.toHaveAttribute('aria-disabled', 'true');
  }
  // Another choice takes what was said of the press away.
  await stepSelect(page).selectOption('hold');
  await expect(banner(page)).toHaveCount(0);
});

test('R.C50 two admins at once: the second is shown the run that took its place, and nothing chosen is lost', async ({ page }) => {
  const other = await page.context().newPage();
  for (const one of [page, other]) {
    await openRun(one, 201);
    await open(one);
  }
  await tick(page).check();
  await tick(other).check();
  await press(page).click();
  await expect(fact(main(page).locator('.automations__strip'), 'step')).toHaveText('hold back');
  await press(other).click();
  const told = dialog(other).getByRole('status').first();
  await expect(told.getByRole('link', { name: 'run: 1 March 2026, 09:00' })).toBeVisible();
  await expect(fact(told, 'state')).toHaveText('running');
  await expect(press(other)).toHaveAttribute('aria-disabled', 'true');
  await expect(stepSelect(other)).toHaveValue('hold');
  await expect(versionSelect(other)).toHaveValue('now');
  await expect(tick(other)).toBeChecked();
  // The page behind has read again.
  await expect(other.locator('main .automations__why')).toContainText('running');
  await told.getByRole('link').click();
  await expect(dialog(other)).toHaveCount(0);
  await expect(fact(main(other).locator('.automations__strip'), 'run')).toHaveText('own.night');
});

test('R.C50 a press that isn’t answered keeps the form, and the next one says that the run was run again', async ({ page }) => {
  await openRun(page, 202);
  await open(page);
  // The server takes the first press, and the page never hears of it.
  let pressed = 0;
  await page.route(
    '**/automation-runs/*/again',
    outlasting(async (route: Route) => {
      if (route.request().method() !== 'POST' || pressed++ > 0) return route.fallback();
      await route.fetch();
      await route.abort('connectionreset');
    }),
  );
  await press(page).click();
  await expect(banner(page)).toContainText('run again: failed');
  await expect(why(page)).toContainText('running');
  await press(page).click();
  await expect(dialog(page).getByRole('link', { name: 'run: 1 March 2026, 09:00' })).toBeVisible();
});

test('R.C50 nothing is pressed while an answer is on its way, and one of an older choice that comes late is not taken', async ({ page }) => {
  const { sent } = asked(page);
  await openRun(page, 202);
  await open(page);
  let release = () => {};
  const gate = new Promise<void>((resolve) => (release = resolve));
  await page.route(
    '**/again?*step=find*',
    outlasting(async (route: Route) => {
      await gate;
      await route.continue();
    }),
  );
  await stepSelect(page).selectOption('find');
  await expect(press(page)).toHaveAttribute('aria-disabled', 'true');
  await expect(calls(page)).toHaveCount(0);
  await press(page).click({ force: true });
  await stepSelect(page).selectOption('hold');
  await expect(press(page)).not.toHaveAttribute('aria-disabled', 'true');
  const late = page.waitForResponse((r) => r.url().includes('step=find'));
  release();
  await (await late).finished();
  await settled(page);
  await expect(stepSelect(page)).toHaveValue('hold');
  await expect(press(page)).not.toHaveAttribute('aria-disabled', 'true');
  await expect(calls(page)).toHaveCount(0);
  expect(sent).toEqual([]);
});

test('R.C50 by keyboard alone: to the failed step’s row with Tab and arrows, the choices, the tick and the press', async ({ page }) => {
  await openRun(page, 201);
  await expect(again(page)).toBeVisible();
  const tabTo = async (target: Locator, key = 'Tab') => {
    await expect(target).toBeVisible();
    for (let i = 0; i < 60 && !(await target.evaluate((el) => el === document.activeElement)); i++) await page.keyboard.press(key);
    await expect(target).toBeFocused();
  };
  // An arrow on a closed list opens it on a Mac, where its first letter chooses.
  const choose = async (mac: string, arrows: number) => {
    if (process.platform === 'darwin') await page.keyboard.press(mac);
    else for (let i = 0; i < arrows; i++) await page.keyboard.press('ArrowUp');
  };
  await tabTo(main(page).getByRole('tab', { name: 'drawing' }));
  await page.keyboard.press('ArrowRight');
  await page.keyboard.press('Enter');
  await expect(main(page).getByRole('tab', { name: 'steps' })).toHaveAttribute('aria-selected', 'true');
  await tabTo(again(page));
  await page.keyboard.press('Enter');
  await expect(stepSelect(page)).toBeVisible();
  // Escape leaves it, and the focus is back on the button.
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
  await expect(again(page)).toBeFocused();
  await page.keyboard.press('Enter');
  await tabTo(stepSelect(page));
  await choose('f', 2);
  await expect(stepSelect(page)).toHaveValue('find');
  await expect(calls(page)).toHaveCount(2);
  await expect(stepSelect(page)).toBeFocused();
  await tabTo(versionSelect(page));
  await choose('1', 1);
  await expect(versionSelect(page)).toHaveValue('its-own');
  await expect(calls(page)).toHaveCount(2);
  await expect(versionSelect(page)).toBeFocused();
  await tabTo(tick(page));
  await page.keyboard.press('Space');
  await expect(tick(page)).toBeChecked();
  await tabTo(press(page));
  await page.keyboard.press('Enter');
  await expect(main(page).locator('.automations__heading .nc-status')).toContainText('running');
  await expect(h1(page)).toBeFocused();
  await expect(dialog(page)).toHaveCount(0);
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
// Nothing of the page or the form sticks out, and nothing of them is scrolled
// sideways.
const outside = (page: Page) =>
  page.evaluate(() => {
    const width = document.documentElement.clientWidth;
    const scrolls = (el: Element) => ['auto', 'scroll'].includes(getComputedStyle(el).overflowX) && el.scrollWidth > el.clientWidth + 1;
    const scrolled = (el: Element) => {
      for (let at = el.parentElement; at; at = at.parentElement) if (['auto', 'scroll', 'hidden'].includes(getComputedStyle(at).overflowX) && at.scrollWidth > at.clientWidth) return true;
      return false;
    };
    return [...document.querySelectorAll('.automations__againform, .automations__againform *, .automations__again, .automations__again *')]
      .filter((el) => (el.getBoundingClientRect().width > 1 && el.getBoundingClientRect().right > width + 0.5 && !scrolled(el)) || scrolls(el))
      .map((el) => `${el.tagName}.${el.getAttribute('class')}`);
  });

for (const [width, text] of [
  [320, 200],
  [390, 100],
  [390, 200],
  [768, 200],
  [1280, 100],
  [1280, 200],
] as const) {
  for (const theme of ['dark', 'light'] as const) {
    test(`R.C50 run again at ${width} pixels, text at ${text} %, ${theme}: nothing beside the page, the accessibility check finds nothing`, async ({ page }) => {
      await page.setViewportSize({ width, height: width < 768 ? 844 : 800 });
      await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: theme });
      const zoom = async () => {
        if (text !== 100) await page.addStyleTag({ content: `html { font-size: ${text}%; }` });
      };
      for (const n of [203, 204, 206]) {
        await openRun(page, n);
        await zoom();
        // Where the drawing is shown the button is in the failed step's card.
        await expect(again(page)).toBeVisible();
        expect(await outside(page)).toEqual([]);
        expect(await violations(page)).toEqual([]);
        if (n === 206) continue;
        await open(page);
        await expect(part(page, 'calls')).toBeVisible();
        await expect(press(page)).toBeInViewport();
        await tick(page).scrollIntoViewIfNeeded();
        await expect(tick(page)).toBeInViewport();
        expect(await outside(page)).toEqual([]);
        expect(await violations(page)).toEqual([]);
      }
    });
  }
}
