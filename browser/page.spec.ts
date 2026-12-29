// R.C46, the editor's page in a real browser, as figures 6 and 7 have it: it
// fills the window below the portal's head, with one row on top and the palette,
// the flow and the form side by side under it, each scrolling in itself.
import { expect, test, type Locator, type Page } from './test';

const main = (page: Page) => page.getByRole('main');
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const row = (page: Page, id: string) => main(page).locator(`button[data-flow-id="${id}"]`);
const form = (page: Page) => main(page).locator('aside.flow__form');
const head = (page: Page) => main(page).locator('.flow__head');
const steps = (page: Page) => main(page).locator('.flow__steps');
const flow = (page: Page) => main(page).locator('.flow__list');
const palette = (page: Page) => main(page).locator('.flow-palette');
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });

// The page on its view list, whose rows these tests read.
async function open(page: Page) {
  await page.goto('/?view=shell&at=%2Fautomations%2Fown.sweep%2Fedit&automations-on=1');
  await page.getByRole('tab', { name: 'list', exact: true }).click();
}
async function holds(page: Page, code: string) {
  const { revision } = await (await page.request.get('/api/portal/automations/own.sweep/draft')).json();
  expect((await page.request.put('/api/portal/automations/own.sweep/draft', { data: { code, revision } })).status()).toBe(200);
}

// A flow of so many notices, one after the other.
const long = (n: number, title = 'my sweep') => `flow: 1
title: ${title}

starts:
  - id: by-hand
    kind: hand
    next: s1

steps:
${Array.from({ length: n }, (_, i) => `  - id: s${i + 1}\n    kind: tell\n    show:\n      a: x\n${i + 1 < n ? `    next: s${i + 2}\n` : ''}`).join('\n')}`;

const box = async (of: Locator) => {
  const b = (await of.boundingBox())!;
  return { left: Math.round(b.x), top: Math.round(b.y), right: Math.round(b.x + b.width), bottom: Math.round(b.y + b.height), width: Math.round(b.width), height: Math.round(b.height) };
};
const pageSize = (page: Page) => page.evaluate(() => [document.documentElement.scrollWidth, document.documentElement.scrollHeight]);
const scrolls = (of: Locator) => of.evaluate((el) => el.scrollHeight > el.clientHeight + 1);

test('R.C46 the editor fills the window: a row of 56 px, then the palette, the flow and the form with no gaps, each scrolling in itself', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  await holds(page, long(30));
  await open(page);
  await row(page, 's1').click();
  await expect(form(page)).toBeVisible();

  const whole = await box(main(page));
  expect([whole.left, whole.right, whole.bottom]).toEqual([0, 1280, 860]);
  const top = await box(head(page));
  expect(top).toMatchObject({ left: 0, right: 1280, top: whole.top, height: 56 });
  const [left, middle, right] = [await box(steps(page)), await box(flow(page)), await box(form(page))];
  expect(left).toMatchObject({ left: 0, width: 216, top: top.bottom, bottom: 860 });
  expect(middle).toMatchObject({ left: left.right, right: right.left, top: top.bottom, bottom: 860 });
  expect(right).toMatchObject({ width: 344, right: 1280, top: top.bottom, bottom: 860 });

  // The page doesn't scroll, its parts do.
  expect(await pageSize(page)).toEqual([1280, 860]);
  expect(await scrolls(flow(page))).toBe(true);
  await row(page, 's30').scrollIntoViewIfNeeded();
  expect(await box(head(page))).toEqual(top);
  expect(await pageSize(page)).toEqual([1280, 860]);

  // The line under the row, and between the three.
  await expect(head(page)).toHaveCSS('border-bottom-width', '1px');
  await expect(steps(page)).toHaveCSS('border-right-width', '1px');
  await expect(form(page)).toHaveCSS('border-left-width', '1px');
});

