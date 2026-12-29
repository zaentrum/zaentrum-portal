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

  // So by key: opened with Enter, the card stays in view.
  await button(page, 'close').click();
  await canvas(page).getByRole('button', { name: 'all in view' }).click();
  await card(page, 'four').hover({ trial: true });
  await card(page, 'four').focus();
  await page.keyboard.press('Enter');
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
  // It stands where the connection was let go, under the others.
  expect(Number(/\n {2}items: \[-?\d+, (-?\d+)\]/.exec(await code(page))?.[1])).toBeGreaterThan(120);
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
  // A hint is no problem.
  await expect(card(page, 'alone')).not.toHaveAccessibleName(/problems/);
  // A problem pressed reaches its card.
  await main(page).getByRole('button', { name: /problems 1/ }).click();
  await main(page).locator('#flow-problems button').first().click();
  await expect(card(page, 'again')).toBeFocused();
});

// The middle of a connection's line, on the screen.
async function onEdge(page: Page, of: string) {
  await expect(canvas(page).locator(`[data-nc-connection="${of}"]`)).toHaveCount(1);
  return page.evaluate((want) => {
    const path = document.querySelector(`[data-nc-connection="${want}"] path`) as SVGPathElement;
    const p = path.getPointAtLength(path.getTotalLength() / 2);
    const m = path.getScreenCTM()!;
    return { x: p.x * m.a + p.y * m.c + m.e, y: p.x * m.b + p.y * m.d + m.f };
  }, of);
}
// Everything in view again, and still: beside a form the drawing is narrower and
// a part of the flow may be out of it.
async function whole(page: Page) {
  await canvas(page).getByRole('button', { name: 'all in view' }).click();
  await card(page, 'by-hand').hover({ trial: true });
}
async function pressConnection(page: Page, of: string) {
  await whole(page);
  const p = await onEdge(page, of);
  await page.mouse.click(p.x, p.y);
}
const selectedCards = (page: Page) => canvas(page).locator('.react-flow__node.selected');
const selectedEdges = (page: Page) => canvas(page).locator('.react-flow__edge.selected');
const places = (page: Page) =>
  page.evaluate(() => Object.fromEntries([...document.querySelectorAll<HTMLElement>('.react-flow__node')].map((n) => [n.dataset.ncCard!, n.style.transform])));
// Another admin saves another flow, and the page has taken it.
async function theirs(page: Page, body: string, shown: () => Promise<void>) {
  await holds(page, body);
  await shown();
}

test('R.C46 one thing is selected, never two, and Delete takes out that one', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await card(page, 'again').click();
  await expect(form(page)).toBeVisible();

  // A connection selected closes the step's form and lets go of the card.
  await pressConnection(page, 'look:next');
  await expect(selectedEdges(page)).toHaveCount(1);
  await expect(selectedCards(page)).toHaveCount(0);
  await expect(form(page)).toHaveCount(0);
  await page.keyboard.press('Delete');
  await expect(edges(page)).toHaveCount(1);
  await expect(cards(page)).toHaveCount(3);
  await saved(page).not.toContain('next: again');

  // A card selected by key lets go of the connection.
  await pressConnection(page, 'by-hand:next');
  await card(page, 'look').focus();
  await page.keyboard.press(' ');
  await expect(selectedCards(page)).toHaveCount(1);
  await expect(selectedEdges(page)).toHaveCount(0);

  // So does one added from the palette: Delete takes the new one alone.
  await pressConnection(page, 'by-hand:next');
  await item(page, 'items').click();
  await expect(card(page, 'items')).toBeFocused();
  await expect(selectedEdges(page)).toHaveCount(0);
  await page.keyboard.press('Delete');
  await expect(card(page, 'items')).toHaveCount(0);
  await expect(edges(page)).toHaveCount(1);
  await saved(page).toContain('next: look');

  // And one pressed as a row of the list.
  await pressConnection(page, 'by-hand:next');
  await page.getByRole('tab', { name: 'list', exact: true }).click();
  await main(page).locator('button[data-flow-id="again"]').click();
  await page.getByRole('tab', { name: 'drawing', exact: true }).click();
  await expect(selectedCards(page)).toHaveCount(1);
  await expect(selectedEdges(page)).toHaveCount(0);
});

