// R.C35, a script step's form and trying it (figure 16), in a real browser. The
// mock holds the draft as the server does; the runs, a run's page and the try
// are answered here, as portal-api answers them.
import { createRequire } from 'node:module';
import { expect, outlasting, test, type Locator, type Page, type Route } from './test';

test.use({ timezoneId: 'UTC' });

const main = (page: Page) => page.getByRole('main');
const form = (page: Page) => main(page).locator('aside.flow__form');
const row = (page: Page, id: string) => main(page).locator(`button[data-flow-id="${id}"]`);
const field = (within: Locator) => within.getByRole('textbox', { name: 'code', exact: true });
const lines = (within: Locator) => within.locator('.cm-content .cm-line');
const dialog = (page: Page) => page.getByRole('dialog', { name: 'by the hour' });
const tryIn = (within: Locator) => within.getByRole('button', { name: 'try', exact: true });
const take = (page: Page) => dialog(page).getByRole('button', { name: 'take', exact: true });
const runs = (page: Page) => dialog(page).getByRole('combobox', { name: 'run' });
const fact = (within: Locator, name: string) => within.locator('.nc-facts__item').filter({ has: within.page().getByRole('term').filter({ hasText: new RegExp(`^${name}$`) }) }).getByRole('definition');
const answered = (page: Page, name: string) => dialog(page).getByRole('region', { name, exact: true }).locator('pre');

const CODE = `def run(input):
    ask = input["start"]
    hour = int(input["run"]["began"][11:13])
    first = input["setting"]["from"]
    last = input["setting"]["until"]

    if ask["waiting"] > 50:
        return {"outcome": "now"}
    if hour >= first and hour < last:
        return {"outcome": "now"}
    return {"outcome": "later"}
`;
const FIXED = CODE.replace('return {"outcome": "later"}', 'return {"outcome": "now"}');

const flowOf = (code: string) => `flow: 1
title: first encode by day

starts:
  - id: by-hand
    kind: hand
    next: by-hour

steps:
  - id: by-hour
    kind: script
    title: by the hour
    code: |
${code.replace(/^(?=.)/gm, '      ')}${code.endsWith('\n') ? '' : '\n'}    next: done

  - id: done
    kind: end
    outcome: done
`;
const FLOW = flowOf(CODE);

const draft = async (page: Page): Promise<{ code: string | null; revision: number }> => (await page.request.get('/api/portal/automations/own.sweep/draft')).json();
const code = async (page: Page) => (await draft(page)).code;
async function holds(page: Page, body: string) {
  const { revision } = await draft(page);
  expect((await page.request.put('/api/portal/automations/own.sweep/draft', { data: { code: body, revision } })).status()).toBe(200);
}

const RUNS = [
  { id: 'r2', began: '2026-12-19T21:12:00Z' },
  { id: 'r1', began: '2026-12-18T21:12:00Z' },
].map((r) => ({ ...r, version: 1, start: 'by-hand', startKind: 'hand', startedByLine: 'harness', state: 'done' }));

interface Sent {
  run: string;
  step: string;
  text?: string;
}

// The try of a script whose text says "later" answers that, and the past run
// answered "now".
const answerOf = (sent: Sent) => {
  const later = sent.text === undefined || sent.text.includes('"later"');
  return {
    run: sent.run,
    step: sent.step,
    result: later ? 'different' : 'same',
    past: { answer: { outcome: 'now' } },
    now: { answer: { outcome: later ? 'later' : 'now' }, steps: 41 },
  };
};

// The runs and the try; what was sent is told in the order it came. hold keeps
// the next answer back until it is let go.
async function tried(page: Page, answer: (route: Route, sent: Sent) => unknown = (route, sent) => route.fulfill({ json: answerOf(sent) })) {
  const sent: Sent[] = [];
  let waits: Promise<void> | null = null;
  await page.route(/\/api\/portal\/automations\/own\.sweep\/runs\?/, (route) => route.fulfill({ json: { runs: RUNS, total: RUNS.length } }));
  await page.route(
    '**/api/portal/automations/own.sweep/try',
    outlasting(async (route) => {
      const body = route.request().postDataJSON() as Sent;
      sent.push(body);
      const held = waits;
      waits = null;
      if (held) await held;
      await answer(route, body);
    }),
  );
  const hold = () => {
    let go!: () => void;
    waits = new Promise<void>((resolve) => (go = resolve));
    return go;
  };
  return { sent, hold };
}

