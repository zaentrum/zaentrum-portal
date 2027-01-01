// R.C51: a flow tested from the editor and from an automation's page, in a real
// browser: what is sent, what stands on the test's page, and what happens after
// a late or a refused answer. The mock goes through its flow as the server does
// (harness/mock-test.mjs); what it can't make is made of an answer on its way
// to the page, and says so where it is done.
import { createRequire } from 'node:module';
import { expect, outlasting, test, type Page, type Route } from './test';

test.use({ timezoneId: 'UTC' });

const EDIT = 'own.flow/edit';
const testId = (n: number) => `7e57${String(n).padStart(28, '0')}`;
const pastId = (n: number) => `9a57${String(n).padStart(28, '0')}`;
const address = (path: string, mode = '1', query = '') => `/?view=shell&at=${encodeURIComponent(`/automations/${path}`)}&test=${mode}${query}`;
const open = (page: Page, path = EDIT, mode = '1', query = '') => page.goto(address(path, mode, query));

const main = (page: Page) => page.getByRole('main');
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const testButton = (page: Page) => main(page).getByRole('button', { name: 'test', exact: true });
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const dialog = (page: Page) => page.getByRole('dialog');
const send = (page: Page) => dialog(page).getByRole('button', { name: 'test', exact: true });
const card = (page: Page, name: string) => main(page).locator('section.automations__card').filter({ has: page.getByRole('heading', { level: 2, name, exact: true }) });
const strip = (page: Page, name: string) => main(page).locator('.automations__strip dt', { hasText: new RegExp(`^${name}$`) }).locator('xpath=following-sibling::dd[1]');
const state = (page: Page) => main(page).locator('.automations__heading .nc-status').first();
const refusal = (page: Page) => page.locator('.automations__seen .nc-banner, .automations__seen [role="alert"], .automations__seen .nc-strip').first();
const answerField = (page: Page) => main(page).getByRole('textbox', { name: 'answer', exact: true });
// A step's card below the drawing, by a press on its card of the drawing.
const choose = async (page: Page, step: string) => {
  await main(page).locator(`[data-nc-card="${step}"]`).click();
  await expect(main(page).locator('#automations-step')).toBeVisible();
};
const stepCard = (page: Page) => main(page).locator('section.automations__card').filter({ has: page.locator('#automations-step') });
const stepFact = (page: Page, name: string) => stepCard(page).locator('dt', { hasText: new RegExp(`^${name}$`) }).locator('xpath=following-sibling::dd[1]');

// Which test's page stands: the run that was read last. The harness's router
// keeps no address.
const reading = new WeakMap<Page, string[]>();
test.beforeEach(({ page }) => {
  const reads: string[] = [];
  reading.set(page, reads);
  page.on('request', (req) => {
    const run = /\/api\/portal\/automation-runs\/([^/?]+)\?.*drawing=/.exec(req.url());
    if (run) reads.push(run[1]);
  });
});
const onTest = async (page: Page, n: number) => {
  await expect.poll(() => reading.get(page)!.at(-1)).toBe(testId(n));
  await expect(main(page).locator('.automations__heading')).toContainText('test');
};
// Whether a test was opened at all.
const opened = (page: Page) => reading.get(page)!.length > 0;

// What was sent, in its order: the path, the method and the body as it went.
function sending(page: Page) {
  const sent: { method: string; path: string; body: string | null }[] = [];
  page.on('request', (req) => {
    const url = new URL(req.url());
    if (!url.pathname.startsWith('/api/portal/automation') || req.method() === 'GET') return;
    sent.push({ method: req.method(), path: url.pathname.slice('/api/portal/'.length), body: req.postData() });
  });
  const tests = () => sent.filter((s) => s.path.endsWith('/test')).map((s) => JSON.parse(s.body!) as Record<string, any>);
  return { sent, tests };
}

const release = (page: Page) => page.evaluate(() => fetch('/api/portal/mock-release'));

// An answer of the mock's, changed on its way to the page.
const changed = (page: Page, url: string, change: (body: any) => void) =>
  page.route(
    url,
    outlasting(async (route: Route) => {
      if (route.request().method() !== 'GET') return route.fallback();
      const response = await route.fetch();
      const body = await response.json();
      change(body);
      await route.fulfill({ response, json: body });
    }),
  );

// From the editor to the test's page, where the form has nothing to fill in but
// is asked for, as there are past runs.
async function testDraft(page: Page) {
  await testButton(page).click();
  await send(page).click();
  await expect(state(page)).toHaveText('done');
}

test('R.C51: the draft is tested by its revision, and its result stands on the flow, marked test', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testButton(page).click();
  await expect(dialog(page)).toContainText('test weekly tidy');
  await expect(dialog(page).getByLabel('input')).toHaveValue('typed');
  await expect(dialog(page).getByLabel('count')).toHaveValue('3');
  // One start: none is asked for.
  await expect(dialog(page).getByLabel('start', { exact: true })).toHaveCount(0);
  await send(page).click();
  await onTest(page, 1);
  expect(tests()).toEqual([{ revision: 3, input: {} }]);
  await expect(h1(page)).toHaveAccessibleName('weekly tidy');
  await expect(main(page).locator('.automations__heading')).toContainText('test');
  await expect(state(page)).toHaveText('done');
  await expect(strip(page, 'version')).toHaveText('draft');
  await expect(strip(page, 'not called')).toHaveText('7');
  await expect(strip(page, 'past run')).toHaveCount(0);
  await expect(button(page, 'run again')).toHaveCount(0);
  await expect(button(page, 'stop')).toHaveCount(0);
  await expect(button(page, 'edit')).toBeVisible();
  // The first that wasn't called is selected, with the command, what it would
  // have been given and its plan's answer.
  await expect(stepCard(page)).toContainText('not called');
  // Once for its plan and once for the command itself.
  await expect(stepFact(page, 'command')).toHaveText(['catalog queue', 'catalog queue']);
  await expect(stepCard(page).getByLabel('given')).toContainText('search: new');
  await expect(stepCard(page).getByLabel('answer').first()).toContainText('queueable');
  await button(page, 'edit').click();
  await expect(main(page).getByRole('button', { name: 'publish' })).toBeVisible();
});

test('R.C51: the version an automation’s page shows is tested by its number', async ({ page }) => {
  const { tests } = sending(page);
  await open(page, 'zaentrum.tidy');
  await testDraft(page);
  expect(tests()).toEqual([{ version: 2, input: {} }]);
  await expect(strip(page, 'version')).toHaveText('2');
  // Nothing of a shipped one is edited.
  await expect(button(page, 'edit')).toHaveCount(0);
  await button(page, 'open').click();
  await expect(button(page, 'run now')).toBeVisible();
  await expect(testButton(page)).toBeVisible();
});

test('R.C51: without past runs, fields or a second start one press asks', async ({ page }) => {
  const { tests } = sending(page);
  await changed(page, '**/api/portal/automations/own.flow/draft', (body) => {
    body.code = body.code.replace(/ {4}takes:\n(?: {6}.*\n)+/, '');
  });
  await open(page, EDIT, 'none');
  await testButton(page).click();
  await expect(state(page)).toHaveText('done');
  await expect(dialog(page)).toHaveCount(0);
  expect(tests()).toEqual([{ revision: 3, input: {} }]);
});

