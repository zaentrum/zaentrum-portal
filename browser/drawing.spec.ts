// R.C46, the editor's view drawing, in a real browser: the cards and their
// connections, what is dragged, dropped, connected and taken out by mouse and
// by key, and a flow of 200 steps.
import { expect, outlasting, test, type Page, type Route } from './test';

const main = (page: Page) => page.getByRole('main');
const canvas = (page: Page) => main(page).locator('.flow__drawing');
const card = (page: Page, id: string) => canvas(page).locator(`.react-flow__node[data-nc-card="${id}"]`);
// The canvas writes an exit's id in its own letters.
const handle = (exit: string) => `k${exit.replace(/[^A-Za-z0-9]/gu, (c) => `_${c.codePointAt(0)!.toString(16)}_`)}`;
const cards = (page: Page) => canvas(page).locator('.react-flow__node');
const edges = (page: Page) => canvas(page).locator('.react-flow__edge');
const out = (page: Page, id: string, exit = 'next') => card(page, id).locator(`.react-flow__handle[data-handleid="${handle(exit)}"]`);
const form = (page: Page) => main(page).locator('aside.flow__form');
const palette = (page: Page) => main(page).locator('.flow-palette');
const item = (page: Page, name: string) => palette(page).getByRole('button', { name, exact: true });
const search = (page: Page) => palette(page).getByRole('searchbox', { name: 'search steps' });
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const id = (page: Page) => form(page).getByRole('textbox', { name: 'id', exact: true });

const open = (page: Page, name = 'own.sweep') => page.goto(`/?view=shell&at=%2Fautomations%2F${name}%2Fedit&automations-on=1`);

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

layout:
  by-hand: [0, 0]
  look: [240, 0]
  again: [480, 40]
`;

const code = async (page: Page, name = 'own.sweep'): Promise<string> => (await (await page.request.get(`/api/portal/automations/${name}/draft`)).json()).code;
async function holds(page: Page, body: string, name = 'own.sweep') {
  const { revision } = await (await page.request.get(`/api/portal/automations/${name}/draft`)).json();
  expect((await page.request.put(`/api/portal/automations/${name}/draft`, { data: { code: body, revision } })).status()).toBe(200);
}
const saved = (page: Page) => expect.poll(() => code(page));

// The middle of a part of the page, once it stands still: the drawing is brought
// into view after its cards are measured.
async function middle(page: Page, of: ReturnType<Page['locator']>) {
  await of.hover({ trial: true });
  const box = (await of.boundingBox())!;
  return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
}
async function drag(page: Page, from: { x: number; y: number }, to: { x: number; y: number }) {
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move((from.x + to.x) / 2, (from.y + to.y) / 2, { steps: 5 });
  await page.mouse.move(to.x, to.y, { steps: 5 });
  await page.mouse.up();
}
// A place of the drawing where no card stands.
async function beneath(page: Page) {
  const box = (await canvas(page).boundingBox())!;
  return { x: box.x + box.width / 2, y: box.y + box.height - 90 };
}

test('R.C46 the drawing: a card for each start and step, its connections, and a press selects', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await expect(cards(page)).toHaveCount(3);
  await expect(edges(page)).toHaveCount(2);
  await expect(card(page, 'look')).toContainText('action');
  await expect(card(page, 'look')).toContainText('look');
  await expect(card(page, 'look')).toContainText('catalog failed');
  await card(page, 'look').click();
  await expect(id(page)).toHaveValue('look');
  // What is selected stays selected from view to view.
  await page.getByRole('tab', { name: 'list', exact: true }).click();
  await expect(main(page).locator('button[data-flow-id="look"]')).toHaveAttribute('aria-current', 'true');
});

// Five cards in a row: a flow that fills the drawing.
const WIDE = `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: one

steps:
  - id: one
    kind: action
    command: catalog failed
    next: two
  - id: two
    kind: action
    command: catalog retry all
    next: three
  - id: three
    kind: action
    command: catalog rules
    next: four
  - id: four
    kind: end

layout:
  by-hand: [0, 0]
  one: [260, 0]
  two: [520, 0]
  three: [780, 0]
  four: [1040, 0]
