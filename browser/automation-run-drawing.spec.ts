// R.C52: a run drawn on its flow, in a real browser. The answers are the
// server's own (mock-automations.mjs, ?automations=drawing); a flow or a mark
// no file holds is made on its way to the page, and says so where it is done.
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { expect, outlasting, test, type Page, type Route } from './test';

test.use({ timezoneId: 'UTC' });

const answer = (name: string) => JSON.parse(readFileSync(new URL(`../server/internal/api/testdata/automations/${name}.json`, import.meta.url), 'utf8')).body;

const id = (n: number) => String(n).padStart(32, '0');
const FAILED = 2;
const GOING = 3;
const WAITING = 4;
const DONE = 5;
const UNREAD = 6;
const openRun = (page: Page, n: number, name = 'own.round') =>
  page.goto(`/?view=shell&at=${encodeURIComponent(`/automations/${name}/runs/${id(n)}`)}&automations=drawing&automations-on=1`);

const main = (page: Page) => page.getByRole('main');
const tab = (page: Page, name: string) => main(page).getByRole('tab', { name, exact: true });
const canvas = (page: Page) => main(page).locator('.nc-canvas');
const card = (page: Page, step: string) => canvas(page).locator(`[data-nc-card="${step}"]`);
const mark = (page: Page, step: string) => card(page, step).locator('.nc-canvas__mark');
const wire = (page: Page, of: string) => canvas(page).locator(`[data-nc-connection="${of}"]`);
const step = (page: Page) => main(page).locator('section.automations__card').filter({ has: page.locator('#automations-step') });
const strip = (page: Page) => main(page).locator('.automations__strip');
const view = (page: Page) => canvas(page).locator('.react-flow__viewport').getAttribute('style');

function reads(page: Page) {
  const all: string[] = [];
  page.on('request', (req) => {
    const url = new URL(req.url());
    // A failed run's page also asks once what running it again comes to.
    if (url.pathname.startsWith('/api/portal/automation-runs/') && !url.pathname.endsWith('/again') && req.method() === 'GET') all.push(url.search);
  });
  return all;
}
const steps = (all: string[]) => all.filter((q) => q.includes('step='));
const pages = (all: string[]) => all.filter((q) => !q.includes('step='));

// The answer of a run, made or changed on its way to the page, for the page's
// reads and a step's.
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

const row = (path: string, state: string, more: object = {}) => ({
  path,
  step: path.split(':')[0],
  visit: 1,
  kind: 'tell',
  name: path.split(':')[0],
  state,
  began: '2026-03-01T09:00:00Z',
  ...more,
});
const marked = (of: string, state: string, exits: string[], more: object = {}) => ({
  step: of,
  times: 1,
  path: `${of}:1`,
  state,
  began: '2026-03-01T09:00:00Z',
  ended: '2026-03-01T09:00:01Z',
  exits,
  ...more,
});

// A run of a flow made here: its steps, and what it came to.
const made = (page: Page, steps: object[], marks: any[], more: object = {}, texts: (step: string, own: boolean) => object = () => ({})) =>
  served(page, (body, at) => {
    const rows = [...marks].reverse().map((m) => row(m.path, m.state, texts(m.step, at.searchParams.has('step'))));
    if (at.searchParams.has('step')) {
      body.steps = rows.filter((r) => r.path === at.searchParams.get('step'));
      return;
    }
    body.steps = rows;
    body.total = rows.length;
    delete body.next;
    if (at.searchParams.get('drawing') === '1') body.definition = { flow: 1, starts: [{ id: 'by-hand', kind: 'hand', next: (steps[0] as { id: string }).id }], steps };
    if (at.searchParams.has('drawing')) body.marks = marks;
    Object.assign(body, more);
  });

