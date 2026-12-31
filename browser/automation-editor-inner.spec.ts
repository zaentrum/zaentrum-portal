// R.C48 and R.C50, the editor and the runs' pages, in a real browser: a step
// that runs another automation, a start by a failure, and from a run to the one
// inside it and back. The mock holds the draft as the server does; the
// automations on offer and the runs are the mock's own (mock-inner.mjs,
// ?inner=1).
import { createRequire } from 'node:module';
import { innerId } from '../harness/mock-inner.mjs';
import { parse } from '../src/lib/flow/read';
import { expect, test, type Page } from './test';

const main = (page: Page) => page.getByRole('main');
const palette = (page: Page) => main(page).locator('.flow-palette');
const form = (page: Page) => main(page).locator('.flow-form');
const row = (page: Page, id: string) => main(page).locator(`button[data-flow-id="${id}"]`);
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true });
const item = (page: Page, name: RegExp) => palette(page).getByRole('button', { name });
const combo = (page: Page, name: string) => form(page).getByRole('combobox', { name, exact: true });
const textbox = (page: Page, name: string) => form(page).getByRole('textbox', { name, exact: true });
// The field of a form that holds the control of that name: its value and what
// is said of it. A value that the control can't hold stands as a group.
const field = (page: Page, name: string, role: 'textbox' | 'combobox' | 'group' = 'textbox') =>
  form(page).locator('.flow-field').filter({ has: page.getByRole(role, { name, exact: true }) });

const address = (at: string) => `/?view=shell&at=${encodeURIComponent(at)}&automations-on=1&automations=publish-first&inner=1`;
const code = async (page: Page): Promise<string> => (await (await page.request.get('/api/portal/automations/own.mine/draft')).json()).code;
const definition = async (page: Page) => {
  const { layout: _, ...rest } = parse(await code(page)).definition!;
  return rest;
};

async function draft(page: Page, holds: string) {
  // The page is opened once so that the mock's cookies stand.
  await page.goto(address('/automations'));
  const { revision } = await (await page.request.get('/api/portal/automations/own.mine/draft')).json();
  expect((await page.request.put('/api/portal/automations/own.mine/draft', { data: { code: holds, revision } })).status()).toBe(200);
  await page.goto(address('/automations/own.mine/edit'));
}
async function open(page: Page, holds: string) {
  await draft(page, holds);
  await tab(page, 'list').click();
}

const EMPTY = 'flow: 1\ntitle: my sweep\n\nstarts: []\n\nsteps: []\n';
const WRITTEN = `flow: 1
title: my sweep

starts:
  - id: failed
    kind: failed
    of:
      - own.copy
      - own.whole
    next: copy

steps:
  - id: copy
    kind: flow
    flow: own.copy
    with:
      item: "{start.run}"
      batch: 20
`;

