// R.C38 and R.C33: a run by hand, the runs of an automation, one run with its
// steps, and stop, in a real browser. The answers are the server's own
// (mock-automations.mjs, ?automations=runs); what no file holds is made of one
// on its way to the page, and says so where it is done.
import { readFileSync } from 'node:fs';
import { expect, outlasting, test, type Locator, type Page, type Route } from './test';

// Times are written in the browser's zone.
test.use({ timezoneId: 'UTC' });

const answer = (name: string) => JSON.parse(readFileSync(new URL(`../server/internal/api/testdata/automations/${name}.json`, import.meta.url), 'utf8'));

const id = (n: number) => String(n).padStart(32, '0');
const address = (path: string, query = '') => `/?view=shell&at=${encodeURIComponent(`/automations${path ? `/${path}` : ''}`)}&automations=runs${query}`;
const open = (page: Page, path = '', query = '&automations-on=1') => page.goto(address(path, query));
const openRun = (page: Page, name: string, n: number) => open(page, `${name}/runs/${id(n)}`);
// Some hours after the runs the files hold.
const evening = (page: Page) => page.clock.install({ time: new Date('2026-03-01T18:00:00Z') });

const main = (page: Page) => page.getByRole('main');
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const card = (page: Page, name: string) => main(page).locator('section.automations__card').filter({ has: page.getByRole('heading', { level: 2, name, exact: true }) });
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const dialog = (page: Page) => page.getByRole('dialog');
const inDialog = (page: Page, name: string) => dialog(page).getByRole('button', { name, exact: true });
const state = (page: Page) => main(page).locator('.automations__heading .nc-status');
const fact = (page: Page, of: string, name: string) => card(page, of).locator('dt', { hasText: new RegExp(`^${name}$`) }).locator('xpath=following-sibling::dd[1]');
const steps = (page: Page) => main(page).locator('.automations__steps tbody tr[data-key]');
const runs = (page: Page) => main(page).locator('.automations__runs tbody tr[data-key]');
const opened = (page: Page) => main(page).locator('.automations__steps tbody tr[data-nc-details]');
const toggle = (page: Page, of: Locator) => of.getByRole('button', { name: /^details: / });
const shown = (page: Page) => main(page).locator('.automations__shown');
const refusal = (page: Page) => main(page).locator('.automations__seen .nc-strip');

// The reads of a run, and what was sent, with each press's key.
function calls(page: Page) {
  const reads: string[] = [];
  const sent: { path: string; key: string | undefined; body: unknown }[] = [];
  page.on('request', (req) => {
    const url = new URL(req.url());
    if (!url.pathname.startsWith('/api/portal/automation')) return;
    if (req.method() === 'GET') {
      if (url.pathname.startsWith('/api/portal/automation-runs/')) reads.push(url.search);
    } else sent.push({ path: url.pathname.slice('/api/portal/'.length), key: req.headers()['idempotency-key'], body: req.postDataJSON() });
  });
  return { reads, sent };
}

// An answer of the mock's, changed on its way to the page.
const changed = (page: Page, url: string, change: (body: any, at: URL) => void) =>
  page.route(
    url,
    outlasting(async (route: Route) => {
      if (route.request().method() !== 'GET') return route.fallback();
      const response = await route.fetch();
      const body = await response.json();
      change(body, new URL(route.request().url()));
      await route.fulfill({ response, json: body });
    }),
  );
const RUN = '**/api/portal/automation-runs/**';

// The palette names what a command answers: here, of two of the files' own.
const palette = (page: Page) =>
  changed(page, '**/api/portal/automation-steps', (body) => {
    body.services[0].commands.push(
      { name: 'catalog find', summary: 'find', changes: false, key: false, letsGo: false, data: null, plan: false, wait: false, inputs: [], outputs: [{ path: 'total', label: 'found' }] },
      {
        name: 'catalog queue',
        summary: 'queue',
        changes: true,
        key: true,
        letsGo: false,
        data: null,
        plan: true,
        wait: false,
        inputs: [],
        outputs: [{ path: 'message' }, { path: 'queueable.titles', label: 'of the call' }],
        planOutputs: [{ path: 'queueable.titles', label: 'titles' }],
      },
    );
  });
// The label over each text of an opened row.
const texts = (page: Page) => opened(page).locator('.automations__box > .automations__label:first-child');

const hidden = (page: Page, is: boolean) =>
  page.evaluate((h) => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => (h ? 'hidden' : 'visible') });
    document.dispatchEvent(new Event('visibilitychange'));
  }, is);