test('R.C51: a past run’s input is sent in place of a typed one, and the test says which', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testButton(page).click();
  await dialog(page).getByLabel('input').selectOption('past');
  await expect(dialog(page).getByLabel('count')).toHaveCount(0);
  const past = dialog(page).getByLabel('past run');
  await expect(past.locator('option')).toHaveText([/09:00, by-hand, failed$/, /09:00, by-hand, done$/]);
  await past.selectOption(pastId(1));
  await send(page).click();
  await onTest(page, 1);
  expect(tests()).toEqual([{ revision: 3, run: pastId(1) }]);
  // Its answers stand in for what isn't called, each said to be its.
  await expect(strip(page, 'not called')).toHaveText('6');
  await expect(strip(page, 'past run').getByRole('link')).toHaveAttribute('href', new RegExp(`/runs/${pastId(1)}$`));
  await choose(page, 'queue');
  await expect(stepFact(page, 'from')).toHaveText('past run');
  // Once more: the same past run.
  await testButton(page).click();
  await expect.poll(() => tests().length).toBe(2);
  expect(tests()[1]).toEqual({ revision: 3, run: pastId(1) });
});

test('R.C51: an answer typed at a step that wasn’t called goes with the next test, and the path goes on', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testDraft(page);
  await choose(page, 'queue');
  await answerField(page).fill('{"message": "typed"');
  await expect(stepCard(page)).toContainText('value: not allowed');
  // What has a fault isn't sent: there is no test while it stands.
  await expect(testButton(page)).toBeDisabled();
  await answerField(page).fill('{"message": "typed", "n": 12345678901234567890}');
  await expect(stepCard(page)).not.toContainText('value: not allowed');
  await testButton(page).click();
  await onTest(page, 2);
  await expect(h1(page)).toBeFocused();
  const sent = tests()[1];
  expect(sent).toMatchObject({ revision: 3, input: {} });
  expect(Object.keys(sent.answers)).toEqual(['queue']);
  await choose(page, 'queue');
  await expect(stepFact(page, 'from')).toHaveText('typed');
  // Typed stays in its field while the page is open.
  await expect(answerField(page)).toHaveValue('{"message": "typed", "n": 12345678901234567890}');
  // The next step of the path is the one that ends it now.
  await choose(page, 'noted');
  await expect(stepCard(page)).toContainText('not called');
  await answerField(page).fill('1');
  await testButton(page).click();
  await onTest(page, 3);
  expect(Object.keys(tests()[2].answers).sort()).toEqual(['noted', 'queue']);
  // What was typed stands in its field alone: the card says it once.
  await choose(page, 'noted');
  await expect(stepFact(page, 'from')).toHaveText('typed');
  await expect(stepCard(page).getByLabel('answer', { exact: true })).toHaveCount(1);
  await expect(answerField(page)).toHaveValue('1');
});

test('R.C51: the number typed keeps all of its digits', async ({ page }) => {
  const { sent } = sending(page);
  await open(page);
  await testDraft(page);
  await choose(page, 'queue');
  await answerField(page).fill('{"n":12345678901234567890}');
  await testButton(page).click();
  await expect.poll(() => sent.filter((s) => s.path.endsWith('/test')).length).toBe(2);
  expect(sent.filter((s) => s.path.endsWith('/test'))[1].body).toContain('"answers":{"queue":{"answer":{"n":12345678901234567890}}}');
});

test('R.C51: a question by its choices, a wait by its fact’s fields, a script’s calls one by one, an automation inside', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testDraft(page);

  await choose(page, 'sure');
  const answer = stepCard(page).getByRole('combobox', { name: 'answer' });
  await expect(answer.locator('option')).toHaveText(['—', 'yes', 'no', 'late']);
  await answer.selectOption('yes');

  await choose(page, 'ready');
  await expect(stepCard(page).getByLabel('given')).toContainText('catalog.package.ready');
  await stepCard(page).getByLabel('itemId').fill('title-1');
  await stepCard(page).getByLabel('rungs').fill('2');
  await stepCard(page).getByLabel('hdr').selectOption('true');

  await choose(page, 'sweep');
  // Two calls are asked for one after the other: the first alone so far.
  await expect(answerField(page)).toHaveCount(1);
  await answerField(page).fill('{"message":"one"}');

  await choose(page, 'label');
  await expect(stepFact(page, 'automation')).toHaveText('own.inner');
  await expect(stepCard(page).getByLabel('given')).toContainText('title: queued');
  await answerField(page).fill('{"id":"inner"}');

  await testButton(page).click();
  await onTest(page, 2);
  expect(tests()[1].answers).toEqual({
    sure: { exit: 'yes' },
    ready: { answer: { itemId: 'title-1', rungs: 2, hdr: true } },
    sweep: { calls: [{ answer: { message: 'one' } }] },
    label: { answer: { id: 'inner' } },
  });
  // The second call of the script, after the one that was answered.
  await choose(page, 'sweep');
  await expect(answerField(page)).toHaveCount(2);
  await expect(answerField(page).first()).toHaveValue('{"message":"one"}');
  await expect(answerField(page).nth(1)).toHaveValue('');
  await answerField(page).nth(1).fill('{"message":"two"}');
  await testButton(page).click();
  await onTest(page, 3);
  expect(tests()[2].answers.sweep).toEqual({ calls: [{ answer: { message: 'one' } }, { answer: { message: 'two' } }] });
  await choose(page, 'sweep');
  await expect(stepCard(page)).not.toContainText('not called');
});

test('R.C51: in a loop and in a branch a step that wasn’t called is one field for all its times', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testDraft(page);
  await main(page).getByRole('tab', { name: 'steps' }).click();
  const rows = main(page).locator('.automations__steps tbody tr[data-key]');
  await expect(rows.filter({ hasText: 'hold back' }).filter({ hasText: 'not called' })).toHaveCount(2);
  // Each that wasn't called stands open.
  const details = main(page).locator('.automations__steps tr[data-nc-details]');
  await expect(details.filter({ hasText: 'catalog queue' }).getByRole('textbox', { name: 'answer' }).first()).toBeVisible();
  // Nothing stands open that is empty: a script's own row has nothing to open.
  expect(await details.evaluateAll((all) => all.filter((tr) => tr.textContent!.trim() === '' && !tr.querySelector('textarea, select, input')).length)).toBe(0);
  const loop = rows.filter({ hasText: 'hold back' }).filter({ hasText: 'not called' });
  const first = loop.first().locator('xpath=following-sibling::tr[1]').getByRole('textbox', { name: 'answer' });
  const second = loop.nth(1).locator('xpath=following-sibling::tr[1]').getByRole('textbox', { name: 'answer' });
  await first.fill('{"held":1}');
  await expect(second).toHaveValue('{"held":1}');
  await testButton(page).click();
  await onTest(page, 2);
  expect(tests()[1].answers).toEqual({ hold: { answer: { held: 1 } } });
});

