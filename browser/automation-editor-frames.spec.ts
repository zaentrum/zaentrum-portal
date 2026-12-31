// R.C48, loops and branches in the editor, in a real browser: a flow with both
// built from an empty editor by mouse alone and by keyboard alone, published,
// and its code compared with one written by hand; the forms of a for each and a
// side by side, the list, and 200 steps in frames.
import { createRequire } from 'node:module';
import { expect, outlasting, test, type Page } from './test';
import { parse } from '../src/lib/flow/read.ts';

const main = (page: Page) => page.getByRole('main');
const canvas = (page: Page) => main(page).locator('.flow__drawing');
const card = (page: Page, id: string) => canvas(page).locator(`.react-flow__node[data-nc-card="${id}"]`);
const cards = (page: Page) => canvas(page).locator('.react-flow__node');
const edges = (page: Page) => canvas(page).locator('.react-flow__edge');
const handle = (exit: string) => `k${exit.replace(/[^A-Za-z0-9]/gu, (c) => `_${c.codePointAt(0)!.toString(16)}_`)}`;
const out = (page: Page, id: string, exit = 'next') => card(page, id).locator(`.react-flow__handle[data-handleid="${handle(exit)}"]`);
const form = (page: Page) => main(page).locator('aside.flow__form');
const palette = (page: Page) => main(page).locator('.flow-palette');
const item = (page: Page, name: string) => palette(page).getByRole('button', { name, exact: true });
const search = (page: Page) => palette(page).getByRole('searchbox', { name: 'search steps' });
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const textbox = (page: Page, name: string) => form(page).getByRole('textbox', { name, exact: true });
const select = (page: Page, name: string) => form(page).getByRole('combobox', { name, exact: true });
const group = (page: Page, name: string) => form(page).getByRole('group', { name, exact: true });
const row = (page: Page, id: string) => main(page).locator(`button[data-flow-id="${id}"]`);
const state = (page: Page) => main(page).locator('.flow__heading .nc-status');
const SAVED = /^saved \d\d:\d\d$/;

const address = (name: string, query = '') => `/?view=shell&at=%2Fautomations%2F${name}%2Fedit&automations-on=1${query}`;
const open = (page: Page, name = 'own.sweep') => page.goto(address(name));
const view = (page: Page, name: 'drawing' | 'list') => page.getByRole('tab', { name, exact: true }).click();
const code = async (page: Page, name = 'own.sweep'): Promise<string> => (await (await page.request.get(`/api/portal/automations/${name}/draft`)).json()).code;
async function holds(page: Page, body: string, name = 'own.sweep') {
  const { revision } = await (await page.request.get(`/api/portal/automations/${name}/draft`)).json();
  expect((await page.request.put(`/api/portal/automations/${name}/draft`, { data: { code: body, revision } })).status()).toBe(200);
}
// A flow as its code says it, without where its cards stand.
const meaning = (body: string) => {
  const read = parse(body);
  expect(read.fault, body).toBeUndefined();
  const { layout: _, ...rest } = read.definition!;
  return rest;
};

// The flow both ways build, written by hand.
const BOTH = `flow: 1
title: both

starts:
  - id: hand
    kind: hand
    next: failed

steps:
  - id: failed
    kind: action
    command: catalog failed
    next: each

  - id: each
    kind: each
    in: "{failed.failed}"
    first: wait
    next: parallel
    steps:
      - id: wait
        kind: wait
        for: 1m

  - id: parallel
    kind: parallel
    branches:
      - name: branch
        first: wait-2
        steps:
          - id: wait-2
            kind: wait
            for: 1m
      - name: branch-2
        first: wait-3
        steps:
          - id: wait-3
            kind: wait
            for: 1m
`;

// A new automation, empty, in the editor on its drawing.
async function made(page: Page) {
  await page.goto('/?view=shell&at=%2Fautomations&automations-on=1&automations=publish-first');
  await button(page, 'new').click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: 'title' }).fill('both');
  await dialog.getByRole('button', { name: 'new', exact: true }).click();
  await expect(dialog).toHaveCount(0);
  await expect(canvas(page)).toBeVisible();
}