// The page reads twice as it is opened here, where React runs each effect
// twice: the count once no more come.
async function settled(page: Page, reads: string[]) {
  await expect.poll(() => reads.length).toBeGreaterThan(0);
  await page.waitForTimeout(500);
  return reads.length;
}

// As a keyboard alone gets there.
async function tabTo(page: Page, target: Locator, most = 80) {
  await expect(target).toBeVisible();
  for (let n = 0; n < most; n++) {
    if (await target.evaluate((el) => el === document.activeElement)) return;
    await page.keyboard.press('Tab');
  }
  await expect(target).toBeFocused();
}

test('R.C38 a run that is done: what it was, its steps newest first, and what a row opens', async ({ page }) => {
  await palette(page);
  await openRun(page, 'own.done', 1);
  await expect(h1(page)).toHaveAccessibleName('finishes');
  await expect(state(page)).toHaveText(/done/);
  await expect(card(page, 'run').locator('dt')).toHaveText(['automation', 'version', 'started', 'started by', 'ended']);
  await expect(fact(page, 'run', 'automation')).toHaveText('own.done');
  await expect(fact(page, 'run', 'started')).toHaveText('1 March 2026, 09:00');
  await expect(fact(page, 'run', 'started by')).toHaveText('by handfirst');
  await expect(button(page, 'stop')).toHaveCount(0);
  await expect(card(page, 'progress')).toHaveCount(0);

  // The first column is the rows' toggle, named for the ear.
  await expect(card(page, 'steps').getByRole('columnheader')).toHaveText(['details', 'time', 'step', 'kind', 'state', 'answer']);
  await expect(steps(page)).toHaveCount(5);
  const cells = (n: number) => steps(page).nth(n).locator('.nc-dt__cell:not(.nc-dt__toggle)');
  await expect(cells(0)).toHaveText(['09:00', 's3', 'end', /done/, '—']);
  // A plan and its call are two rows; a row says what the command labels of its
  // answer, a path without a label by itself, a plan's by the plan's own paths.
  await expect(cells(2)).toHaveText(['09:00', 'catalog queue', 'action', /done/, 'message queued']);
  await expect(cells(3)).toHaveText(['09:00', 'catalog queue', 'plan', /done/, 'titles 3']);
  await expect(cells(4)).toHaveText(['09:00', 'catalog find', 'action', /done/, 'found 3']);
  await expect(shown(page)).toHaveText('5 of 5');

  // An end has nothing more to say.
  await expect(toggle(page, steps(page).nth(0))).toHaveCount(0);
  await expect(opened(page)).toHaveCount(0);
  await toggle(page, steps(page).nth(4)).click();
  await expect(texts(page)).toHaveText(['given', 'answer']);
  await expect(opened(page).locator('pre')).toHaveText(['kind: movie\nsearch: new', 'total: 3']);
  // A press on the row closes it again.
  await steps(page).nth(4).getByText('catalog find').click();
  await expect(opened(page)).toHaveCount(0);
});

test('R.C38 a run that waits, for a place, a time, an action’s end, and one that goes on', async ({ page }) => {
  await openRun(page, 'own.done', 3);
  await expect(state(page)).toHaveText(/waiting/);
  await expect(fact(page, 'run', 'waits for')).toHaveText('a place');
  await expect(fact(page, 'run', 'until')).toHaveCount(0);
  await expect(card(page, 'steps')).toContainText('no steps yet');
  await expect(button(page, 'stop')).toBeVisible();

  await openRun(page, 'own.done', 4);
  await expect(fact(page, 'run', 'waits for')).toHaveText('the time');
  await expect(fact(page, 'run', 'until')).toHaveText('1 March 2026, 09:05');

  await openRun(page, 'own.done', 5);
  await expect(fact(page, 'run', 'waits for')).toHaveText('the end of an action');
  await expect(steps(page).first()).toContainText('waiting');

  await openRun(page, 'own.done', 2);
  await expect(state(page)).toHaveText(/running/);
  await expect(fact(page, 'run', 'waits for')).toHaveCount(0);
  await expect(button(page, 'stop')).toBeVisible();
});