async function open(page: Page, view: 'list' | 'drawing' = 'list') {
  await page.goto('/?view=shell&at=%2Fautomations%2Fown.sweep%2Fedit&automations-on=1');
  await expect(main(page).getByRole('tab', { name: view, exact: true })).toBeVisible();
  if (view === 'list') await main(page).getByRole('tab', { name: 'list', exact: true }).click();
}

// The editor with the script's form open.
async function opened(page: Page, body = FLOW) {
  await holds(page, body);
  await open(page);
  await row(page, 'by-hour').click();
  await expect(field(form(page))).toBeVisible();
}

// And its try dialog, with the runs read.
async function trying(page: Page) {
  await tryIn(form(page)).click();
  await expect(runs(page)).toBeVisible();
}

const textOf = (within: Locator) => lines(within).allTextContents().then((all) => all.join('\n'));

test('a script’s form: the commands, the code with numbered lines, and what is typed is the draft’s', async ({ page }) => {
  await opened(page);
  const kinds = form(page);
  expect(await textOf(kinds)).toBe(CODE);
  await expect(kinds.locator('.cm-lineNumbers .cm-gutterElement:visible')).toHaveText(Array.from({ length: 12 }, (_, i) => String(i + 1)));
  // The installation's commands, chosen as other lists are.
  const calls = kinds.getByRole('group', { name: 'commands' });
  await calls.getByRole('checkbox', { name: 'catalog retry', exact: true }).check();
  await expect.poll(() => code(page)).toContain('    calls: [catalog retry]\n');
  await calls.getByRole('checkbox', { name: 'catalog retry', exact: true }).uncheck();
  await expect.poll(() => code(page)).toBe(FLOW);

  // Typed at the end of the text.
  await field(kinds).click();
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.press('ArrowRight');
  await page.keyboard.type('# by day');
  await expect.poll(() => code(page)).toBe(flowOf(`${CODE}# by day`).replace('    code: |\n', '    code: |-\n'));
  const undo = main(page).getByRole('button', { name: 'undo', exact: true });
  const redo = main(page).getByRole('button', { name: 'redo', exact: true });
  await undo.click();
  await expect.poll(() => code(page)).toBe(FLOW);
  expect(await textOf(kinds)).toBe(CODE);
  await redo.click();
  await expect(lines(kinds).last()).toHaveText('# by day');
  // The keys in the field are the editor's.
  await field(kinds).click();
  await page.keyboard.press('ControlOrMeta+z');
  await expect(lines(kinds).last()).toHaveText('');
  await page.keyboard.press('ControlOrMeta+Shift+z');
  await expect(lines(kinds).last()).toHaveText('# by day');

  // The code view says the same.
  await main(page).getByRole('tab', { name: 'code', exact: true }).click();
  await expect(main(page).locator('.flow__code .cm-content')).toContainText('# by day');
});

test('a new line stands as far in as the one before, and leaves no line of spaces', async ({ page }) => {
  await opened(page, flowOf('def run(input):\n    a = 1\n'));
  await lines(form(page)).nth(1).click();
  await page.keyboard.press('End');
  await page.keyboard.press('Enter');
  await page.keyboard.press('Enter');
  await page.keyboard.type('return a');
  await expect.poll(() => code(page)).toBe(flowOf('def run(input):\n    a = 1\n\n    return a\n'));
});

test('a code that can’t be read: the problem at its line, and said to a screen reader', async ({ page }) => {
  const problem = { path: 'steps/by-hour/code', code: 'code', step: 'by-hour', line: 14, at: 2, details: 'got newline, want primary expression' };
  await page.route(
    '**/api/portal/automations/own.sweep/draft',
    outlasting(async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({ response, json: { ...body, problems: [...(body.problems ?? []), problem] } });
    }),
  );
  await opened(page);
  const text = field(form(page));
  await expect(form(page).locator('.cm-line.cm-wrong')).toContainText('ask = input["start"]');
  await expect(form(page).locator('.cm-note')).toHaveText('code: not readable');
  await expect(text).toHaveAttribute('aria-invalid', 'true');
  await expect(text).toHaveAccessibleDescription('line 2code: not readable');
  await expect(form(page).getByRole('status')).toHaveText('line 2 code: not readable');
  await form(page).getByText('details', { exact: true }).click();
  await expect(form(page).locator('details pre')).toHaveText('got newline, want primary expression');
});

