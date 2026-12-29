// R.C46, what the editor takes from the last run, in a real browser: the paths a
// step answered among the values from before, and how many entries came beside
// the inputs of a command with pages. The mock holds the draft as the server
// does; the run is answered here, as portal-api answers one.
import { expect, test, type Page, type Route } from './test';

const main = (page: Page) => page.getByRole('main');
const row = (page: Page, id: string) => main(page).locator(`button[data-flow-id="${id}"]`);
const form = (page: Page) => main(page).locator('aside.flow__form');
const values = (page: Page) => form(page).locator('.flow-field__values');
// The values of the steps before, each as it reads.
const listed = (page: Page) => values(page).getByRole('group', { name: 'steps' }).getByRole('button');
const list = (page: Page, field: string) => form(page).getByRole('button', { name: `${field}: value` });
// What stands under “page”.
const counted = (page: Page) => form(page).locator('dl').filter({ has: page.getByRole('term').filter({ hasText: /^page$/ }) }).getByRole('definition');

async function open(page: Page) {
  await page.goto('/?view=shell&at=%2Fautomations%2Fown.sweep%2Fedit&automations-on=1');
  await page.getByRole('tab', { name: 'list', exact: true }).click();
}
const code = async (page: Page): Promise<string> => (await (await page.request.get('/api/portal/automations/own.sweep/draft')).json()).code;
async function holds(page: Page, body: string) {
  const { revision } = await (await page.request.get('/api/portal/automations/own.sweep/draft')).json();
  expect((await page.request.put('/api/portal/automations/own.sweep/draft', { data: { code: body, revision } })).status()).toBe(200);
}

const FLOW = `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: failed-steps

steps:
  - id: failed-steps
    kind: action
    command: catalog failed
    next: again

  - id: again
    kind: action
    command: catalog retry all
    next: told

  - id: told
    kind: tell
    title: tried again
    show:
      "tried again": "0"
`;

interface Answered {
  step: string;
  command: string;
  body: unknown;
  cut?: boolean;
  page?: { entries: number; total?: number };
}
// A step's row of a run, as the page of a run answers it.
const stepRow = ({ step, command, body, cut = false, page }: Answered) => {
  const text = typeof body === 'string' ? body : JSON.stringify(body);
  return {
    path: `${step}:1`,
    step,
    visit: 1,
    kind: 'action',
    name: command,
    command,
    state: 'done',
    began: '2026-03-01T02:00:00Z',
    answer: { text: cut ? text.slice(0, 8) : text, size: cut ? 70000 : text.length, cut },
    ...(page ? { page } : null),
  };
};

// The last run of own.sweep: its rows, and of a path the row its own read
// answers. The reads made of it are told in the order they came.
async function ran(page: Page, rows: Answered[], whole: Record<string, Answered> = {}) {
  const reads: string[] = [];
  const run = { id: 'r1', version: 1, start: 'by-hand', startKind: 'hand', startedByLine: 'harness', began: '2026-03-01T02:00:00Z', state: 'done' };
  await page.route(/\/api\/portal\/automations\/own\.sweep\/runs\?/, (route: Route) => {
    reads.push('runs');
    return route.fulfill({ json: { runs: rows.length ? [run] : [], total: rows.length ? 1 : 0 } });
  });
  await page.route(/\/api\/portal\/automation-runs\/r1/, (route: Route) => {
    const step = new URL(route.request().url()).searchParams.get('step');
    reads.push(step === null ? 'run' : step);
    const steps = step === null ? rows.map(stepRow).reverse() : [stepRow(whole[step])];
    return route.fulfill({ json: { ...run, automation: 'own.sweep', title: 'my sweep', steps, total: steps.length } });
  });
  return reads;
}

const FAILED: Answered = { step: 'failed-steps', command: 'catalog failed', body: { failed: [{ id: 1 }], failedTotal: 1, oldest: { at: '2026-02-28' } } };
const AGAIN: Answered = { step: 'again', command: 'catalog retry all', body: { message: 'ok', retried: 3, skipped: { locked: 1 } } };

test('R.C46 what the last run answered is listed by its path behind what is declared, read once and only when asked', async ({ page }) => {
  const reads = await ran(page, [FAILED, AGAIN]);
  await holds(page, FLOW);
  await open(page);
  await row(page, 'told').click();
  await expect(list(page, 'tried again')).toBeVisible();
  expect(reads).toEqual([]);

  await list(page, 'tried again').click();
  await expect(listed(page)).toHaveText([
    'failed-steps·failed',
    'failed-steps·failedTotal',
    'failed-steps·oldest.at',
    'again·message',
    'again·retried',
    'again·skipped.locked',
  ]);
  expect(reads).toEqual(['runs', 'run']);

  await listed(page).filter({ hasText: 'again·retried' }).click();
  await expect.poll(() => code(page)).toContain('"tried again": "{again.retried}"');
  // Named by its step and path, and the form reads the run no second time.
  await list(page, 'tried again').click();
  await expect(listed(page)).toHaveCount(6);
  expect(reads).toEqual(['runs', 'run']);
});

test('R.C46 a step that had another command in the last run lists the declared values alone', async ({ page }) => {
  await ran(page, [FAILED, { ...AGAIN, command: 'catalog retry' }]);
  await holds(page, FLOW);
  await open(page);
  await row(page, 'told').click();
  await list(page, 'tried again').click();
  await expect(listed(page)).toHaveText(['failed-steps·failed', 'failed-steps·failedTotal', 'failed-steps·oldest.at', 'again·message']);
});