for (const by of ['mouse', 'keyboard'] as const) {
  test(`R.C48 R.C50 a flow with another automation in it and a start by a failure, by ${by} alone`, async ({ page }) => {
    const press = async (target: ReturnType<typeof item>) => {
      if (by === 'mouse') return target.click();
      await target.focus();
      await page.keyboard.press('Enter');
    };
    const check = async (name: string) => {
      const box = form(page).getByRole('checkbox', { name: new RegExp(name.replace('.', '\\.')) });
      if (by === 'mouse') return box.check();
      await box.focus();
      await page.keyboard.press('Space');
    };
    await open(page, EMPTY);
    await press(item(page, /^a failed run$/));
    await expect(row(page, 'failed')).toHaveAttribute('aria-current', 'true');
    // Every automation but this one and a removed one, by title and full name.
    const of = form(page).getByRole('group', { name: 'automations' });
    await expect(of.getByRole('checkbox')).toHaveCount(2);
    await check('own.copy');
    await check('own.whole');
    // What may be run stands in the palette, each by its title and full name:
    // not one that leads back here.
    await expect(item(page, /leads back/)).toHaveCount(0);
    await press(item(page, /^copy a title\s*own\.copy$/));
    await expect(row(page, 'copy')).toHaveAttribute('aria-current', 'true');
    await expect(combo(page, 'automation')).toHaveValue('own.copy');
    await expect(combo(page, 'automation').locator('option', { hasText: 'own.back' })).toHaveCount(0);
    // A needed input is said at its field; a default stands in its field and
    // nothing is written for it.
    await expect(field(page, 'item')).toContainText('value: missing');
    await expect(textbox(page, 'batch')).toHaveAttribute('placeholder', '10');
    await expect(textbox(page, 'after')).toHaveAttribute('placeholder', '1');
    await expect(combo(page, 'kind')).toHaveValue('movie');
    // The run that failed, from what started this one.
    await press(form(page).getByRole('button', { name: 'item: value' }));
    await press(form(page).getByRole('group', { name: 'start' }).getByRole('button', { name: 'run', exact: true }));
    await textbox(page, 'batch').fill('20');
    await textbox(page, 'batch').press('Tab');
    await expect.poll(() => definition(page)).toEqual(parse(WRITTEN).definition);
    await expect(main(page).locator('.flow__heading .nc-status')).toContainText('saved');
    await expect(form(page)).not.toContainText('value: missing');
  });
}

const RUNS = (flow: string, lines = '') => `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: copy

steps:
  - id: copy
    kind: flow
    flow: ${flow}
${lines}`;

test('R.C48 each problem stands at its field: what is taken has changed since the draft', async ({ page }) => {
  await open(page, RUNS('own.copy', '    with:\n      batch: 500\n      kind: song\n      gone: x\n'));
  await row(page, 'copy').click();
  await expect(field(page, 'item')).toContainText('value: missing');
  await expect(field(page, 'batch')).toContainText('value: out of range');
  await expect(field(page, 'kind', 'group')).toContainText('value: out of range');
  // One it takes no longer is said at its own line, and can be taken out.
  await expect(form(page)).toContainText('input: unknown');
  await form(page).getByRole('button', { name: /gone/ }).click();
  await expect.poll(() => code(page)).not.toContain('gone:');
  await expect(form(page)).not.toContainText('input: unknown');
});

for (const [flow, word] of [
  ['own.back', 'automation: in a circle'],
  ['own.deep', 'automation: over five deep'],
  ['own.nowhere', 'automation: unknown'],
] as const) {
  test(`R.C48 the code names ${flow}: the problem stands at the step`, async ({ page }) => {
    await open(page, RUNS(flow));
    await expect(row(page, 'copy').locator('.flow-list__mark')).toContainText(word);
    await row(page, 'copy').click();
    await expect(combo(page, 'automation')).toHaveValue(flow);
    await expect(field(page, 'automation', 'combobox')).toContainText(word);
  });
}

test('R.C48 another automation keeps the inputs it takes, and one undo brings the others back', async ({ page }) => {
  await open(page, RUNS('own.copy', '    with:\n      item: t1\n'));
  await row(page, 'copy').click();
  await combo(page, 'automation').selectOption('own.note');
  await expect.poll(() => code(page)).toContain('flow: own.note');
  expect(await code(page)).not.toContain('item:');
  await main(page).getByRole('button', { name: 'undo', exact: true }).click();
  await expect.poll(() => code(page)).toContain('item: t1');
  expect(await code(page)).toContain('flow: own.copy');
});

test('R.C48 R.C50 an older server: no automation to run, no start by a failure', async ({ page }) => {
  await page.route('**/api/portal/automation-steps', async (route) => {
    const response = await route.fetch();
    const { automations: _, ...body } = await response.json();
    await route.fulfill({ response, json: { ...body, starts: ['hand', 'schedule'], steps: ['action', 'choose', 'each', 'parallel', 'wait', 'tell', 'end'] } });
  });
  await open(page, EMPTY);
  await expect(item(page, /^by hand$/)).toBeVisible();
  await expect(item(page, /a failed run|an automation|own\./)).toHaveCount(0);
});