test('Tab goes on from the code field, and back', async ({ page }) => {
  await opened(page);
  await field(form(page)).click();
  await page.keyboard.press('Tab');
  await expect(tryIn(form(page))).toBeFocused();
  await page.keyboard.press('Shift+Tab');
  await expect(field(form(page))).toBeFocused();
  expect(await code(page)).toBe(FLOW);
});

const BEFORE = `flow: 1
title: first encode by day

starts:
  - id: by-hand
    kind: hand
    next: done

steps:
  - id: done
    kind: end
    outcome: done
`;

test('figure 16 by mouse: a script is added, tried, mended, tried and taken', async ({ page }) => {
  const api = await tried(page);
  await holds(page, BEFORE);
  await open(page);
  await row(page, 'by-hand').click();
  await main(page).locator('.flow-palette').getByRole('button', { name: 'script', exact: true }).click();
  await form(page).getByRole('textbox', { name: 'title' }).fill('by the hour');
  await field(form(page)).click();
  await page.keyboard.insertText(CODE);
  await expect.poll(() => code(page)).toContain('return {"outcome": "later"}');
  await trying(page);
  // The newest run, by when it began.
  await expect(runs(page).locator('option:checked')).toHaveText('19 December 2026, 21:12');
  expect(await textOf(dialog(page))).toBe(CODE);
  await tryIn(dialog(page)).click();
  await expect(fact(dialog(page), 'state')).toHaveText(/different$/);
  await expect(fact(dialog(page), 'steps of the script')).toHaveText('41');
  await expect(answered(page, 'past answer')).toHaveText('{"outcome": "now"}');
  await expect(answered(page, 'answer now')).toHaveText('{"outcome": "later"}');
  expect(api.sent).toEqual([{ run: 'r2', step: expect.any(String), text: CODE }]);

  // The word is taken by a double press on it, and typed over.
  const word = await lines(dialog(page))
    .nth(10)
    .evaluate((line) => {
      const text = line.firstChild as Text;
      const range = document.createRange();
      range.setStart(text, text.data.indexOf('later'));
      range.setEnd(text, text.data.indexOf('later') + 'later'.length);
      const box = range.getBoundingClientRect();
      return { x: box.x + box.width / 2, y: box.y + box.height / 2 };
    });
  await page.mouse.dblclick(word.x, word.y);
  await page.keyboard.insertText('now');
  // What was said of the other text is gone.
  await expect(dialog(page).getByRole('region', { name: 'answer now' })).toHaveCount(0);
  await tryIn(dialog(page)).click();
  await expect(fact(dialog(page), 'state')).toHaveText(/same$/);
  const before = await code(page);
  await take(page).click();
  await expect(dialog(page)).toHaveCount(0);
  await expect(tryIn(form(page))).toBeFocused();
  await expect.poll(() => code(page)).toBe(before!.replace('"later"', '"now"'));
  expect(await textOf(form(page))).toBe(FIXED);
});

// Tab until the control has the focus.
async function tabTo(page: Page, to: Locator, key = 'Tab') {
  for (let i = 0; i < 80; i++) {
    if (await to.evaluate((e) => e === document.activeElement)) return;
    await page.keyboard.press(key);
  }
  await expect(to).toBeFocused();
}

test('figure 16 by keyboard: the step is opened, tried with another run, mended and taken', async ({ page }) => {
  const api = await tried(page);
  await holds(page, FLOW);
  await open(page);
  await row(page, 'by-hour').focus();
  await page.keyboard.press('Enter');
  await tabTo(page, field(form(page)));
  await tabTo(page, tryIn(form(page)));
  await page.keyboard.press('Enter');
  await expect(runs(page)).toBeVisible();
  await tabTo(page, runs(page));
  // By its label's first letters, as a select is read by keys.
  await page.keyboard.type('18');
  await expect(runs(page)).toHaveValue('r1');
  await tabTo(page, tryIn(dialog(page)));
  await page.keyboard.press('Enter');
  await expect(fact(dialog(page), 'state')).toHaveText(/different$/);
  await tabTo(page, field(dialog(page)), 'Shift+Tab');
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.insertText(FIXED);
  await tabTo(page, tryIn(dialog(page)));
  await page.keyboard.press('Enter');
  await expect(fact(dialog(page), 'state')).toHaveText(/same$/);
  await tabTo(page, take(page));
  await page.keyboard.press('Enter');
  await expect(dialog(page)).toHaveCount(0);
  await expect(tryIn(form(page))).toBeFocused();
  await expect.poll(() => code(page)).toBe(flowOf(FIXED));
  expect(api.sent.map((s) => s.run)).toEqual(['r1', 'r1']);
});