test('R.C38 a run that failed: the reason first, the step that failed open, its tries named', async ({ page }) => {
  await openRun(page, 'own.done', 8);
  await expect(state(page)).toHaveText(/failed/);
  await expect(card(page, 'run').locator('dt').first()).toHaveText('reason');
  await expect(fact(page, 'run', 'reason')).toHaveText('no answer');
  await expect(button(page, 'stop')).toHaveCount(0);
  await expect(opened(page)).toHaveCount(1);
  await expect(opened(page).locator('.automations__table tbody tr')).toHaveCount(2);
  await expect(opened(page).locator('.automations__table tbody tr').first()).toContainText('no answer');
  await expect(texts(page).filter({ hasText: /^tries$/ })).toHaveCount(1);
  await expect(opened(page).getByRole('table', { name: 'tries' })).toBeVisible();

  // A plan that failed is open with its step: what the service said stands on the plan.
  await openRun(page, 'own.planless', 11);
  await expect(opened(page)).toHaveCount(2);
  await expect(opened(page).last()).toContainText('the catalog is being read');

  await openRun(page, 'own.done', 7);
  await expect(fact(page, 'run', 'reason')).toHaveText('refused');
  await expect(opened(page)).toHaveCount(1);
  await expect(opened(page).locator('.automations__box').first()).toHaveText(/^detailsthis title has no original$/);
  // One call: no table of tries.
  await expect(opened(page).locator('.automations__table')).toHaveCount(0);
});

test('R.C38 a text that was cut says so with its size; markup stays text; a long title wraps at a phone’s width', async ({ page }) => {
  const title = 'a'.repeat(80);
  await changed(page, RUN, (body) => {
    body.title = title;
    body.steps[0].details = '<img src=x onerror="window.ran = 1"> <b>bold</b>';
  });
  await page.setViewportSize({ width: 390, height: 844 });
  await openRun(page, 'own.done', 9);
  await expect(h1(page)).toHaveAccessibleName(title);
  await toggle(page, steps(page).first()).click();
  await expect(opened(page).locator('pre').first()).toHaveText('<img src=x onerror="window.ran = 1"> <b>bold</b>');
  await expect(opened(page).locator('img, b')).toHaveCount(0);
  await expect(opened(page)).toContainText('cut · 74 KiB');
  expect(await page.evaluate(() => (window as { ran?: number }).ran)).toBeUndefined();
  // Nothing scrolls sideways, and each thing can be read where it stands.
  const wide = () => main(page).evaluate((el) => Array.from(el.querySelectorAll('*')).filter((e) => e.getBoundingClientRect().right > 391 && !e.closest('pre')).length);
  expect(await wide()).toBe(0);
});

test('R.C38 long texts: the beginnings until the whole is read, once for a row', async ({ page }) => {
  const { reads } = calls(page);
  const whole = () => reads.filter((q) => q.includes('step='));
  let release = () => {};
  const gate = new Promise<void>((done) => (release = done));
  await page.route(
    (url) => url.searchParams.has('step'),
    outlasting(async (route) => {
      await gate;
      await route.fallback();
    }),
  );
  await openRun(page, 'own.wordy', 10);
  await expect(steps(page)).toHaveCount(1);
  // Nothing is asked for a row that stays shut.
  await page.waitForTimeout(300);
  expect(whole()).toEqual([]);
  await toggle(page, steps(page).first()).click();
  await expect(texts(page)).toHaveText(['given', 'answer', 'until done']);
  const cut = opened(page).getByText(/^cut · /);
  await expect(cut).toHaveText(['cut · 3 KiB', 'cut · 4 KiB', 'cut · 4 KiB']);
  const lengths = () => opened(page).locator('pre').allTextContents().then((all) => all.map((t) => t.length));
  const begun = await lengths();
  release();
  await expect(cut).toHaveCount(0);
  const full = await lengths();
  expect(full.every((n, i) => n > begun[i])).toBe(true);
  expect(whole()).toEqual(['?step=s0%3A1']);

  // Kept while the page is open: shut and opened again, nothing is asked.
  await toggle(page, steps(page).first()).click();
  await toggle(page, steps(page).first()).click();
  await expect(opened(page)).toHaveCount(1);
  await expect(cut).toHaveCount(0);
  await page.waitForTimeout(300);
  expect(whole()).toHaveLength(1);
});

test('R.C38 a whole text that can’t be read: the beginning stays, with try again', async ({ page }) => {
  let down = true;
  await page.route(
    (url) => url.searchParams.has('step'),
    outlasting((route) => (down ? route.fulfill({ status: 502, body: 'bad gateway' }) : route.fallback())),
  );
  await openRun(page, 'own.wordy', 10);
  await toggle(page, steps(page).first()).click();
  await expect(opened(page).locator('.nc-strip')).toContainText('couldn\'t load the run');
  await expect(opened(page).locator('.nc-strip')).toContainText('details');
  await expect(opened(page).getByText(/^cut · /)).toHaveCount(3);
  down = false;
  await opened(page).getByRole('button', { name: 'try again' }).click();
  await expect(opened(page).getByText(/^cut · /)).toHaveCount(0);
  await expect(opened(page).locator('.nc-strip')).toHaveCount(0);
});