test('R.C51: each kind of start has its own form, and only what it takes is sent', async ({ page }) => {
  const { tests } = sending(page);
  await open(page, 'zaentrum.tidy', '1', '&starts=1');
  await testButton(page).click();
  const start = dialog(page).getByLabel('start', { exact: true });
  await expect(start.locator('option')).toHaveText(['by-hand', 'settled', 'every night', 'after a failure', 'from another']);
  const press = async () => {
    const before = tests().length;
    await send(page).click();
    await expect.poll(() => tests().length).toBe(before + 1);
    await onTest(page, before + 1);
    await button(page, 'open').click();
    await testButton(page).click();
    return tests()[before];
  };

  await dialog(page).getByLabel('count').fill('');
  await expect(send(page)).toBeDisabled();
  await dialog(page).getByLabel('count').fill('5');
  expect(await press()).toEqual({ version: 2, start: 'by-hand', input: { count: 5 } });

  // A fact's fields, filled with the example its schema brings.
  await start.selectOption('on-settled');
  await expect(dialog(page).getByLabel('itemId')).toHaveValue('title-1');
  await expect(dialog(page).getByLabel('outcome')).toHaveValue('"kept"');
  await expect(dialog(page).getByLabel('bytes')).toHaveValue('1200');
  await dialog(page).getByLabel('bytes').fill('many');
  await expect(send(page)).toBeDisabled();
  await expect(dialog(page)).toContainText('value: not allowed');
  await dialog(page).getByLabel('bytes').fill('7');
  await dialog(page).getByLabel('outcome').selectOption('"retired"');
  expect(await press()).toEqual({ version: 2, start: 'on-settled', input: { itemId: 'title-1', outcome: 'retired', bytes: 7 } });

  await start.selectOption('nightly');
  await expect(dialog(page).getByRole('textbox')).toHaveCount(0);
  expect(await press()).toEqual({ version: 2, start: 'nightly' });

  await start.selectOption('after-failure');
  await dialog(page).getByLabel('reason').fill('refused');
  await dialog(page).getByLabel('run').fill('r1');
  expect(await press()).toEqual({ version: 2, start: 'after-failure', input: { run: 'r1', reason: 'refused' } });

  await start.selectOption('from-another');
  await expect(send(page)).toBeDisabled();
  await dialog(page).getByLabel('title').fill('a title');
  expect(await press()).toEqual({ version: 2, start: 'from-another', input: { title: 'a title' } });
  // What was chosen and typed stays while the page is open.
  await expect(start).toHaveValue('from-another');
  await expect(dialog(page).getByLabel('title')).toHaveValue('a title');
});

test('R.C51: a draft that isn’t saved is saved first, and the press is of the revision that save made', async ({ page }) => {
  const { sent } = sending(page);
  await open(page);
  await main(page).getByRole('tab', { name: 'code', exact: true }).click();
  const code = main(page).getByRole('textbox', { name: 'code' });
  await code.click();
  await page.keyboard.press('ControlOrMeta+ArrowUp');
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await page.keyboard.type('# typed just now');
  await testButton(page).click();
  await send(page).click();
  await onTest(page, 1);
  expect(sent.map((s) => `${s.method} ${s.path}`)).toEqual(['PUT automations/own.flow/draft', 'POST automations/own.flow/test']);
  expect(JSON.parse(sent[0].body!).code).toContain('# typed just now');
  expect(JSON.parse(sent[1].body!).revision).toBe(4);
});

test('R.C51: a draft that can’t be saved is not tested, and the page says so', async ({ page }) => {
  const { tests } = sending(page);
  await page.route('**/api/portal/automations/own.flow/draft', (route) => (route.request().method() === 'PUT' ? route.fulfill({ status: 502, body: 'bad gateway' }) : route.fallback()));
  await open(page);
  await main(page).getByRole('tab', { name: 'code', exact: true }).click();
  await main(page).getByRole('textbox', { name: 'code' }).click();
  await page.keyboard.press('ControlOrMeta+ArrowUp');
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await page.keyboard.type('# typed');
  await testButton(page).click();
  await expect(main(page)).toContainText('draft: not saved');
  await expect(dialog(page)).toHaveCount(0);
  expect(tests()).toEqual([]);
});

test('R.C51: test is off with a fault in the code, on with problems', async ({ page }) => {
  await open(page);
  await expect(testButton(page)).toBeEnabled();
  await main(page).getByRole('tab', { name: 'code', exact: true }).click();
  const code = main(page).getByRole('textbox', { name: 'code' });
  await code.click();
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.type('flow: 1\nnonsense');
  await expect(main(page)).toContainText('fault');
  await expect(testButton(page)).toBeDisabled();
  await page.keyboard.press('ControlOrMeta+a');
  // A step that leads to none: a problem.
  await page.keyboard.insertText('flow: 1\ntitle: t\nstarts:\n  - id: h\n    kind: hand\n    next: a\nsteps:\n  - id: a\n    kind: action\n    command: catalog find\n    next: nowhere\n');
  await expect(main(page)).toContainText('problems');
  await expect(testButton(page)).toBeEnabled();
});

test('R.C51: each refusal keeps the form with what was chosen, and comes into view', async ({ page }) => {
  const words: [string, string][] = [
    ['full', 'tests: 3 running'],
    ['large', 'input: too large'],
    ['gone', 'no such run'],
    ['cut', 'log: cleared'],
    ['off', 'automations off'],
    ['where', 'where: not met'],
    ['unknown', 'test: failed'],
  ];
  for (const [mode, said] of words) {
    await open(page, EDIT, mode);
    await testButton(page).click();
    await dialog(page).getByLabel('count').fill('9');
    await send(page).click();
    await expect(refusal(page), mode).toContainText(said);
    await expect(page.locator('.automations__seen')).toBeFocused();
    await expect(dialog(page).getByLabel('count'), mode).toHaveValue('9');
    await expect(send(page), mode).toBeEnabled();
    expect(opened(page), mode).toBe(false);
  }
  // The code of one that has no word stands under details.
  await dialog(page).getByText('details').click();
  await expect(dialog(page)).toContainText('brand-new');
});

test('R.C51: a test of one’s own that goes on can be opened and stopped from the form', async ({ page }) => {
  const { sent, tests } = sending(page);
  await open(page, EDIT, 'goes-on');
  await testButton(page).click();
  await send(page).click();
  await expect(refusal(page)).toContainText('test: running');
  await expect(dialog(page).getByRole('link', { name: 'open' })).toHaveAttribute('href', new RegExp(`/tests/${testId(1)}$`));
  await dialog(page).getByRole('button', { name: 'stop' }).click();
  await expect(page.locator('.automations__seen')).toHaveCount(0);
  await expect(send(page)).toBeFocused();
  expect(sent.at(-1)!.path).toBe(`automation-runs/${testId(1)}/stop`);
  await send(page).click();
  await onTest(page, 2);
  expect(tests()).toHaveLength(2);
});