for (const [name, status, said] of [
  ['body', 400, 'try: failed'],
  ['nul', 400, 'try: failed'],
  ['no-automation', 404, 'automation: unknown'],
  ['no-run', 404, 'no such run'],
  ['no-step', 404, 'step: unknown'],
  ['not-own', 409, 'try: failed'],
  ['no-input', 409, 'try: failed'],
  ['cut', 409, 'try: failed'],
  ['unavailable', 503, 'try: failed'],
] as const) {
  test(`a try that is refused: ${name}`, async ({ page }) => {
    let refuse = true;
    await tried(page, (route, sent) => (refuse ? route.fulfill({ status, json: { error: name } }) : route.fulfill({ json: answerOf(sent) })));
    await opened(page);
    await trying(page);
    await tryIn(dialog(page)).click();
    const banner = dialog(page).getByRole('alert');
    await expect(banner).toContainText(said);
    await expect(dialog(page).getByRole('region', { name: 'answer now' })).toHaveCount(0);
    await dialog(page).getByRole('button', { name: 'details' }).click();
    await expect(dialog(page)).toContainText(name);
    // And the dialog goes on.
    refuse = false;
    await tryIn(dialog(page)).click();
    await expect(fact(dialog(page), 'state')).toHaveText(/different$/);
    await expect(dialog(page).getByRole('alert')).toHaveCount(0);
  });
}

test('a try with no answer at all, and a script’s own failure and question', async ({ page }) => {
  let how: 'gone' | 'failed' | 'asks' = 'gone';
  await tried(page, (route, sent) => {
    if (how === 'gone') return route.abort();
    const now =
      how === 'failed'
        ? { reason: 'script-error', details: 'key "gone" not in dict', line: 2, steps: 0 }
        : { ask: { kind: 'plan', command: 'catalog retry', with: {} }, steps: 5 };
    return route.fulfill({ json: { run: sent.run, step: sent.step, ...(how === 'failed' ? { result: 'different' } : null), past: { answer: { outcome: 'now' } }, now } });
  });
  await opened(page);
  await trying(page);
  await tryIn(dialog(page)).click();
  await expect(dialog(page).getByRole('alert')).toContainText('try: failed');

  how = 'failed';
  await tryIn(dialog(page)).click();
  const now = dialog(page).getByRole('region', { name: 'answer now' });
  await expect(now).toContainText('script error');
  await expect(now).toContainText('line 2');
  await now.getByText('details', { exact: true }).click();
  await expect(now.locator('pre')).toHaveText('key "gone" not in dict');
  await expect(fact(dialog(page), 'steps of the script')).toHaveText('0');
  // The line it failed at, in the text.
  await expect(dialog(page).locator('.cm-line.cm-wrong')).toContainText('ask = input["start"]');

  how = 'asks';
  await tryIn(dialog(page)).click();
  await expect(fact(dialog(page), 'state')).toHaveText(/no answer$/);
  await expect(now).toContainText('catalog retry');
  await expect(dialog(page).getByRole('status')).toHaveText('no answer catalog retry');
  await expect(dialog(page).locator('.cm-wrong')).toHaveCount(0);
});