test('R.C38 what a wait brought stands under “until done”, below the answer', async ({ page }) => {
  await openRun(page, 'own.lately', 12);
  await expect(state(page)).toHaveText(/done/);
  await toggle(page, steps(page).last()).click();
  await expect(texts(page)).toHaveText(['given', 'answer', 'until done']);
  await expect(opened(page).locator('pre').last()).toHaveText('id: j0\nstate: RUNNING');
});

test('R.C38 a step on another day has its date before the time', async ({ page }) => {
  // No file holds a run over two days: the done one, its end a day later.
  await changed(page, RUN, (body) => {
    body.steps[0].began = '2026-12-23T13:01:00Z';
  });
  await openRun(page, 'own.done', 1);
  await expect(steps(page).locator('time')).toHaveText(['23 December, 13:01', '09:00', '09:00', '09:00', '09:00']);
  // The date is not broken inside: it stands on one line.
  const lines = await steps(page)
    .locator('time')
    .first()
    .evaluate((el) => {
      const date = document.createRange();
      date.setStart(el.firstChild!, 0);
      date.setEnd(el.firstChild!, el.textContent!.indexOf(',') + 1);
      return date.getClientRects().length;
    });
  expect(lines).toBe(1);
});

test('R.C38 the run’s automation is a link to its page, and plain text once it is removed', async ({ page }) => {
  await openRun(page, 'own.done', 1);
  await fact(page, 'run', 'automation').getByRole('link', { name: 'own.done' }).click();
  await expect(card(page, 'runs')).toBeVisible();
  await expect(h1(page)).toHaveAccessibleName('finishes');

  await changed(page, '**/api/portal/automations/own.done', (body) => {
    body.state = 'removed';
  });
  await openRun(page, 'own.done', 1);
  await expect(steps(page)).toHaveCount(5);
  await page.waitForTimeout(300);
  await expect(fact(page, 'run', 'automation')).toHaveText('own.done');
  await expect(fact(page, 'run', 'automation').getByRole('link')).toHaveCount(0);
});

test('R.C38 loading, couldn’t load with try again, and no such run', async ({ page }) => {
  await page.goto(address(`own.done/runs/${id(1)}`, '&automations-on=1').replace('automations=runs', 'automations=slow'));
  await expect(main(page).locator('.automations__loading .automations__block')).toHaveCount(3);

  let down = true;
  await page.route(
    RUN,
    outlasting((route) => (down ? route.fulfill({ status: 502, body: 'bad gateway' }) : route.fallback())),
  );
  await openRun(page, 'own.done', 1);
  await expect(main(page)).toContainText('couldn\'t load the run');
  await expect(main(page)).toContainText('details');
  down = false;
  await button(page, 'try again').click();
  await expect(state(page)).toHaveText(/done/);

  await openRun(page, 'own.done', 99);
  await expect(main(page)).toContainText('no such run');
  await expect(main(page).getByRole('button')).toHaveCount(0);
});

test('R.C33 run now asks what the start takes, opens the run’s page, and the run ends while it is open', async ({ page }) => {
  await evening(page);
  const { reads, sent } = calls(page);
  // The run waits, as a start answers it, until it is let end.
  let ended = false;
  await page.route(RUN, outlasting((route) => route.fulfill({ json: answer(ended ? 'run-done' : 'run-started').body })));
  await open(page, 'own.done');
  await button(page, 'run now').click();
  await expect(dialog(page).getByRole('heading')).toHaveText('run now');
  await expect(dialog(page).locator('.automations__name')).toHaveText('own.done');
  await expect(inDialog(page, 'run now')).toBeDisabled();
  await dialog(page).getByLabel('how many').fill('11');
  await expect(dialog(page)).toContainText('allowed: 1 to 10');
  await expect(inDialog(page, 'run now')).toBeDisabled();
  await dialog(page).getByLabel('how many').fill('3');
  await inDialog(page, 'run now').click();

  await expect(page.locator('.automations__run')).toBeVisible();
  await expect(state(page)).toHaveText(/waiting/);
  await expect(h1(page)).toBeFocused();
  // A take left at its default is the server's to fill in.
  expect(sent.map((s) => [s.path, s.body])).toEqual([['automations/own.done/start', { input: { count: 3 } }]]);
  expect(sent[0].key).toMatch(/^[0-9a-f]{32}$/);
  await expect(card(page, 'steps')).toContainText('no steps yet');

  const base = await settled(page, reads);
  ended = true;
  await page.clock.fastForward(5_000);
  await expect(state(page)).toHaveText(/done/);
  await expect(steps(page)).toHaveCount(5);
  await expect(button(page, 'stop')).toHaveCount(0);
  // At the end once more, and then no more.
  await page.clock.fastForward(5_000);
  await expect.poll(() => reads.length).toBe(base + 2);
  await page.clock.fastForward(60_000);
  await page.waitForTimeout(500);
  expect(reads.length).toBe(base + 2);
});

