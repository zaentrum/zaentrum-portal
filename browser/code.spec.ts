// R.C46, the view code and the view both, in a real browser: the draft's code as
// its field holds it, beside and between the drawing and the list. The mock holds
// the draft with its revision as the server does (mock-automations.mjs).
import { readFileSync } from 'node:fs';
import { expect, test, type Page } from './test';
import { words } from '../src/lib/automationsWords.ts';
import { removeStep } from '../src/lib/flow/model.ts';
import { parse } from '../src/lib/flow/read.ts';
import { write } from '../src/lib/flow/write.ts';
import { problemsOf, type Palette } from '../src/lib/palette.ts';

const main = (page: Page) => page.getByRole('main');
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true });
const view = (page: Page, name: 'drawing' | 'list' | 'code' | 'both') => tab(page, name).click();
const field = (page: Page) => main(page).getByRole('textbox', { name: 'code', exact: true });
const found = (page: Page) => main(page).locator('.flow-found');
const form = (page: Page) => main(page).locator('aside.flow__form');
const card = (page: Page, id: string) => main(page).locator(`.react-flow__node[data-nc-card="${id}"]`);
const row = (page: Page, id: string) => main(page).locator(`button[data-flow-id="${id}"]`);
const state = (page: Page) => main(page).locator('.flow__heading .nc-status');
const SAVED = /^saved \d\d:\d\d$/;

const FLOW = `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: look

steps:
  # what is looked at
  - id: look
    kind: action
    command: catalog failed
    next: again

  - id: again
    kind: action
    command: catalog retry all

layout:
  by-hand: [0, 0]
  look: [0, 120]
  again: [0, 240]
`;

const open = (page: Page, query = '') => page.goto(`/?view=shell&at=%2Fautomations%2Fown.sweep%2Fedit&automations-on=1${query ? `&${query}` : ''}`);
async function holds(page: Page, code: string) {
  const { revision } = await (await page.request.get('/api/portal/automations/own.sweep/draft')).json();
  expect((await page.request.put('/api/portal/automations/own.sweep/draft', { data: { code, revision } })).status()).toBe(200);
}
const draft = async (page: Page): Promise<string> => (await (await page.request.get('/api/portal/automations/own.sweep/draft')).json()).code;

// What stands in the field, line by line, without what is drawn behind a line or
// in a fold's place.
const fieldText = (page: Page) =>
  field(page).evaluate((el) =>
    [...el.querySelectorAll('.cm-line')]
      .map((line) => {
        const copy = line.cloneNode(true) as HTMLElement;
        for (const other of copy.querySelectorAll('.cm-note, .cm-fold')) other.remove();
        return copy.textContent;
      })
      .join('\n'),
  );

// The numbered line of the field, from 1, where nothing above it is folded.
const line = (page: Page, n: number) => field(page).locator('.cm-line').nth(n - 1);
const lineOf = (code: string, start: string) => code.split('\n').findIndex((l) => l.trim().startsWith(start)) + 1;
// The cursor at the end of a line.
async function at(page: Page, n: number) {
  await line(page, n).click();
  await page.keyboard.press('End');
}

// The whole text of the field is replaced, as a paste does.
async function paste(page: Page, text: string) {
  await field(page).focus();
  await page.keyboard.press('ControlOrMeta+a');
  await field(page).evaluate((el, text) => {
    const clipboardData = new DataTransfer();
    clipboardData.setData('text/plain', text);
    el.dispatchEvent(new ClipboardEvent('paste', { clipboardData, bubbles: true, cancelable: true }));
  }, text);
}

test('R.C46 the view code: the draft’s lines with their numbers and colours, layout folded', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await expect(page.getByRole('tab')).toHaveText(['drawing', 'list', 'code', 'both']);
  await view(page, 'code');
  await expect(field(page)).toBeVisible();
  const lines = FLOW.split('\n');
  const folded = lines.slice(0, lineOf(FLOW, 'layout:')).join('\n');
  expect(await fieldText(page)).toBe(folded + '\n');
  await expect(main(page).locator('.cm-lineNumbers .cm-gutterElement').filter({ hasText: /^10$/ })).toBeVisible();
  const colour = (selector: string) => field(page).locator(selector).first().evaluate((el) => getComputedStyle(el).color);
  expect(await colour('.cm-key')).toBe('rgb(127, 182, 245)');
  expect(await colour('.cm-remark')).toBe('rgb(127, 168, 140)');
  // Folded, the places are one button that says of which field.
  const fold = field(page).getByRole('button', { name: 'layout' });
  await expect(fold).toHaveAttribute('aria-expanded', 'false');
  await fold.click();
  await expect(fold).toHaveAttribute('aria-expanded', 'true');
  expect(await fieldText(page)).toBe(FLOW);
  // The draft is as it was: a look changes nothing.
  await expect(state(page)).toHaveText(SAVED);
  expect(await draft(page)).toBe(FLOW);
});