test('R.C46 a connection pressed takes Delete from a card with the focus, and closes the flow’s own form', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await expect(cards(page)).toHaveCount(3);
  await main(page).getByRole('heading', { level: 1 }).getByRole('button').click();
  await expect(form(page)).toBeVisible();
  await pressConnection(page, 'by-hand:next');
  await expect(selectedEdges(page)).toHaveCount(1);
  await expect(form(page)).toHaveCount(0);

  // Pressed while a card has the focus, with no other press between.
  await card(page, 'again').focus();
  const p = await onEdge(page, 'look:next');
  await page.mouse.click(p.x, p.y);
  await page.keyboard.press('Delete');
  await expect(edges(page)).toHaveCount(1);
  await expect(cards(page)).toHaveCount(3);
  await saved(page).not.toContain('next: again');
});

test('R.C46 a step asked for is forgotten once something else is done', async ({ page }) => {
  // Nine rounds, and one of them waits for the other admin's draft to be seen.
  test.slow();
  await holds(page, FLOW);
  await open(page);
  await expect(cards(page)).toHaveCount(3);
  // A connection from look's failed, let go over nothing.
  const ask = async () => {
    await whole(page);
    await drag(page, await middle(page, out(page, 'look', 'failed')), await beneath(page));
    await expect(search(page)).toBeFocused();
  };
  const added = async () => {
    await item(page, 'items').click();
    await expect(card(page, 'items')).toBeVisible();
    await saved(page).toContain('- id: items');
    const body = await code(page);
    await button(page, 'undo').click();
    await expect(card(page, 'items')).toHaveCount(0);
    // The step back is saved too, a second later: without the wait the next
    // round would read this one's save as its own.
    await saved(page).not.toContain('- id: items');
    return body;
  };
  const ground = async () => {
    const box = (await canvas(page).boundingBox())!;
    await page.mouse.click(box.x + 40, box.y + 40);
  };
  const ways: [string, () => Promise<unknown>][] = [
    ['another card pressed', () => card(page, 'again').click()],
    ['a connection pressed', () => pressConnection(page, 'by-hand:next')],
    ['a press beside', ground],
    [
      'another view',
      async () => {
        await page.getByRole('tab', { name: 'list', exact: true }).click();
        await page.getByRole('tab', { name: 'drawing', exact: true }).click();
      },
    ],
    [
      'Escape',
      async () => {
        await card(page, 'look').focus();
        await page.keyboard.press('Escape');
      },
    ],
    [
      'the flow’s own form',
      async () => {
        await main(page).getByRole('heading', { level: 1 }).getByRole('button').click();
        await button(page, 'close').click();
      },
    ],
    [
      'a change to the flow, and back',
      async () => {
        await button(page, 'tidy').click();
        await button(page, 'undo').click();
      },
    ],
  ];
  // Escape with nothing selected and no form to close.
  await ask();
  await card(page, 'look').focus();
  await page.keyboard.press('Escape');
  expect(await added(), 'Escape with nothing selected').not.toContain('failed: items');

  for (const [how, give] of ways) {
    await ask();
    await give();
    expect(await added(), how).not.toContain('failed: items');
  }

  // Typing in the search, scrolling the palette, zooming and moving the drawing
  // keep it.
  await ask();
  // Asked for, the palette offers no start: the request is seen to stand after
  // each of these.
  const stands = (after: string) => expect(palette(page).getByRole('group', { name: 'start' }), after).toHaveCount(0);
  await page.keyboard.type('ite');
  for (let i = 0; i < 3; i++) await page.keyboard.press('Backspace');
  await stands('typing');
  await palette(page).hover();
  await page.mouse.wheel(0, 200);
  await stands('scrolling');
  await canvas(page).getByRole('button', { name: 'zoom out' }).click();
  await stands('zooming');
  // By its ground, in the corner where no card stands: a card moved is a change
  // to the flow.
  const box = (await canvas(page).boundingBox())!;
  const at = { x: box.x + 30, y: box.y + 30 };
  await drag(page, at, { x: at.x + 60, y: at.y + 30 });
  await stands('moving the drawing');
  await canvas(page).getByRole('button', { name: 'all in view' }).click();
  await stands('all in view');
  expect(await added()).toContain('failed: items');

  // Another admin's draft taken ends it.
  await ask();
  await theirs(page, FLOW.replace('title: my sweep', 'title: theirs'), () => expect(main(page).getByRole('heading', { level: 1 })).toHaveAccessibleName('theirs', { timeout: 12000 }));
  expect(await added()).not.toContain('failed: items');
});

