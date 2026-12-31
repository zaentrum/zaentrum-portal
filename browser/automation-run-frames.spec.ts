// R.C52: a run's page with loops and branches, in a real browser. The answers
// are the server's own (mock-automations.mjs, ?automations=frames); what no file
// holds is made on its way to the page, and says so where it is done.
import { createRequire } from 'node:module';
import { expect, outlasting, test, type Page, type Route } from './test';

test.use({ timezoneId: 'UTC' });

const id = (n: number) => String(n).padStart(32, '0');
const GOING = 1;
const STOPPED = 2;
const WENT_ON = 3;
const NESTED = 4;
const SIDE = 5;
const WAITING = 6;
const MANY = 7;
const openRun = (page: Page, n: number) => page.goto(`/?view=shell&at=${encodeURIComponent(`/automations/own.loops/runs/${id(n)}`)}&automations=frames&automations-on=1`);

const main = (page: Page) => page.getByRole('main');
const tab = (page: Page, name: string) => main(page).getByRole('tab', { name, exact: true });
const canvas = (page: Page) => main(page).locator('.nc-canvas');
const card = (page: Page, step: string) => canvas(page).locator(`[data-nc-card="${step}"]`);
const mark = (page: Page, step: string) => card(page, step).locator('.nc-canvas__mark');
const wire = (page: Page, of: string) => canvas(page).locator(`[data-nc-connection="${of}"]`);
const step = (page: Page) => main(page).locator('section.automations__card').filter({ has: page.locator('#automations-step') });
const view = (page: Page) => canvas(page).locator('.react-flow__viewport').getAttribute('style');
const field = (page: Page, loop: string) => card(page, loop).getByRole('spinbutton');
// The buttons are for a pointer: a screen reader is not given them.
const back = (page: Page, loop: string) => card(page, loop).locator('.item-field__step').first();
const on = (page: Page, loop: string) => card(page, loop).locator('.item-field__step').last();

function reads(page: Page) {
  const all: string[] = [];
  page.on('request', (req) => {
    const url = new URL(req.url());
    if (url.pathname.startsWith('/api/portal/automation-runs/') && req.method() === 'GET') all.push(url.search);
  });
  return all;
}
const chose = (all: string[]) => all.filter((q) => q.includes('item='));

const served = (page: Page, make: (body: any, at: URL) => void) =>
  page.route(
    '**/api/portal/automation-runs/**',
    outlasting(async (route: Route) => {
      const at = new URL(route.request().url());
      const response = await route.fetch();
      const body = await response.json();
      make(body, at);
      await route.fulfill({ response, json: body });
    }),
  );

// The answers for chosen items, each held until it is let through.
async function held(page: Page) {
  const gates = new Map<string, (status?: number) => Promise<void>>();
  await page.route(
    (url) => url.searchParams.has('item'),
    outlasting(async (route) => {
      const asked = new URL(route.request().url()).searchParams.getAll('item').join(' ');
      const status = await new Promise<number | undefined>((go) =>
        gates.set(asked, async (s) => {
          const done = page.waitForResponse((r) => r.request() === route.request());
          go(s);
          await done;
          // The page takes the answer a moment after it has come.
          await page.waitForTimeout(200);
        }),
      );
      if (status) await route.fulfill({ status, body: 'bad gateway' });
      else await route.fallback();
    }),
  );
  return {
    has: (asked: string) => expect.poll(() => gates.has(asked)).toBe(true),
    let: async (asked: string, status?: number) => {
      await expect.poll(() => gates.has(asked)).toBe(true);
      const go = gates.get(asked)!;
      gates.delete(asked);
      await go(status);
    },
  };
}

test('R.C52 a loop that goes on: the counts at its head, the item the server shows, back and on', async ({ page }) => {
  const all = reads(page);
  await openRun(page, GOING);
  await expect(mark(page, 's1')).toHaveText('1 done');
  await expect(card(page, 's1')).toHaveAttribute('aria-label', /, running, 1 done/);
  await expect(field(page, 's1')).toHaveValue('item 4 of 7');
  await expect(field(page, 's1')).toHaveAttribute('aria-valuetext', 'item 4 of 7');
  await expect(field(page, 's1')).toHaveAttribute('aria-valuenow', '4');
  await expect(field(page, 's1')).toHaveAttribute('aria-valuemin', '1');
  await expect(field(page, 's1')).toHaveAttribute('aria-valuemax', '7');
  await expect(field(page, 's1')).toHaveAccessibleName('s1');
  // One field for a screen reader, and no button beside it.
  await expect(card(page, 's1').getByRole('button')).toHaveCount(0);
  await expect(card(page, 'x')).toHaveAttribute('aria-label', /, running/);
  expect(chose(all)).toEqual([]);

  await on(page, 's1').click();
  await expect(field(page, 's1')).toHaveValue('item 5 of 7');
  // An item that hasn't begun: all in it not reached.
  await expect(card(page, 'x')).toHaveAttribute('aria-label', /, not reached/);
  await expect(mark(page, 's1')).toHaveText('1 done');
  expect(chose(all)).toContain('?limit=1&offset=0&drawing=marks&item=s1%3A5');
  await back(page, 's1').click();
  await back(page, 's1').click();
  await expect(field(page, 's1')).toHaveValue('item 3 of 7');
  await expect(card(page, 'x')).toHaveAttribute('aria-label', /, running/);
});