const run = (name: string, n: number) => address(`/automations/${name}/runs/${innerId(n)}`);
const heading = (page: Page) => main(page).getByRole('heading', { level: 1 });
const link = (page: Page, name: string) => main(page).getByRole('link', { name: `run: ${name}` });
const steps = (page: Page) => main(page).getByRole('grid', { name: 'steps' });

for (const by of ['mouse', 'keyboard'] as const) {
  test(`R.C48 from a run to the one inside it and back, by ${by} alone`, async ({ page }) => {
    const press = async (target: ReturnType<typeof link>) => {
      if (by === 'mouse') return target.click();
      await target.focus();
      await page.keyboard.press('Enter');
    };
    await page.goto(run('own.whole', 101));
    await press(tab(page, 'steps'));
    // Each run inside stands at its step's row, with how it stands; one that is
    // gone by its name alone.
    const at = (step: string) => steps(page).getByRole('row').filter({ has: page.getByRole('rowheader', { name: new RegExp(`^${step}`) }) });
    await expect(at('third')).toContainText('waits for a place');
    await expect(at('second copy')).toContainText('done');
    await expect(at('first')).toContainText('own.copy');
    await expect(at('first').getByRole('link')).toHaveCount(0);
    await expect(main(page).getByRole('list', { name: 'runs' })).toHaveCount(0);
    await press(at('second copy').getByRole('link', { name: 'run: own.copy' }));
    await expect(page.locator('h1')).toContainText('copy a title');
    await expect(heading(page)).toBeFocused();
    // The inner run's page leads to its outer one.
    await press(link(page, 'own.whole').first());
    await expect(heading(page)).toContainText('whole night');
    await expect(heading(page)).toBeFocused();
    await expect(tab(page, 'steps')).toBeVisible();
  });
}

test('R.C48 the drawing’s step and the list say the run inside, and lead to it', async ({ page }) => {
  await page.goto(run('own.whole', 106));
  // Below the drawing: the step selected, which is the one the run is at.
  await expect(main(page)).toContainText('paused');
  await expect(link(page, 'own.copy')).toBeVisible();
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(run('own.whole', 101));
  const list = main(page).getByRole('list', { name: 'flow' });
  await expect(list).toContainText('waits for a place');
  // Closed, the run stands under the step's row; open, in what the step holds,
  // once.
  await expect(list.getByRole('link', { name: 'run: own.copy' })).toHaveCount(2);
  await row(page, 'third').click();
  await expect(list.getByRole('link', { name: 'run: own.copy' })).toHaveCount(2);
  await list.getByRole('link', { name: 'run: own.copy' }).last().click();
  await expect(heading(page)).toContainText('copy a title');
});