test('R.C46 a drag forgets a card that is gone: it comes back where the code says', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await expect(cards(page)).toHaveCount(3);
  await card(page, 'again').hover({ trial: true });
  const where = (await places(page)).again;
  const from = await middle(page, card(page, 'again'));
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x, from.y + 120, { steps: 5 });
  const without = FLOW.replace('    next: again\n', '').replace('  - id: again\n    kind: action\n    command: catalog retry all\n\n', '').replace('  again: [480, 40]\n', '');
  await theirs(page, without, () => expect(cards(page)).toHaveCount(2, { timeout: 12000 }));
  await page.mouse.up();
  await theirs(page, FLOW, () => expect(cards(page)).toHaveCount(3, { timeout: 12000 }));
  await expect.poll(async () => (await places(page)).again).toBe(where);
});

test('R.C46 the first place written by hand leaves the other cards where they are', async ({ page }) => {
  await holds(page, FLOW.slice(0, FLOW.indexOf('layout:')));
  await open(page);
  await expect(cards(page)).toHaveCount(3);
  await card(page, 'again').hover({ trial: true });
  const before = await places(page);
  const p = await onEdge(page, 'by-hand:next');
  const box = (await canvas(page).boundingBox())!;
  await item(page, 'items').dragTo(canvas(page), { targetPosition: { x: p.x - box.x, y: p.y - box.y } });
  await expect(cards(page)).toHaveCount(4);
  const after = await places(page);
  for (const [of, at] of Object.entries(before)) expect(after[of], of).toBe(at);
  await saved(page).toMatch(/layout:\n(?: {2}[a-z-]+: \[-?\d+, -?\d+\]\n){4}/);
});

const LONG = 'w'.repeat(200);
const SPACED = 'a title of many words that goes on and on '.repeat(5).trim();

for (const size of [100, 200]) {
  test(`R.C46 a title of 200 signs is one line on its card at ${size}% text, whole under the pointer`, async ({ page }) => {
    await holds(
      page,
      FLOW.replace('    command: catalog failed\n', `    title: ${LONG}\n    command: catalog failed\n`)
        .replace('    command: catalog retry all\n', `    title: ${SPACED}\n    command: catalog ${'x'.repeat(90)}\n`)
        .replace('layout:\n', '  - id: every\n    kind: each\n    title: ' + LONG + '\n    in: "{look.items}"\n\nlayout:\n'),
    );
    await open(page);
    await expect(cards(page)).toHaveCount(4);
    if (size !== 100) await page.addStyleTag({ content: `html { font-size: ${size}% }` });
    for (const [of, title, rows] of [['look', LONG, 2], ['again', SPACED, 2]] as const) {
      await expect(card(page, of)).toHaveAccessibleName(new RegExp(title));
      await expect(card(page, of).locator(`[title="${title}"]`)).toHaveCount(1);
      // Its height in the canvas's own units.
      expect(await card(page, of).evaluate((el) => (el as HTMLElement).offsetHeight), of).toBeLessThanOrEqual(62 + rows * 18);
      // Cut, not wrapped.
      expect(await card(page, of).locator('.nc-canvas-text__title').evaluate((el) => el.scrollWidth > el.clientWidth && getComputedStyle(el).textOverflow), of).toBe('ellipsis');
    }
    const head = card(page, 'every').locator('.nc-canvas__framehead');
    await expect(head.locator(`[title="${LONG}"]`)).toHaveCount(1);
    expect(await head.locator('.nc-canvas-text__title').evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
    // The list stays in sight beside it, whole.
    await expect(head.locator('.nc-canvas-text__detail')).toBeInViewport({ ratio: 0.5 });
    expect(await head.locator('.nc-canvas-text__detail').evaluate((el) => el.scrollWidth <= el.clientWidth && el.clientWidth > 0)).toBe(true);
  });
}

const SHAPES = `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: read-floor

steps:
  - id: read-floor
    kind: action
    command: portal storage
    next: hold-back

  - id: hold-back
    kind: each
    in: "{read-floor.volumes}"
    first: later
    steps:
      - id: later
        kind: answer
        outcome: later
        reason: below-floor
    next: side

  - id: side
    kind: parallel
    branches:
      - name: first way
        first: deep
        steps:
          - id: deep
            kind: each
            in: "{read-floor.volumes}"
      - name: second way
        first: now
        steps:
          - id: now
            kind: answer
            outcome: now
    next: not-measured

  - id: not-measured
    kind: end
    outcome: failed
    reason: no-answer
`;

test('R.C46 what a card says: an outcome with its reason, a frame’s list, every branch by name', async ({ page }) => {
  await holds(page, SHAPES);
  await open(page);
  await expect(cards(page)).toHaveCount(8);
  await expect(card(page, 'not-measured').locator('.nc-canvas-text__detail')).toHaveText('failed · no answer');
  await expect(card(page, 'later').locator('.nc-canvas-text__detail')).toHaveText('later · below-floor');
  await expect(card(page, 'now').locator('.nc-canvas-text__detail')).toHaveText('now');
  await expect(card(page, 'hold-back').locator('.nc-canvas__framehead .nc-canvas-text__title')).toHaveText('hold-back');
  await expect(card(page, 'hold-back').locator('.nc-canvas__framehead .nc-canvas-text__detail')).toHaveText('read-floor');
  // The first way holds a frame and no card.
  await expect(card(page, 'side').locator('.nc-canvas__caption')).toHaveText(['first way', 'second way']);
});

test('R.C46 a press beside closes the flow’s own form, in the drawing and in the list', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  const title = main(page).getByRole('heading', { level: 1 }).getByRole('button');
  // By key: Enter opens a card's form.
  await expect(card(page, 'look')).toBeVisible();
  await card(page, 'look').focus();
  await page.keyboard.press('Enter');
  await expect(id(page)).toHaveValue('look');
  await title.click();
  await expect(selectedCards(page)).toHaveCount(0);
  const box = (await canvas(page).boundingBox())!;
  await page.mouse.click(box.x + 40, box.y + 40);
  await expect(form(page)).toHaveCount(0);
  await card(page, 'look').click();
  await expect(id(page)).toHaveValue('look');
  // And the step's, which lets go of the card.
  await page.mouse.click(box.x + 40, box.y + 40);
  await expect(form(page)).toHaveCount(0);
  await expect(selectedCards(page)).toHaveCount(0);
  await card(page, 'look').click();
  await expect(id(page)).toHaveValue('look');

  await page.getByRole('tab', { name: 'list', exact: true }).click();
  await title.click();
  await expect(form(page)).toBeVisible();
  // Under the last row, where the window still shows the list.
  const list = (await main(page).locator('.flow__list').boundingBox())!;
  await page.mouse.click(list.x + list.width / 2, Math.min(list.y + list.height, page.viewportSize()!.height) - 4);
  await expect(form(page)).toHaveCount(0);
});