test('R.C52 the number typed: Enter takes it, past an end takes the end, Escape doesn’t; the arrows, Home and End', async ({ page }) => {
  await openRun(page, GOING);
  const its = field(page, 's1');
  await expect(its).toHaveValue('item 4 of 7');
  await its.focus();
  await page.keyboard.type('2');
  await expect(its).toHaveValue('2');
  await page.keyboard.press('Enter');
  await expect(its).toHaveValue('item 2 of 7');
  await expect(its).toBeFocused();
  // Still selected whole: the next number takes its place.
  await page.keyboard.type('99');
  await page.keyboard.press('Enter');
  await expect(its).toHaveValue('item 7 of 7');
  await expect(on(page, 's1')).toBeDisabled();
  await expect(back(page, 's1')).toBeEnabled();
  await page.keyboard.type('0');
  await page.keyboard.press('Enter');
  await expect(its).toHaveValue('item 1 of 7');
  await expect(back(page, 's1')).toBeDisabled();
  await page.keyboard.type('5');
  await page.keyboard.press('Escape');
  await expect(its).toHaveValue('item 1 of 7');
  await page.keyboard.press('ArrowUp');
  await expect(its).toHaveValue('item 2 of 7');
  await page.keyboard.press('End');
  await expect(its).toHaveValue('item 7 of 7');
  await page.keyboard.press('ArrowDown');
  await expect(its).toHaveValue('item 6 of 7');
  await page.keyboard.press('Home');
  await expect(its).toHaveValue('item 1 of 7');
});

test('R.C52 leaving the field takes what was typed', async ({ page }) => {
  await openRun(page, GOING);
  await expect(field(page, 's1')).toHaveValue('item 4 of 7');
  await field(page, 's1').focus();
  await page.keyboard.type('2');
  await page.keyboard.press('Tab');
  await expect(field(page, 's1')).not.toBeFocused();
  await expect(field(page, 's1')).toHaveValue('item 2 of 7');
});

test('R.C52 back and on leave the focus in the field, and let go what was typed and not taken', async ({ page }) => {
  const all = reads(page);
  await openRun(page, GOING);
  const its = field(page, 's1');
  await expect(its).toHaveValue('item 4 of 7');
  await its.focus();
  await on(page, 's1').click();
  await expect(its).toHaveValue('item 5 of 7');
  await expect(its).toBeFocused();
  await page.keyboard.type('2');
  await back(page, 's1').click();
  await expect(its).toHaveValue('item 4 of 7');
  await expect(its).toBeFocused();
  // The arrows are back and on by keys.
  await page.keyboard.type('2');
  await page.keyboard.press('ArrowUp');
  await expect(its).toHaveValue('item 5 of 7');
  // One that is off at an end lets go too.
  await page.keyboard.press('End');
  await expect(its).toHaveValue('item 7 of 7');
  await page.keyboard.type('3');
  const off = (await on(page, 's1').boundingBox())!;
  await page.mouse.click(off.x + off.width / 2, off.y + off.height / 2);
  await expect(its).toHaveValue('item 7 of 7');
  await expect(its).toBeFocused();
  // Leaving takes nothing of what was let go.
  await page.keyboard.press('Tab');
  await page.waitForTimeout(300);
  await expect(its).toHaveValue('item 7 of 7');
  expect(chose(all).filter((q) => /s1%3A[23]$/.test(q))).toEqual([]);
});