test('R.C52 a run that failed: the drawing first, the step that failed selected, the switch asks nothing', async ({ page }) => {
  const all = reads(page);
  await openRun(page, FAILED);
  await expect(tab(page, 'drawing')).toHaveAttribute('aria-selected', 'true');
  await expect(strip(page).locator('dt')).toHaveText(['automation', 'reason', 'version', 'started', 'started by', 'took']);
  await expect(mark(page, 's0')).toHaveText('2 s');
  await expect(card(page, 's3')).toHaveAttribute('aria-label', /action .*s3.*, failed, 2 s/);
  await expect(card(page, 's3').locator('.nc-canvas__card')).toHaveClass(/is-failed/);
  await expect(card(page, 'by-hand')).toHaveAttribute('aria-label', /, done, 09:00/);
  // A way it took is bright, one by failed red.
  await expect(wire(page, 'by-hand:next')).toHaveClass(/is-taken/);
  await expect(wire(page, 's1:failed')).toHaveClass(/wire--failed.*is-taken/);
  await expect(wire(page, 's1:next')).toHaveClass(/is-taken/);
  await expect(wire(page, 's1:next')).not.toHaveClass(/wire--failed/);
  await expect(wire(page, 's2:case:again')).toHaveClass(/is-taken/);

  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('s3');
  await expect(step(page).locator('.automations__cardhead .nc-status')).toHaveText(/failed/);
  await expect(step(page)).toContainText('this title has no original');
  await expect(step(page).locator('pre').filter({ hasText: 'id: refused' })).toHaveCount(1);

  expect(pages(all)[0]).toBe('?limit=50&offset=0&drawing=1');
  expect(pages(all).slice(1).every((q) => q.endsWith('drawing=marks'))).toBe(true);
  expect(new Set(steps(all))).toEqual(new Set(['?step=s3%3A1']));
  await page.waitForTimeout(500);
  const before = all.length;
  await tab(page, 'steps').click();
  await expect(main(page).locator('.automations__steps tbody tr[data-key]')).toHaveCount(10);
  await expect(canvas(page)).toHaveCount(0);
  await tab(page, 'drawing').click();
  await expect(step(page)).toContainText('this title has no original');
  expect(pages(all.slice(before))).toEqual([]);
});

test('R.C52 a run that goes on, one that waits, one that is done, one without a step', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
  await openRun(page, GOING, 'own.going');
  // The two have one sign: the word stands on the card, and is read out once.
  await expect(mark(page, 's1')).toHaveText(/^running 1\d s$/);
  await expect(card(page, 's1')).toHaveAttribute('aria-label', /^(?!(.*running){2}).*, running, 1\d s/);
  await expect(card(page, 's1').locator('.nc-canvas__notes')).toHaveAttribute('aria-hidden', 'true');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('s1');
  await expect(wire(page, 's0:next')).toHaveClass(/is-taken/);

  await openRun(page, WAITING, 'own.waiting');
  await expect(mark(page, 's1')).toHaveText('waiting 09:05');
  await expect(card(page, 's1')).toHaveAttribute('aria-label', /^(?!(.*waiting){2}).*, waiting, 09:05/);
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('s1');

  await openRun(page, DONE, 'own.short');
  await expect(mark(page, 's0')).toHaveText('2 s');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('s0');

  await openRun(page, 1, 'own.short');
  await expect(card(page, 's0')).toHaveAttribute('aria-label', /not reached/);
  await expect(wire(page, 'by-hand:next')).not.toHaveClass(/is-taken/);
  await expect(step(page)).toHaveCount(0);
});

test('R.C52 a run that is stopped, a wait without a time, a step not come to has its title alone', async ({ page }) => {
  const title = 'a'.repeat(80);
  await made(
    page,
    [
      { id: 'a', kind: 'tell', next: 'b', failed: 'c', late: 'c' },
      { id: 'b', kind: 'wait', for: '1h', next: 'c' },
      { id: 'c', kind: 'tell', title: '<img src=x onerror="window.ran = 1">' },
      { id: 'd', kind: 'end', title },
    ],
    [marked('a', 'done', ['late']), marked('b', 'waiting', [], { ended: undefined }), marked('gone', 'done', ['next']), marked('d', 'stopped', ['no-such'])],
    { state: 'stopped', reason: 'by-admin' },
  );
  await openRun(page, DONE, 'own.short');
  await expect(mark(page, 'd')).toHaveText('stopped');
  await expect(mark(page, 'b')).toHaveText('waiting');
  await expect(wire(page, 'a:late')).toHaveClass(/wire--failed.*is-taken/);
  await expect(wire(page, 'a:failed')).not.toHaveClass(/is-taken|wire--failed/);
  await expect(card(page, 'gone')).toHaveCount(0);
  await card(page, 'c').click();
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('<img src=x onerror="window.ran = 1">');
  await expect(step(page)).toHaveText('<img src=x onerror="window.ran = 1">');
  await expect(main(page).locator('img')).toHaveCount(0);
  await card(page, 'd').click();
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText(title);
  const wide = await step(page).evaluate((el) => el.getBoundingClientRect().right - document.documentElement.clientWidth);
  expect(wide).toBeLessThanOrEqual(0);
});