test('a slow answer that the text or the run overtook is not shown, and the dialog waits for it', async ({ page }) => {
  const api = await tried(page);
  await opened(page);
  await trying(page);

  let go = api.hold();
  await tryIn(dialog(page)).click();
  await expect(dialog(page).getByRole('button', { name: 'cancel' })).toBeDisabled();
  await expect(take(page)).toBeDisabled();
  await page.keyboard.press('Escape');
  await dialog(page).getByRole('button', { name: /close/i }).click();
  await expect(dialog(page)).toBeVisible();
  // The text is changed while it is on its way.
  await field(dialog(page)).click();
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.press('ArrowRight');
  await page.keyboard.type('#');
  go();
  await expect(dialog(page).getByRole('button', { name: 'cancel' })).toBeEnabled();
  await expect(dialog(page).getByRole('region', { name: 'answer now' })).toHaveCount(0);
  await expect(dialog(page).getByRole('status')).toHaveText('');

  // And the run.
  await page.keyboard.press('Backspace');
  go = api.hold();
  await tryIn(dialog(page)).click();
  await runs(page).selectOption('r1');
  go();
  await expect(dialog(page).getByRole('button', { name: 'cancel' })).toBeEnabled();
  await expect(dialog(page).getByRole('region', { name: 'answer now' })).toHaveCount(0);

  await tryIn(dialog(page)).click();
  await expect(fact(dialog(page), 'state')).toHaveText(/different$/);
  await runs(page).selectOption('r2');
  await expect(dialog(page).getByRole('region', { name: 'answer now' })).toHaveCount(0);
});

test('take writes the text into the draft and nothing else; closed, the text is kept', async ({ page }) => {
  await tried(page);
  await opened(page);
  await trying(page);
  await field(dialog(page)).click();
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.insertText(FIXED);
  await dialog(page).getByRole('button', { name: 'cancel' }).click();
  await expect(dialog(page)).toHaveCount(0);
  expect(await code(page)).toBe(FLOW);
  expect(await textOf(form(page))).toBe(CODE);

  await trying(page);
  expect(await textOf(dialog(page))).toBe(FIXED);
  // Undo leads back to what the draft says, and redo to what was typed.
  await field(dialog(page)).click();
  await page.keyboard.press('ControlOrMeta+z');
  expect(await textOf(dialog(page))).toBe(CODE);
  await page.keyboard.press('ControlOrMeta+Shift+z');
  expect(await textOf(dialog(page))).toBe(FIXED);
  // The flow behind the dialog took none of the keys.
  expect(await code(page)).toBe(FLOW);

  // The page is loaded anew, as where a sign-in ended.
  await page.reload();
  await main(page).getByRole('tab', { name: 'list', exact: true }).click();
  await row(page, 'by-hour').click();
  await trying(page);
  expect(await textOf(dialog(page))).toBe(FIXED);
  await take(page).click();
  await expect.poll(() => code(page)).toBe(flowOf(FIXED));
  expect(await textOf(form(page))).toBe(FIXED);
  await main(page).getByRole('button', { name: 'undo', exact: true }).click();
  await expect.poll(() => code(page)).toBe(FLOW);
  await main(page).getByRole('button', { name: 'redo', exact: true }).click();
  await expect.poll(() => code(page)).toBe(flowOf(FIXED));
  // What was taken is kept no longer.
  expect(await page.evaluate(() => Object.keys(sessionStorage).filter((k) => k.startsWith('portal.script.')))).toEqual([]);
});

const definition = {
  flow: 1,
  title: 'first encode by day',
  starts: [{ id: 'by-hand', kind: 'hand', next: 'by-hour' }],
  steps: [
    { id: 'by-hour', kind: 'script', title: 'by the hour', code: CODE, next: 'done' },
    { id: 'done', kind: 'end', outcome: 'done' },
  ],
};

// The page of a run of own.sweep whose script failed, and the same page as the
// dialog reads it for the run's code.
async function ran(page: Page) {
  const began = '2026-12-18T21:12:00Z';
  const at = { began, ended: '2026-12-18T21:12:02Z' };
  const script = { path: 'by-hour:1', step: 'by-hour', visit: 1, kind: 'script', name: 'by-hour', title: 'by the hour', state: 'failed', reason: 'script-error', line: 2, ...at };
  const run = { id: 'r1', automation: 'own.sweep', title: 'first encode by day', version: 1, start: 'by-hand', startKind: 'hand', startedByLine: 'harness', state: 'failed', reason: 'script-error', ...at };
  await page.route(/\/api\/portal\/automation-runs\/r1(\?|$)/, (route) =>
    route.fulfill({
      json: { ...run, steps: [script], total: 1, definition, marks: [{ step: 'by-hour', times: 1, path: 'by-hour:1', state: 'failed', exits: ['failed'], ...at }] },
    }),
  );
}

