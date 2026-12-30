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
  // The connections are drawn after the cards: once their ends are measured.
  await expect(canvas(page).locator('[data-nc-connection="look:next"] path').first()).toBeAttached();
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

// Six cards in a row, wider than the drawing at 100 %.
const ROW = `flow: 1
title: a row

starts:
  - id: by-hand
    kind: hand
    next: one

steps:
${['one', 'two', 'three', 'four', 'five'].map((id, i, all) => `  - id: ${id}\n    kind: wait\n    for: 1m\n${all[i + 1] ? `    next: ${all[i + 1]}\n` : ''}`).join('\n')}
layout:
  by-hand: [0, 0]
  one: [220, 0]
  two: [440, 0]
  three: [660, 0]
  four: [880, 0]
  five: [1100, 0]
`;

test('R.C46 the drawing opens with the whole flow in view, at its full height, never above 100 %', async ({ page }) => {
  await page.setViewportSize({ width: 1280, height: 860 });
  await holds(page, FLOOR);
  await open(page);
  await expect.poll(() => allInside(page)).toBe(16);
  const opened = await zoom(page);
  // No smaller than "all in view" makes it of the same drawing.
  await button(page, 'all in view').click();
  await expect.poll(() => zoom(page)).toBe(opened);
  expect(opened).toBeGreaterThanOrEqual(65);
  expect(opened).toBeLessThanOrEqual(100);

  // A small flow is not made larger than it is, whatever the text's size.
  await holds(page, 'flow: 1\ntitle: small\n\nstarts:\n  - id: by-hand\n    kind: hand\n');
  await page.addInitScript(() => document.addEventListener('DOMContentLoaded', () => (document.documentElement.style.fontSize = '200%')));
  await page.reload();
  await expect(cards(page)).toHaveCount(1);
  await expect.poll(() => allInside(page)).toBe(1);
  // Before the first look at the flow is taken the zoom is 100 % too.
  await page.waitForTimeout(800);
  expect(await zoom(page)).toBe(100);
});

test('R.C46 moved or zoomed by the person, the drawing is not brought into view again', async ({ page }) => {
  await holds(page, ROW);
  let release = () => {};
  const held = new Promise<void>((r) => (release = r));
  await page.route(
    '**/api/portal/automation-steps',
    outlasting(async (route: Route) => {
      await held;
      await route.fallback();
    }),
  );
  await open(page);
  await expect(card(page, 'five')).toBeVisible();
  await button(page, 'zoom in').click();
  await button(page, 'zoom in').click();
  await page.waitForTimeout(500);
  const at = await view(page);
  release();
  await expect(palette(page)).toBeVisible();
  await page.waitForTimeout(500);
  expect(await view(page)).toBe(at);
});