test('R.C51: where the draft was saved over meanwhile the refusal says by whom, and the editor takes theirs', async ({ page }) => {
  const { tests } = sending(page);
  await open(page, EDIT, 'moved');
  await testButton(page).click();
  await send(page).click();
  await expect(refusal(page)).toContainText('changed by second');
  expect(tests()[0].revision).toBe(3);
  // What the server holds is read; the next press is of that.
  await send(page).click();
  await onTest(page, 1);
  expect(tests().map((t) => t.revision)).toEqual([3, 4]);
});

test('R.C51: an answer of a step that is gone from the draft is dropped, and counted', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testDraft(page);
  await choose(page, 'queue');
  await answerField(page).fill('1');
  await choose(page, 'sure');
  await stepCard(page).getByRole('combobox', { name: 'answer' }).selectOption('no');
  await button(page, 'edit').click();
  await main(page).getByRole('tab', { name: 'code', exact: true }).click();
  const code = main(page).getByRole('textbox', { name: 'code' });
  await code.click();
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.insertText('flow: 1\ntitle: weekly tidy\nstarts:\n  - id: by-hand\n    kind: hand\n    next: queue\nsteps:\n  - id: queue\n    kind: action\n    command: catalog queue\n');
  await testButton(page).click();
  await expect(dialog(page).locator('dt', { hasText: 'answers dropped' }).locator('xpath=following-sibling::dd[1]')).toHaveText('1');
  await send(page).click();
  await onTest(page, 2);
  expect(tests()[1].answers).toEqual({ queue: { answer: 1 } });
});

test('R.C51: a step gone while the form is open is counted before anything is sent without it', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testDraft(page);
  await choose(page, 'sure');
  await stepCard(page).getByRole('combobox', { name: 'answer' }).selectOption('no');
  await button(page, 'edit').click();
  await testButton(page).click();
  await expect(send(page)).toBeEnabled();
  // Another saves the draft without the step the answer is of.
  await page.evaluate(() =>
    fetch('/api/portal/automations/own.flow/draft', {
      method: 'PUT',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ revision: 3, code: 'flow: 1\ntitle: weekly tidy\nstarts:\n  - id: by-hand\n    kind: hand\n    next: queue\nsteps:\n  - id: queue\n    kind: action\n    command: catalog queue\n' }),
    }),
  );
  await send(page).click();
  await expect(refusal(page)).toContainText('changed by');
  expect(tests()).toHaveLength(2);
  // Theirs is read: the press says what is dropped, and asks nothing yet.
  const dropped = dialog(page).locator('dt', { hasText: 'answers dropped' }).locator('xpath=following-sibling::dd[1]');
  await send(page).click();
  await expect(dropped).toHaveText('1');
  expect(tests()).toHaveLength(2);
  await send(page).click();
  await onTest(page, 2);
  expect(tests()[2]).toEqual({ revision: 4, input: {} });
});

test('R.C51: a test that goes on is read again and stops by one press', async ({ page }) => {
  const { sent } = sending(page);
  await open(page, EDIT, 'runs');
  await testButton(page).click();
  await send(page).click();
  await expect(state(page)).toHaveText('running');
  await expect(testButton(page)).toHaveCount(0);
  await button(page, 'stop').click();
  await expect(state(page)).toHaveText('stopped');
  // No question before it.
  await expect(dialog(page)).toHaveCount(0);
  await expect(state(page).locator('xpath=ancestor::span[contains(@class,"automations__state")]')).toBeFocused();
  expect(sent.map((s) => s.path)).toEqual(['automations/own.flow/test', `automation-runs/${testId(1)}/stop`]);
  await expect(strip(page, 'reason')).toContainText('by an admin');
  await expect(testButton(page)).toBeVisible();
});

test('R.C51: a read begun before the stop and answered after it leaves the test stopped', async ({ page }) => {
  await page.clock.install();
  await open(page, EDIT, 'runs');
  await testButton(page).click();
  await send(page).click();
  await expect(state(page)).toHaveText('running');
  // The next read is answered with what stood then, and only once it is let.
  let let_go: () => void = () => {};
  const held = new Promise<void>((done) => (let_go = done));
  let reads = 0;
  await page.route(
    `**/api/portal/automation-runs/${testId(1)}?*`,
    outlasting(async (route: Route) => {
      const first = ++reads === 1;
      const response = await route.fetch();
      if (first) await held;
      await route.fulfill({ response });
    }),
  );
  await page.clock.runFor(5500);
  await expect.poll(() => reads).toBe(1);
  const stopped = page.waitForResponse((r) => r.url().endsWith(`${testId(1)}/stop`));
  await button(page, 'stop').click();
  await stopped;
  let_go();
  await expect(state(page)).toHaveText('stopped');
  await page.clock.runFor(30_000);
  await expect(state(page)).toHaveText('stopped');
});

test('R.C51: a reload in the middle keeps the test, which is read on until it is over', async ({ page }) => {
  await page.clock.install();
  await open(page, EDIT, 'slow');
  await testButton(page).click();
  await send(page).click();
  await expect(state(page)).toHaveText('running');
  // The address of the test's page, as the portal's router keeps it.
  await open(page, `own.flow/tests/${testId(1)}`, 'slow');
  await expect(h1(page)).toHaveAccessibleName('weekly tidy');
  await expect(main(page).locator('.automations__heading')).toContainText('test');
  await expect(state(page)).toHaveText('running');
  // Over at the server: the page finds out by reading again.
  await release(page);
  await page.clock.runFor(5500);
  await expect(state(page)).toHaveText('done');
  await expect(strip(page, 'not called')).toHaveText('7');
});

test('R.C51: after a reload a test is made again with its own input', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testButton(page).click();
  await dialog(page).getByLabel('count').fill('8');
  await send(page).click();
  await expect(state(page)).toHaveText('done');
  // Loaded anew, at the test's own address: nothing typed is held any more.
  await open(page, `own.flow/tests/${testId(1)}`);
  await expect(state(page)).toHaveText('done');
  await testButton(page).click();
  await expect.poll(() => tests().length).toBe(2);
  expect(tests()[1]).toEqual({ revision: 3, input: { count: 8 } });
});

test('R.C51: two presses ask once', async ({ page }) => {
  const { tests } = sending(page);
  await open(page, EDIT, 'held');
  await testButton(page).click();
  await send(page).dblclick();
  // While it is asked the button's name begins with what turns in it.
  await expect(dialog(page).locator('button[type="submit"]')).toHaveAttribute('aria-busy', 'true');
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toBeVisible();
  await dialog(page).getByLabel('count').press('Enter');
  await release(page);
  await onTest(page, 1);
  expect(tests()).toHaveLength(1);
});

test('R.C51: on a test’s page too, and by stop', async ({ page }) => {
  const { sent } = sending(page);
  await open(page);
  await testDraft(page);
  await open(page, `own.flow/tests/${testId(1)}`, 'held');
  await testButton(page).dblclick();
  await release(page);
  await onTest(page, 2);
  expect(sent.filter((s) => s.path.endsWith('/test'))).toHaveLength(2);
});