test('R.C52 a run that failed and went on: the step that failed selected, not the last', async ({ page }) => {
  await made(
    page,
    [
      { id: 'a', kind: 'tell', next: 'c', failed: 'b' },
      { id: 'b', kind: 'tell', next: 'c' },
      { id: 'c', kind: 'end' },
    ],
    [marked('a', 'failed', ['failed']), marked('b', 'done', ['next']), marked('c', 'done', [])],
    { state: 'failed', reason: 'refused' },
  );
  await openRun(page, DONE, 'own.short');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('a');
  await expect(wire(page, 'a:failed')).toHaveClass(/wire--failed.*is-taken/);
  await expect(wire(page, 'b:next')).toHaveClass(/is-taken/);
  await expect(wire(page, 'a:next')).not.toHaveClass(/is-taken/);
});

test('R.C52 it can only be read: no key and no drag changes it; the keys select', async ({ page }) => {
  await openRun(page, FAILED);
  await expect(card(page, 's0')).toBeVisible();
  await page.waitForTimeout(500);
  const at = async () => card(page, 's0').getAttribute('style');
  const before = await at();
  await expect(main(page).getByRole('button', { name: 'tidy' })).toHaveCount(0);
  await card(page, 's0').focus();
  for (const key of ['Delete', 'Backspace', 'ArrowDown', 'Shift+ArrowRight', 'a']) await page.keyboard.press(key);
  const box = (await card(page, 's0').boundingBox())!;
  await page.mouse.move(box.x + 20, box.y + 10);
  await page.mouse.down();
  await page.mouse.move(box.x + 120, box.y + 90, { steps: 4 });
  await page.mouse.up();
  expect(await at()).toBe(before);
  await expect(canvas(page).locator('[data-nc-card]')).toHaveCount(5);

  await card(page, 's1').focus();
  await page.keyboard.press('Enter');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('s1');
  await expect(card(page, 's1')).toHaveAttribute('aria-label', /selected/);
  await card(page, 's2').focus();
  await page.keyboard.press('Space');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('s2');
  await page.keyboard.press('Space');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('s2');
});

test('R.C52 the run goes on: the marks change, the view and the selection stay, the step is read where it changed', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
  let over = false;
  await served(page, (body, at) => {
    if (!over) return;
    const ended = '2026-03-01T09:00:20Z';
    body.state = 'done';
    body.ended = ended;
    for (const r of body.steps) if (r.path === 's1:1') Object.assign(r, { state: 'done', ended, exit: 'next' });
    if (at.searchParams.has('drawing')) Object.assign(body.marks[1], { state: 'done', ended });
  });
  const all = reads(page);
  await openRun(page, GOING, 'own.going');
  await expect(mark(page, 's1')).toHaveText(/^running 1\d s$/);
  await expect(step(page)).toContainText('id: hang');
  await card(page, 's0').click();
  await expect(step(page)).toContainText('id: t1');
  await canvas(page).getByRole('button', { name: 'zoom in' }).click();
  await page.waitForTimeout(600);
  const before = await view(page);
  const asked = steps(all).length;

  // The marks of s0 are as they were: nothing is asked for it.
  await page.clock.fastForward(5_000);
  await expect.poll(() => pages(all).length).toBeGreaterThan(2);
  await page.waitForTimeout(300);
  expect(steps(all)).toHaveLength(asked);

  await card(page, 's1').click();
  await expect(step(page)).toContainText('id: hang');
  const running = steps(all).length;
  over = true;
  await page.clock.fastForward(5_000);
  await expect(mark(page, 's1')).toHaveText('20 s');
  await expect.poll(() => steps(all).length).toBe(running + 1);
  await expect(step(page).locator('.automations__cardhead .nc-status')).toHaveText(/done/);
  expect(await view(page)).toBe(before);
});

test('R.C52 a step that goes on shows the newest the list holds, its own read not asked again', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
  let brought = false;
  await served(page, (body, at) => {
    // What its wait last read, in the list's row alone: the mark stays as it was.
    if (brought && !at.searchParams.has('step')) for (const r of body.steps) if (r.path === 's1:1') r.followed = { text: 'read: newest', size: 12, cut: false };
  });
  const all = reads(page);
  await openRun(page, GOING, 'own.going');
  await expect(step(page)).toContainText('id: hang');
  await expect(step(page)).not.toContainText('read: newest');
  const asked = steps(all).length;
  brought = true;
  await page.clock.fastForward(5_000);
  await expect(step(page)).toContainText('read: newest');
  expect(steps(all)).toHaveLength(asked);
});

