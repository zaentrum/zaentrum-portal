// R.C46, what the editor's drawing shows of a flow, in a real browser: the whole
// of it as it opens, the step a form opens for, what a card says, and what one
// press or key selects and ends.
import { readFileSync } from 'node:fs';
import { expect, outlasting, test, type Page, type Route } from './test';

const main = (page: Page) => page.getByRole('main');
const canvas = (page: Page) => main(page).locator('.flow__drawing');
const card = (page: Page, id: string) => canvas(page).locator(`.react-flow__node[data-nc-card="${id}"]`);
const cards = (page: Page) => canvas(page).locator('.react-flow__node');
const form = (page: Page) => main(page).locator('aside.flow__form');
const palette = (page: Page) => main(page).locator('.flow-palette');
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const idField = (page: Page) => form(page).getByRole('textbox', { name: 'id', exact: true });
const zoom = async (page: Page) => Number(/(\d+)\s*%/.exec((await canvas(page).locator('.nc-canvas__zoom').textContent())!)![1]);
// Where the drawing stands: moved and zoomed.
const view = (page: Page) => canvas(page).locator('.react-flow__viewport').evaluate((el) => (el as HTMLElement).style.transform);

const open = (page: Page) => page.goto('/?view=shell&at=%2Fautomations%2Fown.sweep%2Fedit&automations-on=1');
async function holds(page: Page, code: string) {
  const { revision } = await (await page.request.get('/api/portal/automations/own.sweep/draft')).json();
  expect((await page.request.put('/api/portal/automations/own.sweep/draft', { data: { code, revision } })).status()).toBe(200);
}

// The specification's own flow, with its own places.
const FLOOR = readFileSync(new URL('../server/internal/flow/testdata/shared/examples/floor.yaml', import.meta.url), 'utf8');

type Box = { x: number; y: number; width: number; height: number };
const boxOf = async (page: Page, selector: string): Promise<Box> => (await main(page).locator(selector).boundingBox())!;
const apart = (a: Box, b: Box) => a.x + a.width <= b.x + 0.5 || b.x + b.width <= a.x + 0.5 || a.y + a.height <= b.y + 0.5 || b.y + b.height <= a.y + 0.5;

// Whether the card lies whole inside the drawing.
async function inside(page: Page, id: string) {
  const [around, box] = [(await canvas(page).boundingBox())!, (await card(page, id).boundingBox())!];
  return box.x >= around.x - 0.5 && box.y >= around.y - 0.5 && box.x + box.width <= around.x + around.width + 0.5 && box.y + box.height <= around.y + around.height + 0.5;
}
const allInside = async (page: Page) => {
  const ids = await cards(page).evaluateAll((l) => l.map((n) => (n as HTMLElement).dataset.ncCard!));
  for (const id of ids) if (!(await inside(page, id))) return `${id} is out`;
  return ids.length;
};

test('R.C46 the drawing fills its place: the views in the row’s middle, no page to scroll, zoom and overview in sight', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  await holds(page, FLOOR);
  await open(page);
  await expect(cards(page)).toHaveCount(16);
  const [steps, drawing, tabs, head] = [await boxOf(page, '.flow__steps'), await boxOf(page, '.flow__drawing'), await boxOf(page, '.flow__views'), await boxOf(page, '.flow__head')];
  expect([drawing.x, drawing.y, drawing.x + drawing.width, drawing.y + drawing.height]).toEqual([steps.x + steps.width, steps.y, 1280, 860]);
  expect(Math.abs(tabs.x + tabs.width / 2 - 640)).toBeLessThan(2);
  expect(head.height).toBe(56);
  await card(page, 'pause').click();
  await expect(form(page)).toBeVisible();
  for (const selector of ['.nc-canvas__bar', '.react-flow__minimap']) {
    const b = await boxOf(page, selector);
    expect(b.y + b.height).toBeLessThanOrEqual(860);
  }
  expect(await page.evaluate(() => document.documentElement.scrollHeight)).toBe(860);
});

const THREE = `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: look

steps:
  - id: look
    kind: wait
    for: 1m
    next: again

  - id: again
    kind: wait
    for: 2m
`;

test('R.C46 a press on the card that is selected already ends a request for a step', async ({ page }) => {
  await holds(page, THREE);
  await open(page);
  await card(page, 'again').click();
  await expect(idField(page)).toHaveValue('again');
  const starts = palette(page).getByRole('group', { name: 'start' });
  await card(page, 'again').focus();
  await page.keyboard.press('a');
  await expect(starts).toHaveCount(0);
  await card(page, 'again').click();
  await expect(starts).toHaveCount(1);
});

test('R.C46 a card reached by Tab lets go of a selected connection', async ({ page }) => {
  await holds(page, THREE);
  await open(page);
  await expect.poll(() => allInside(page)).toBe(3);
  const middle = await page.evaluate(() => {
    const path = document.querySelector('[data-nc-connection="look:next"] path') as SVGPathElement;
    const p = path.getPointAtLength(path.getTotalLength() / 2);
    const m = path.getScreenCTM()!;
    return { x: p.x * m.a + p.y * m.c + m.e, y: p.x * m.b + p.y * m.d + m.f };
  });
  await page.mouse.click(middle.x, middle.y);
  const selected = canvas(page).locator('.react-flow__edge.selected');
  await expect(selected).toHaveCount(1);
  // By Tab to the first card there is.
  for (let i = 0; i < 40; i++) {
    await page.keyboard.press('Tab');
    if (await page.evaluate(() => (document.activeElement as HTMLElement).dataset.ncCard !== undefined)) break;
  }
  await expect.poll(() => page.evaluate(() => (document.activeElement as HTMLElement).dataset.ncCard)).not.toBeUndefined();
  await expect(selected).toHaveCount(0);
});