// A flow 4 signs short of the most a draft may be, without a place.
function full() {
  const base = FLOW.slice(0, FLOW.indexOf('layout:')).replace('    next: again\n', '');
  const room = 256 * 1024 - 4 - base.length;
  const line = (n: number) => `  # ${'x'.repeat(n - 5)}\n`;
  const lines = Math.floor(room / 200) - 1;
  return base.replace('  - id: look\n', `${line(200).repeat(lines)}${line(room - 200 * lines)}  - id: look\n`);
}

test('R.C46 a change the flow can’t take is said, and the flow stays as it was', async ({ page }) => {
  const body = full();
  await holds(page, body);
  await open(page);
  await expect(cards(page)).toHaveCount(3);
  const said = main(page).getByText('flow: too large');
  const stays = async (how: string) => {
    await expect(said, how).toBeVisible();
    expect(await code(page), how).toBe(body);
  };
  // Connected.
  await drag(page, await middle(page, out(page, 'look')), await middle(page, card(page, 'again')));
  await stays('a connection');
  await expect(edges(page)).toHaveCount(1);
  await page.reload();
  await expect(cards(page)).toHaveCount(3);
  // Tidied.
  await button(page, 'tidy').click();
  await stays('tidy');
  await page.reload();
  await expect(cards(page)).toHaveCount(3);
  // Moved.
  await card(page, 'again').hover({ trial: true });
  const where = (await places(page)).again;
  const from = await middle(page, card(page, 'again'));
  await drag(page, from, { x: from.x, y: from.y + 100 });
  await stays('a move');
  await expect.poll(async () => (await places(page)).again).toBe(where);
});