test('R.C33 one start that takes nothing runs at the press; where several start by hand, which is asked', async ({ page }) => {
  const { sent } = calls(page);
  await open(page, 'own.long');
  await button(page, 'run now').click();
  await expect(page.locator('.automations__run')).toBeVisible();
  await expect(dialog(page)).toHaveCount(0);
  expect(sent[0].body).toBeNull();

  await open(page, 'own.two');
  await button(page, 'run now').click();
  await expect(dialog(page).getByLabel('start').locator('option')).toHaveText(['everything', 'one title']);
  await dialog(page).getByLabel('start').selectOption({ label: 'one title' });
  await inDialog(page, 'run now').click();
  await expect(page.locator('.automations__run')).toBeVisible();
  expect(sent[1].body).toEqual({ start: 'one', input: {} });
  expect(sent[1].key).not.toBe(sent[0].key);
});

test('R.C33 a start that is refused is said in the banner, and none is offered without a start by hand', async ({ page }) => {
  await open(page, 'own.long', '');
  await button(page, 'run now').click();
  await expect(refusal(page)).toContainText('automations off');

  // In the question, where one is asked.
  await open(page, 'own.pausing');
  await button(page, 'run now').click();
  await dialog(page).getByLabel('how many').fill('3');
  await inDialog(page, 'run now').click();
  await expect(dialog(page).locator('.nc-strip')).toContainText('paused');
  await inDialog(page, 'cancel').click();

  await page.route('**/api/portal/automations/own.done/start', outlasting((route) => route.fulfill({ status: 400, json: answer('start-value').body })));
  await open(page, 'own.done');
  await button(page, 'run now').click();
  await dialog(page).getByLabel('how many').fill('3');
  await inDialog(page, 'run now').click();
  await expect(dialog(page).locator('.nc-strip')).toContainText('allowed: 1 to 10');
  await inDialog(page, 'cancel').click();

  // The start went since the page was read.
  await page.route('**/api/portal/automations/own.done/start', outlasting((route) => route.fulfill({ status: 409, json: answer('start-no-hand').body })));
  await open(page, 'own.done');
  await button(page, 'run now').click();
  await dialog(page).getByLabel('how many').fill('3');
  await inDialog(page, 'run now').click();
  await expect(dialog(page).locator('.nc-strip')).toContainText('start by hand: none');
  await inDialog(page, 'cancel').click();

  await changed(page, '**/api/portal/automations/own.done', (body) => {
    body.definition.starts = body.definition.starts.filter((s: { kind: string }) => s.kind !== 'hand');
  });
  await open(page, 'own.done');
  await expect(card(page, 'runs')).toBeVisible();
  await expect(button(page, 'run now')).toHaveCount(0);
});

test('R.C33 a press that gets no answer is sent again with its key; the next press has a new one', async ({ page }) => {
  const { sent } = calls(page);
  let lost = 1;
  await page.route('**/api/portal/automations/own.long/start', outlasting((route) => (lost-- > 0 ? route.abort() : route.fallback())));
  await open(page, 'own.long');
  await button(page, 'run now').click();
  await expect(page.locator('.automations__run')).toBeVisible();
  expect(sent).toHaveLength(2);
  expect(sent[1].key).toBe(sent[0].key);

  await open(page, 'own.long');
  await button(page, 'run now').click();
  await expect(page.locator('.automations__run')).toBeVisible();
  expect(sent).toHaveLength(3);
  expect(sent[2].key).not.toBe(sent[0].key);
});