const home = (page: Page) => page.getByRole('link', { name: 'zaentrum, home' });

test('R.C51: an answer that comes after the page was left leads nowhere', async ({ page }) => {
  const { tests } = sending(page);
  await page.route('**/api/portal/automations/own.flow/runs?*', (route) => route.fulfill({ json: { runs: [], total: 0 } }));
  await changed(page, '**/api/portal/automations/own.flow/draft', (body) => {
    body.code = body.code.replace(/ {4}takes:\n(?: {6}.*\n)+/, '');
  });
  await open(page, EDIT, 'held');
  await testButton(page).click();
  await expect.poll(() => tests().length).toBe(1);
  await home(page).click();
  await expect(testButton(page)).toHaveCount(0);
  const answered = page.waitForResponse((r) => r.url().endsWith('/own.flow/test') && r.request().method() === 'POST');
  await release(page);
  await answered;
  await expect(main(page).locator('.automations__heading')).toHaveCount(0);
  expect(opened(page)).toBe(false);
});

test('R.C51: the past runs that come after the page was left open nothing and ask nothing', async ({ page }) => {
  let answer: () => void = () => {};
  const asked = new Promise<void>((done) => (answer = done));
  await page.route(
    '**/api/portal/automations/own.flow/runs?*',
    outlasting(async (route: Route) => {
      await asked;
      await route.fulfill({ json: { runs: [], total: 0 } });
    }),
  );
  await changed(page, '**/api/portal/automations/own.flow/draft', (body) => {
    body.code = body.code.replace(/ {4}takes:\n(?: {6}.*\n)+/, '');
  });
  const { tests } = sending(page);
  await open(page);
  await testButton(page).click();
  await expect(main(page).locator('button[aria-busy="true"]')).toBeVisible();
  await home(page).click();
  await expect(testButton(page)).toHaveCount(0);
  const came = page.waitForResponse((r) => r.url().includes('/own.flow/runs?'));
  answer();
  await came;
  // What would follow is under way at once: a whole turn of the page later.
  await page.evaluate(() => fetch('/api/portal/automations/own.flow'));
  await expect(dialog(page)).toHaveCount(0);
  expect(tests()).toEqual([]);
});

test('R.C51: a problem of the draft stands at the step where it stopped, in the editor’s words', async ({ page }) => {
  await open(page);
  await testDraft(page);
  // The mock stops at no problem: made of its answer.
  await changed(page, `**/api/portal/automation-runs/${testId(1)}?*`, (body) => {
    body.state = 'failed';
    body.reason = 'not-declared';
    for (const row of body.steps) if (row.step === 'find') Object.assign(row, { state: 'failed', exit: 'failed', reason: 'not-declared', problem: 'no-step' });
    for (const mark of body.marks ?? []) if (mark.step === 'find') Object.assign(mark, { state: 'failed', reason: 'not-declared', exits: ['failed'] });
  });
  await open(page, `own.flow/tests/${testId(1)}`);
  await expect(strip(page, 'reason')).toHaveText('step: unknown');
  await choose(page, 'find');
  await expect(stepFact(page, 'reason')).toHaveText('step: unknown');
});

test('R.C51: a portal-api that has no test shows none, and someone without administrator’s rights no page', async ({ page }) => {
  await open(page, EDIT, 'old');
  await expect(main(page).getByRole('button', { name: 'publish' })).toBeVisible();
  await expect(testButton(page)).toHaveCount(0);
  await open(page, 'zaentrum.tidy', 'old');
  await expect(h1(page)).toHaveAccessibleName('nightly tidy');
  await expect(button(page, 'copy').or(main(page).getByRole('button', { name: /automation:/ }))).not.toHaveCount(0);
  await expect(testButton(page)).toHaveCount(0);
  // Someone else is sent home, from the editor and from a test's page alike.
  for (const path of ['zaentrum.tidy', EDIT, `own.flow/tests/${testId(1)}`]) {
    await page.goto(`/?view=app&at=${encodeURIComponent(`/automations/${path}`)}&me=viewer&test=1`);
    await expect(h1(page), path).toHaveText('apps');
    await expect(testButton(page), path).toHaveCount(0);
  }
});

test('R.C51: below 768 pixels the editor is read with no test, the pages of a version and of a test have it', async ({ page }) => {
  const { tests } = sending(page);
  await page.setViewportSize({ width: 390, height: 844 });
  await open(page);
  await expect(h1(page)).toHaveAccessibleName('weekly tidy');
  await expect(testButton(page)).toHaveCount(0);
  await open(page, 'zaentrum.tidy');
  await testButton(page).click();
  await send(page).click();
  await expect(state(page)).toHaveText('done');
  // The flow is listed: the step that wasn't called is open under its row, with
  // its field.
  await expect(answerField(page)).toBeVisible();
  await answerField(page).fill('1');
  await testButton(page).click();
  await expect.poll(() => tests().length).toBe(2);
  expect(tests()[1].answers).toEqual({ queue: { answer: 1 } });
});

test('R.C51: an open form stays where the window narrows under the editor', async ({ page }) => {
  await open(page);
  await testButton(page).click();
  await dialog(page).getByLabel('count').fill('4');
  await page.setViewportSize({ width: 390, height: 844 });
  await expect(dialog(page).getByLabel('count')).toHaveValue('4');
  await send(page).click();
  await onTest(page, 1);
});

// A flow of the draft's own, put into the editor's code field.
async function typeCode(page: Page, text: string) {
  await main(page).getByRole('tab', { name: 'code', exact: true }).click();
  await main(page).getByRole('textbox', { name: 'code' }).click();
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.insertText(text);
}
const flowOf = (...steps: string[]) => `flow: 1\ntitle: weekly tidy\nstarts:\n  - id: by-hand\n    kind: hand\n    next: queue\nsteps:\n${steps.join('')}`;
const action = (id: string, command: string, next?: string) => `  - id: ${id}\n    kind: action\n    command: ${command}\n${next ? `    next: ${next}\n` : ''}`;
const dropped = (page: Page) => dialog(page).locator('dt', { hasText: 'answers dropped' }).locator('xpath=following-sibling::dd[1]');
const combo = (page: Page, name: string) => stepCard(page).getByRole('combobox', { name, exact: true });
const DRAFT = '**/api/portal/automations/own.flow/draft';

test('R.C51: without a draft the version the page shows at the press is tested', async ({ page }) => {
  const { tests } = sending(page);
  // No draft; then another publishes a version, which the page reads.
  let version = 2;
  await changed(page, DRAFT, (body) => Object.assign(body, { code: null, definition: null, revision: version + 1 }));
  await changed(page, '**/api/portal/automations/own.flow', (body) => (body.version = version));
  await page.route(
    '**/api/portal/automations/own.flow/versions/3',
    outlasting(async (route: Route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({ response, json: { ...body, number: 3, code: body.code.replace('title: weekly tidy', 'title: weekly tidy, later') } });
    }),
  );
  await open(page);
  await expect(h1(page)).toHaveAccessibleName('weekly tidy');
  version = 3;
  await page.evaluate(() => document.dispatchEvent(new Event('visibilitychange')));
  await expect(h1(page)).toHaveAccessibleName('weekly tidy, later');
  await testButton(page).click();
  await send(page).click();
  await onTest(page, 1);
  expect(tests()).toEqual([{ version: 3, input: {} }]);
});