test('R.C52 the step below as figure 12 has it: two columns from 1024 pixels, one below that', async ({ page }) => {
  await openRun(page, FAILED);
  await expect(step(page)).toContainText('this title has no original');
  const columns = step(page).locator('.automations__stepcols').first();
  await expect(columns.locator(':scope > :first-child dt')).toHaveText(['command', 'reason', 'started']);
  await expect(columns.locator(':scope > :last-child')).toContainText('id: refused');
  // What it was given stands before the service's own sentence, as in the figure.
  await expect(columns.locator(':scope > :last-child .automations__label')).toHaveText(['given', 'details']);
  const sides = () => columns.evaluate((el) => Array.from(el.children, (c) => c.getBoundingClientRect()).map((b) => ({ x: b.x, y: b.y, right: b.right, bottom: b.bottom })));
  for (const width of [1024, 1280]) {
    await page.setViewportSize({ width, height: 900 });
    const [left, right] = await sides();
    expect(right.x).toBeGreaterThanOrEqual(left.right);
    expect(right.y).toBe(left.y);
  }
  await page.setViewportSize({ width: 1023, height: 900 });
  const [first, second] = await sides();
  expect(second.x).toBe(first.x);
  expect(second.y).toBeGreaterThanOrEqual(first.bottom);
  // The row in steps is as it was: the failed one stands open, says why, and
  // nothing the row itself has.
  await tab(page, 'steps').click();
  await expect(main(page).locator('.automations__steps tbody tr[data-nc-details] dt')).toHaveText(['reason']);
});

test('R.C52 with the drawing the page is as wide as the shell, with the steps as before', async ({ page }) => {
  await page.setViewportSize({ width: 1920, height: 900 });
  await openRun(page, FAILED);
  await expect(card(page, 's3')).toBeVisible();
  const root = main(page).locator('.automations__run');
  // What the page leaves of the shell's column, and the widths of its parts.
  const spare = () => root.evaluate((el) => {
    const s = getComputedStyle(el.parentElement!);
    return el.parentElement!.clientWidth - parseFloat(s.paddingLeft) - parseFloat(s.paddingRight) - el.getBoundingClientRect().width;
  });
  expect(await spare()).toBeLessThan(1);
  const wide = (await root.boundingBox())!.width;
  for (const part of [strip(page), canvas(page), step(page)]) expect((await part.boundingBox())!.width).toBeCloseTo(wide, 0);
  await tab(page, 'steps').click();
  expect((await root.boundingBox())!.width).toBeLessThan(wide);
  expect(await root.evaluate((el) => getComputedStyle(el).maxWidth)).not.toBe('none');
});

test('R.C52 the step’s texts can’t be read: the beginnings with try again', async ({ page }) => {
  let down = true;
  await page.route(
    (url) => url.searchParams.has('step'),
    outlasting((route) => (down ? route.fulfill({ status: 502, body: 'bad gateway' }) : route.fallback())),
  );
  await openRun(page, FAILED);
  await expect(step(page).locator('.nc-strip')).toContainText('couldn\'t load the run');
  await expect(step(page)).toContainText('this title has no original');
  down = false;
  await step(page).getByRole('button', { name: 'try again' }).click();
  await expect(step(page).locator('.nc-strip')).toHaveCount(0);
});

test('R.C52 a flow that can’t be read: the steps alone, without the switch, and no word of it', async ({ page }) => {
  const all = reads(page);
  await openRun(page, UNREAD, 'own.lost');
  await expect(main(page).locator('.automations__steps tbody tr[data-key]')).toHaveCount(1);
  await expect(main(page).getByRole('tab')).toHaveCount(0);
  await expect(canvas(page)).toHaveCount(0);
  await expect(main(page).locator('.nc-strip')).toHaveCount(0);
  await expect.poll(() => pages(all).length).toBeGreaterThan(1);
  expect(pages(all).slice(1).some((q) => q.includes('drawing'))).toBe(false);
});

// The flow's list, a row of it, and what stands under an open one.
const list = (page: Page) => main(page).locator('.flow-list');
const listRow = (page: Page, of: string) => list(page).locator(`[data-flow-id="${of}"]`);
const under = (page: Page, of: string) => list(page).getByRole('region', { name: of, exact: true });
const open = (page: Page) => list(page).locator('[aria-expanded="true"]');
const seen = (page: Page, of: string) => listRow(page, of).locator('.flow-list__seen');
const taken = (page: Page, of: string) => listRow(page, of).locator('.flow-list__exit');