// A number being typed is shorter than the item it takes the place of.
for (const [where, width] of [['drawing', 1280], ['list', 390]] as const) {
  test(`R.C52 back and on stand still while a number is typed, and a press on one is one, in the ${where}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const all = reads(page);
    await openRun(page, GOING);
    const its = where === 'drawing' ? field(page, 's1') : listField(page, 's1');
    const beside = (at: 'first' | 'last') => (where === 'drawing' ? (at === 'first' ? back : on)(page, 's1') : listStep(page, 's1', at));
    // As they stand once the frames after a change are drawn.
    const stand = async () => {
      await page.evaluate(() => new Promise((done) => requestAnimationFrame(() => requestAnimationFrame(() => requestAnimationFrame(done)))));
      return { field: await its.boundingBox(), back: await beside('first').boundingBox(), on: await beside('last').boundingBox() };
    };
    await expect(its).toHaveValue('item 4 of 7');
    await its.focus();
    await page.keyboard.press('End');
    await expect(its).toHaveValue('item 7 of 7');
    const before = await stand();
    await page.keyboard.type('3');
    expect(await stand()).toEqual(before);
    // Where on was seen, off at this end: it lets go what was typed.
    await page.mouse.click(before.on!.x + before.on!.width / 2, before.on!.y + before.on!.height / 2);
    await expect(its).toHaveValue('item 7 of 7');
    await expect(its).toBeFocused();
    await page.keyboard.type('3');
    await page.mouse.click(before.back!.x + before.back!.width / 2, before.back!.y + before.back!.height / 2);
    await expect(its).toHaveValue('item 6 of 7');
    await expect(its).toBeFocused();
    expect(chose(all).filter((q) => q.includes('s1%3A3'))).toEqual([]);
  });
}

// NESTED as it goes on: each timed read brings the marks as they stand now, at
// the end without the inner loop's item, then without any loop's.
for (const [where, width] of [['drawing', 1280], ['list', 390]] as const) {
  test(`R.C52 a field that a timed read takes away hands its focus on, in the ${where}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
    let now: 'both' | 'outer' | 'none' = 'both';
    await served(page, (body) => {
      body.state = 'running';
      if (now === 'both' || !body.marks) return;
      const outer = body.marks.find((m: any) => m.step === 's1');
      if (outer) outer.shown = 1;
      body.marks = body.marks.filter((m: any) => m.step === 's0' || (now === 'outer' && m.step === 's1'));
    });
    await openRun(page, NESTED);
    const its = (loop: string) => (where === 'drawing' ? field(page, loop) : listField(page, loop));
    await expect(its('i')).toHaveValue('item 2 of 2');
    await its('i').focus();
    now = 'outer';
    await page.clock.fastForward(5_000);
    await expect(its('i')).toHaveCount(0);
    await expect(its('s1')).toBeFocused();
    now = 'none';
    await page.clock.fastForward(5_000);
    await expect(its('s1')).toHaveCount(0);
    await expect(where === 'drawing' ? card(page, 's1') : listRow(page, 's1')).toBeFocused();
  });
}

// The contrast of the darkest and the lightest dot of a picture.
const contrast = (page: Page, png: Buffer) =>
  page.evaluate(async (data) => {
    const image = new Image();
    image.src = `data:image/png;base64,${data}`;
    await image.decode();
    const sheet = document.createElement('canvas');
    sheet.width = image.width;
    sheet.height = image.height;
    const g = sheet.getContext('2d')!;
    g.drawImage(image, 0, 0);
    const dots = g.getImageData(0, 0, sheet.width, sheet.height).data;
    const linear = (v: number) => (v / 255 <= 0.04045 ? v / 255 / 12.92 : ((v / 255 + 0.055) / 1.055) ** 2.4);
    let low = 1;
    let high = 0;
    for (let i = 0; i < dots.length; i += 4) {
      const light = 0.2126 * linear(dots[i]) + 0.7152 * linear(dots[i + 1]) + 0.0722 * linear(dots[i + 2]);
      low = Math.min(low, light);
      high = Math.max(high, light);
    }
    return (high + 0.05) / (low + 0.05);
  }, png.toString('base64'));

test('R.C52 back and on show in forced colors', async ({ page }) => {
  await page.emulateMedia({ forcedColors: 'active' });
  await openRun(page, GOING);
  await expect(field(page, 's1')).toHaveValue('item 4 of 7');
  await page.waitForTimeout(600);
  for (const button of [back(page, 's1'), on(page, 's1')]) expect(await contrast(page, await button.screenshot())).toBeGreaterThan(4.5);
});