test('R.C51: the draft’s answers and a version’s are each their own', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  // A step the running version doesn't have.
  await typeCode(page, flowOf(action('queue', 'catalog queue', 'extra'), action('extra', 'catalog queue')));
  await testDraft(page);
  await choose(page, 'queue');
  await answerField(page).fill('1');
  await testButton(page).click();
  await onTest(page, 2);
  await choose(page, 'extra');
  await answerField(page).fill('2');
  await testButton(page).click();
  await onTest(page, 3);

  // The running version, from its automation's page: none of the draft's.
  await page.setViewportSize({ width: 390, height: 844 });
  await button(page, 'open').click();
  await testButton(page).click();
  await expect(send(page)).toBeEnabled();
  await expect(dropped(page)).toHaveCount(0);
  await send(page).click();
  await onTest(page, 4);
  expect(tests()[3]).toEqual({ version: 2, input: {} });
  await answerField(page).fill('9');
  await testButton(page).click();
  await onTest(page, 5);
  expect(tests()[4]).toEqual({ version: 2, input: {}, answers: { queue: { answer: 9 } } });

  // The draft's answers stand as they were typed.
  await page.setViewportSize({ width: 1280, height: 800 });
  await button(page, 'edit').click();
  await testButton(page).click();
  await expect(send(page)).toBeEnabled();
  await expect(dropped(page)).toHaveCount(0);
  await send(page).click();
  await onTest(page, 6);
  expect(tests()[5]).toEqual({ revision: 4, input: {}, answers: { queue: { answer: 1 }, extra: { answer: 2 } } });
});

test('R.C51: an answer goes with the step it was typed for, not with another of its id', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testDraft(page);
  await choose(page, 'queue');
  await answerField(page).fill('1');
  await button(page, 'edit').click();
  // The same id calls another command now.
  await typeCode(page, flowOf(action('queue', 'catalog note')));
  await testButton(page).click();
  await expect(dropped(page)).toHaveText('1');
  await send(page).click();
  await onTest(page, 2);
  expect(tests()[1]).toEqual({ revision: 4, input: {} });
  await choose(page, 'queue');
  await expect(answerField(page)).toHaveValue('');
});

test('R.C51: a script’s typed call goes by its place, the calls before it from the past run chosen now', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testButton(page).click();
  await dialog(page).getByLabel('input').selectOption('past');
  await dialog(page).getByLabel('past run').selectOption(pastId(1));
  await send(page).click();
  await onTest(page, 1);
  // The past run's script made the first call alone: the second is typed.
  await choose(page, 'sweep');
  await expect(answerField(page)).toHaveCount(2);
  await answerField(page).nth(1).fill('{"message":"two"}');
  await testButton(page).click();
  await onTest(page, 2);
  expect(tests()[1]).toEqual({ revision: 3, run: pastId(1), answers: { sweep: { calls: [{ answer: { message: 'past one' } }, { answer: { message: 'two' } }] } } });

  // The past run's answer is only a beginning, wherever it is read: the typed
  // call isn't sent, which is said before anything is sent without it.
  await changed(page, `**/api/portal/automation-runs/${pastId(1)}?step=*`, (body) => {
    for (const row of body.steps) row.answer.cut = true;
  });
  await choose(page, 'sweep');
  await expect(answerField(page).first()).toHaveValue('');
  await testButton(page).click();
  await expect(refusal(page)).toContainText('sweep: not sent');
  await expect(stepCard(page)).toContainText('not sent');
  await expect(answerField(page).nth(1)).toHaveValue('{"message":"two"}');
  expect(tests()).toHaveLength(2);
  await testButton(page).click();
  await onTest(page, 3);
  expect(tests()[2]).toEqual({ revision: 3, run: pastId(1) });

  // Another past run is chosen, whose script asked for nothing.
  await button(page, 'edit').click();
  await testButton(page).click();
  await dialog(page).getByLabel('past run').selectOption(pastId(2));
  await send(page).click();
  await expect(refusal(page)).toContainText('sweep: not sent');
  await expect(dialog(page).locator('dt', { hasText: 'sweep' }).locator('xpath=following-sibling::dd[1]')).toHaveText('not sent');
  expect(tests()).toHaveLength(3);
  await send(page).click();
  await onTest(page, 4);
  expect(tests()[3]).toEqual({ revision: 3, run: pastId(2) });
});

test('R.C51: a faulty answer is neither sent nor left out: the form shows it, and there is no test until it is right', async ({ page }) => {
  const { tests } = sending(page);
  // Nothing to fill in: one press would ask.
  await changed(page, DRAFT, (body) => {
    body.code = body.code.replace(/ {4}takes:\n(?: {6}.*\n)+/, '');
  });
  await open(page, EDIT, 'none');
  await testButton(page).click();
  await expect(state(page)).toHaveText('done');
  await choose(page, 'queue');
  await answerField(page).fill('{"a":');
  await expect(stepCard(page)).toContainText('value: not allowed');
  await expect(testButton(page)).toBeDisabled();
  await button(page, 'edit').click();
  await testButton(page).click();
  await expect(dialog(page)).toContainText('queue them');
  await expect(dialog(page).getByRole('textbox', { name: 'answer' })).toHaveValue('{"a":');
  await expect(send(page)).toBeDisabled();
  await dialog(page).getByRole('textbox', { name: 'answer' }).press('Enter');
  expect(tests()).toHaveLength(1);
  await dialog(page).getByRole('textbox', { name: 'answer' }).fill('{"a":1}');
  await expect(send(page)).toBeEnabled();
  // The field stays once it is right: it is being typed in.
  await expect(dialog(page).getByRole('textbox', { name: 'answer' })).toHaveValue('{"a":1}');
  await send(page).click();
  await onTest(page, 2);
  expect(tests()[1].answers).toEqual({ queue: { answer: { a: 1 } } });
});

test('R.C51: where a step may end by another exit, it is chosen in place of an answer', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testDraft(page);

  await choose(page, 'queue');
  await expect(combo(page, 'exit').locator('option')).toHaveText(['next', 'failed', 'late']);
  await expect(combo(page, 'reason')).toHaveCount(0);
  await combo(page, 'exit').selectOption('failed');
  await expect(answerField(page)).toHaveCount(0);
  await expect(combo(page, 'reason').locator('option')).toHaveCount(4);
  await combo(page, 'reason').selectOption('no-answer');

  await choose(page, 'ready');
  await expect(combo(page, 'exit').locator('option')).toHaveText(['next', 'late']);
  await combo(page, 'exit').selectOption('late');
  await expect(stepCard(page).getByLabel('itemId')).toHaveCount(0);

  await choose(page, 'sweep');
  await expect(combo(page, 'exit').locator('option')).toHaveText(['next', 'failed', 'late']);
  await combo(page, 'exit').selectOption('failed');

  await choose(page, 'label');
  await combo(page, 'exit').selectOption('late');

  await testButton(page).click();
  await onTest(page, 2);
  expect(tests()[1].answers).toEqual({
    queue: { exit: 'failed', reason: 'no-answer' },
    ready: { exit: 'late' },
    sweep: { calls: [{ exit: 'failed', reason: 'refused' }] },
    label: { exit: 'late' },
  });
  await expect(state(page)).toHaveText(/failed$/);
  await choose(page, 'queue');
  await expect(stepFact(page, 'from')).toHaveText('typed');
  await expect(combo(page, 'exit')).toHaveValue('failed');
  await expect(combo(page, 'reason')).toHaveValue('no-answer');
  // And back to an answer.
  await combo(page, 'exit').selectOption('');
  await expect(answerField(page)).toBeVisible();
});