// The installation's own made a platform's, which is read alone.
async function platform(page: Page) {
  await page.route(
    '**/api/portal/automations/own.sweep',
    outlasting(async (route) => {
      const response = await route.fetch();
      const body = await response.json();
      await route.fulfill({ response, json: { ...body, from: 'platform', state: 'on', version: 1, draft: false, definition } });
    }),
  );
  await page.route('**/api/portal/automations/own.sweep/versions/1', (route) => route.fulfill({ json: { number: 1, code: FLOW } }));
}

const runPage = (page: Page) => page.goto('/?view=shell&at=%2Fautomations%2Fown.sweep%2Fruns%2Fr1&automations-on=1');

test('one that is not the installation’s own is read: the run’s code, no take, no text sent', async ({ page }) => {
  const api = await tried(page);
  await ran(page);
  await platform(page);
  await open(page);
  await row(page, 'by-hour').click();
  await expect(field(form(page))).toHaveAttribute('aria-readonly', 'true');
  // No field to write in, and still one the keyboard reaches.
  await expect(field(form(page))).toHaveAttribute('contenteditable', 'false');
  await field(form(page)).focus();
  await expect(field(form(page))).toBeFocused();
  await expect(form(page).locator('.cm-editor')).toHaveClass(/\bcm-focused\b/);
  await field(form(page)).click();
  await page.keyboard.type('x');
  expect(await textOf(form(page))).toBe(CODE);
  await tryIn(form(page)).click();
  await runs(page).selectOption('r1');
  await expect(field(dialog(page))).toHaveAttribute('aria-readonly', 'true');
  expect(await textOf(dialog(page))).toBe(CODE);
  await expect(take(page)).toHaveCount(0);
  await tryIn(dialog(page)).click();
  await expect(fact(dialog(page), 'state')).toHaveText(/different$/);
  expect(api.sent).toEqual([{ run: 'r1', step: 'by-hour' }]);
  await dialog(page).getByRole('button', { name: 'cancel' }).click();

  // And from a run's page.
  await runPage(page);
  await tryIn(main(page)).click();
  await expect(field(dialog(page))).toHaveAttribute('aria-readonly', 'true');
  await expect(take(page)).toHaveCount(0);
  await tryIn(dialog(page)).click();
  await expect(fact(dialog(page), 'state')).toHaveText(/different$/);
  expect(api.sent.at(-1)).toEqual({ run: 'r1', step: 'by-hour:1' });
});

test('from a run’s page: the draft’s text with that run’s input, taken, and the editor takes it back', async ({ page }) => {
  const api = await tried(page);
  await ran(page);
  await holds(page, FLOW);
  await runPage(page);
  await tryIn(main(page)).click();
  await expect(runs(page)).toHaveValue('r1');
  await field(dialog(page)).click();
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.insertText(FIXED);
  await tryIn(dialog(page)).click();
  await expect(fact(dialog(page), 'state')).toHaveText(/same$/);
  expect(api.sent).toEqual([{ run: 'r1', step: 'by-hour:1', text: FIXED }]);
  await take(page).click();
  await expect(dialog(page)).toHaveCount(0);
  await expect.poll(() => code(page)).toBe(flowOf(FIXED));

  // To the editor inside the portal: the draft held is the one taken into.
  await main(page).getByRole('link', { name: 'own.sweep' }).first().click();
  await main(page).getByRole('link', { name: 'edit', exact: true }).or(main(page).getByRole('button', { name: 'edit', exact: true })).click();
  await main(page).getByRole('button', { name: 'undo', exact: true }).click();
  await expect.poll(() => code(page)).toBe(FLOW);
});

test('from a run’s page: a draft that is not saved is said, and the text stays', async ({ page }) => {
  await tried(page);
  await ran(page);
  await holds(page, FLOW);
  await page.route('**/api/portal/automations/own.sweep/draft', (route) => (route.request().method() === 'PUT' ? route.fulfill({ status: 500, body: 'no' }) : route.fallback()));
  await runPage(page);
  await tryIn(main(page)).click();
  await field(dialog(page)).click();
  await page.keyboard.press('ControlOrMeta+a');
  await page.keyboard.insertText(FIXED);
  await take(page).click();
  await expect(dialog(page).getByRole('alert')).toContainText('draft: not saved');
  expect(await textOf(dialog(page))).toBe(FIXED);
  expect(await code(page)).toBe(FLOW);
});