test('R.C52 back and on point the way the text runs', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openRun(page, STOPPED);
  await expect(listField(page, 's1')).toHaveValue('item 2 of 4');
  const turned = async () => Promise.all((['first', 'last'] as const).map((which) => listStep(page, 's1', which).locator('svg').evaluate((el) => getComputedStyle(el).transform)));
  expect(await turned()).toEqual(['none', 'none']);
  await page.evaluate(() => (document.documentElement.dir = 'rtl'));
  await expect.poll(turned).toEqual(['matrix(-1, 0, 0, 1, 0, 0)', 'matrix(-1, 0, 0, 1, 0, 0)']);
});

test('R.C52 the field’s keys and presses stay in it: no card moves, none is chosen, the view stays', async ({ page }) => {
  await openRun(page, STOPPED);
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('x');
  await expect(card(page, 'x')).toBeVisible();
  await page.waitForTimeout(600);
  const at = async () => [await view(page), await card(page, 's1').getAttribute('style'), await card(page, 'x').getAttribute('style')];
  const before = await at();
  await field(page, 's1').click();
  await expect(field(page, 's1')).toBeFocused();
  for (const key of ['ArrowLeft', 'ArrowRight', 'Shift+ArrowDown', 'Delete', 'Backspace', 'a', 'Enter', 'Space', 'Escape']) await page.keyboard.press(key);
  await on(page, 's1').click();
  await back(page, 's1').click();
  await field(page, 's1').dblclick();
  await page.waitForTimeout(400);
  expect(await at()).toEqual(before);
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('x');
  await expect(card(page, 's1')).not.toHaveAttribute('aria-label', /selected/);
  await expect(canvas(page).locator('[data-nc-card]')).toHaveCount(4);
});

test('R.C52 quick presses, the answers in another order: the last one counts, and nothing changes before its answer', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
  const gates = await held(page);
  await openRun(page, GOING);
  await expect(field(page, 's1')).toHaveValue('item 4 of 7');
  await back(page, 's1').click();
  await back(page, 's1').click();
  await back(page, 's1').click();
  await gates.has('s1:1');
  // The number and the marks wait for the answer.
  await expect(field(page, 's1')).toHaveValue('item 4 of 7');
  await expect(card(page, 'x')).toHaveAttribute('aria-label', /, running/);
  await gates.let('s1:2');
  await expect(field(page, 's1')).toHaveValue('item 4 of 7');
  await gates.let('s1:1');
  await expect(field(page, 's1')).toHaveValue('item 1 of 7');
  await expect(card(page, 'x')).toHaveAttribute('aria-label', /, done/);
  // The oldest comes last, and is dropped.
  await gates.let('s1:3');
  await expect(field(page, 's1')).toHaveValue('item 1 of 7');
  await expect(card(page, 'x')).toHaveAttribute('aria-label', /, done/);
});

test('R.C52 the run’s own read, under way at a press, brings no marks of the item before', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
  let release: (() => void) | undefined;
  let hold = false;
  await page.route(
    (url) => url.searchParams.get('limit') === '50',
    outlasting(async (route) => {
      if (hold) {
        hold = false;
        await new Promise<void>((go) => (release = go));
      }
      await route.fallback();
    }),
  );
  await openRun(page, GOING);
  await expect(field(page, 's1')).toHaveValue('item 4 of 7');
  hold = true;
  await page.clock.fastForward(5_000);
  await expect.poll(() => !!release).toBe(true);
  await back(page, 's1').click();
  // The press doesn't wait for the read under way.
  await expect(field(page, 's1')).toHaveValue('item 3 of 7');
  const done = page.waitForResponse((r) => r.url().includes('limit=50'));
  // Any read after this one is held back, and the field is looked at once: asked
  // until it were right, the next timed read would put it right.
  const answers = release!;
  hold = true;
  answers();
  await done;
  await page.waitForTimeout(300);
  expect(await field(page, 's1').inputValue()).toBe('item 3 of 7');
  // The next read asks for the item chosen.
  const next = page.waitForRequest((r) => r.url().includes('limit=50'));
  await page.clock.fastForward(5_000);
  expect((await next).url()).toContain('drawing=marks&item=s1%3A3');
});

test('R.C52 a read that fails says so, and the old item stays', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
  const all = reads(page);
  const gates = await held(page);
  await openRun(page, GOING);
  await expect(field(page, 's1')).toHaveValue('item 4 of 7');
  await on(page, 's1').click();
  await gates.let('s1:5', 502);
  await expect(main(page).locator('.nc-strip')).toBeVisible();
  await expect(field(page, 's1')).toHaveValue('item 4 of 7');
  await expect(card(page, 'x')).toHaveAttribute('aria-label', /, running/);
  // The run is read as before, without the item that couldn't be read.
  const before = all.length;
  await page.clock.fastForward(5_000);
  await expect.poll(() => all.length).toBeGreaterThan(before);
  expect(all.slice(before).filter((q) => q.includes('item='))).toEqual([]);
  await expect(main(page).locator('.nc-strip')).toHaveCount(0);
  await on(page, 's1').click();
  await gates.let('s1:5');
  await expect(field(page, 's1')).toHaveValue('item 5 of 7');
});