`;

// Whether a card lies whole inside the drawing, from side to side.
async function inside(page: Page, of: string) {
  const around = (await canvas(page).boundingBox())!;
  const box = (await card(page, of).boundingBox())!;
  return box.x >= around.x && box.x + box.width <= around.x + around.width;
}

test('R.C46 the whole flow is in view however late the palette is, and stays where a form takes room', async ({ page }) => {
  await holds(page, WIDE);
  let release = () => {};
  const held = new Promise<void>((r) => (release = r));
  await page.route(
    '**/api/portal/automation-steps',
    outlasting(async (route: Route) => {
      await held;
      await route.fallback();
    }),
  );
  await page.setViewportSize({ width: 1280, height: 860 });
  await open(page);
  await card(page, 'four').hover({ trial: true });
  release();
  await expect(search(page)).toBeVisible();
  for (const of of ['by-hand', 'four']) await expect.poll(() => inside(page, of)).toBe(true);

  // Its form beside the drawing: what was pressed is in what is left.
  await card(page, 'four').click();
  await expect(form(page)).toBeVisible();
  await expect.poll(() => inside(page, 'four')).toBe(true);
});

test('R.C46 a command dragged from the palette stands where it is let go', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await expect(cards(page)).toHaveCount(3);
  const box = (await canvas(page).boundingBox())!;
  await item(page, 'items').dragTo(canvas(page), { targetPosition: { x: box.width / 2, y: box.height - 90 } });
  await expect(card(page, 'items')).toBeVisible();
  await expect(id(page)).toHaveValue('items');
  await saved(page).toMatch(/\n {2}items: \[-?\d+, -?\d+\]/);
});

test('R.C46 a connection is drawn from an exit to a card, and one let go over nothing asks for the step', async ({ page }) => {
  await holds(page, FLOW.replace('    next: again\n', ''));
  await open(page);
  await expect(edges(page)).toHaveCount(1);
  await drag(page, await middle(page, out(page, 'look')), await middle(page, card(page, 'again')));
  await expect(edges(page)).toHaveCount(2);
  await saved(page).toContain('next: again');

  await drag(page, await middle(page, out(page, 'again')), await beneath(page));
  await expect(search(page)).toBeFocused();
  await page.keyboard.type('items');
  await page.keyboard.press('Enter');
  await expect(card(page, 'items')).toBeFocused();
  await expect(edges(page)).toHaveCount(3);
  await saved(page).toMatch(/command: catalog retry all\n {4}next: items/);
});

test('R.C46 by key: A adds after a card, Escape goes back, Delete takes it out with its connections', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  // A card takes the focus once it is drawn.
  await expect(card(page, 'again')).toBeVisible();
  await card(page, 'again').focus();
  await page.keyboard.press('a');
  await expect(search(page)).toBeFocused();
  await page.keyboard.press('Escape');
  await expect(card(page, 'again')).toBeFocused();
  await page.keyboard.press('a');
  await page.keyboard.type('items');
  await page.keyboard.press('Enter');
  await expect(card(page, 'items')).toBeFocused();
  await saved(page).toContain('next: items');

  await page.keyboard.press('Delete');
  await expect(card(page, 'items')).toHaveCount(0);
  await expect(edges(page)).toHaveCount(2);
  await saved(page).not.toContain('items');
});

test('R.C46 a card moved is one step of undo, and tidy places every step anew', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await expect(cards(page)).toHaveCount(3);
  const from = await middle(page, card(page, 'again'));
  await drag(page, from, { x: from.x, y: from.y + 120 });
  await saved(page).not.toContain('again: [480, 40]');
  await button(page, 'undo').click();
  await saved(page).toBe(FLOW);
  await expect(button(page, 'undo')).toBeDisabled();

  await button(page, 'tidy').click();
  await saved(page).not.toBe(FLOW);
  await button(page, 'undo').click();
  await saved(page).toBe(FLOW);
});

test('R.C46 marks on a card: its problems with their number, and a remark', async ({ page }) => {
  await holds(page, `${FLOW.replace('    command: catalog retry all\n', '    command: catalog gone\n\n  # Old.\n  - id: alone\n    kind: end\n    outcome: done\n')}`);
  await open(page);
  await expect(card(page, 'again')).toHaveAccessibleName(/problems 1/);
  await expect(card(page, 'alone')).toHaveAccessibleName(/hint/);
  await expect(card(page, 'alone')).toHaveAccessibleName(/remark/);
});

const many = (n: number) =>
  `flow: 1
title: two hundred

starts:
  - id: by-hand
    kind: hand
    next: step-1

steps:
${Array.from({ length: n }, (_, i) => `  - id: step-${i + 1}\n    kind: action\n    command: catalog retry all\n${i + 1 < n ? `    next: step-${i + 2}\n` : ''}`).join('\n')}`;

test('R.C46 200 steps: the page opens within 2 seconds, and a drag stays above 30 frames a second', async ({ page }) => {
  await holds(page, many(200));
  const began = Date.now();
  await open(page);
  await expect(cards(page)).toHaveCount(201);
  const opened = Date.now() - began;

  const from = await middle(page, canvas(page));
  await page.evaluate(() => {
    const w = window as unknown as { frames_: number; since: number; counting: boolean };
    w.frames_ = 0;
    w.since = performance.now();
    w.counting = true;
    const tick = () => {
      w.frames_++;
      if (w.counting) requestAnimationFrame(tick);
    };
    requestAnimationFrame(tick);
  });
  await page.mouse.move(from.x, from.y + 150);
  await page.mouse.down();
  for (let i = 0; i < 90; i++) await page.mouse.move(from.x + (i % 30) * 6, from.y + 150 + (i % 20) * 4);
  await page.mouse.up();
  const fps = await page.evaluate(() => {
    const w = window as unknown as { frames_: number; since: number; counting: boolean };
    w.counting = false;
    return (w.frames_ * 1000) / (performance.now() - w.since);
  });
  console.log(`200 steps: opened in ${opened} ms, dragged at ${fps.toFixed(0)} frames a second`);
  expect(opened).toBeLessThan(2000);
  expect(fps).toBeGreaterThan(30);
});