test('R.C33 stop asks first, with its lines; then the page says who stopped it', async ({ page }) => {
  const { sent } = calls(page);
  await openRun(page, 'own.pausing', 6);
  await expect(state(page)).toHaveText(/paused/);
  await button(page, 'stop').click();
  await expect(dialog(page).getByRole('heading')).toHaveText('stop run');
  await expect(dialog(page).locator('dt')).toHaveText(['begun actions', 'retiring']);
  await expect(dialog(page).locator('dd')).toHaveText(['continue', 'stops']);
  await inDialog(page, 'cancel').click();
  expect(sent).toEqual([]);

  await button(page, 'stop').click();
  await inDialog(page, 'stop').click();
  await expect(dialog(page)).toHaveCount(0);
  await expect(state(page)).toHaveText(/stopped/);
  await expect(fact(page, 'run', 'reason')).toHaveText('by an adminfirst');
  await expect(button(page, 'stop')).toHaveCount(0);
  await expect(h1(page)).toBeFocused();
  expect(sent.map((s) => s.path)).toEqual([`automation-runs/${id(6)}/stop`]);
  expect(sent[0].key).toMatch(/^[0-9a-f]{32}$/);
});

test('R.C33 a run that is being stopped names who, and offers no stop', async ({ page }) => {
  await page.route(RUN, outlasting((route) => route.fulfill({ json: answer('run-stop').body })));
  await openRun(page, 'own.pausing', 6);
  await expect(state(page)).toHaveText(/paused/);
  await expect(fact(page, 'run', 'reason')).toHaveText('by an adminfirst');
  await expect(button(page, 'stop')).toHaveCount(0);
});

test('R.C33 a run that ends in the moment of stop: the page shows what it came to, without an error', async ({ page }) => {
  // No file holds a stop answered by a run that had just ended: the done run.
  for (const stop of [{ status: 200, json: answer('run-done').body }, { status: 409, json: answer('run-stop-ended').body }]) {
    let ended = false;
    await page.unroute(RUN);
    await page.route(
      RUN,
      outlasting((route) => {
        if (route.request().method() === 'POST') {
          ended = true;
          return route.fulfill(stop);
        }
        return ended ? route.fulfill({ json: answer('run-done').body }) : route.fallback();
      }),
    );
    await openRun(page, 'own.done', 2);
    await button(page, 'stop').click();
    await inDialog(page, 'stop').click();
    await expect(dialog(page)).toHaveCount(0);
    await expect(state(page)).toHaveText(/done/);
    await expect(refusal(page)).toHaveCount(0);
    await expect(main(page).locator('.nc-strip')).toHaveCount(0);
  }
});

test('R.C38 a run is read again while it is seen, and not while the tab is hidden', async ({ page }) => {
  await evening(page);
  const { reads } = calls(page);
  await openRun(page, 'own.done', 2);
  await expect(state(page)).toHaveText(/running/);
  const base = await settled(page, reads);
  await page.clock.fastForward(5_000);
  await expect.poll(() => reads.length).toBe(base + 1);
  await page.waitForTimeout(500);
  await hidden(page, true);
  await page.clock.fastForward(60_000);
  await page.waitForTimeout(500);
  expect(reads.length).toBe(base + 1);
  await hidden(page, false);
  await expect.poll(() => reads.length).toBe(base + 2);
});

// No file holds 5,000 steps: the going run's one, as often as asked for, the
// newest first. grown is how many began since the page was opened.
function manySteps(page: Page, count: number) {
  const grown = { by: 0 };
  return changed(page, RUN, (body, at) => {
    const one = answer('run-going').body.steps[0];
    const total = count + grown.by;
    const limit = Number(at.searchParams.get('limit'));
    const offset = Number(at.searchParams.get('offset'));
    body.total = total;
    body.steps = Array.from({ length: Math.max(0, Math.min(limit, total - offset)) }, (_, i) => {
      const n = total - offset - i;
      return { ...one, path: `s0:${n}`, visit: n, name: `step ${n}`, title: `step ${n}`, state: 'done' };
    });
    body.next = offset + limit < total ? offset + limit : undefined;
  }).then(() => grown);
}

test('R.C38 the pages of steps go on by next, not by the count of rows', async ({ page }) => {
  // No file holds a page in which a time has no row: it is counted all the same.
  const asked: number[] = [];
  await changed(page, RUN, (body, at) => {
    const one = answer('run-done').body.steps[0];
    const offset = Number(at.searchParams.get('offset'));
    asked.push(offset);
    body.total = 100;
    body.steps = Array.from({ length: offset ? 50 : 49 }, (_, i) => ({ ...one, path: `s0:${100 - offset - i}`, title: `step ${100 - offset - i}` }));
    body.next = offset ? undefined : 50;
  });
  await openRun(page, 'own.done', 1);
  await expect(steps(page)).toHaveCount(49);
  await expect(shown(page)).toContainText('50 of 100');
  asked.length = 0;
  await button(page, 'show more').click();
  await expect(steps(page)).toHaveCount(99);
  expect(asked.at(-1)).toBe(50);
  await expect(shown(page)).toHaveText('99 of 99');
  await expect(button(page, 'show more')).toHaveCount(0);
});