test('R.C46 a long form and a long palette scroll in themselves', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 660 });
  await holds(page, long(2));
  await open(page);
  await h1(page).getByRole('button').click();
  for (let i = 0; i < 4; i++) await form(page).getByRole('button', { name: 'parameters: new' }).click();
  expect(await scrolls(form(page))).toBe(true);
  expect(await scrolls(steps(page))).toBe(true);
  expect(await pageSize(page)).toEqual([1280, 660]);
});

test('R.C46 in a window lower than 40 rem the page scrolls and the parts are 32 rem high', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 620 });
  await holds(page, long(30));
  await open(page);
  await row(page, 's1').click();
  for (const part of [steps(page), flow(page), form(page)]) expect((await box(part)).height).toBe(512);
  expect((await pageSize(page))[1]).toBeGreaterThan(620);
  // At 40 rem it is filled again.
  await page.setViewportSize({ width: 1280, height: 640 });
  await expect.poll(() => pageSize(page)).toEqual([1280, 640]);
});

test('R.C46 the list of problems and the banners take their room above the three, which get lower', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  await holds(page, long(3).replace('next: s2', 'next: nowhere'));
  await open(page);
  const before = await box(flow(page));
  await main(page).getByRole('button', { name: /problems \d+$/ }).click();
  const list = await box(main(page).getByRole('list', { name: 'problems' }));
  const after = await box(flow(page));
  expect(after.top).toBeGreaterThanOrEqual(list.bottom);
  expect(after.height).toBeLessThan(before.height);
  expect(after.bottom).toBe(860);
  expect(await pageSize(page)).toEqual([1280, 860]);
});

test('R.C46 the title is one line, cut at the row’s end, the whole of it under the pointer, and still opens the flow’s form', async ({ page }) => {
  const title = 'a title of many words that goes on and on and on, past where the row has room for it';
  await page.setViewportSize({ width: 1024, height: 800 });
  await holds(page, long(2, `"${title}"`));
  await open(page);
  const pressed = h1(page).getByRole('button');
  await expect(pressed).toHaveAttribute('title', title);
  await expect(pressed).toHaveCSS('text-overflow', 'ellipsis');
  expect(await pressed.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
  expect((await box(head(page))).height).toBe(56);
  // The draft's state stands beside it, undo and redo at the right.
  const [name, state, undo] = [await box(pressed), await box(head(page).locator('.nc-status')), await box(button(page, 'undo'))];
  expect(state.left).toBeGreaterThanOrEqual(name.right);
  expect(state.top).toBeLessThan(name.bottom);
  expect(undo.left).toBeGreaterThan(state.right);
  await pressed.click();
  await expect(form(page).getByRole('textbox', { name: 'title' })).toHaveValue(title);
});

test('R.C46 where the row is too narrow it wraps, and nothing in it is cut off', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 900 });
  await holds(page, long(2));
  await open(page);
  await page.addStyleTag({ content: 'html { font-size: 200% }' });
  await expect.poll(async () => (await box(head(page))).height).toBeGreaterThan(112);
  for (const part of [h1(page), head(page).locator('.nc-status'), button(page, 'undo'), button(page, 'redo')]) {
    await expect(part).toBeVisible();
    const b = await box(part);
    expect(b.left).toBeGreaterThanOrEqual(0);
    expect(b.right).toBeLessThanOrEqual(768);
  }
  expect((await pageSize(page))[0]).toBe(768);
});

test('R.C46 folded, the palette is its button over the flow’s corner and covers no line of the list; unfolded it lies over the left side', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 900 });
  await holds(page, long(3));
  await open(page);
  await page.addStyleTag({ content: 'html { font-size: 200% }' });
  await expect(palette(page)).toBeHidden();
  const fold = await box(button(page, 'steps'));
  const first = await box(row(page, 'by-hand'));
  expect(first.top).toBeGreaterThanOrEqual(fold.bottom);
  const wide = (await box(flow(page))).width;
  await button(page, 'steps').click();
  await expect(palette(page)).toBeVisible();
  const [over, under] = [await box(steps(page)), await box(flow(page))];
  expect(over.left).toBe(0);
  expect(under.width).toBe(wide);
  expect(under.left).toBe(0);
});