test('R.C51: a test that failed is no run: nothing is run again from it and nothing tried', async ({ page }) => {
  const asked: string[] = [];
  page.on('request', (req) => {
    if (/\/automation-runs\/[^/]+\/again/.test(req.url())) asked.push(req.url());
  });
  await open(page);
  await testDraft(page);
  await choose(page, 'sweep');
  await combo(page, 'exit').selectOption('failed');
  await testButton(page).click();
  await onTest(page, 2);
  await expect(state(page)).toHaveText(/failed$/);
  await choose(page, 'sweep');
  await expect(stepCard(page)).toContainText('catalog queue');
  await expect(button(page, 'try')).toHaveCount(0);
  await expect(button(page, 'run again')).toHaveCount(0);
  await main(page).getByRole('tab', { name: 'steps' }).click();
  await expect(main(page).locator('.automations__steps tbody tr[data-key]').first()).toBeVisible();
  await expect(button(page, 'try')).toHaveCount(0);
  expect(asked).toEqual([]);
});

test('R.C51: a typed answer the wait doesn’t wait for is said at its field', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await testDraft(page);
  await choose(page, 'ready');
  await stepCard(page).getByLabel('rungs').fill('2');
  await expect(stepCard(page)).toContainText('where: not met');
  await stepCard(page).getByLabel('itemId').fill('another');
  await expect(stepCard(page)).toContainText('where: not met');
  await testButton(page).click();
  await onTest(page, 2);
  expect(tests()[1].answers).toEqual({ ready: { answer: { itemId: 'another', rungs: 2 } } });
  await choose(page, 'ready');
  await expect(stepCard(page)).toContainText('not called');
  await stepCard(page).getByLabel('itemId').fill('title-1');
  await expect(stepCard(page)).not.toContainText('where: not met');
});

test('R.C51: a save already on its way is waited for, then what was typed since is saved, then tested', async ({ page }) => {
  const { sent } = sending(page);
  let puts = 0;
  let letGo: () => void = () => {};
  const held = new Promise<void>((done) => (letGo = done));
  await page.route(
    DRAFT,
    outlasting(async (route: Route) => {
      if (route.request().method() === 'PUT' && ++puts === 1) await held;
      await route.fallback();
    }),
  );
  await open(page);
  await main(page).getByRole('tab', { name: 'code', exact: true }).click();
  await main(page).getByRole('textbox', { name: 'code' }).click();
  await page.keyboard.press('ControlOrMeta+ArrowUp');
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await page.keyboard.type('# one');
  await expect.poll(() => puts).toBe(1);
  await page.keyboard.type(' two');
  await testButton(page).click();
  letGo();
  await send(page).click();
  await onTest(page, 1);
  expect(sent.map((s) => s.method)).toEqual(['PUT', 'PUT', 'POST']);
  expect(JSON.parse(sent[1].body!).code).toContain('# one two');
  expect(JSON.parse(sent[2].body!).revision).toBe(5);
});

test('R.C51: where the save before a test meets another’s, nothing is tested and the editor asks whose stays', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await expect(testButton(page)).toBeEnabled();
  await page.evaluate(
    (code) => fetch('/api/portal/automations/own.flow/draft', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ revision: 3, code }) }),
    flowOf(action('queue', 'catalog queue')),
  );
  await main(page).getByRole('tab', { name: 'code', exact: true }).click();
  await main(page).getByRole('textbox', { name: 'code' }).click();
  await page.keyboard.press('ControlOrMeta+ArrowUp');
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await page.keyboard.type('# mine');
  await testButton(page).click();
  await expect(button(page, 'take theirs')).toBeVisible();
  await expect(testButton(page)).not.toHaveAttribute('aria-busy', 'true');
  await expect(main(page)).not.toContainText('draft: not saved');
  await expect(dialog(page)).toHaveCount(0);
  expect(tests()).toEqual([]);
});

test('R.C51: test is off while a field holds what the flow didn’t take', async ({ page }) => {
  await open(page);
  await expect(testButton(page)).toBeEnabled();
  await main(page).getByRole('tab', { name: 'list' }).click();
  await main(page).locator('button[data-flow-id="queue"]').click();
  const id = main(page).locator('aside.flow__form').getByRole('textbox', { name: 'id', exact: true });
  await id.fill('find');
  await id.press('Tab');
  await expect(testButton(page)).toBeDisabled();
  await id.fill('queue');
  await id.press('Tab');
  await expect(testButton(page)).toBeEnabled();
});

test('R.C51: a test made once more has the start, and the version, of the first', async ({ page }) => {
  const { tests } = sending(page);
  await open(page, 'zaentrum.tidy', '1', '&starts=1');
  await testButton(page).click();
  await dialog(page).getByLabel('start', { exact: true }).selectOption('nightly');
  await send(page).click();
  await onTest(page, 1);
  await testButton(page).click();
  await expect.poll(() => tests().length).toBe(2);
  // A schedule gives nothing: the input of the first stands empty.
  expect(tests()[1]).toEqual({ version: 2, start: 'nightly', input: {} });
  await onTest(page, 2);
});

test('R.C51: one press asks nothing where an answer was dropped: the form says it first', async ({ page }) => {
  const { tests } = sending(page);
  await changed(page, DRAFT, (body) => {
    body.code = body.code.replace(/ {4}takes:\n(?: {6}.*\n)+/, '');
  });
  await open(page, EDIT, 'none');
  await testButton(page).click();
  await expect(state(page)).toHaveText('done');
  await choose(page, 'queue');
  await answerField(page).fill('1');
  await button(page, 'edit').click();
  await typeCode(page, flowOf(action('queue', 'catalog note')));
  await testButton(page).click();
  await expect(dropped(page)).toHaveText('1');
  expect(tests()).toHaveLength(1);
  await send(page).click();
  await onTest(page, 2);
  expect(tests()[1]).toEqual({ revision: 4, input: {} });
});

test('R.C51: stop on a test that has just ended shows how it ended, and no refusal', async ({ page }) => {
  await page.clock.install();
  await open(page, EDIT, 'slow');
  await testButton(page).click();
  await send(page).click();
  await expect(state(page)).toHaveText('running');
  // Over at the server, which the page hasn't read yet.
  await release(page);
  await button(page, 'stop').click();
  await expect(state(page)).toHaveText('done');
  await expect(page.locator('.automations__seen')).toHaveCount(0);
});