test('R.C38 5,000 steps: 50 rows, “show more” adds 50, and rows that come meanwhile move nothing under the reader', async ({ page }) => {
  await evening(page);
  const grown = await manySteps(page, 5_000);
  const { reads } = calls(page);
  await openRun(page, 'own.done', 2);
  await expect(steps(page)).toHaveCount(50);
  await expect(shown(page)).toContainText('50 of 5,000');

  const named = (name: string) => steps(page).filter({ has: page.getByText(name, { exact: true }) });
  const top = async (of: Locator) => (await of.boundingBox())!.y;
  await button(page, 'show more').scrollIntoViewIfNeeded();
  const last = await top(named('step 4951'));
  grown.by = 3;
  await button(page, 'show more').click();
  await expect(steps(page)).toHaveCount(103);
  await expect(shown(page)).toContainText('103 of 5,003');
  expect(Math.abs((await top(named('step 4951'))) - last)).toBeLessThan(2);

  // Under the pointer: a row stays where it is, open, when others come.
  await named('step 4960').scrollIntoViewIfNeeded();
  await toggle(page, named('step 4960')).click();
  await named('step 4960').hover();
  const held = await top(named('step 4960'));
  const before = reads.length;
  grown.by = 5;
  await page.clock.fastForward(5_000);
  await expect(named('step 5005')).toHaveCount(1);
  expect(reads.length).toBeGreaterThan(before);
  expect(Math.abs((await top(named('step 4960'))) - held)).toBeLessThan(2);
  await expect(opened(page)).toHaveCount(1);
  // No read asks for more than the server gives at once.
  expect(reads.every((q) => Number(new URLSearchParams(q).get('limit')) <= 100)).toBe(true);
});

test('R.C38 an automation’s page: its runs, its last run and its next', async ({ page }) => {
  await evening(page);
  await open(page, 'own.done');
  await expect(fact(page, 'automation', 'last run')).toHaveText('1 March 2026, 09:00');
  await expect(fact(page, 'automation', 'next run')).toHaveText('in 30 days');
  await expect(card(page, 'runs').getByRole('columnheader')).toHaveText(['started', 'started by', 'state', 'took']);
  await expect(runs(page)).toHaveCount(3);
  await expect(runs(page).first().locator('.nc-dt__cell')).toHaveText(['1 March 2026, 09:00', 'by handfirst', /done/, '2 s']);
  await expect(runs(page).nth(1).locator('.nc-dt__cell').nth(1)).toHaveText('schedule');
  await expect(shown(page)).toHaveText('3 of 3');
  await runs(page).first().getByText('by hand').click();
  await expect(page.locator('.automations__run')).toBeVisible();
  await expect(fact(page, 'run', 'automation')).toHaveText('own.done');
  await expect(state(page)).toHaveText(/done/);
});

test('R.C38 an automation’s runs: none; why one ended and how far it got; couldn’t load', async ({ page }) => {
  await open(page, 'own.two');
  await expect(card(page, 'runs')).toContainText('no runs yet');
  await expect(fact(page, 'automation', 'last run')).toHaveText('—');
  await expect(fact(page, 'automation', 'next run')).toHaveCount(0);

  // No file holds a stopped or a campaign's run in a list.
  await changed(page, '**/api/portal/automations/own.done/runs*', (body) => {
    Object.assign(body.runs[0], { state: 'stopped', reason: 'by-admin', stoppedBy: 'second', progress: { done: 40, of: 1200 } });
    Object.assign(body.runs[1], { state: 'running', ended: undefined, startKind: 'schedule' });
  });
  await open(page, 'own.done');
  await expect(card(page, 'runs').getByRole('columnheader')).toHaveText(['started', 'started by', 'state', 'took', 'progress']);
  await expect(runs(page).first().locator('.nc-dt__cell').nth(2)).toHaveText(/stopped.*by an admin/);
  await expect(runs(page).first().locator('.nc-dt__cell').nth(4)).toHaveText('40 of 1,200');
  await expect(runs(page).nth(1).locator('.nc-dt__cell')).toHaveText([/March/, 'schedule', /running/, '—', '—']);

  let down = true;
  await page.route('**/api/portal/automations/own.long/runs*', outlasting((route) => (down ? route.fulfill({ status: 500, body: '' }) : route.fallback())));
  await open(page, 'own.long');
  await expect(card(page, 'runs').getByRole('button', { name: 'try again' })).toBeVisible();
  await expect(card(page, 'runs')).toContainText('couldn\'t load the runs');
  down = false;
  await card(page, 'runs').getByRole('button', { name: 'try again' }).click();
  await expect(runs(page)).toHaveCount(1);
  await expect(card(page, 'runs').locator('.nc-strip')).toHaveCount(0);
});