test('from a run’s page: a step the draft has no longer is said, and the run’s code is read', async ({ page }) => {
  await tried(page);
  await ran(page);
  await holds(page, BEFORE);
  await runPage(page);
  await tryIn(main(page)).click();
  await expect(dialog(page).getByText('step: unknown')).toBeVisible();
  await expect(field(dialog(page))).toHaveAttribute('aria-readonly', 'true');
  await expect(take(page)).toHaveCount(0);
});

const axe = createRequire(import.meta.url).resolve('axe-core/axe.min.js');
async function violations(page: Page) {
  await page.addScriptTag({ path: axe });
  return page.evaluate(async () => {
    type Run = (of: unknown) => Promise<{ violations: { id: string; nodes: { html: string }[] }[] }>;
    const { run } = (window as unknown as { axe: { run: Run } }).axe;
    // The shell's own user menu is the design system's, and is checked there.
    const found = await run({ exclude: ['.nc-usermenu__trigger'] });
    return found.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html.slice(0, 80)).join(' | ')}`);
  });
}

for (const scheme of ['light', 'dark'] as const) {
  test(`${scheme}: the form and the dialog, with a problem and an answer, have nothing axe finds`, async ({ page }) => {
    await page.emulateMedia({ colorScheme: scheme, reducedMotion: 'reduce' });
    await tried(page, (route, sent) => route.fulfill({ json: { ...answerOf(sent), now: { reason: 'script-error', details: 'x', line: 2, steps: 4 } } }));
    await page.route(
      '**/api/portal/automations/own.sweep/draft',
      outlasting(async (route) => {
        const response = await route.fetch();
        const body = await response.json();
        await route.fulfill({ response, json: { ...body, problems: [{ path: 'steps/by-hour/code', code: 'code', at: 2, details: 'x' }] } });
      }),
    );
    await opened(page);
    await expect(form(page).locator('.cm-note')).toBeVisible();
    expect(await violations(page)).toEqual([]);
    await trying(page);
    await tryIn(dialog(page)).click();
    await expect(dialog(page).getByRole('region', { name: 'answer now' })).toBeVisible();
    expect(await violations(page)).toEqual([]);
  });
}

// Nothing is wider than its window, and the dialog's parts stand in it.
async function fits(page: Page, width: number) {
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
  const body = dialog(page).locator('.nc-modal__body');
  expect(await body.evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0);
  for (const part of [field(dialog(page)), runs(page), tryIn(dialog(page)), take(page)]) {
    const box = (await part.boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(0);
    expect(box.x + box.width).toBeLessThanOrEqual(width);
  }
}

for (const [name, width, style] of [
  ['390 px', 390, ''],
  ['320 px', 320, ''],
  ['320 px with the largest text', 320, 'html { font-size: 200% }'],
] as const) {
  test(`${name}: the flow is a list to read, and the dialog from a run’s page stands in the window`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await tried(page);
    await ran(page);
    await holds(page, FLOW);
    await runPage(page);
    if (style) await page.addStyleTag({ content: style });
    await row(page, 'by-hour').or(tryIn(main(page))).first().waitFor();
    if (!(await tryIn(main(page)).isVisible())) await row(page, 'by-hour').click();
    await tryIn(main(page)).click();
    await expect(runs(page)).toBeVisible();
    await tryIn(dialog(page)).click();
    await expect(fact(dialog(page), 'state')).toHaveText(/different$/);
    await fits(page, width);
  });
}

test('200 % text: the script’s form and the dialog stand in the window', async ({ page }) => {
  await tried(page);
  await opened(page);
  await page.addStyleTag({ content: 'html { font-size: 200% }' });
  const box = (await field(form(page)).boundingBox())!;
  expect(box.x + box.width).toBeLessThanOrEqual(1280);
  expect(await form(page).evaluate((e) => e.scrollWidth - e.clientWidth)).toBeLessThanOrEqual(0);
  await trying(page);
  await tryIn(dialog(page)).click();
  await expect(fact(dialog(page), 'state')).toHaveText(/different$/);
  await fits(page, 1280);
});