test('R.C52 on a phone a run that failed: the flow as a list with its marks, the step that failed open, no canvas', async ({ page }) => {
  await page.setViewportSize({ width: 767, height: 900 });
  const all = reads(page);
  const code: string[] = [];
  page.on('request', (req) => code.push(req.url()));
  await openRun(page, FAILED);
  await expect(main(page).getByRole('tab')).toHaveText(['list', 'steps']);
  await expect(tab(page, 'list')).toHaveAttribute('aria-selected', 'true');
  await expect(strip(page).locator('dt')).toHaveText(['automation', 'reason', 'version', 'started', 'started by', 'took']);

  await expect(open(page)).toHaveAttribute('data-flow-id', 's3');
  await expect(under(page, 's3')).toContainText('this title has no original');
  await expect(under(page, 's3').locator('pre').filter({ hasText: 'id: refused' })).toHaveCount(1);
  // Each step's state by its word, how long, how often past once, and the
  // exits the run took.
  await expect(seen(page, 'by-hand')).toHaveText(/^done\s*09:00$/);
  await expect(seen(page, 's0')).toHaveText(/^done\s*2 s\s*times 3$/);
  // The design system's sign says the kind of state before the word.
  await expect(seen(page, 's3')).toHaveText(/^error:\s*failed\s*2 s$/);
  await expect(seen(page, 's3').locator('.nc-status--error')).toHaveCount(1);
  await expect(taken(page, 's1')).toHaveCount(2);
  await expect(taken(page, 's1').filter({ hasText: 'failed' })).toHaveCount(1);
  await expect(taken(page, 's2')).toHaveText([/again/, /otherwise/]);
  await expect(taken(page, 's3')).toHaveText([/^failed/]);
  // A screen reader is given the row's state with its name.
  await expect(list(page).getByRole('button', { name: /s3 error: failed 2 s/ })).toHaveAttribute('aria-expanded', 'true');

  // A press opens another step in its place; the keys do the same.
  await listRow(page, 's0').click();
  await expect(under(page, 's0')).toContainText('search: new');
  await expect(under(page, 's3')).toHaveCount(0);
  await listRow(page, 's1').focus();
  await page.keyboard.press('Enter');
  await expect(under(page, 's1')).toContainText('id: once');
  await page.keyboard.press('Space');
  await expect(open(page)).toHaveCount(0);
  await expect(listRow(page, 's1')).toBeFocused();

  await tab(page, 'steps').click();
  await expect(main(page).locator('.automations__steps tbody tr[data-key]')).toHaveCount(10);
  await expect(list(page)).toHaveCount(0);
  // What was let go stays let go.
  await tab(page, 'list').click();
  await expect(open(page)).toHaveCount(0);

  expect(pages(all)[0]).toBe('?limit=50&offset=0&drawing=1');
  expect(pages(all).slice(1).every((q) => q.endsWith('drawing=marks'))).toBe(true);
  expect(code.filter((u) => /RunDrawing|xyflow|canvas\.css/.test(u))).toEqual([]);
});

test('R.C52 on a phone a run that goes on: read every 5 seconds, a step not come to grey; widened, the drawing has it', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
  await page.setViewportSize({ width: 390, height: 844 });
  const marks: any[] = [marked('a', 'done', ['next']), marked('b', 'running', [], running)];
  await made(page, chain(['a', 'b', 'c']), marks, { state: 'running' });
  const all = reads(page);
  await openRun(page, DONE, 'own.short');
  await expect(seen(page, 'c')).toHaveText('not reached');
  await expect(list(page).getByRole('button', { name: /not reached/ })).toHaveCount(0);
  await expect(taken(page, 'c')).toHaveCount(0);
  const grey = await listRow(page, 'c').locator('.flow-list__title').evaluate((el) => getComputedStyle(el).color);
  expect(grey).not.toBe(await listRow(page, 'a').locator('.flow-list__title').evaluate((el) => getComputedStyle(el).color));
  // A run that didn't fail opens with no step open.
  await expect(open(page)).toHaveCount(0);
  await listRow(page, 'a').click();
  await expect(under(page, 'a')).toBeVisible();

  marks.splice(1, 1, marked('b', 'done', ['next']), marked('c', 'running', [], running));
  await page.clock.fastForward(5_000);
  await expect(seen(page, 'b')).toContainText('done');
  await expect(list(page).getByRole('button', { name: /c running/ })).toHaveCount(1);
  await expect(listRow(page, 'a')).toHaveAttribute('aria-expanded', 'true');

  await page.setViewportSize({ width: 1280, height: 800 });
  await expect(card(page, 'c')).toHaveAttribute('aria-label', /, running/);
  await expect(tab(page, 'drawing')).toHaveAttribute('aria-selected', 'true');
  await page.setViewportSize({ width: 767, height: 800 });
  await expect(listRow(page, 'a')).toHaveAttribute('aria-expanded', 'true');
  // The flow was read once.
  expect(all.filter((q) => q.includes('drawing=1'))).toHaveLength(1);
});