test('R.C51: the button keeps the focus while it asks, and the closed form hands it back', async ({ page }) => {
  let answer = () => {};
  const held = new Promise<void>((done) => (answer = done));
  await page.route('**/api/portal/automations/own.flow/runs?*', async (route) => {
    await held;
    await route.fallback();
  });
  await open(page);
  await testButton(page).focus();
  await page.keyboard.press('Enter');
  const asking = main(page).locator('button[aria-busy="true"]');
  await expect(asking).toHaveText('test');
  await expect(asking).toBeEnabled();
  await expect(asking).toBeFocused();
  answer();
  await expect(dialog(page)).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
  await expect(testButton(page)).toBeFocused();
});

// The focus, reached by Tab alone.
async function tabTo(page: Page, name: RegExp | string, most = 80) {
  for (let i = 0; i < most; i++) {
    await page.keyboard.press('Tab');
    const on = await page.evaluate(() => {
      const el = document.activeElement as HTMLElement | null;
      if (!el) return '';
      const label = (el as HTMLInputElement).labels?.[0]?.textContent;
      return (el.getAttribute('aria-label') ?? label ?? el.textContent ?? '').trim();
    });
    if (typeof name === 'string' ? on === name : name.test(on)) return;
  }
  throw new Error(`Tab never reached ${String(name)}`);
}

test('R.C51: by keyboard alone a flow is tested, answered and tested again', async ({ page }) => {
  const { tests } = sending(page);
  await open(page);
  await expect(testButton(page)).toBeEnabled();
  await tabTo(page, 'test');
  await page.keyboard.press('Enter');
  await expect(dialog(page)).toBeVisible();
  await tabTo(page, /^input/);
  // An arrow on a closed list opens it on a Mac, where its first letter chooses.
  const mac = process.platform === 'darwin';
  await page.keyboard.press(mac ? 'p' : 'ArrowDown');
  await expect(dialog(page).getByLabel('input')).toHaveValue('past');
  // Escape leaves the form, the focus back on the button; what was chosen stays.
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
  await expect(testButton(page)).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByLabel('input')).toHaveValue('past');
  await tabTo(page, /^input/);
  await page.keyboard.press(mac ? 't' : 'ArrowUp');
  await expect(dialog(page).getByLabel('input')).toHaveValue('typed');
  await tabTo(page, /^count/);
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.type('6');
  await page.keyboard.press('Enter');
  await expect(state(page)).toHaveText('done');
  await expect(h1(page)).toBeFocused();
  await main(page).getByRole('tab', { name: 'steps' }).press('Enter');
  // The table is one stop of Tab, its rows are reached by the arrows, and what
  // stands open below a row by Tab again.
  const on = () =>
    page.evaluate(() => {
      const row = document.activeElement?.matches('tr[data-nc-item]') ? document.activeElement : null;
      return { row: !!row, field: !!row?.nextElementSibling?.matches('tr[data-nc-details]') && !!row.nextElementSibling.querySelector('textarea') };
    });
  for (let i = 0; i < 20 && !(await on()).row; i++) await page.keyboard.press('Tab');
  for (let i = 0; i < 30 && !(await on()).field; i++) await page.keyboard.press('ArrowDown');
  await tabTo(page, 'answer', 5);
  await page.keyboard.type('true');
  // Back to the button of the page's head, the other way round.
  for (let i = 0; i < 80 && !(await testButton(page).evaluate((el) => el === document.activeElement)); i++) await page.keyboard.press('Shift+Tab');
  await page.keyboard.press('Enter');
  await expect.poll(() => tests().length).toBe(2);
  expect(tests()[0]).toEqual({ revision: 3, input: { count: 6 } });
  expect(Object.keys(tests()[1].answers)).toHaveLength(1);
});

for (const width of [320, 390, 768, 1280]) {
  for (const large of [false, true]) {
    test(`R.C51: at ${width} pixels${large ? ' with text twice as large' : ''} the form and the test’s page are within the window`, async ({ page }) => {
      await page.setViewportSize({ width, height: 800 });
      await open(page, 'zaentrum.tidy', '1', '&starts=1');
      if (large) await page.addStyleTag({ content: 'html { font-size: 200% }' });
      await testButton(page).click();
      await dialog(page).getByLabel('start', { exact: true }).selectOption('on-settled');
      const inside = () =>
        page.evaluate(() => {
          const wide = document.documentElement.clientWidth;
          return [...document.querySelectorAll<HTMLElement>('[role="dialog"] button, [role="dialog"] select, [role="dialog"] input, main button, main textarea, main select')]
            .filter((el) => el.offsetParent !== null && !el.closest('.nc-canvas, .react-flow, .nc-table-scroll'))
            .filter((el) => {
              const box = el.getBoundingClientRect();
              return box.width > 0 && (box.left < -1 || box.right > wide + 1);
            })
            .map((el) => el.outerHTML.slice(0, 120));
        });
      expect(await inside()).toEqual([]);
      await send(page).click();
      await expect(state(page)).toHaveText('done');
      await expect(answerField(page).first()).toBeVisible();
      expect(await inside()).toEqual([]);
      expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBeLessThanOrEqual(0);
    });
  }
}

const axe = createRequire(import.meta.url).resolve('axe-core/axe.min.js');
async function wrong(page: Page) {
  await page.addScriptTag({ path: axe });
  return page.evaluate(async () => {
    type Run = (of: object, o: object) => Promise<{ violations: { id: string; nodes: { html: string }[] }[] }>;
    const { run } = (window as unknown as { axe: { run: Run } }).axe;
    // The user menu of the bar above is the design system's.
    const result = await run({ exclude: ['.nc-usermenu__trigger'] }, { runOnly: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa'] });
    return result.violations.map((v) => `${v.id} ${v.nodes.map((n) => n.html.slice(0, 200)).join(', ')}`);
  });
}

test('R.C51: axe finds nothing in the form, in a refusal or on a test’s page', async ({ page }) => {
  await open(page, EDIT, 'full', '&starts=1');
  await testButton(page).click();
  await dialog(page).getByLabel('start', { exact: true }).selectOption('on-settled');
  expect(await wrong(page)).toEqual([]);
  await send(page).click();
  await expect(refusal(page)).toBeVisible();
  expect(await wrong(page)).toEqual([]);
  await open(page);
  await testDraft(page);
  await choose(page, 'ready');
  await stepCard(page).getByLabel('itemId').fill('another');
  await expect(stepCard(page)).toContainText('where: not met');
  expect(await wrong(page)).toEqual([]);
  await choose(page, 'queue');
  await combo(page, 'exit').selectOption('failed');
  expect(await wrong(page)).toEqual([]);
  await combo(page, 'exit').selectOption('');
  await answerField(page).fill('{');
  expect(await wrong(page)).toEqual([]);
  await answerField(page).fill('');
  await main(page).getByRole('tab', { name: 'steps' }).click();
  expect(await wrong(page)).toEqual([]);
});