test('R.C46 a change in the list writes only its lines into the code; the cursor stays', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await view(page, 'code');
  await field(page).getByRole('button', { name: 'layout' }).click();
  await at(page, lineOf(FLOW, 'title:'));
  await view(page, 'list');
  await row(page, 'again').focus();
  await page.keyboard.press('Delete');
  await expect(row(page, 'again')).toHaveCount(0);
  await view(page, 'code');
  const written = write(removeStep(parse(FLOW).definition!, 'again'));
  await expect.poll(() => fieldText(page)).toBe(written);
  await field(page).focus();
  await page.keyboard.type('s');
  await expect.poll(() => fieldText(page)).toBe(written.replace('title: my sweep', 'title: my sweeps'));
  // Saved as typed.
  await expect.poll(() => draft(page)).toBe(written.replace('title: my sweep', 'title: my sweeps'));
});

test('R.C46 what is typed shows in the drawing and the list once the keys rest, and undo goes back over all views', async ({ page }) => {
  await holds(page, FLOW);
  await page.clock.install();
  await open(page);
  await view(page, 'both');
  await expect(card(page, 'look')).toBeVisible();
  await at(page, lineOf(FLOW, 'command: catalog failed'));
  await page.clock.runFor(1500);
  // Typed, and not yet read: the drawing still says what it said.
  await page.keyboard.press('Shift+Home');
  await page.keyboard.type('command: catalog retry all');
  await page.clock.runFor(200);
  await expect(card(page, 'look')).toContainText('catalog failed');
  await page.clock.runFor(200);
  await expect(card(page, 'look')).toContainText('catalog retry all');
  await page.clock.runFor(1500);
  const typed = FLOW.replace('command: catalog failed', 'command: catalog retry all');
  // A step taken out in the list, then back over both, and forth.
  await view(page, 'list');
  await row(page, 'again').focus();
  await page.keyboard.press('Delete');
  await expect(row(page, 'again')).toHaveCount(0);
  await button(page, 'undo').click();
  await view(page, 'code');
  await field(page).getByRole('button', { name: 'layout' }).click();
  expect(await fieldText(page)).toBe(typed);
  // In the field the keys are the editor's own history.
  await field(page).focus();
  await page.keyboard.press('ControlOrMeta+z');
  await expect.poll(() => fieldText(page)).toBe(FLOW);
  await expect(button(page, 'undo')).toBeDisabled();
  await page.keyboard.press('ControlOrMeta+Shift+z');
  await expect.poll(() => fieldText(page)).toBe(typed);
  await page.keyboard.press('ControlOrMeta+Shift+z');
  await expect.poll(() => fieldText(page)).toBe(write(removeStep(parse(typed).definition!, 'again')));
  await expect(button(page, 'redo')).toBeDisabled();
  // Ctrl does as well as the platform's own key, and Shift with a small "z", as
  // Caps Lock makes it, is redo and no second undo.
  await page.keyboard.press('Control+z');
  await expect.poll(() => fieldText(page)).toBe(typed);
  await page.keyboard.press('Control+Shift+z');
  await expect.poll(() => fieldText(page)).toBe(write(removeStep(parse(typed).definition!, 'again')));
});

test('R.C46 Enter keeps the indent, Tab leaves the field, pasted tabs are taken and have their fault', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await view(page, 'code');
  await at(page, lineOf(FLOW, 'kind: hand'));
  await page.keyboard.press('Enter');
  await page.keyboard.type('# below');
  await expect.poll(() => fieldText(page)).toContain('    kind: hand\n    # below\n');
  const before = await fieldText(page);
  await page.keyboard.press('Tab');
  await expect(field(page)).not.toBeFocused();
  expect(await fieldText(page)).toBe(before);
  await paste(page, 'flow: 1\ntitle:\ttabbed\n');
  await expect.poll(() => fieldText(page)).toBe('flow: 1\ntitle:\ttabbed\n');
  await expect(found(page).getByRole('listitem')).toHaveText([`line 2error: ${words.fault.tab}`]);
});