test('R.C46 a flow with a fault takes no change on the drawing', async ({ page }) => {
  await holds(page, FLOW);
  await open(page);
  await expect(cards(page)).toHaveCount(3);
  const broken = `${FLOW}  broken: [\n`;
  await theirs(page, broken, () => expect(button(page, 'tidy')).toHaveCount(0, { timeout: 12000 }));
  await card(page, 'again').hover({ trial: true });
  const where = (await places(page)).again;
  const from = await middle(page, card(page, 'again'));
  // Not even while it is held, and no port offers a connection.
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  await page.mouse.move(from.x, from.y + 100, { steps: 5 });
  expect((await places(page)).again).toBe(where);
  await page.mouse.up();
  expect((await places(page)).again).toBe(where);
  await expect(canvas(page).locator('.react-flow__handle.connectable')).toHaveCount(0);
  await card(page, 'again').focus();
  await page.keyboard.press('Delete');
  await expect(cards(page)).toHaveCount(3);
  await expect(button(page, 'undo')).toBeDisabled();
  expect(await code(page)).toBe(broken);
});

test('R.C46 no connection is offered across two branches, and a failed one is drawn as such', async ({ page }) => {
  await holds(
    page,
    `flow: 1
title: my sweep

steps:
  - id: side
    kind: parallel
    branches:
      - name: a
        first: one
        steps:
          - id: one
            kind: action
            command: catalog retry all
            failed: after
          - id: after
            kind: end
      - name: b
        first: two
        steps:
          - id: two
            kind: action
            command: catalog retry all
`,
  );
  await open(page);
  await expect(cards(page)).toHaveCount(4);
  await expect(canvas(page).locator('.nc-canvas__wire--failed')).toHaveCount(1);
  await drag(page, await middle(page, out(page, 'one')), await middle(page, card(page, 'two')));
  await expect(edges(page)).toHaveCount(1);
  await expect(main(page).getByRole('alert')).toHaveCount(0);
  await expect(button(page, 'undo')).toBeDisabled();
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

// The same steps laid out by hand, twenty to a row.
const laid = (n: number) =>
  `${many(n)}\nlayout:\n  by-hand: [0, 0]\n${Array.from({ length: n }, (_, i) => `  step-${i + 1}: [${((i + 1) % 20) * 240}, ${Math.floor((i + 1) / 20) * 140}]\n`).join('')}`;

test('R.C46 200 steps: the page opens within 2 seconds, and a card dragged changes its own line alone', async ({ page }) => {
  await holds(page, laid(200));
  const began = Date.now();
  await open(page);
  await expect(cards(page)).toHaveCount(201);
  const opened = Date.now() - began;

  // A first drag, so that what is measured is no first one; it also writes the
  // flow in the editor's own form.
  const first = await middle(page, card(page, 'step-25'));
  await drag(page, first, { x: first.x, y: first.y + 12 });
  await saved(page).not.toBe(laid(200));
  await expect(main(page).locator('.flow__heading')).not.toContainText('not saved');
  const before = await code(page);

  // What the page itself takes for each move of the drag, by the browser's own
  // count. Under 33 ms is above 30 frames a second: it is said here, not held,
  // for this is the development build and the machine decides. Held: no drag
  // takes many times that.
  const from = await middle(page, card(page, 'step-50'));
  const cdp = await page.context().newCDPSession(page);
  await cdp.send('Performance.enable');
  const busy = async () => (await cdp.send('Performance.getMetrics')).metrics.find((m) => m.name === 'TaskDuration')!.value * 1000;
  await page.mouse.move(from.x, from.y);
  await page.mouse.down();
  // Its first moves select the card and open its form: not the drag's.
  for (let i = 1; i <= 5; i++) await page.mouse.move(from.x + i * 2, from.y + 6);
  await expect(form(page)).toBeVisible();
  const worked = await busy();
  for (let i = 0; i < 90; i++) await page.mouse.move(from.x + (i % 30) * 2, from.y + 6 + (i % 20));
  const move = ((await busy()) - worked) / 90;
  await page.mouse.up();
  console.log(`200 steps: opened in ${opened} ms; a card's drag takes the page ${move.toFixed(1)} ms a move`);
  expect(opened).toBeLessThan(2000);
  expect(move).toBeLessThan(250);

  // The card's place changed in the code, and no other line did.
  await saved(page).not.toBe(before);
  const [was, now] = [before.split('\n'), (await code(page)).split('\n')];
  expect(now.length).toBe(was.length);
  const changed = now.filter((line, i) => line !== was[i]);
  expect(changed).toHaveLength(1);
  expect(changed[0]).toMatch(/^ {2}step-50: \[-?\d+, -?\d+\]$/);
});