test('R.C52 the server’s item moves while the run goes on; a chosen one stays, also as the run ends', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
  let now = 4;
  let over = false;
  await served(page, (body, at) => {
    const loop = body.marks?.find((m: any) => m.step === 's1');
    if (loop && !at.searchParams.has('item')) loop.shown = now;
    if (!over) return;
    body.state = 'done';
    body.ended = '2026-03-01T09:00:20Z';
    if (loop) Object.assign(loop, { state: 'done', ended: body.ended, done: 7, left: 0, running: 0, exits: ['next'] });
  });
  const all = reads(page);
  await openRun(page, GOING);
  await expect(field(page, 's1')).toHaveValue('item 4 of 7');
  now = 5;
  await page.clock.fastForward(5_000);
  await expect(field(page, 's1')).toHaveValue('item 5 of 7');

  await field(page, 's1').focus();
  await page.keyboard.type('3');
  await page.keyboard.press('Enter');
  await expect(field(page, 's1')).toHaveValue('item 3 of 7');
  await page.getByRole('main').getByRole('button', { name: 'zoom in' }).click();
  await field(page, 's1').focus();
  await page.waitForTimeout(600);
  const at = await view(page);
  now = 6;
  over = true;
  await page.clock.fastForward(5_000);
  await expect(mark(page, 's1')).toHaveText('7 done');
  await expect(field(page, 's1')).toHaveValue('item 3 of 7');
  // Nothing but the marks and the counts changed.
  await expect(field(page, 's1')).toBeFocused();
  expect(await view(page)).toBe(at);
  expect(all.at(-1)).toContain('item=s1%3A3');
});

test('R.C52 a loop that stopped: opened on the step that failed, in the item that failed; the step below is of the item shown', async ({ page }) => {
  const all = reads(page);
  await openRun(page, STOPPED);
  await expect(mark(page, 's1')).toHaveText('1 done · 1 failed');
  await expect(card(page, 's1').locator('.nc-canvas__frame')).toHaveClass(/is-failed/);
  await expect(field(page, 's1')).toHaveValue('item 2 of 4');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('x');
  await expect(step(page)).toContainText('refused');
  await expect(wire(page, 's0:next')).toHaveClass(/is-taken/);
  expect(all.filter((q) => q.includes('step='))).toContain('?step=s1%3A1%5B2%5D%2Fx%3A1');

  await back(page, 's1').click();
  await expect(field(page, 's1')).toHaveValue('item 1 of 4');
  // The same step stays chosen, read of the item shown.
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('x');
  await expect(step(page).locator('.automations__cardhead .nc-status')).toHaveText(/done/);
  await expect.poll(() => all.filter((q) => q.includes('step='))).toContain('?step=s1%3A1%5B1%5D%2Fx%3A1');

  await field(page, 's1').focus();
  await page.keyboard.press('End');
  await expect(field(page, 's1')).toHaveValue('item 4 of 4');
  // Where that item didn't come to it, its title stands there and nothing else.
  await expect(step(page)).toHaveText('x');
});

test('R.C52 a loop that went on past a failure, and one that waits', async ({ page }) => {
  await openRun(page, WENT_ON);
  await expect(mark(page, 's1')).toHaveText('3 done · 1 failed');
  await expect(field(page, 's1')).toHaveValue('item 2 of 4');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('x');

  await openRun(page, WAITING);
  await expect(mark(page, 's1')).toHaveText('0 done');
  await expect(card(page, 's1')).toHaveAttribute('aria-label', /, waiting, 0 done/);
  await expect(field(page, 's1')).toHaveValue('item 2 of 3');
  await expect(mark(page, 'w')).toHaveText('waiting 09:05');
  await back(page, 's1').click();
  await expect(field(page, 's1')).toHaveValue('item 1 of 3');
  await expect(wire(page, 'x:next')).toHaveClass(/is-taken/);
});