test('R.C46 a fault: at its line, listed under the code, the drawing grey with what was last read, and saved as typed', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await view(page, 'both');
  await expect(card(page, 'look')).toBeVisible();
  // The colon behind "kind" is taken out.
  const n = lineOf(FLOW, 'kind: action');
  await at(page, n);
  for (let i = 0; i < ' action'.length; i++) await page.keyboard.press('ArrowLeft');
  await page.keyboard.press('Backspace');
  const broken = FLOW.split('\n');
  broken[n - 1] = broken[n - 1].replace('kind:', 'kind');
  const fault = parse(broken.join('\n')).fault!;
  expect([fault.line, fault.code]).toEqual([n, 'key']);
  await expect(field(page).locator('.cm-wrong')).toHaveCount(1);
  await expect(line(page, n)).toHaveClass(/cm-wrong/);
  await expect(line(page, n).locator('.cm-note')).toHaveText(words.fault[fault.code]);
  await expect(found(page).getByRole('heading')).toHaveText('fault');
  await expect(found(page).getByRole('listitem')).toHaveText([`line ${n}error: ${words.fault[fault.code]}`]);
  await expect(state(page)).toHaveText('error: fault');
  // The drawing keeps the last text it could read, and takes no change; the
  // palette and the form are gone.
  await expect(card(page, 'look')).toContainText('catalog failed');
  await expect(main(page).locator('.flow__drawing')).toHaveClass(/flow__drawing--grey/);
  await expect(main(page).locator('.flow-palette')).toHaveCount(0);
  await card(page, 'again').click();
  await expect(form(page)).toHaveCount(0);
  // Saved as it is typed.
  await expect.poll(() => draft(page)).toBe(broken.join('\n'));
  // No banner beside the line that says it; in the list there is one, and "fault"
  // opens the line.
  await expect(page.locator('.nc-strip')).toHaveCount(0);
  await view(page, 'list');
  await expect(page.locator('.nc-strip')).toContainText(`line ${n}: ${words.fault[fault.code]}`);
  await button(page, 'error: fault').click();
  await expect(tab(page, 'code')).toHaveAttribute('aria-selected', 'true');
  await expect(field(page)).toBeFocused();
  await page.keyboard.press('Delete');
  await expect(field(page).locator('.cm-wrong')).toHaveCount(1);
});

test('R.C46 by keyboard alone a fault is found and mended', async ({ page }) => {
  await holds(page, FLOW.replace('    kind: hand\n', '    kind: hand\n   odd: 1\n'));
  await open(page);
  // The draft opens with the fault: from the title on, Tab reaches it.
  await expect(state(page)).toHaveText('error: fault');
  await page.getByRole('heading', { level: 1 }).focus();
  for (let i = 0; i < 6; i++) {
    await page.keyboard.press('Tab');
    if (await button(page, 'error: fault').evaluate((el) => el === document.activeElement)) break;
  }
  await expect(button(page, 'error: fault')).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(field(page)).toBeFocused();
  // The line goes, from its end: its words, its indent two at a time, its break.
  await page.keyboard.press('End');
  for (let i = 0; i < 'odd: 1'.length + 3; i++) await page.keyboard.press('Backspace');
  await expect.poll(() => fieldText(page)).toContain('    kind: hand\n    next: look\n');
  await expect(field(page).locator('.cm-wrong')).toHaveCount(0);
  await expect(found(page)).toHaveCount(0);
});

test('R.C46 problems stand at their lines and under the code, and are told once as they appear', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await view(page, 'code');
  const told = main(page).locator('[role="status"].automations__hidden').filter({ hasText: /./ });
  await expect(told).toHaveCount(0);
  await at(page, lineOf(FLOW, 'command: catalog retry all'));
  await page.keyboard.type(' now');
  const n = lineOf(FLOW, 'command: catalog retry all');
  await expect(found(page).getByRole('heading')).toHaveText('problems');
  await expect(found(page).getByRole('listitem')).toHaveText([`line ${n}againerror: ${words.problem['not-offered']}`]);
  await expect(line(page, n).locator('.cm-note')).toHaveText(words.problem['not-offered']);
  await expect(told).toHaveText(`line ${n} again ${words.problem['not-offered']} `);
  // Another appears: it alone is told.
  const m = lineOf(FLOW, 'command: catalog failed');
  await at(page, m);
  await page.keyboard.type(' now');
  await expect(found(page).getByRole('listitem')).toHaveCount(2);
  await expect(told).toHaveText(`line ${m} look ${words.problem['not-offered']} `);
  // A screen reader finds the line, the field and the words.
  await expect(main(page).locator('.flow__code')).toMatchAriaSnapshot(`
    - textbox "code"
    - region "problems":
      - heading "problems" [level=2]
      - list:
        - listitem:
          - button /line ${m} look/
        - listitem:
          - button /line ${n} again/
  `);
  // The count at the draft's state goes to the list, and a press there to the line.
  await button(page, 'error: problems 2').click();
  await expect(found(page).getByRole('button').first()).toBeFocused();
  await found(page).getByRole('button').last().press('Enter');
  await expect(field(page)).toBeFocused();
  await expect(line(page, n)).toHaveClass(/cm-activeLine/);
});