test('R.C38 more runs than 50: “show more” adds 50 under those shown, and what is at hand stays put', async ({ page }) => {
  // No file holds 120 runs: the done one, as often as asked for.
  const grown = { by: 0 };
  await changed(page, '**/api/portal/automations/own.done/runs*', (body, at) => {
    const one = body.runs[0];
    const total = 120 + grown.by;
    const offset = Number(at.searchParams.get('offset'));
    body.total = total;
    body.runs = Array.from({ length: Math.min(50, total - offset) }, (_, i) => ({ ...one, id: id(1000 + total - offset - i), startedBy: `run ${total - offset - i}` }));
  });
  await open(page, 'own.done');
  await expect(runs(page)).toHaveCount(50);
  await expect(shown(page)).toContainText('50 of 120');
  const named = (name: string) => runs(page).filter({ has: page.getByText(name, { exact: true }) });
  await button(page, 'show more').scrollIntoViewIfNeeded();
  const last = (await named('run 71').boundingBox())!.y;
  grown.by = 2;
  await button(page, 'show more').click();
  await expect(runs(page)).toHaveCount(102);
  await expect(shown(page)).toContainText('102 of 122');
  expect(Math.abs((await named('run 71').boundingBox())!.y - last)).toBeLessThan(2);
  await button(page, 'show more').click();
  await expect(runs(page)).toHaveCount(122);
  await expect(button(page, 'show more')).toHaveCount(0);
});

test('R.C38 the list says each automation’s last run: its state, and how long ago it began', async ({ page }) => {
  await evening(page);
  await changed(page, '**/api/portal/automations', (body) => {
    Object.assign(body.automations[0], { lastRun: null });
  });
  await open(page);
  await expect(main(page).getByRole('columnheader', { name: 'last run' })).toBeVisible();
  const row = (name: string) => main(page).getByRole('row').filter({ has: page.getByText(name, { exact: true }) });
  await expect(row('own.done').locator('.automations__last')).toHaveText('done9 hours ago');
  await expect(row('own.failing').locator('.automations__last')).toContainText('failed');
  // The first of the list, which was made to have none.
  await expect(row('own.leaving').locator('.nc-dt__cell').last()).toHaveText('—');
});

test('R.C33 by keyboard alone: run now, a step opened, and stop', async ({ page }) => {
  await open(page, 'own.done');
  await tabTo(page, button(page, 'run now'));
  await page.keyboard.press('Enter');
  await tabTo(page, dialog(page).getByLabel('how many'));
  await page.keyboard.type('3');
  await page.keyboard.press('Enter');
  await expect(page.locator('.automations__run')).toBeVisible();
  await expect(h1(page)).toBeFocused();

  await openRun(page, 'own.done', 5);
  await tabTo(page, toggle(page, steps(page).first()));
  await page.keyboard.press('Enter');
  await expect(opened(page)).toHaveCount(1);
  await openRun(page, 'own.done', 2);
  await tabTo(page, button(page, 'stop'));
  await page.keyboard.press('Enter');
  await tabTo(page, inDialog(page, 'stop'));
  await page.keyboard.press('Enter');
  await expect(state(page)).toHaveText(/stopped/);
  await expect(h1(page)).toBeFocused();
});

test('R.C38 at a phone’s width: an automation’s runs, a run and stop', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const wide = () => main(page).evaluate((el) => Array.from(el.querySelectorAll('*')).filter((e) => e.getBoundingClientRect().right > 391 && !e.closest('pre')).length);
  await open(page, 'own.done');
  await expect(runs(page)).toHaveCount(3);
  await expect(button(page, 'run now')).toBeVisible();
  expect(await wide()).toBe(0);
  await runs(page).first().getByRole('link').click();
  await expect(steps(page)).toHaveCount(5);
  expect(await wide()).toBe(0);
  await openRun(page, 'own.done', 2);
  await button(page, 'stop').click();
  await inDialog(page, 'stop').click();
  await expect(state(page)).toHaveText(/stopped/);
  expect(await wide()).toBe(0);
});