test('R.C52 a loop in a loop: a field each, and the inner choice goes as the outer item changes', async ({ page }) => {
  const all = reads(page);
  await openRun(page, NESTED);
  await expect(field(page, 's1')).toHaveValue('item 2 of 2');
  await expect(field(page, 'i')).toHaveValue('item 2 of 2');
  await back(page, 'i').click();
  await expect(field(page, 'i')).toHaveValue('item 1 of 2');
  expect(chose(all).at(-1)).toBe('?limit=1&offset=0&drawing=marks&item=i%3A1');
  await back(page, 's1').click();
  await expect(field(page, 's1')).toHaveValue('item 1 of 2');
  await expect(field(page, 'i')).toHaveValue('item 2 of 2');
  expect(chose(all).at(-1)).toBe('?limit=1&offset=0&drawing=marks&item=s1%3A1');
});

test('R.C52 side by side: the time at its head, each branch named, no field; the branch that failed is chosen', async ({ page }) => {
  await openRun(page, SIDE);
  await expect(mark(page, 's0')).toHaveText('2 s');
  await expect(card(page, 's0').locator('.nc-canvas__caption')).toHaveText(['left', 'right']);
  await expect(canvas(page).getByRole('spinbutton')).toHaveCount(0);
  await expect(card(page, 'l')).toHaveAttribute('aria-label', /, done/);
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('r');
});

test('R.C52 the view steps: under a step’s name its item, its loops by their titles, a branch by its name', async ({ page }) => {
  const names = () => main(page).locator('.automations__steps tbody tr[data-key] th');
  await openRun(page, NESTED);
  await tab(page, 'steps').click();
  await expect(names()).toHaveCount(10);
  // Newest first: y of the second item, then the inner loop's.
  await expect(names().nth(0)).toHaveText(/^catalog hold\s*item 2 of 2$/);
  await expect(names().nth(1).locator('.automations__label')).toHaveText(['s1 item 2 of 2', 'i item 2 of 2']);
  await expect(names().nth(9)).toHaveText('catalog find');
  await openRun(page, SIDE);
  await tab(page, 'steps').click();
  await expect(names().nth(0)).toHaveText(/^catalog hold\s*right$/);
  await expect(names().nth(1)).toHaveText(/^catalog hold\s*left$/);
});

// A frame's head, its field and the first card under it, as they stand on the
// page.
const places = (page: Page, loop: string, first: string) =>
  card(page, loop).evaluate((el, of) => {
    const box = (e: Element | null) => e!.getBoundingClientRect();
    const own = box(el);
    const input = box(el.querySelector('.item-field'));
    const title = box(el.querySelector('.nc-canvas-text__title'));
    const shown = (selector: string) => getComputedStyle(el.querySelector(selector)!).visibility === 'visible';
    const button = el.querySelector<HTMLElement>('.item-field__step')!;
    return {
      inside: input.left >= own.left - 1 && input.right <= own.right + 1,
      below: input.top >= title.bottom - 1,
      clear: input.bottom <= box(document.querySelector(`[data-nc-card="${of}"]`)).top + 1,
      list: !!el.querySelector('.nc-canvas-text__detail') && shown('.nc-canvas-text__detail'),
      kind: shown('.nc-canvas-text__name'),
      title: el.querySelector('.nc-canvas-text__title bdi')!.getAttribute('title'),
      button: [button.offsetWidth, button.offsetHeight],
    };
  }, first);

test('R.C52 a frame with one card: the list goes, the kind’s word, and the field stands in a row of its own', async ({ page }) => {
  await openRun(page, STOPPED);
  await expect(field(page, 's1')).toHaveValue('item 2 of 4');
  // With the counts beside them, the kind's word has no room either: the icon
  // stays, and the title.
  await expect.poll(() => places(page, 's1', 'x')).toEqual({ inside: true, below: true, clear: true, list: false, kind: false, title: 's1', button: [24, 24] });
  await expect(card(page, 's1').locator('.nc-canvas-text__icon svg')).toBeVisible();
  await expect(card(page, 's1').locator('.nc-canvas-text__title')).toBeVisible();
});

test('R.C52 a long title in a narrow head is cut and stands whole under the pointer; a wide head holds all in one row', async ({ page }) => {
  const title = 'a title of a loop that is long';
  let wide = false;
  await served(page, (body) => {
    const loop = body.definition?.steps[1];
    if (!loop) return;
    loop.title = title;
    if (!wide) return;
    loop.title = 'short';
    loop.steps = ['x', 'b', 'c'].map((of, i, all) => ({ id: of, kind: 'tell', ...(all[i + 1] ? { next: all[i + 1] } : null) }));
  });
  await openRun(page, STOPPED);
  await expect.poll(() => places(page, 's1', 'x')).toMatchObject({ inside: true, below: true, clear: true, list: false, kind: false, title });
  const cut = await card(page, 's1').locator('.nc-canvas-text__title').evaluate((el) => [el.scrollWidth > el.clientWidth, getComputedStyle(el).textOverflow]);
  expect(cut).toEqual([true, 'ellipsis']);
  wide = true;
  await openRun(page, STOPPED);
  await expect.poll(() => places(page, 's1', 'x')).toMatchObject({ inside: true, below: false, list: true, kind: true });
});