test('R.C46 both: the cursor’s line selects its step without opening its form; its card opens it; a card moves the cursor', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await view(page, 'both');
  await expect(card(page, 'look')).toBeVisible();
  const selected = () => main(page).locator('.react-flow__node.selected').evaluateAll((all) => all.map((el) => el.getAttribute('data-nc-card')));
  await at(page, lineOf(FLOW, 'command: catalog failed'));
  await expect.poll(selected).toEqual(['look']);
  await expect(form(page)).toHaveCount(0);
  await at(page, lineOf(FLOW, 'command: catalog retry all'));
  await expect.poll(selected).toEqual(['again']);
  // A line of no step selects none.
  await at(page, 2);
  await expect.poll(selected).toEqual([]);
  await at(page, lineOf(FLOW, 'kind: hand'));
  await expect.poll(selected).toEqual(['by-hand']);
  // The card of the cursor's step opens its form; Escape closes it.
  await card(page, 'by-hand').click();
  await expect(form(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(form(page)).toHaveCount(0);
  // Another card: the cursor goes to its step's first line.
  await card(page, 'again').click();
  await expect(form(page)).toBeVisible();
  await expect(line(page, lineOf(FLOW, '- id: again'))).toHaveClass(/cm-activeLine/);
  await expect(card(page, 'again')).toBeFocused();
  // Typing in the step keeps its form; the form says what was typed.
  await at(page, lineOf(FLOW, 'command: catalog retry all'));
  await page.keyboard.type(' x');
  await expect(main(page).locator('.flow-found')).toBeVisible();
  await expect(form(page)).toBeVisible();
  await expect(form(page)).toContainText('catalog retry all x');
});

test('R.C46 from the palette in the view code a step is added after the cursor’s, and the cursor stands in it', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await view(page, 'code');
  await at(page, lineOf(FLOW, 'command: catalog failed'));
  await main(page).locator('.flow-palette').getByRole('button', { name: 'wait', exact: true }).click();
  await expect(field(page)).toBeFocused();
  await expect(form(page)).toHaveCount(0);
  await page.keyboard.press('End');
  await page.keyboard.type('x');
  await expect.poll(() => fieldText(page)).toMatch(/- id: waitx\n/);
  // It is linked from the cursor's step, by the first exit that leads nowhere.
  await expect.poll(() => fieldText(page)).toContain('command: catalog failed\n    next: again\n    late: wait\n');
});

test('R.C46 signs that can’t be seen are shown in the code', async ({ page }) => {
  await holds(page, FLOW.replace('title: my sweep', 'title: "my\u202e sweep\u00a0"'));
  await open(page);
  await view(page, 'code');
  await expect(line(page, 2)).toHaveText('title: "my\\u202e sweep\\u00a0"');
  await expect(line(page, 2).locator('.cm-unseen')).toHaveText(['\\u202e', '\\u00a0']);
});

// Every text both readers are held to, typed into the field: the same fault at
// the same line, the same problems in the same order.
test('R.C46 every shared text in the field has the fault or the problems the reader and the check give it', async ({ page }) => {
  test.setTimeout(150_000);
  const shared = JSON.parse(readFileSync(new URL('../server/internal/flow/testdata/shared/texts.json', import.meta.url), 'utf8')) as {
    read: { name: string; typed: string }[];
    refused: { name: string; line: number; code: string; typed: string }[];
    problems: { name: string; typed: string }[];
  };
  await holds(page, FLOW);
  await open(page);
  await view(page, 'code');
  await expect(main(page).locator('.flow-palette')).toBeVisible();
  const palette = (await (await page.request.get('/api/portal/automation-steps')).json()) as Palette;
  const listed = () =>
    found(page)
      .getByRole('listitem')
      .evaluateAll((all) => all.map((li) => [li.querySelector('span')!.textContent, li.querySelector('.nc-status')!.textContent!.replace(/^(error|warning): /, '')]));
  const blank = (code: string) => {
    const d = parse(code).definition as { starts?: unknown[]; steps?: unknown[] };
    return !d.starts?.length && !d.steps?.length;
  };
  let faults = 0;
  let problems = 0;
  for (const c of [...shared.refused, ...shared.problems, ...shared.read]) {
    const read = parse(c.typed);
    const want: string[][] = read.fault
      ? [[`line ${read.fault.line}`, words.fault[read.fault.code]]]
      : blank(c.typed)
        ? []
        : problemsOf(read.definition, read.lines, palette).map((p) => [`line ${(p as { line?: number }).line}`, words.problem[p.code] ?? p.code]);
    if ('code' in c) expect([read.fault?.line, read.fault?.code], c.name).toEqual([c.line, c.code]);
    await paste(page, c.typed);
    await expect.poll(listed, { message: c.name, timeout: 5000 }).toEqual(want);
    if (read.fault) faults++;
    else problems += want.length;
  }
  // The texts are of both kinds.
  expect(faults).toBeGreaterThan(20);
  expect(problems).toBeGreaterThan(20);
});