test('R.C52 on a phone a flow that can’t be read: the steps alone, no list and no tabs', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await served(page, (body, at) => {
    if (at.searchParams.get('drawing') === '1') body.definition = null;
  });
  await openRun(page, FAILED);
  await expect(main(page).locator('.automations__steps tbody tr[data-key]')).toHaveCount(10);
  await expect(main(page).getByRole('tab')).toHaveCount(0);
  await expect(list(page)).toHaveCount(0);
});

const axe = createRequire(import.meta.url).resolve('axe-core/axe.min.js');
for (const [width, rtl] of [[320, false], [390, true]] as const) {
  test(`R.C52 the run’s list at ${width} pixels, text 200 %${rtl ? ', right to left' : ''}: nothing beside the page, the accessibility check finds nothing`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await openRun(page, FAILED);
    if (rtl) await page.evaluate(() => (document.documentElement.dir = 'rtl'));
    await page.addStyleTag({ content: 'html { font-size: 200% }' });
    await expect(under(page, 's3')).toContainText('this title has no original');
    // The page itself; the shell's bar above it has its own tests.
    const over = await main(page).evaluate((el) =>
      Array.from(el.querySelectorAll('*'))
        .filter((e) => {
          const box = e.getBoundingClientRect();
          return box.width > 1 && (box.left < -1 || box.right > document.documentElement.clientWidth + 1);
        })
        .map((e) => `${e.tagName}.${String(e.getAttribute('class'))} ${Math.round(e.getBoundingClientRect().right)}`),
    );
    expect(over).toEqual([]);
    await page.addScriptTag({ path: axe });
    const found = await page.evaluate(async () => {
      type Run = (of: unknown) => Promise<{ violations: { id: string; nodes: { html: string }[] }[] }>;
      const { run } = (window as unknown as { axe: { run: Run } }).axe;
      // The shell's own user menu is the design system's, and is checked there.
      const of = await run({ exclude: ['.nc-usermenu__trigger'] });
      return of.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html.slice(0, 80)).join(' | ')}`);
    });
    expect(found).toEqual([]);
  });
}

test('R.C52 200 steps open within 2 seconds, with the selected step in the middle', async ({ page }) => {
  const many = Array.from({ length: 200 }, (_, i) => ({ id: `s${i}`, kind: 'tell', ...(i < 199 ? { next: `s${i + 1}` } : null) }));
  await made(page, many, many.slice(0, 150).map((s, i) => marked(s.id, i === 149 ? 'failed' : 'done', i === 149 ? [] : ['next'])), { state: 'failed' });
  // The page's code is loaded once before, as a first visit of any run does.
  await openRun(page, FAILED);
  await expect(card(page, 's149')).toBeVisible();
  const from = Date.now();
  await openRun(page, FAILED);
  await expect(card(page, 's149')).toBeInViewport();
  await expect(mark(page, 's149')).toHaveText('1 s');
  const took = Date.now() - from;
  console.log(`200 steps opened in ${took} ms`);
  expect(took).toBeLessThan(process.env.CI ? 8000 : 2000);
  await page.waitForTimeout(300);
  await expect(canvas(page).locator('.nc-canvas__zoom')).toHaveText('100 %');
  const off = await card(page, 's149').evaluate((el) => {
    const c = el.closest('.nc-canvas')!.getBoundingClientRect();
    const b = el.getBoundingClientRect();
    return [Math.abs(b.x + b.width / 2 - (c.x + c.width / 2)), Math.abs(b.y + b.height / 2 - (c.y + c.height / 2))];
  });
  expect(Math.max(...off)).toBeLessThan(2);
});

const chain = (ids: string[]) => ids.map((id, i) => ({ id, kind: 'tell', ...(ids[i + 1] ? { next: ids[i + 1] } : null) }));
const running = { state: 'running', ended: undefined };
const middleOf = (page: Page, of: string) =>
  card(page, of).evaluate((el) => {
    const c = el.closest('.nc-canvas')!.getBoundingClientRect();
    const b = el.getBoundingClientRect();
    return Math.max(Math.abs(b.x + b.width / 2 - (c.x + c.width / 2)), Math.abs(b.y + b.height / 2 - (c.y + c.height / 2)));
  });

test('R.C52 a long run: the step that failed is selected, though the page of rows ends before it', async ({ page }) => {
  await made(page, chain(['a', 'b', 'c']), [marked('a', 'failed', ['next']), marked('b', 'done', ['next']), marked('c', 'done', [])], {
    state: 'failed',
    reason: 'refused',
    steps: [row('c:1', 'done')],
    total: 3,
    next: 1,
  });
  await openRun(page, DONE, 'own.short');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('a');
  await expect(step(page)).toContainText('started');
});

test('R.C52 a step called constructor is drawn as any other', async ({ page }) => {
  const errors: Error[] = [];
  page.on('pageerror', (e) => errors.push(e));
  await made(page, chain(['a', 'constructor']), [marked('a', 'done', ['next']), marked('constructor', 'done', [])], { state: 'done' });
  await openRun(page, DONE, 'own.short');
  await expect(card(page, 'constructor')).toBeVisible();
  await expect(card(page, 'a')).toBeVisible();
  await card(page, 'constructor').click();
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('constructor');
  expect(errors).toEqual([]);
});

test('R.C52 back from steps the selected step stands in the middle', async ({ page }) => {
  const ids = Array.from({ length: 200 }, (_, i) => `s${i}`);
  await made(page, chain(ids), ids.slice(0, 150).map((s, i) => marked(s, i === 149 ? 'failed' : 'done', i === 149 ? [] : ['next'])), { state: 'failed' });
  await openRun(page, FAILED);
  await expect(card(page, 's149')).toBeInViewport();
  await card(page, 's20').focus();
  await page.keyboard.press('Enter');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('s20');
  await tab(page, 'steps').click();
  await tab(page, 'drawing').click();
  await expect.poll(() => middleOf(page, 's20')).toBeLessThan(2);
});

test('R.C52 one step stays selected: space on it and escape say nothing', async ({ page }) => {
  await openRun(page, FAILED);
  await expect(card(page, 's3')).toHaveAttribute('aria-label', /, selected/);
  await card(page, 's3').focus();
  const said = canvas(page).locator('.nc-sr-only[role="status"]');
  for (const key of ['Space', 'Escape']) {
    await page.keyboard.press(key);
    // The canvas says what it says a moment after the key.
    await page.waitForTimeout(400);
    expect(await said.textContent()).toBe('');
    await expect(card(page, 's3')).toHaveAttribute('aria-label', /, selected/);
  }
  await card(page, 's1').focus();
  await page.keyboard.press('Space');
  await expect(said).toContainText('s1');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('s1');
});

test('R.C52 the drawing’s code can’t be loaded: the steps, the step selected and stop stay', async ({ page }) => {
  await page.route(/RunDrawing/, outlasting((route) => route.abort()));
  await openRun(page, GOING, 'own.going');
  await expect(main(page).locator('.nc-strip').filter({ hasText: "couldn't load the automations" })).toBeVisible();
  await expect(main(page).getByRole('button', { name: 'try again' })).toBeVisible();
  await expect(step(page)).toContainText('id: hang');
  await expect(main(page).getByRole('button', { name: 'stop', exact: true })).toBeVisible();
  await tab(page, 'steps').click();
  await expect(main(page).locator('.automations__steps tbody tr[data-key]')).toHaveCount(2);
});

test('R.C52 a title with a sign that turns the direction is shown as its code', async ({ page }) => {
  await made(page, [{ id: 'a', kind: 'tell', title: 'ab\u202ecd' }], [marked('a', 'done', [])], { state: 'done' });
  await openRun(page, DONE, 'own.short');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('ab\\u202ecd');
});

test('R.C52 the next step’s text starts at its beginning', async ({ page }) => {
  const long = (of: string) => ({ answer: { text: Array.from({ length: 500 }, (_, i) => `${of} ${i}`).join('\n'), size: 4000, cut: false } });
  await made(page, chain(['a', 'b']), [marked('a', 'done', ['next']), marked('b', 'done', [])], { state: 'done' }, long);
  await openRun(page, DONE, 'own.short');
  const pre = step(page).locator('pre');
  await card(page, 'a').click();
  await expect(pre).toContainText('a 499');
  await pre.evaluate((el) => (el.scrollTop = 2000));
  await card(page, 'b').click();
  await expect(pre).toContainText('b 499');
  expect(await pre.evaluate((el) => el.scrollTop)).toBe(0);
});

test('R.C52 the run goes on: the ways it took are drawn, the step selected at the opening stays', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
  const marks: any[] = [marked('a', 'running', [], running)];
  await made(page, chain(['a', 'b']), marks, { state: 'running' });
  await openRun(page, DONE, 'own.short');
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('a');
  await expect(wire(page, 'a:next')).not.toHaveClass(/is-taken/);
  marks.splice(0, 1, marked('a', 'done', ['next']), marked('b', 'running', [], running));
  await page.clock.fastForward(5_000);
  await expect(card(page, 'b')).toHaveAttribute('aria-label', /, running/);
  await expect(wire(page, 'a:next')).toHaveClass(/is-taken/);
  await expect(step(page).getByRole('heading', { level: 2 })).toHaveText('a');
});

test('R.C52 a read without marks leaves the drawing’s marks', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
  let bare = false;
  await served(page, (body) => {
    if (bare) delete body.marks;
  });
  const all = reads(page);
  await openRun(page, GOING, 'own.going');
  await expect(mark(page, 's0')).toHaveText('2 s');
  bare = true;
  const before = pages(all).length;
  await page.clock.fastForward(5_000);
  await expect.poll(() => pages(all).length).toBeGreaterThan(before);
  await page.waitForTimeout(300);
  await expect(mark(page, 's0')).toHaveText('2 s');
});

test('R.C52 a step’s whole texts: an answer for a step let go is thrown away, and they stay while read again', async ({ page }) => {
  await page.clock.install({ time: new Date('2026-03-01T09:00:12Z') });
  const marks: any[] = [marked('a', 'done', ['next']), marked('b', 'done', [])];
  await made(page, chain(['a', 'b']), marks, { state: 'running' }, (of, own) => ({ answer: own ? { text: `whole of ${of}`, size: 99, cut: false } : { text: 'beginning', size: 99, cut: true } }));
  const gates = new Map<string, () => void>();
  let hold: string | undefined;
  await page.route(
    (url) => url.searchParams.has('step'),
    outlasting(async (route) => {
      const of = new URL(route.request().url()).searchParams.get('step')!;
      if (of === hold) await new Promise<void>((done) => gates.set(of, done));
      await route.fallback();
    }),
  );
  await openRun(page, DONE, 'own.short');
  await card(page, 'b').click();
  await expect(step(page)).toContainText('whole of b');
  hold = 'a:1';
  await card(page, 'a').click();
  await expect.poll(() => gates.has('a:1')).toBe(true);
  await card(page, 'b').click();
  await expect(step(page)).toContainText('whole of b');
  const late = page.waitForResponse((r) => r.url().includes('step=a'));
  gates.get('a:1')!();
  await late;
  await page.waitForTimeout(300);
  await expect(step(page)).toContainText('whole of b');

  hold = 'b:1';
  gates.clear();
  marks[1] = { ...marks[1], times: 2 };
  await page.clock.fastForward(5_000);
  await expect.poll(() => gates.has('b:1')).toBe(true);
  await expect(step(page)).toContainText('whole of b');
  // Let go and waited for, so that nothing is under way as the page closes.
  const last = page.waitForResponse((r) => r.url().includes('step=b'));
  gates.get('b:1')!();
  await last;
  await page.waitForTimeout(300);
});

test('R.C52 a drawing that can be read as a whole is not zoomed to the step', async ({ page }) => {
  await openRun(page, FAILED);
  await expect(card(page, 's3')).toBeVisible();
  await page.waitForTimeout(500);
  // The whole flow is in view: the selected step, its last, is not put in the middle.
  for (const of of ['by-hand', 's0', 's1', 's2', 's3']) await expect(card(page, of)).toBeInViewport({ ratio: 1 });
  expect(await middleOf(page, 's3')).toBeGreaterThan(50);
});

for (const [width, size] of [[768, '100%'], [1024, '100%'], [1280, '100%'], [1920, '100%'], [768, '200%'], [1280, '200%']] as const) {
  test(`R.C52 at ${width} pixels, text ${size}, motion reduced: what the drawing adds stays in the page`, async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.setViewportSize({ width, height: 900 });
    await openRun(page, FAILED);
    await page.addStyleTag({ content: `html { font-size: ${size} }` });
    await expect(card(page, 's3')).toBeVisible();
    await expect(step(page)).toContainText('this title has no original');
    const over = await main(page).evaluate((el) =>
      Array.from(el.querySelectorAll('.automations__strip, .automations__drawing, #automations-step, .automations__drawing .nc-canvas__bar'))
        .map((e) => e.getBoundingClientRect().right - document.documentElement.clientWidth)
        .filter((d) => d > 1),
    );
    expect(over).toEqual([]);
  });
}