// The flow's list, a row of it and what stands under one.
const list = (page: Page) => main(page).locator('.flow-list');
const listRow = (page: Page, of: string) => list(page).locator(`[data-flow-id="${of}"]`);
const listField = (page: Page, loop: string) => list(page).getByRole('spinbutton', { name: loop, exact: true });
const listStep = (page: Page, loop: string, at: 'first' | 'last') => listRow(page, loop).locator('xpath=..').locator(':scope > .flow-list__items .item-field__step')[at]();

test('R.C52 on a phone: the counts at the loop’s row, the field under it, the marks of the item shown', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openRun(page, STOPPED);
  await expect(canvas(page)).toHaveCount(0);
  await expect(listRow(page, 's1').locator('.flow-list__seen')).toHaveText(/^failed:?\s*1 done · 1 failed$/);
  await expect(listField(page, 's1')).toHaveValue('item 2 of 4');
  await expect(listRow(page, 'x').locator('.flow-list__seen')).toContainText('failed');
  await expect(list(page).getByRole('region', { name: 'x', exact: true })).toContainText('refused');
  for (const which of ['first', 'last'] as const) {
    const box = (await listStep(page, 's1', which).boundingBox())!;
    expect(Math.min(box.width, box.height)).toBeGreaterThanOrEqual(44);
  }
  // The field stands under the row, not on it.
  const row = (await listRow(page, 's1').boundingBox())!;
  expect((await listField(page, 's1').boundingBox())!.y).toBeGreaterThanOrEqual(row.y + row.height - 1);

  await listStep(page, 's1', 'first').click();
  await expect(listField(page, 's1')).toHaveValue('item 1 of 4');
  await expect(listRow(page, 'x').locator('.flow-list__seen')).toContainText('done');
  await expect(list(page).getByRole('region', { name: 'x', exact: true })).toBeVisible();
  await listStep(page, 's1', 'last').click();
  await listStep(page, 's1', 'last').click();
  await listStep(page, 's1', 'last').click();
  await expect(listField(page, 's1')).toHaveValue('item 4 of 4');
  await expect(listRow(page, 'x').locator('.flow-list__seen')).toHaveText('not reached');
  await expect(list(page).getByRole('region', { name: 'x', exact: true })).toHaveCount(0);
  // The frame's row opens what the loop was given and answered.
  await listRow(page, 's1').click();
  await expect(list(page).getByRole('region', { name: 's1', exact: true })).toContainText('in: ');
});