test('R.C46 two admins: what one types is kept when the other saved first, with a fault too', async ({ page, browser, baseURL, mock }) => {
  await holds(page, FLOW);
  await open(page);
  await view(page, 'code');
  await expect(field(page)).toBeVisible();
  // The second admin takes a step out on the drawing's side.
  const context = await browser.newContext({ baseURL, extraHTTPHeaders: { 'x-mock-port': new URL(mock).port } });
  await context.addCookies([{ name: 'mock-who', value: 'second', url: baseURL! }]);
  const other = await context.newPage();
  // This page's saves wait until the other's has been made.
  let release!: () => void;
  const waits = new Promise<void>((resolve) => (release = resolve));
  await page.route('**/api/portal/automations/*/draft', async (route) => {
    if (route.request().method() === 'PUT') await waits;
    await route.fallback();
  });
  await at(page, lineOf(FLOW, 'title:'));
  await page.keyboard.type(': mine');
  const mine = FLOW.replace('title: my sweep', 'title: my sweep: mine');
  expect(parse(mine).fault?.code).toBe('text');
  await open(other);
  await view(other, 'list');
  await row(other, 'again').focus();
  await other.keyboard.press('Delete');
  const theirs = write(removeStep(parse(FLOW).definition!, 'again'));
  await expect.poll(() => draft(other)).toBe(theirs);
  release();
  // Refused: the text stays in the field with its fault, and the person chooses.
  await expect(button(page, words.edit.theirs)).toBeVisible();
  await field(page).getByRole('button', { name: 'layout' }).click();
  expect(await fieldText(page)).toBe(mine);
  await button(page, words.edit.mine).click();
  await expect.poll(() => draft(page)).toBe(mine);
  expect(await fieldText(page)).toBe(mine);
  // Now theirs is newer again, and taken: the field has their lines.
  await expect.poll(() => draft(other), { timeout: 10_000 }).toBe(mine);
  await other.reload();
  await view(other, 'code');
  await at(other, lineOf(mine, 'title:'));
  for (let i = 0; i < ': mine'.length; i++) await other.keyboard.press('Backspace');
  await expect.poll(() => draft(other)).toBe(FLOW);
  await expect.poll(() => fieldText(page), { timeout: 10_000 }).toBe(FLOW);
  await expect(found(page)).toHaveCount(0);
  await expect(button(page, 'undo')).toBeDisabled();
  await context.close();
});

for (const [width, views] of [
  [768, ['drawing', 'list', 'code']],
  [1024, ['drawing', 'list', 'code']],
  [1200, ['drawing', 'list', 'code', 'both']],
  [1920, ['drawing', 'list', 'code', 'both']],
] as const) {
  for (const size of [100, 200]) {
    test(`R.C46 at ${width} px and ${size} % text the views stand in the window, and the page doesn’t scroll`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await holds(page, FLOW.replace('command: catalog failed', 'command: catalog failed now'));
      await open(page);
      await expect(page.getByRole('tab')).toHaveText([...views]);
      if (size === 200) await page.addStyleTag({ content: 'html { font-size: 200% }' });
      for (const name of views.slice(2)) {
        await view(page, name);
        await expect(field(page)).toBeVisible();
        await expect(found(page).getByRole('listitem')).toHaveCount(1);
        const box = (await main(page).locator('.flow__code').boundingBox())!;
        expect(box.x).toBeGreaterThanOrEqual(0);
        expect(box.x + box.width).toBeLessThanOrEqual(width + 0.5);
        expect((await field(page).boundingBox())!.width).toBeGreaterThan(200);
        const over = await page.evaluate(() => [document.documentElement.scrollWidth - window.innerWidth, document.documentElement.scrollHeight - window.innerHeight]);
        expect(over[0]).toBeLessThanOrEqual(0);
        // At twice the text the window is lower than the editor's least height,
        // and the page scrolls, as the drawing's does.
        if (size === 100) {
          expect(box.y + box.height).toBeLessThanOrEqual(900.5);
          expect(over[1]).toBeLessThanOrEqual(0);
        }
      }
    });
  }
}