// The start of an empty drawing.
const starts = (page: Page) => main(page).getByRole('region', { name: 'start', exact: true }).getByRole('button', { name: 'by hand', exact: true });

// Published, as the server's answers have it, with the draft as it was built.
async function published(page: Page, press: (of: ReturnType<Page['locator']>) => Promise<unknown>) {
  await expect.poll(async () => meaning((await code(page, 'own.both')) ?? '')).toEqual(meaning(BOTH));
  await expect(state(page)).toHaveText(SAVED);
  await expect(button(page, 'publish')).toBeEnabled();
  await press(button(page, 'publish'));
  // Off until what publishing asks about is read.
  const yes = page.getByRole('dialog').getByRole('button', { name: 'publish', exact: true });
  await expect(yes).toBeEnabled();
  await press(yes);
  await expect(button(page, 'edit')).toBeVisible();
}

// The middle of a card or of a frame's head, once it stands still. A frame's
// body is the drawing's own to point at.
async function middle(of: ReturnType<Page['locator']>) {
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
// An item of the palette let go at a place of the page.
async function letGo(page: Page, name: string, at: { x: number; y: number }) {
  await canvas(page).hover({ trial: true });
  const box = (await canvas(page).boundingBox())!;
  await item(page, name).dragTo(canvas(page), { targetPosition: { x: at.x - box.x, y: at.y - box.y } });
}
// The form closed, so that the drawing has its room.
async function closed(page: Page) {
  if (await form(page).count()) await button(page, 'close').click();
  await expect(form(page)).toHaveCount(0);
  await button(page, 'all in view').click();
}
const head = (page: Page, id: string) => card(page, id).locator('.nc-canvas__framehead').first();

test('R.C48 by mouse alone: both frames from an empty editor, published, the code as written by hand', async ({ page }) => {
  await page.setViewportSize({ width: 1600, height: 1000 });
  await made(page);
  await starts(page).click();
  await expect(card(page, 'hand')).toBeVisible();
  await closed(page);
  const area = async () => (await canvas(page).boundingBox())!;

  let box = await area();
  await letGo(page, 'failed', { x: box.x + box.width * 0.35, y: box.y + box.height * 0.2 });
  await closed(page);
  await drag(page, await middle(out(page, 'hand')), await middle(card(page, 'failed')));
  await expect(edges(page)).toHaveCount(1);

  box = await area();
  await letGo(page, 'for each', { x: box.x + box.width * 0.25, y: box.y + box.height * 0.55 });
  await closed(page);
  await drag(page, await middle(out(page, 'failed')), await middle(head(page, 'each')));
  await expect(edges(page)).toHaveCount(2);

  // Into the loop, where the pointer is let go in it.
  await head(page, 'each').hover({ trial: true });
  const loop = (await card(page, 'each').boundingBox())!;
  await letGo(page, 'wait', { x: loop.x + loop.width / 2, y: loop.y + loop.height / 2 });
  await expect(card(page, 'wait')).toBeVisible();
  await textbox(page, 'after').fill('1');
  await closed(page);

  box = await area();
  await letGo(page, 'side by side', { x: box.x + box.width * 0.75, y: box.y + box.height * 0.55 });
  await closed(page);
  await drag(page, await middle(out(page, 'each')), await middle(head(page, 'parallel')));
  await expect(edges(page)).toHaveCount(3);

  // Under each branch's name, into that branch.
  for (const [at, id] of [[0, 'wait-2'], [1, 'wait-3']] as const) {
    const name = card(page, 'parallel').locator('.nc-canvas__caption').nth(at);
    await head(page, 'parallel').hover({ trial: true });
    const caption = (await name.boundingBox())!;
    const frame = (await card(page, 'parallel').boundingBox())!;
    await letGo(page, 'wait', { x: frame.x + frame.width / 2, y: caption.y + caption.height * 2 });
    await expect(card(page, id)).toBeVisible();
    await textbox(page, 'after').fill('1');
    await closed(page);
  }

  // The list the loop walks: a value from before, picked.
  await head(page, 'each').click();
  await button(page, 'list: value').click();
  await form(page).getByRole('group', { name: 'steps' }).getByRole('button', { name: /^failed\W*failed$/ }).click();
  await expect(textbox(page, 'list')).toHaveValue('{failed.failed}');
  await published(page, (of) => of.click());
});

test('R.C48 by keyboard alone: both frames from an empty editor, published, the code as written by hand', async ({ page }) => {
  await page.goto('/?view=shell&at=%2Fautomations&automations-on=1&automations=publish-first');
  const dialog = page.getByRole('dialog');
  await button(page, 'new').press('Enter');
  await dialog.getByRole('textbox', { name: 'title' }).focus();
  await page.keyboard.type('both');
  await dialog.getByRole('button', { name: 'new', exact: true }).press('Enter');
  await expect(dialog).toHaveCount(0);
  await starts(page).press('Enter');
  await expect(card(page, 'hand')).toBeFocused();

  // A on a card asks for the step after it; Enter in the search adds it.
  const add = async (after: string, sought: string, id: string) => {
    await card(page, after).focus();
    await page.keyboard.press('a');
    await expect(search(page)).toBeFocused();
    await page.keyboard.type(sought);
    await page.keyboard.press('Enter');
    await expect(card(page, id)).toBeFocused();
  };
  const duration = async () => {
    await textbox(page, 'after').focus();
    await page.keyboard.type('1');
  };
  await add('hand', 'failed', 'failed');
  await add('failed', 'for each', 'each');
  // The empty loop takes the step in.
  await add('each', 'wait', 'wait');
  await duration();
  // With something in it, the next goes after it.
  await add('each', 'side by side', 'parallel');
  // An empty side by side takes the step into its first branch.
  await add('parallel', 'wait', 'wait-2');
  await duration();
  // The other branch gets its own from first step, in the frame's form.
  await card(page, 'parallel').focus();
  await page.keyboard.press('Enter');
  await select(page, 'first step').nth(1).focus();
  // The first letter of "new step" picks it, which asks for the step.
  await page.keyboard.type('n');
  await expect(search(page)).toBeFocused();
  await page.keyboard.type('wait');
  await page.keyboard.press('Enter');
  await expect(card(page, 'wait-3')).toBeVisible();
  await duration();
  await card(page, 'each').focus();
  await page.keyboard.press('Enter');
  await textbox(page, 'list').focus();
  await page.keyboard.type('{failed.failed}');
  await published(page, (of) => of.press('Enter'));
});

// A new card takes the focus some frames after it is added, once it is drawn
// and measured. The page's frames are held, so that a person can be there first.
async function holdFrames(page: Page) {
  await page.evaluate(() => {
    const { requestAnimationFrame: ask, cancelAnimationFrame: drop } = window;
    const held = new Map<number, FrameRequestCallback>();
    let n = 1e9;
    window.requestAnimationFrame = (frame) => (held.set(++n, frame), n);
    window.cancelAnimationFrame = (of) => void (held.delete(of) || drop(of));
    Object.assign(window, {
      letFramesGo: () => {
        Object.assign(window, { requestAnimationFrame: ask, cancelAnimationFrame: drop });
        for (const frame of held.values()) ask(frame);
        held.clear();
      },
    });
  });
}
// Let go, and frames enough for all that waited on them.
const letFramesGo = (page: Page) =>
  page.evaluate(
    () =>
      new Promise<void>((done) => {
        (window as unknown as { letFramesGo: () => void }).letFramesGo();
        let left = 10;
        const next = () => (left-- ? requestAnimationFrame(next) : done());
        next();
      }),
  );

// A wait added after the step “two”, its card not yet given the focus.
async function addedBeforeFocus(page: Page) {
  await holds(page, TWO);
  await open(page);
  // A card is hidden, and takes no focus, until the drawing has measured it.
  await expect(card(page, 'two')).toBeVisible();
  await card(page, 'two').focus();
  await expect(card(page, 'two')).toBeFocused();
  await page.keyboard.press('a');
  await expect(search(page)).toBeFocused();
  await page.keyboard.type('wait');
  await holdFrames(page);
  await page.keyboard.press('Enter');
  await expect(textbox(page, 'after')).toHaveValue('');
}

test('R.C46 a field taken before the new card has the focus keeps it, and what is typed', async ({ page }) => {
  await addedBeforeFocus(page);
  await textbox(page, 'after').focus();
  await letFramesGo(page);
  await expect(textbox(page, 'after')).toBeFocused();
  await page.keyboard.type('5');
  await expect(textbox(page, 'after')).toHaveValue('5');
  await page.keyboard.press('Tab');
  await expect.poll(() => code(page)).toMatch(/- id: wait\n\s+kind: wait\n\s+for: 5m/);
});

test('R.C46 what is typed on in the search before the new card has the focus stays there', async ({ page }) => {
  await addedBeforeFocus(page);
  await page.keyboard.type('note');
  await letFramesGo(page);
  await expect(search(page)).toBeFocused();
  await page.keyboard.type('s');
  await expect(search(page)).toHaveValue('notes');
});

test('R.C46 a key that types nothing leaves the new card to take the focus', async ({ page }) => {
  await addedBeforeFocus(page);
  await search(page).evaluate((el) => el.blur());
  await page.keyboard.press('a');
  await letFramesGo(page);
  await expect(card(page, 'wait')).toBeFocused();
});

// A loop over a command's list and a side by side with one branch empty.
const FRAMES = `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: look

steps:
  - id: look
    kind: action
    command: catalog failed
    next: every

  - id: every
    kind: each
    in: "{look.failed}"
    first: told
    next: both
    steps:
      - id: told
        kind: tell
        show:
          what: "{item.itemTitle}"

  - id: both
    kind: parallel
    branches:
      - name: left
        first: one
        steps:
          - id: one
            kind: end
            outcome: done
      - name: right
        steps: []
`;

test('R.C48 the form of a for each: its fields, stop where nothing is written, and first step', async ({ page }) => {
  await holds(page, FRAMES);
  await open(page);
  await head(page, 'every').click();
  await expect(textbox(page, 'list')).toHaveValue('{look.failed}');
  // Of a command with pages: what the last run got of it, none yet.
  await expect(form(page).locator('dl.flow-form__facts').filter({ hasText: 'page' })).toContainText('—');
  await expect(textbox(page, 'at once')).toHaveValue('');
  await expect(textbox(page, 'most')).toHaveValue('');
  // The server reads a value from before in both, so each offers one.
  await expect(button(page, 'most: value')).toBeVisible();
  await button(page, 'at once: value').click();
  await form(page).getByRole('group', { name: 'steps' }).getByRole('button').first().click();
  await expect.poll(() => code(page)).toMatch(/at-once: "\{look\./);
  const failure = select(page, 'after a failure');
  await expect(failure).toHaveValue('stop');
  await expect(failure.locator('option')).toHaveText(['stop', 'go on']);
  expect(await code(page)).not.toContain('on-failure');
  await failure.selectOption('go on');
  await expect.poll(() => code(page)).toContain('on-failure: go-on');
  // What each item keeps is named of the item's own.
  await button(page, 'keeps: value').click();
  const listed = form(page).locator('.flow-field__values');
  await expect(listed).toContainText('index');
  await expect(listed).not.toContainText('look');
  await page.keyboard.press('Escape');
  const first = select(page, 'first step');
  await expect(first.locator('option')).toHaveText(['told', 'new step']);
  await expect(group(page, 'progress')).toBeVisible();
  // A new step from first step stands in the loop and begins it.
  await first.selectOption('new step');
  await search(page).fill('notice');
  await search(page).press('Enter');
  await expect.poll(() => code(page)).toContain('first: tell');
  await expect(card(page, 'tell')).toBeVisible();
  // To read alone, where nothing is written, stop is said too.
  await page.route('**/api/portal/automations/zaentrum.nightly-retry/versions/*', outlasting((route) => route.fulfill({ json: { number: 1, code: FRAMES } })));
  await open(page, 'zaentrum.nightly-retry');
  await view(page, 'list');
  await row(page, 'every').click();
  await expect(form(page).locator('dl.flow-form__facts').filter({ hasText: 'after a failure' })).toContainText('stop');
});

test('R.C48 the form of a side by side: a line a branch, added, named and taken out', async ({ page }) => {
  await holds(page, FRAMES);
  await open(page);
  await head(page, 'both').click();
  const names = form(page).getByRole('textbox', { name: 'name', exact: true });
  await expect(names).toHaveCount(2);
  await expect(select(page, 'first step').nth(1)).toHaveValue('');
  await button(page, 'branches: new').click();
  await expect(names).toHaveCount(3);
  await expect(names.nth(2)).toHaveValue('branch');
  await names.nth(1).fill('second');
  await names.nth(1).press('Enter');
  await expect.poll(() => code(page)).toContain('name: second');
  await names.nth(1).fill('left');
  await names.nth(1).press('Enter');
  await expect(form(page)).toContainText('name: taken');
  await names.nth(1).fill('second');
  await names.nth(1).press('Enter');
  // Fewer than two is a problem, said; no button is off. What takes a branch
  // out leaves the focus among the branches.
  await button(page, 'branch: remove').press('Enter');
  await expect(names).toHaveCount(2);
  await expect(group(page, 'branches').locator(':focus')).toHaveCount(1);
  await button(page, 'second: remove').press('Enter');
  await expect(group(page, 'branches').locator(':focus')).toHaveCount(1);
  await expect(names).toHaveCount(1);
  await expect(group(page, 'branches').locator('.flow-form__problem').last()).toBeVisible();
  await expect(button(page, 'left: remove')).toBeEnabled();
  await expect(button(page, 'branches: new')).toBeEnabled();
});

// A side by side whose first branch has two steps.
const TWO = `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: both

steps:
  - id: both
    kind: parallel
    branches:
      - name: left
        first: one
        steps:
          - id: one
            kind: wait
            for: 1m
          - id: two
            kind: wait
            for: 1m
      - name: right
        first: three
        steps:
          - id: three
            kind: wait
            for: 1m
`;

test('R.C48 a branch’s first step is set in that branch, one of its own or a new one', async ({ page }) => {
  await holds(page, TWO);
  await open(page);
  await head(page, 'both').click();
  const firsts = select(page, 'first step');
  await firsts.nth(0).selectOption('two');
  await expect.poll(() => code(page)).toContain('first: two');
  expect(await code(page)).toContain('first: three');
  await firsts.nth(1).selectOption('new step');
  await search(page).fill('notice');
  await search(page).press('Enter');
  // It begins the second branch and leads on to what began it.
  await expect.poll(() => code(page)).toMatch(/name: right\n\s+first: tell\n/);
  await expect.poll(() => code(page)).toMatch(/- id: tell\n\s+kind: tell\n(.*\n)*?\s+next: three\n/);
  expect(await code(page)).toContain('first: two');
});

test('R.C48 a frame taken out takes all in it without a question, and one step back brings it', async ({ page }) => {
  await holds(page, FRAMES);
  await open(page);
  await expect(cards(page)).toHaveCount(6);
  // Counted while still hidden, and a hidden card takes no focus.
  await expect(card(page, 'both')).toBeVisible();
  await card(page, 'both').focus();
  await page.keyboard.press('Delete');
  await expect(cards(page)).toHaveCount(4);
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await button(page, 'undo').click();
  await expect(cards(page)).toHaveCount(6);
  await expect.poll(async () => meaning(await code(page))).toEqual(meaning(FRAMES));
});

test('R.C48 the list: a frame and a branch say with which step they begin, and the keys hold inside', async ({ page }) => {
  await holds(page, FRAMES);
  await open(page);
  await view(page, 'list');
  await expect(row(page, 'every').locator('.flow-list__exit').first()).toHaveText(/first step\s*3 told/);
  const branches = main(page).locator('.flow-list__branch');
  await expect(branches.nth(0).locator('> .flow-list__exit')).toHaveText(/first step\s*5 one/);
  await expect(branches.nth(1).locator('> .flow-list__exit')).toHaveText(/first step\s*—/);
  await row(page, 'told').press('a');
  await expect(search(page)).toBeFocused();
  await search(page).fill('wait');
  await search(page).press('Enter');
  await expect.poll(() => code(page)).toMatch(/next: wait\n(.*\n)*      - id: wait/);
  await row(page, 'one').press('Delete');
  await expect(row(page, 'one')).toHaveCount(0);
  await expect(branches.nth(0).locator('> .flow-list__exit')).toHaveText(/first step\s*—/);
});

// 200 steps, ten in each of twenty loops.
function large(): string {
  const steps: string[] = [];
  for (let f = 0; f < 20; f++) {
    steps.push(`  - id: every-${f}\n    kind: each\n    in: "{by-hand.items}"\n    first: s-${f}-0\n${f < 19 ? `    next: every-${f + 1}\n` : ''}    steps:`);
    for (let i = 0; i < 9; i++) steps.push(`      - id: s-${f}-${i}\n        kind: wait\n        for: 1m\n${i < 8 ? `        next: s-${f}-${i + 1}\n` : ''}`.trimEnd());
  }
  return `flow: 1\ntitle: large\n\nstarts:\n  - id: by-hand\n    kind: hand\n    takes:\n      - name: items\n        label: items\n        type: text\n    next: every-0\n\nsteps:\n${steps.join('\n')}\n`;
}

// The times are said, not held: they are the machine's.
test('R.C48 200 steps in frames open', async ({ page }) => {
  await holds(page, large());
  await open(page);
  await expect(cards(page)).toHaveCount(201);
  await view(page, 'list');
  const began = Date.now();
  await view(page, 'drawing');
  await expect(cards(page)).toHaveCount(201);
  const again = Date.now() - began;
  const from = Date.now();
  await page.reload();
  await expect(cards(page)).toHaveCount(201);
  console.log(`200 steps in frames: opened ${Date.now() - from} ms, the drawing again ${again} ms`);
});

const overflow = (page: Page) =>
  page.evaluate(() => {
    const wide = document.documentElement.clientWidth;
    const out = [...document.querySelectorAll<HTMLElement>('.automations, .automations *')]
      .filter((el) => {
        const box = el.getBoundingClientRect();
        if (box.width <= 1 || el.closest('.flow--fill .flow__title') || el.parentElement?.closest('.flow__drawing')) return false;
        const clips = getComputedStyle(el).overflowX;
        return box.right > wide + 0.5 || box.left < -0.5 || (el.scrollWidth > el.clientWidth + 1 && el.clientWidth > 0 && clips === 'hidden');
      })
      .map((el) => `${el.tagName}.${el.getAttribute('class')} ${el.textContent?.slice(0, 20)}`);
    if (document.documentElement.scrollWidth > wide) out.push('the page scrolls sideways');
    return out;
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

for (const width of [768, 1024, 1280, 1920]) {
  test(`R.C48 at ${width} px and 200% text, motion reduced: the forms of the frames cut nothing off, and the check finds nothing`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await holds(page, FRAMES);
    await open(page);
    await page.addStyleTag({ content: 'html { font-size: 200% }' });
    await view(page, 'list');
    for (const id of ['every', 'both']) {
      await row(page, id).press('Enter');
      await expect(form(page)).toBeVisible();
      await expect.poll(() => overflow(page)).toEqual([]);
      expect(await violations(page)).toEqual([]);
      await page.keyboard.press('Escape');
    }
    await view(page, 'drawing');
    await expect(card(page, 'every')).toBeVisible();
    await expect.poll(() => overflow(page)).toEqual([]);
    expect(await violations(page)).toEqual([]);
  });
}

for (const width of [390, 320]) {
  test(`R.C48 at ${width} px and 200% text the list of a flow with frames is read, nothing wider than the window`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await holds(page, FRAMES);
    await open(page);
    await page.addStyleTag({ content: 'html { font-size: 200% }' });
    await expect(main(page).locator('div.flow-list__row')).toHaveCount(6);
    await expect(main(page).locator('.flow-list__branch > .flow-list__exit')).toHaveCount(2);
    await expect.poll(() => overflow(page)).toEqual([]);
    expect(await violations(page)).toEqual([]);
  });
}