const axe = createRequire(import.meta.url).resolve('axe-core/axe.min.js');
async function checked(page: Page) {
  await page.addScriptTag({ path: axe });
  return page.evaluate(async () => {
    type Run = (of: unknown) => Promise<{ violations: { id: string; nodes: { html: string }[] }[] }>;
    const { run } = (window as unknown as { axe: { run: Run } }).axe;
    // The shell's own user menu is the design system's, and is checked there.
    const of = await run({ exclude: ['.nc-usermenu__trigger'] });
    return of.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html.slice(0, 120)).join(' | ')}`);
  });
}
const beside = (page: Page) =>
  main(page).evaluate((el) =>
    Array.from(el.querySelectorAll('*'))
      .filter((e) => {
        if (e.closest('.nc-canvas')) return false;
        const box = e.getBoundingClientRect();
        return box.width > 1 && (box.left < -1 || box.right > document.documentElement.clientWidth + 1);
      })
      .map((e) => `${e.tagName}.${String(e.getAttribute('class'))} ${Math.round(e.getBoundingClientRect().right)}`),
  );

for (const [width, rtl] of [[320, false], [390, true]] as const) {
  test(`R.C52 a loop in the list at ${width} pixels, text 200 %${rtl ? ', right to left' : ''}: nothing beside the page, the accessibility check finds nothing`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await openRun(page, NESTED);
    if (rtl) await page.evaluate(() => (document.documentElement.dir = 'rtl'));
    await page.addStyleTag({ content: 'html { font-size: 200% }' });
    await expect(listField(page, 'i')).toHaveValue('item 2 of 2');
    expect(await beside(page)).toEqual([]);
    expect(await checked(page)).toEqual([]);
  });
}

for (const [width, size] of [[768, '100%'], [1024, '100%'], [1280, '100%'], [1920, '100%'], [768, '200%'], [1280, '200%']] as const) {
  test(`R.C52 loops at ${width} pixels, text ${size}, motion reduced: the fields in their frames, the accessibility check finds nothing`, async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.setViewportSize({ width, height: 900 });
    await openRun(page, NESTED);
    await page.addStyleTag({ content: `html { font-size: ${size} }` });
    await expect(field(page, 'i')).toHaveValue('item 2 of 2');
    for (const loop of ['s1', 'i']) await expect.poll(() => places(page, loop, loop === 's1' ? 'i' : 'x')).toMatchObject({ inside: true });
    expect(await beside(page)).toEqual([]);
    expect(await checked(page)).toEqual([]);
  });
}

test('R.C52 a field out of sight is brought into sight as the keyboard reaches it', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 800 });
  await openRun(page, NESTED);
  await expect(field(page, 'i')).toHaveValue('item 2 of 2');
  await page.waitForTimeout(600);
  // The drawing is moved so that the field stands past its left edge.
  const box = (await canvas(page).boundingBox())!;
  await page.mouse.move(box.x + box.width - 40, box.y + 40);
  await page.mouse.down();
  await page.mouse.move(box.x + 40, box.y + 40, { steps: 5 });
  await page.mouse.up();
  await expect(field(page, 's1')).not.toBeInViewport();
  await field(page, 's1').focus();
  await expect(field(page, 's1')).toBeInViewport({ ratio: 1 });
  expect(await canvas(page).evaluate((el) => [el.scrollLeft, el.scrollTop])).toEqual([0, 0]);
});

// The times are said, not held: they are the machine's.
test('R.C52 10,000 items cost nothing: one small read for another item', async ({ page }) => {
  await openRun(page, MANY);
  await expect(field(page, 's1')).toHaveValue('item 10,000 of 10,000');
  const from = Date.now();
  await openRun(page, MANY);
  await expect(field(page, 's1')).toHaveValue('item 10,000 of 10,000');
  const opened = Date.now() - from;
  await expect(mark(page, 's1')).toHaveText('9,997 done');
  const answered = page.waitForResponse((r) => r.url().includes('item='));
  const at = Date.now();
  await field(page, 's1').focus();
  await page.keyboard.type('5000');
  await page.keyboard.press('Enter');
  await expect(field(page, 's1')).toHaveValue('item 5,000 of 10,000');
  const took = Date.now() - at;
  const size = (await (await answered).body()).length;
  console.log(`10,000 items: opened in ${opened} ms, another item in ${took} ms, ${size} bytes`);
  expect(size).toBeLessThan(8000);
});

test('R.C52 200 steps in frames open', async ({ page }) => {
  // Ten loops of twenty steps each, made on their way to the page.
  const loops = Array.from({ length: 10 }, (_, l) => ({
    id: `l${l}`,
    kind: 'each',
    in: '{start.ids}',
    first: `l${l}s0`,
    ...(l < 9 ? { next: `l${l + 1}` } : null),
    steps: Array.from({ length: 20 }, (_, i) => ({ id: `l${l}s${i}`, kind: 'tell', ...(i < 19 ? { next: `l${l}s${i + 1}` } : null) })),
  }));
  const done = { times: 1, state: 'done', began: '2026-03-01T09:00:00Z', ended: '2026-03-01T09:00:01Z', exits: ['next'] };
  const marks = loops.flatMap((l, n) => [
    { ...done, step: l.id, path: `${l.id}:1`, total: 20, done: 20, failed: 0, left: 0, running: 0, shown: n + 1 },
    ...l.steps.map((s) => ({ ...done, step: s.id, path: `${l.id}:1[${n + 1}]/${s.id}:1` })),
  ]);
  await served(page, (body, at) => {
    if (at.searchParams.has('step')) return;
    if (at.searchParams.get('drawing') === '1') body.definition = { flow: 1, starts: [{ id: 'by-hand', kind: 'hand', next: 'l0' }], steps: loops };
    if (at.searchParams.has('drawing')) body.marks = marks;
    body.state = 'done';
  });
  // The page's code is loaded once before, as a first visit of any run does.
  await openRun(page, STOPPED);
  await expect(card(page, 'l9')).toBeVisible();
  const from = Date.now();
  await openRun(page, STOPPED);
  await expect(canvas(page).locator('.item-field')).toHaveCount(10);
  await expect(mark(page, 'l9s19')).toHaveText('1 s');
  console.log(`200 steps in frames opened in ${Date.now() - from} ms`);
});