// The button that stands for the lines of layout.
const fold = (page: Page) => field(page).getByRole('button', { name: 'layout' });

// The view code, open on FLOW or on what is named.
async function coded(page: Page, code = FLOW) {
  await holds(page, code);
  await open(page);
  await view(page, 'code');
  await expect(field(page)).toBeVisible();
}

test('R.C46 a deletion at the folded layout opens it and takes nothing', async ({ page }) => {
  await coded(page);
  const head = lineOf(FLOW, 'layout:');
  const stays = async (text: string) => {
    await expect(fold(page)).toHaveAttribute('aria-expanded', 'true');
    expect(await fieldText(page)).toBe(text);
  };
  // Behind the folded line, and before it.
  await at(page, head);
  await page.keyboard.press('Backspace');
  await stays(FLOW);
  await fold(page).click();
  await at(page, head);
  await page.keyboard.press('ArrowLeft');
  await page.keyboard.press('Delete');
  await stays(FLOW);
  // From the empty last line: the first press takes its line break alone.
  await fold(page).click();
  await field(page).focus();
  await page.keyboard.press(process.platform === 'darwin' ? 'Meta+ArrowDown' : 'Control+End');
  await page.keyboard.press('Backspace');
  await expect(fold(page)).toHaveAttribute('aria-expanded', 'false');
  await page.keyboard.press('Backspace');
  await stays(FLOW.slice(0, -1));
  // A selection of more than the fold goes as it was made.
  await fold(page).click();
  await field(page).focus();
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.press('Delete');
  expect(await fieldText(page)).toBe('');
});

test('R.C46 the folded layout opens where the cursor comes into it, by undo or by typing', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await card(page, 'again').focus();
  await page.keyboard.press('ArrowDown');
  await expect.poll(() => draft(page)).not.toBe(FLOW);
  await view(page, 'code');
  await expect(fold(page)).toHaveAttribute('aria-expanded', 'false');
  await field(page).focus();
  await page.keyboard.press('ControlOrMeta+z');
  await expect(fold(page)).toHaveAttribute('aria-expanded', 'true');
  await page.keyboard.type('zzz');
  expect(await fieldText(page)).toContain('zzz');
  await page.keyboard.press('ControlOrMeta+z');
  await expect.poll(() => fieldText(page)).toBe(FLOW);
  // Folded again with the cursor in it: it stays folded.
  await fold(page).click();
  await expect(fold(page)).toHaveAttribute('aria-expanded', 'false');
  // What is typed behind the folded line is its last line's, and shows.
  await at(page, lineOf(FLOW, 'layout:'));
  await page.keyboard.type(' #x');
  await expect(fold(page)).toHaveAttribute('aria-expanded', 'true');
  expect(await fieldText(page)).toBe(`${FLOW.slice(0, -1)} #x\n`);
});

test('R.C46 the folded layout is open where it holds a fault', async ({ page }) => {
  await holds(page, FLOW.replace('look: [0, 120]', 'look: [0, x]'));
  await open(page);
  await expect(fold(page)).toHaveAttribute('aria-expanded', 'true');
  await expect(field(page).locator('.cm-wrong')).toContainText('look: [0, x]');
  // The cursor is elsewhere, and it doesn't fold: the fault stays in sight.
  await line(page, 2).click();
  await fold(page).click();
  await expect(fold(page)).toHaveAttribute('aria-expanded', 'true');
  await expect(field(page).locator('.cm-wrong')).toContainText('look: [0, x]');
});