test('R.C50 a run begun by a failure leads to the run that failed; one that is gone is named', async ({ page }) => {
  await page.goto(run('own.tell-failure', 104));
  await expect(main(page)).toContainText('a failed run');
  await link(page, 'own.whole').first().click();
  await expect(heading(page)).toContainText('whole night');
  await expect(main(page)).toContainText('failed');
  for (const [name, n] of [
    ['own.copy', 108],
    ['own.tell-failure', 109],
  ] as const) {
    await page.goto(run(name, n));
    await expect(main(page)).toContainText(n === 108 ? 'an automation' : 'a failed run');
    await expect(main(page).getByRole('link', { name: /^run: / })).toHaveCount(0);
  }
  await expect(main(page)).toContainText('own.whole');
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
// Nothing of a form, a list or a run sticks out of the page, unless what it
// stands in is scrolled.
const outside = (page: Page) =>
  page.evaluate(() => {
    const width = document.documentElement.clientWidth;
    const scrolled = (el: Element) => {
      for (let at = el.parentElement; at; at = at.parentElement) if (['auto', 'scroll', 'hidden'].includes(getComputedStyle(at).overflowX) && at.scrollWidth > at.clientWidth) return true;
      return false;
    };
    return [...document.querySelectorAll('.flow-form *, .flow-list *, .flow-palette *, .automations__run *')]
      .filter((el) => el.getBoundingClientRect().width > 1 && el.getBoundingClientRect().right > width + 0.5 && !scrolled(el))
      .map((el) => `${el.tagName}.${el.getAttribute('class')}`);
  });
const shot = async (page: Page, name: string) => {
  if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/${name}.png`, animations: 'disabled' });
};

for (const [width, text] of [
  [320, 200],
  [390, 100],
  [768, 200],
  [1280, 100],
] as const) {
  for (const theme of ['dark', 'light'] as const) {
    test(`R.C48 the form and the runs at ${width} pixels, text at ${text} %, ${theme}`, async ({ page }) => {
      await page.setViewportSize({ width, height: width === 390 ? 844 : 800 });
      await page.emulateMedia({ reducedMotion: 'reduce', colorScheme: theme });
      const zoom = async () => {
        if (text !== 100) await page.addStyleTag({ content: `html { font-size: ${text}%; }` });
      };
      await draft(page, WRITTEN);
      await zoom();
      // Where the window holds it the forms; narrower, the flow is read alone.
      const read = main(page).getByRole('list', { name: 'flow' });
      await expect(tab(page, 'list').or(read).first()).toBeVisible();
      if (await tab(page, 'list').count()) {
        if (width === 1280) {
          await expect(main(page).locator('.react-flow__node').first()).toBeVisible();
          await shot(page, `drawing-${width}-${text}-${theme}`);
        }
        await tab(page, 'list').click();
        await row(page, 'copy').click();
        await expect(combo(page, 'automation')).toHaveValue('own.copy');
        await shot(page, `form-flow-${width}-${text}-${theme}`);
        expect(await outside(page)).toEqual([]);
        expect(await violations(page)).toEqual([]);
        // Narrower, the form lies over the list.
        await main(page).getByRole('button', { name: 'close', exact: true }).click();
        await row(page, 'failed').click();
        // Both by title and full name, once the list is read.
        const of = form(page).getByRole('group', { name: 'automations' });
        await expect(of.getByRole('checkbox', { name: /whole night\s*own\.whole/ })).toBeChecked();
        await expect(of.getByRole('checkbox', { name: /copy a title\s*own\.copy/ })).toBeChecked();
        await shot(page, `form-failed-${width}-${text}-${theme}`);
      } else {
        await expect(read).toContainText('own.copy');
        await shot(page, `list-${width}-${text}-${theme}`);
      }
      expect(await outside(page)).toEqual([]);
      expect(await violations(page)).toEqual([]);
      for (const [name, n, holds] of [
        ['own.whole', 101, 'whole night'],
        ['own.copy', 102, 'copy a title'],
        ['own.tell-failure', 104, 'a failed run'],
      ] as const) {
        await page.goto(run(name, n));
        await zoom();
        await expect(main(page)).toContainText(holds);
        await expect(main(page).getByRole('link', { name: /^run: / }).first()).toBeVisible();
        // The canvas is loaded after the page.
        if (width === 1280) await expect(main(page).locator('.react-flow__node').first()).toBeVisible();
        await shot(page, `run-${n}-${width}-${text}-${theme}`);
        expect(await outside(page)).toEqual([]);
        expect(await violations(page)).toEqual([]);
        if (await tab(page, 'steps').count()) {
          await tab(page, 'steps').click();
          await expect(steps(page)).toBeVisible();
          await shot(page, `run-${n}-steps-${width}-${text}-${theme}`);
          expect(await outside(page)).toEqual([]);
          expect(await violations(page)).toEqual([]);
        }
      }
    });
  }
}