test('R.C46 a step whose form opens is brought into sight by as little as it takes; closed, nothing moves', async ({ page }) => {
  // The form lies over the drawing's right side.
  await page.setViewportSize({ width: 1024, height: 860 });
  await holds(page, ROW);
  await open(page);
  await expect.poll(() => allInside(page)).toBe(6);
  // One that the form doesn't cover: nothing moves.
  const opened = await view(page);
  await card(page, 'by-hand').click();
  await expect(idField(page)).toHaveValue('by-hand');
  await page.waitForTimeout(500);
  expect(await view(page)).toBe(opened);
  await button(page, 'close').click();

  // One that it covers stands 8 px left of it, no farther, at the same zoom.
  const size = await zoom(page);
  await card(page, 'five').click();
  await expect(form(page)).toBeVisible();
  await expect.poll(async () => Math.round((await boxOf(page, 'aside.flow__form')).x - (await card(page, 'five').boundingBox())!.x - (await card(page, 'five').boundingBox())!.width)).toBe(8);
  expect(await zoom(page)).toBe(size);
  const moved = await view(page);
  expect(moved.replace(/translate\([^,]+,/, '')).toBe(opened.replace(/translate\([^,]+,/, ''));

  await button(page, 'close').click();
  await expect(form(page)).toHaveCount(0);
  await page.waitForTimeout(500);
  expect(await view(page)).toBe(moved);
});

test('R.C46 closing the form moves nothing, also where the step is out of sight by then', async ({ page }) => {
  await holds(page, ROW);
  await open(page);
  await expect.poll(() => allInside(page)).toBe(6);
  await card(page, 'one').click();
  await expect(form(page)).toBeVisible();
  // The person moves the drawing by its ground until the card is gone.
  const around = (await canvas(page).boundingBox())!;
  await page.mouse.move(around.x + 100, around.y + 60);
  await page.mouse.down();
  await page.mouse.move(around.x + 100, around.y + 700, { steps: 8 });
  await page.mouse.up();
  await expect.poll(() => inside(page, 'one')).toBe(false);
  await idField(page).press('Escape');
  await expect(form(page)).toHaveCount(0);
  const at = await view(page);
  await page.waitForTimeout(500);
  expect(await view(page)).toBe(at);
});

for (const width of [768, 1280, 1920]) {
  test(`R.C46 at ${width} px a step opened by key stands clear of the form and what lies over the drawing`, async ({ page }) => {
    await page.setViewportSize({ width, height: 760 });
    await holds(page, FLOOR);
    await open(page);
    await expect.poll(() => allInside(page)).toBe(16);
    for (let i = 0; i < 3; i++) await button(page, 'zoom in').click();
    await page.waitForTimeout(500);
    await card(page, 'now').focus();
    await page.keyboard.press('Enter');
    await expect(idField(page)).toHaveValue('now');
    await expect
      .poll(async () => {
        const its = (await card(page, 'now').boundingBox())!;
        const over = ['aside.flow__form', '.nc-canvas__bar', '.react-flow__minimap'];
        for (const selector of over) {
          const other = await main(page).locator(selector).boundingBox();
          if (other && !apart(its, other)) return selector;
        }
        return (await inside(page, 'now')) ? 'clear' : 'outside';
      })
      .toBe('clear');
  });
}

for (const width of [768, 1024]) {
  test(`R.C46 at ${width} px the form over the drawing covers neither its zoom nor its overview`, async ({ page }) => {
    await page.setViewportSize({ width, height: 860 });
    await holds(page, FLOOR);
    await open(page);
    await expect.poll(() => allInside(page)).toBe(16);
    await card(page, 'pause').click();
    await expect(form(page)).toBeVisible();
    const [over, zooms] = [await boxOf(page, 'aside.flow__form'), await boxOf(page, '.nc-canvas__bar')];
    expect(apart(zooms, over), 'the zoom').toBe(true);
    // The design system shows no overview on a drawing narrower than 37.5 rem.
    const overview = await main(page).locator('.nc-canvas__overview').boundingBox();
    expect(overview === null).toBe(width === 768);
    if (overview) expect([apart(overview, over), apart(overview, zooms)], 'the overview').toEqual([true, true]);
  });
}

// At 200 % text the form leaves 160 px of the drawing in the wider window, and
// nothing of it in the narrower one.
for (const [width, beside] of [
  [1280, true],
  [768, false],
] as const) {
  test(`R.C46 at ${width} px and 200 % text no control of the zoom lies over the form`, async ({ page }) => {
    await page.setViewportSize({ width, height: 860 });
    await holds(page, FLOOR);
    await open(page);
    await page.addStyleTag({ content: 'html { font-size: 200% }' });
    await expect(cards(page)).toHaveCount(16);
    await card(page, 'pause').click();
    await expect(form(page)).toBeVisible();
    await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
    // Each control: left of the form, under it, or lying over it.
    const controls = () =>
      form(page).evaluate((over) =>
        Array.from(document.querySelectorAll('.nc-canvas__bar button'), (control) => {
          const b = control.getBoundingClientRect();
          if (b.right <= over.getBoundingClientRect().left + 0.5) return 'beside';
          return over.contains(document.elementFromPoint(b.x + b.width / 2, b.y + b.height / 2)) ? 'under' : 'over';
        }),
      );
    if (beside) await expect.poll(controls).toEqual(['beside', 'beside', 'beside', 'beside']);
    else {
      await expect.poll(controls).not.toContain('over');
      // The palette unfolded still lies over the form.
      await button(page, 'steps').click();
      const [its, over] = [await boxOf(page, '.flow__steps'), await boxOf(page, 'aside.flow__form')];
      expect(its.x + its.width).toBeGreaterThan(over.x);
      // Where both are: the middle of the window's height, between their edges.
      const top = await page.evaluate(
        ({ x, y }) => document.elementFromPoint(x, y)?.closest('.flow__steps, .flow__form, .nc-canvas__bar')?.className,
        { x: (over.x + its.x + its.width) / 2, y: 430 },
      );
      expect(top).toContain('flow__steps');
    }
  });
}

test('R.C46 as figures 6 and 7 have them: a form’s head, a value’s name under its field, tidy as its neighbours', async ({ page }) => {
  await holds(
    page,
    'flow: 1\ntitle: looks\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: some\n\nsteps:\n  - id: some\n    kind: choose\n    value: "{run.id}"\n    cases:\n      - name: some\n        set: true\n',
  );
  await open(page);
  const style = (of: ReturnType<typeof button>, names: string[]) => of.evaluate((el, names) => names.map((n) => getComputedStyle(el).getPropertyValue(n)), names);
  const looks = ['background-color', 'border-top-color', 'border-top-width', 'color'];
  expect(await style(button(page, 'tidy'), looks)).toEqual(await style(button(page, 'all in view'), looks));

  await card(page, 'some').click();
  const head = form(page).locator('.flow-form__kind');
  await expect(head).toHaveText('choice');
  expect(await style(head, ['font-family', 'font-size', 'color'])).toEqual([expect.stringMatching(/^"?JetBrains Mono/), '13px', 'rgb(230, 230, 230)']);

  // The value's name: a field's help text, 4 px under the field.
  const field = form(page).getByRole('textbox', { name: 'value', exact: true });
  const named = form(page).locator('.flow-field__under');
  await expect(named).toHaveText('id');
  // The field as it is seen: its frame, where the control stands in one.
  const of = await field.evaluate((el) => (el.closest('.nc-input') ?? el).getBoundingClientRect().toJSON() as { y: number; height: number });
  const [under, braces] = [(await named.boundingBox())!, (await button(page, 'value: value').boundingBox())!];
  expect(Math.round(under.y - (of.y + of.height))).toBe(4);
  for (const part of [named, named.locator('.flow-named bdi').last()]) {
    expect(await style(part, ['font-family', 'font-size', 'color'])).toEqual([expect.stringMatching(/^"?Inter/), '12px', 'rgb(123, 133, 151)']);
  }
  // The button stands at the field's own height, not beside the name.
  expect(Math.abs(braces.y + braces.height - (of.y + of.height))).toBeLessThanOrEqual(1);
  expect(braces.y).toBeGreaterThanOrEqual(of.y - 1);
});

test('R.C46 a card says a value from before as the form does, and a decision point by its title', async ({ page }) => {
  await holds(page, FLOOR);
  // The palette as it declares what the flow's two reading commands answer.
  let points: unknown[] = [];
  await page.route('**/api/portal/automation-steps', async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    const portal = json.services.find((s: { service: string }) => s.service === 'portal');
    const storage = portal.commands.find((c: { name: string }) => c.name === 'portal storage');
    storage.outputs.push({ path: 'floor.state' });
    portal.commands.push({ ...storage, name: 'portal automations', inputs: [], outputs: [{ path: 'automations', columns: [{ path: 'fills' }, { path: 'name' }] }] });
    json.points = points;
    await route.fulfill({ response, json });
  });
  await open(page);
  const detail = (id: string) => card(page, id).locator('.nc-canvas-text__detail').first();
  await expect(detail('which-side')).toHaveText('read-floor · floor.state');
  await expect(detail('fills')).toHaveText('item · fills');
  // No title in the palette: the point's id.
  await expect(detail('before-encode')).toHaveText('catalog.before-encode');
  // The form of the step says the same.
  await card(page, 'fills').click();
  await expect(form(page).locator('.flow-named').first()).toHaveText(/^item·fills$/);

  // The view list says each of them the same.
  const listed = (id: string) => main(page).locator(`button[data-flow-id="${id}"] .flow-list__calls`);
  await page.getByRole('tab', { name: 'list', exact: true }).click();
  await expect(listed('which-side')).toHaveText('read-floor · floor.state');
  await expect(listed('fills')).toHaveText('item · fills');
  await expect(listed('before-encode')).toHaveText('catalog.before-encode');

  points = [{ service: 'catalog', name: 'before-encode', label: 'before the first encode' }];
  await page.reload();
  await expect(detail('before-encode')).toHaveText('before the first encode');
  await page.getByRole('tab', { name: 'list', exact: true }).click();
  await expect(listed('before-encode')).toHaveText('before the first encode');
});

test('R.C46 the frames of the specification’s flow stand apart, and no card of it on another', async ({ page }) => {
  await holds(page, FLOOR);
  await open(page);
  await expect.poll(() => allInside(page)).toBe(16);
  const all = await cards(page).evaluateAll((l) =>
    l.map((n) => {
      const b = n.getBoundingClientRect();
      return { id: (n as HTMLElement).dataset.ncCard!, frame: n.classList.contains('react-flow__node-nc-frame'), x: b.x, y: b.y, width: b.width, height: b.height };
    }),
  );
  // What stands in a frame lies inside it; the rest are each on their own.
  const inFrame = ['fills', 'pause', 'fills-too', 'resume'];
  const top = all.filter((c) => !inFrame.includes(c.id));
  for (const level of [top, all.filter((c) => inFrame.includes(c.id))]) {
    for (const a of level) for (const b of level) if (a.id < b.id) expect(apart(a, b), `${a.id} on ${b.id}`).toBe(true);
  }
  expect(all.filter((c) => c.frame).map((c) => c.id).sort()).toEqual(['hold-back', 'let-go']);
});