test('R.C46 a draft with a fault opens in the code at it; with nothing read the drawing and the list say it', async ({ page }) => {
  // An automation that was never published: nothing stands for its draft.
  await page.route('**/api/portal/automations/own.sweep', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), definition: null, version: null } });
  });
  const broken = FLOW.replace('kind: hand', 'kind hand');
  const n = parse(broken).fault!.line;
  await holds(page, broken);
  await open(page);
  await expect(tab(page, 'code')).toHaveAttribute('aria-selected', 'true');
  await expect(field(page)).toBeFocused();
  await expect(main(page).locator('.cm-activeLine')).toContainText('kind hand');
  const nothing = async () => {
    await expect(found(page)).toHaveCount(1);
    await expect(found(page).getByRole('heading')).toHaveText(words.edit.fault);
    await expect(found(page).getByRole('listitem')).toContainText(words.reasonLine(n));
    await expect(main(page).locator('.react-flow__node, .flow-list__row')).toHaveCount(0);
    // Said once: no banner says the line a second time.
    await expect(main(page).getByText(`${words.reasonLine(n)}:`)).toHaveCount(0);
  };
  for (const name of ['list', 'drawing'] as const) {
    await view(page, name);
    await nothing();
    await found(page).getByRole('button').click();
    await expect(tab(page, 'code')).toHaveAttribute('aria-selected', 'true');
    await expect(field(page)).toBeFocused();
  }
  await view(page, 'both');
  await expect(found(page)).toHaveCount(1);
  // The narrow page has no code to go to.
  await page.setViewportSize({ width: 767, height: 800 });
  await nothing();
  await expect(found(page).getByRole('button')).toHaveCount(0);
  // Mended, the flow is there.
  await page.setViewportSize({ width: 1280, height: 800 });
  await found(page).getByRole('button').click();
  for (let i = 0; i < 'kind'.length; i++) await page.keyboard.press('ArrowRight');
  await page.keyboard.type(':');
  await view(page, 'drawing');
  await expect(card(page, 'look')).toBeVisible();
  await expect(found(page)).toHaveCount(0);
});

test('R.C46 after undo the cursor stands at what it changed', async ({ page }) => {
  await coded(page);
  await at(page, lineOf(FLOW, 'title:'));
  await page.keyboard.type('s');
  await at(page, lineOf(FLOW, 'command: catalog failed'));
  await page.keyboard.press('ControlOrMeta+z');
  await page.keyboard.type('Q');
  expect(await fieldText(page)).toContain('title: my sweepQ\n');
  expect(await fieldText(page)).toContain('command: catalog failed\n');
});

test('R.C46 undo and redo from the browser’s menu are the editor’s own', async ({ page }) => {
  await coded(page);
  await at(page, lineOf(FLOW, 'title:'));
  await page.keyboard.type('s');
  // What a menu sends; false: the browser does nothing of its own.
  const menu = (inputType: string) =>
    field(page).evaluate((el, inputType) => el.dispatchEvent(new InputEvent('beforeinput', { inputType, bubbles: true, cancelable: true })), inputType);
  expect(await menu('historyUndo')).toBe(false);
  await expect.poll(() => fieldText(page)).toContain('title: my sweep\n');
  expect(await menu('historyRedo')).toBe(false);
  await expect.poll(() => fieldText(page)).toContain('title: my sweeps\n');
});

for (const [platform, keys, redoes] of [
  ['MacIntel', 'Meta+y', false],
  ['Linux x86_64', 'Control+y', true],
] as const) {
  test(`R.C46 ${keys} in the code ${redoes ? 'redoes away from a Mac' : 'is the browser’s own on a Mac'}`, async ({ page }) => {
    await page.addInitScript((platform) => Object.defineProperty(navigator, 'platform', { get: () => platform }), platform);
    await coded(page);
    await at(page, lineOf(FLOW, 'title:'));
    await page.keyboard.type('s');
    await page.keyboard.press('Control+z');
    await expect.poll(() => fieldText(page)).toContain('title: my sweep\n');
    await page.evaluate(() => window.addEventListener('keydown', (e) => e.key === 'y' && (document.body.dataset.taken = String(e.defaultPrevented))));
    await page.keyboard.press(keys);
    await expect(page.locator('body')).toHaveAttribute('data-taken', String(redoes));
    expect(await fieldText(page)).toContain(redoes ? 'title: my sweeps\n' : 'title: my sweep\n');
  });
}

test('R.C46 on a page from right to left the code stands from left to right; its focus frame is whole', async ({ page }) => {
  await coded(page);
  await at(page, 2);
  // The frame's right edge, where the ground of the cursor's line ends.
  const row = (await line(page, 2).boundingBox())!;
  const whole = (await main(page).locator('.cm-editor').boundingBox())!;
  const dot = await page.screenshot({ clip: { x: Math.floor(whole.x + whole.width) - 1, y: Math.floor(row.y + row.height / 2), width: 1, height: 1 } });
  const colour = await page.evaluate(async (data) => {
    const image = new Image();
    image.src = `data:image/png;base64,${data}`;
    await image.decode();
    const canvas = document.createElement('canvas').getContext('2d')!;
    canvas.drawImage(image, 0, 0);
    return `rgb(${[...canvas.getImageData(0, 0, 1, 1).data].slice(0, 3).join(', ')})`;
  }, dot.toString('base64'));
  const blue = await main(page).locator('.cm-editor').evaluate((el) => {
    const probe = el.appendChild(document.createElement('i'));
    probe.style.color = 'var(--cloud-blue)';
    const named = getComputedStyle(probe).color;
    probe.remove();
    return named;
  });
  expect(colour).toBe(blue);
  await page.evaluate(() => (document.documentElement.dir = 'rtl'));
  await expect(field(page)).toHaveCSS('direction', 'ltr');
  const numbers = (await main(page).locator('.cm-gutters').boundingBox())!;
  const text = (await field(page).boundingBox())!;
  expect(numbers.x + numbers.width).toBeLessThanOrEqual(text.x + 0.5);
});