test('R.C46 a flow that never ran lists the declared values alone, and says nothing of it', async ({ page }) => {
  const reads = await ran(page, []);
  await holds(page, FLOW);
  await open(page);
  await row(page, 'told').click();
  await list(page, 'tried again').click();
  await expect(listed(page)).toHaveText(['failed-steps·failed', 'failed-steps·failedTotal', 'again·message']);
  await expect.poll(() => reads).toEqual(['runs']);
  await expect(main(page).getByRole('alert')).toHaveCount(0);
});

test('R.C46 an answer cut in the run’s page is read once more, and one cut even there adds nothing', async ({ page }) => {
  const reads = await ran(page, [{ ...FAILED, cut: true }, { ...AGAIN, cut: true }], {
    'failed-steps:1': FAILED,
    'again:1': { ...AGAIN, cut: true },
  });
  await holds(page, FLOW);
  await open(page);
  await row(page, 'told').click();
  await list(page, 'tried again').click();
  await expect(listed(page)).toHaveText(['failed-steps·failed', 'failed-steps·failedTotal', 'failed-steps·oldest.at', 'again·message']);
  expect([...reads].sort()).toEqual(['again:1', 'failed-steps:1', 'run', 'runs']);
});

// A step whose command has pages, one that says how many there are in all and
// one that doesn't.
const PAGED = `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: listed

steps:
  - id: listed
    kind: action
    command: portal automations runs
    with:
      name: own.sweep
    next: one

  - id: one
    kind: action
    command: portal automations run
    with:
      id: r1
`;
const many = Array.from({ length: 50 }, (_, i) => ({ id: `r${i}` }));
const LISTED: Answered = { step: 'listed', command: 'portal automations runs', body: { runs: many, total: 1240 } };

test('R.C46 beside a command with pages how many came and how many there are, as the run kept it', async ({ page }) => {
  const reads = await ran(page, [{ ...LISTED, cut: true, page: { entries: 50, total: 1240 } }, { step: 'one', command: 'portal automations run', body: {}, cut: true, page: { entries: 7 } }], {
    'listed:1': LISTED,
  });
  await holds(page, PAGED);
  await open(page);
  await row(page, 'listed').click();
  await expect(counted(page)).toHaveText('50 of 1,240');
  // The counts are kept: the cut answer is not read for them.
  expect(reads).toEqual(['runs', 'run']);
  // The next step's form reads the earlier answer whole, for its values, and
  // not its own, whose counts are kept.
  await row(page, 'one').click();
  await expect(counted(page)).toHaveText('7');
  await expect.poll(() => reads).toEqual(['runs', 'run', 'runs', 'run', 'listed:1']);
});

test('R.C46 the counts kept stand at once, while an earlier step’s answer is still being read', async ({ page }) => {
  await ran(page, [{ ...LISTED, cut: true }, { step: 'one', command: 'portal automations run', body: {}, page: { entries: 7 } }]);
  // The earlier answer's read never comes back.
  await page.route(/\/api\/portal\/automation-runs\/r1\?step=/, () => new Promise<void>(() => {}));
  await holds(page, PAGED);
  await open(page);
  await row(page, 'one').click();
  await expect(counted(page)).toHaveText('7');
});

test('R.C46 by keyboard alone, at 768 pixels with text at 200 %, right to left: the page fact and a path of the last run', async ({ page }) => {
  await page.setViewportSize({ width: 768, height: 1000 });
  await ran(page, [{ ...LISTED, page: { entries: 50, total: 1240 } }]);
  await holds(page, `${PAGED}    show:\n      left: "0"\n`.replace('kind: action\n    command: portal automations run\n    with:\n      id: r1', 'kind: tell\n    title: counted'));
  await open(page);
  await page.evaluate(() => (document.documentElement.dir = 'rtl'));
  await page.addStyleTag({ content: 'html { font-size: 200% }' });
  await row(page, 'listed').press('Enter');
  await expect(counted(page)).toHaveText('50 of 1,240');
  await counted(page).scrollIntoViewIfNeeded();
  await expect(counted(page)).toBeInViewport({ ratio: 1 });

  await row(page, 'one').press('Enter');
  await list(page, 'left').press('Enter');
  const path = listed(page).filter({ hasText: 'listed·total' });
  await expect(path).toHaveCount(1);
  await path.focus();
  await path.scrollIntoViewIfNeeded();
  await expect(path).toBeInViewport({ ratio: 1 });
  await page.keyboard.press('Enter');
  await expect.poll(() => code(page)).toContain('left: "{listed.total}"');
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(768);
});

test('R.C46 a run from before counts are kept is counted from the answer, read whole where the page cut it', async ({ page }) => {
  const reads = await ran(page, [{ ...LISTED, cut: true }], { 'listed:1': LISTED });
  await holds(page, PAGED);
  await open(page);
  await row(page, 'listed').click();
  await expect(counted(page)).toHaveText('50 of 1,240');
  expect(reads).toEqual(['runs', 'run', 'listed:1']);
});

for (const [name, rows, whole] of [
  ['before the first run', [], {}],
  ['where the step had another command', [{ ...LISTED, command: 'portal automations run' }], {}],
  ['where the answer was cut as it is kept', [{ ...LISTED, cut: true }], { 'listed:1': { ...LISTED, cut: true } }],
] as const) {
  test(`R.C46 page: “—” ${name}`, async ({ page }) => {
    const reads = await ran(page, [...rows], whole);
    await holds(page, PAGED);
    await open(page);
    await row(page, 'listed').click();
    await expect.poll(() => reads.length).toBe(rows.length === 0 ? 1 : 'listed:1' in whole ? 3 : 2);
    await expect(counted(page)).toHaveText('—');
  });
}