test('R.C46 leaving the field reads what was typed at once', async ({ page }) => {
  await page.clock.install();
  await coded(page);
  await at(page, lineOf(FLOW, 'title:'));
  await page.clock.pauseAt(Date.now() + 60_000);
  await page.keyboard.type('Z');
  // No time passes, so nothing is read while the focus is in the field.
  await expect(main(page).getByRole('heading', { level: 1 })).not.toContainText('my sweepZ');
  await page.keyboard.press('Tab');
  await expect(main(page).getByRole('heading', { level: 1 })).toContainText('my sweepZ');
});

test('R.C46 an answer about an older text leaves what stands behind the lines where it is', async ({ page }) => {
  await page.clock.install();
  let sent = 0;
  let release!: () => void;
  const waits = new Promise<void>((resolve) => (release = resolve));
  await page.route('**/api/portal/automations/*/draft', async (route) => {
    if (route.request().method() !== 'PUT') return route.fallback();
    sent++;
    await waits;
    // The answer says its problem twice, so that it is seen to have come.
    const response = await route.fetch();
    const answer = await response.json();
    await route.fulfill({ response, json: { ...answer, problems: [...answer.problems, ...answer.problems] } });
  });
  await coded(page);
  const wrong = lineOf(FLOW, 'command: catalog failed');
  await at(page, wrong);
  await page.clock.pauseAt(Date.now() + 60_000);
  await page.keyboard.type(' now');
  await page.clock.runFor(1500);
  await expect.poll(() => sent).toBe(1);
  await expect(line(page, wrong).locator('.cm-note')).toHaveCount(1);
  // A line more above, not yet read, and then the answer.
  await at(page, lineOf(FLOW, 'title:'));
  await page.keyboard.press('Enter');
  release();
  await expect(found(page).getByRole('listitem')).toHaveCount(2);
  await expect(line(page, wrong + 1).locator('.cm-note')).toHaveCount(1);
  await expect(field(page).locator('.cm-note')).toHaveCount(1);
});

test('R.C46 a window made too narrow for both keeps the view that is worked in', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await view(page, 'both');
  const narrow = () => page.setViewportSize({ width: 1100, height: 800 });
  const wide = () => page.setViewportSize({ width: 1280, height: 800 });
  // In the code, from the drawing: the code stays, with its cursor and the focus.
  await at(page, lineOf(FLOW, 'title:'));
  await narrow();
  await expect(tab(page, 'code')).toHaveAttribute('aria-selected', 'true');
  await expect(field(page)).toBeFocused();
  await page.keyboard.type('s');
  expect(await fieldText(page)).toContain('title: my sweeps\n');
  // A press on the drawing, and the focus on a card of it.
  await wide();
  await main(page).locator('.react-flow__pane').click({ position: { x: 20, y: 300 } });
  await narrow();
  await expect(tab(page, 'drawing')).toHaveAttribute('aria-selected', 'true');
  await wide();
  await at(page, lineOf(FLOW, 'title:'));
  await card(page, 'again').focus();
  await narrow();
  await expect(tab(page, 'drawing')).toHaveAttribute('aria-selected', 'true');
});

test('R.C46 a window made too narrow for both shows the view used last', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await view(page, 'code');
  await view(page, 'both');
  await expect(main(page).locator('.flow__drawing')).toBeVisible();
  await page.setViewportSize({ width: 1100, height: 800 });
  await expect(tab(page, 'code')).toHaveAttribute('aria-selected', 'true');
  await expect(main(page).locator('.flow__drawing')).toHaveCount(0);
  await page.setViewportSize({ width: 1280, height: 800 });
  await expect(tab(page, 'both')).toHaveAttribute('aria-selected', 'true');
  await expect(main(page).locator('.flow__drawing')).toBeVisible();
  await expect(field(page)).toBeVisible();
});
