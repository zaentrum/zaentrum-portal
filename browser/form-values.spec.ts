// R.C46, the editor's forms in a real browser: what stands in the code is seen
// in the form, and stays as it is until somebody changes that very thing.
import { readFileSync } from 'node:fs';
import { expect, test, type Page } from './test';

const main = (page: Page) => page.getByRole('main');
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const row = (page: Page, id: string) => main(page).locator(`button[data-flow-id="${id}"]`);
const form = (page: Page) => main(page).locator('aside.flow__form');
const palette = (page: Page) => main(page).locator('.flow-palette');
const search = (page: Page) => palette(page).getByRole('searchbox', { name: 'search steps' });
const text = (page: Page, name: string) => form(page).getByRole('textbox', { name, exact: true });
const choice = (page: Page, name: string) => form(page).getByRole('combobox', { name, exact: true });
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const written = (page: Page, name: string) => form(page).getByRole('group', { name, exact: true });
const left = (page: Page) => form(page).locator('.flow-form__gone');

// The forms, from the rows of the view list.
async function open(page: Page, query = '') {
  await page.goto(`/?view=shell&at=%2Fautomations%2Fown.sweep%2Fedit&automations-on=1${query}`);
  await page.getByRole('tab', { name: 'list', exact: true }).click();
}

const code = async (page: Page): Promise<string> => (await (await page.request.get('/api/portal/automations/own.sweep/draft')).json()).code;
async function holds(page: Page, body: string) {
  const { revision } = await (await page.request.get('/api/portal/automations/own.sweep/draft')).json();
  expect((await page.request.put('/api/portal/automations/own.sweep/draft', { data: { code: body, revision } })).status()).toBe(200);
}
const saved = (page: Page) => expect.poll(() => code(page));

const HEAD = `flow: 1
title: my sweep

starts:
  - id: by-hand
    kind: hand
    next: look

steps:
`;
const step = (body: string) => HEAD + body;

// Every focusable thing of the form, by Tab, from its first to beyond its last.
async function tabThrough(page: Page): Promise<number> {
  await form(page).locator('input, select, textarea, button').first().focus();
  let n = 0;
  while (await form(page).evaluate((f) => f.contains(document.activeElement))) {
    await page.keyboard.press('Tab');
    if (++n > 200) throw new Error('the focus never left the form');
  }
  return n;
}

test('R.C46 every form of a flow of every kind and field, opened, gone through and left: the same bytes and no save', async ({ page }) => {
  const HAND = readFileSync(new URL('./vectors/every-field.yaml', import.meta.url), 'utf8');
  await holds(page, HAND);
  const saves: string[] = [];
  page.on('request', (r) => {
    if (r.method() === 'PUT') saves.push(r.url());
  });
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(String(e)));
  await open(page);
  await expect(main(page).locator('.flow__list')).toBeVisible();
  const ids = await main(page).locator('button[data-flow-id]').evaluateAll((l) => l.map((e) => e.getAttribute('data-flow-id')!));
  // Seven starts and thirteen steps.
  expect(ids.filter(Boolean)).toHaveLength(20);
  for (const id of ids.filter(Boolean)) {
    await row(page, id).click();
    await expect(form(page)).toBeVisible();
    expect(await tabThrough(page), id).toBeGreaterThan(2);
    await form(page).getByRole('button', { name: 'close' }).click();
  }
  await h1(page).getByRole('button').click();
  expect(await tabThrough(page)).toBeGreaterThan(20);
  // Past the second after which a change would be saved.
  await page.waitForTimeout(1600);
  expect(saves).toEqual([]);
  expect(errors).toEqual([]);
  expect(await code(page)).toBe(HAND);
});

test('R.C46 what a form has no control for stands below as written, with its problem, and can be taken out', async ({ page }) => {
  await holds(page, readFileSync(new URL('./vectors/every-field.yaml', import.meta.url), 'utf8'));
  await open(page);
  // A choice's limit and a hand start's schedule. A flow start's takes have
  // their form.
  await row(page, 'some').click();
  await expect(left(page).filter({ hasText: 'limit' })).toContainText('5m');
  await expect(left(page).filter({ hasText: 'limit' })).toContainText('field: not used');
  await row(page, 'by-hand').click();
  await expect(left(page).filter({ hasText: 'written form' })).toContainText('0 3 * * *');
  await row(page, 'inner').click();
  await expect(written(page, 'takes').getByRole('textbox', { name: 'name', exact: true })).toHaveValue('word');
  await expect(left(page).filter({ hasText: 'takes' })).toHaveCount(0);
  // A wait for a time of day that holds a time besides.
  await row(page, 'hold').click();
  await expect(left(page).filter({ hasText: 'after' })).toContainText('10m');
  // A parameter's values beside a type that has none, and its labels.
  await h1(page).getByRole('button').click();
  await expect(left(page).filter({ hasText: 'labels' })).toHaveCount(1);
  await expect(left(page).filter({ hasText: 'values' })).toHaveCount(1);
  await expect(left(page).filter({ hasText: 'campaign' })).toContainText('true');
  await expect(left(page).filter({ hasText: 'titles' })).toContainText('mein Durchlauf');
  await expect(choice(page, 'type').nth(3).locator('option:checked')).toHaveText('number');
  // A list's entry that is none of the choices stands below them.
  await row(page, 'look').click();
  await expect(written(page, 'rule')).toContainText('no-such-rule');
  await form(page).getByRole('button', { name: 'rule 2: remove' }).click();
  await saved(page).not.toContain('no-such-rule');
  await saved(page).toContain('rule: [over-size-cap]');

  await row(page, 'some').click();
  await form(page).getByRole('button', { name: 'limit: remove' }).click();
  await saved(page).not.toContain('limit: 5m');
  await expect(left(page).filter({ hasText: 'limit' })).toHaveCount(0);
  // The case that holds two ways still says the one it doesn't show.
  await expect(left(page)).toHaveCount(1);
  await expect(left(page)).toContainText('is there');
  await row(page, 'inner').click();
  // The flow start's own, not the case called “words”.
  expect(await code(page)).toContain('- name: word\n');
  await written(page, 'takes').getByRole('button', { name: 'word: remove', exact: true }).click();
  await saved(page).not.toContain('- name: word\n');
});

test('R.C46 until done only where the command waits, and progress with its two fields', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: action
    command: catalog failed
    until-done: true
`));
  await open(page);
  await row(page, 'look').click();
  await expect(form(page).getByRole('switch', { name: 'until done' })).toHaveCount(0);
  await expect(left(page).filter({ hasText: 'until done' })).toContainText('true');
  await form(page).getByRole('button', { name: 'until done: remove' }).click();
  await saved(page).not.toContain('until-done');

  await text(page, 'done').fill('3');
  await text(page, 'of').fill('{setting.batch}');
  await saved(page).toContain('progress:\n      done: 3\n      of: "{setting.batch}"');
  await text(page, 'done').fill('"3"');
  await saved(page).toContain('done: "3"');
  await text(page, 'done').fill('');
  await text(page, 'of').fill('');
  await saved(page).not.toContain('progress');
});

test('R.C46 a case with both bounds shows both, keeps the other, and each way takes its values along or back', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: choose
    value: "{look.failed}"
    cases:
      - name: between
        least: 1
        most: 9
      - name: one
        least: 4
      - name: words
        is: [a, b]
`));
  await open(page);
  await row(page, 'look').click();
  const entry = (name: string) => form(page).locator('.flow-form__entry').filter({ has: page.getByRole('combobox', { name: `${name}: value` }) });
  await expect(entry('between').getByRole('textbox', { name: 'at least' })).toHaveValue('1');
  await expect(entry('between').getByRole('textbox', { name: 'at most' })).toHaveValue('9');
  await entry('between').getByRole('textbox', { name: 'at most' }).fill('12');
  await saved(page).toContain('least: 1\n        most: 12');
  // Choosing the other bound of two changes nothing.
  await choice(page, 'between: value').selectOption('most');
  await saved(page).toContain('least: 1\n        most: 12');

  // One bound goes with the choice; the other can be set beside it.
  await choice(page, 'one: value').selectOption('most');
  await saved(page).toContain('name: one\n        most: 4');
  await entry('one').getByRole('textbox', { name: 'at least' }).fill('2');
  await saved(page).toContain('name: one\n        least: 2\n        most: 4');
  // Both emptied, a case that isn't finished: its fields stay.
  await entry('one').getByRole('textbox', { name: 'at least' }).fill('');
  await entry('one').getByRole('textbox', { name: 'at most' }).fill('');
  await expect(entry('one').getByRole('textbox', { name: 'at least' })).toBeVisible();
  await saved(page).not.toContain('most: 4');

  // is and is not take the values along; another way keeps them.
  await choice(page, 'words: value').selectOption('not');
  await saved(page).toContain('not: [a, b]');
  await saved(page).not.toMatch(/ is:/);
  await choice(page, 'words: value').selectOption('set');
  await saved(page).toContain('name: words\n        set: true');
  await choice(page, 'words: value').selectOption('is');
  await saved(page).toContain('name: words\n        is: [a, b]');
  // And the bounds go back where they were.
  await choice(page, 'between: value').selectOption('unset');
  await saved(page).not.toContain('most: 12');
  await choice(page, 'between: value').selectOption('least');
  await saved(page).toContain('least: 1\n        most: 12');
});

test('R.C46 the way a case shows is one that stands there, and a case held against nothing says so at its value', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: choose
    value: "{look.failed}"
    cases:
      - name: one
        least: 4
        most: 9
      - name: none
`));
  await open(page);
  await row(page, 'look').click();
  const entry = (name: string) => form(page).locator('.flow-form__entry').filter({ has: page.getByRole('combobox', { name: `${name}: value` }) });
  const field = (name: string) => entry('one').getByRole('textbox', { name });
  const way = choice(page, 'one: value').locator('option:checked');

  // Nothing to hold it against: said at the selector, not under the name.
  const none = entry('none');
  await expect(none.locator('.flow-form__problem')).toHaveText('value: missing');
  await expect(none.locator('select + .flow-form__problem, :has(> select) + .flow-form__problem')).toHaveCount(1);
  await expect(none.getByRole('textbox', { name: 'name' })).not.toHaveAttribute('aria-invalid', 'true');

  // “at most” chosen and then emptied: the selector goes where a value is.
  await choice(page, 'one: value').selectOption('most');
  await field('at most').fill('');
  await expect(way).toHaveText('at least');
  await field('at most').fill('7');
  await field('at least').fill('');
  await expect(way).toHaveText('at most');

  // Chosen with nothing there it stands, and the problem at its value's field.
  await choice(page, 'none: value').selectOption('least');
  await choice(page, 'none: value').selectOption('most');
  await expect(none.getByText('value: missing')).toHaveCount(1);
  await expect(none.locator('.flow-form__problem')).toHaveCount(0);
  await none.getByRole('textbox', { name: 'at least' }).fill('2');
  await expect(choice(page, 'none: value').locator('option:checked')).toHaveText('at least');
});

const CASES = step(`  - id: look
    kind: choose
    value: "{start.n}"
    cases:
      - name: a
        is: [p, q]
`);

test('R.C46 what a case kept goes with it to its new name, and a new case of the old name has none of it', async ({ page }) => {
  await holds(page, CASES);
  await open(page);
  await row(page, 'look').click();
  await choice(page, 'a: value').selectOption('set');
  await saved(page).not.toContain('is: [p, q]');
  await text(page, 'name').fill('b');
  await text(page, 'name').press('Enter');
  await saved(page).toContain('name: b');

  // A new case takes the old name: nothing of the other's is its own.
  await button(page, 'cases: new').click();
  const added = text(page, 'name').last();
  await added.fill('a');
  await added.press('Enter');
  await saved(page).toContain('name: a');
  await choice(page, 'a: value').selectOption('set');
  await choice(page, 'a: value').selectOption('is');
  await expect(form(page).locator('.flow-form__entry').nth(1).getByRole('textbox', { name: /^is \d/ })).toHaveCount(0);

  // The renamed one has its values back.
  await choice(page, 'b: value').selectOption('is');
  await saved(page).toContain('name: b\n        is: [p, q]');
});

test('R.C46 another’s draft taken forgets what the form kept of the cases and of a wait', async ({ page }) => {
  await page.clock.install();
  await holds(page, `${CASES}
  - id: hold
    kind: wait
    for: 45m
`);
  await open(page);
  await row(page, 'look').click();
  await choice(page, 'a: value').selectOption('set');
  await page.clock.runFor(1100);
  await saved(page).toContain('set: true');

  // Another admin's draft holds no values for the case.
  await holds(page, CASES.replace('title: my sweep', 'title: theirs').replace('is: [p, q]', 'set: true'));
  await page.clock.runFor(5100);
  await expect(h1(page)).toHaveAccessibleName('theirs');
  await choice(page, 'a: value').selectOption('is');
  await expect(form(page).getByRole('textbox', { name: /^is \d/ })).toHaveCount(0);
  // Saved, so that the next draft of the other's is taken too.
  await page.clock.runFor(1100);
  await saved(page).not.toContain('set: true');

  await holds(page, `${CASES}
  - id: hold
    kind: wait
    for: 45m
`);
  await page.clock.runFor(5100);
  await expect(h1(page)).toHaveAccessibleName('my sweep');
  await row(page, 'hold').click();
  await choice(page, 'until').selectOption('until');
  await page.clock.runFor(1100);
  await saved(page).not.toContain('for: 45m');
  await holds(page, `${CASES.replace('title: my sweep', 'title: theirs')}
  - id: hold
    kind: wait
    until: "06:00"
`);
  await page.clock.runFor(5100);
  await expect(h1(page)).toHaveAccessibleName('theirs');
  await choice(page, 'until').selectOption('for');
  await expect(text(page, 'after')).toHaveValue('');
});

test('R.C46 a line of a list the flow can’t take is said at that line, and what was typed stays', async ({ page }) => {
  await holds(page, CASES);
  await open(page);
  await row(page, 'look').click();
  // More than a flow may hold.
  const long = 'x'.repeat(300_000);
  await text(page, 'is 2').fill(long);
  await expect(form(page).locator('span[data-line]').nth(1)).toContainText('flow: too large');
  await expect(form(page).locator('span[data-line]').nth(0)).not.toContainText('flow: too large');
  expect((await text(page, 'is 2').inputValue()).length).toBe(long.length);
  await page.waitForTimeout(1300);
  expect(await code(page)).toContain('is: [p, q]');
});

test('R.C46 each “remove” of what a form has no control for is named by its line first', async ({ page }) => {
  await holds(page, `flow: 1
title: my sweep

parameters:
  - name: low
    label: low
    type: int
    values: [a]
  - name: high
    label: high
    type: int
    values: [b]

starts:
  - id: by-hand
    kind: hand
    next: look

steps:
  - id: look
    kind: choose
    value: "{start.n}"
    cases:
      - name: one
        is: [a]
        set: true
      - name: two
        is: [b]
        set: true
`);
  await open(page);
  await row(page, 'look').click();
  // What a case is held against stands beside the way it is held.
  await expect(button(page, 'one: is there: remove')).toHaveCount(1);
  await expect(button(page, 'two: is there: remove')).toHaveCount(1);
  await button(page, 'two: is there: remove').click();
  await saved(page).not.toMatch(/name: two\n.*\n +set: true/);
  await saved(page).toMatch(/name: one\n.*\n +set: true/);
  await h1(page).getByRole('button').click();
  await expect(button(page, 'low: values: remove')).toHaveCount(1);
  await expect(button(page, 'high: values: remove')).toHaveCount(1);
});

test('R.C46 an action’s form is in the order of figure 7', async ({ page }) => {
  await holds(page, step(`  # said of it
  - id: look
    kind: action
    command: catalog rework matching
`));
  await open(page);
  await row(page, 'look').click();
  await expect(form(page).getByRole('switch', { name: 'until done' })).toHaveCount(1);
  const order = await form(page)
    .locator('.flow-form :is(legend, label, dt, .nc-facts__name)')
    .allTextContents();
  const at = (word: string) => order.findIndex((t) => t.replaceAll('*', '').trim() === word);
  const found = ['id', 'title', 'command', 'inputs', 'exits', 'try again', 'limit', 'progress', 'remark'].map(at);
  expect(found, order.join(' | ')).toEqual([...found].sort((a, b) => a - b));
  expect(found).not.toContain(-1);
});

test('R.C46 what a case is held against is read as written: a number, true, false, a text in quotes', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: choose
    value: x
    cases:
      - name: a
        is: ["5"]
`));
  await open(page);
  await row(page, 'look').click();
  await expect(text(page, 'is 1')).toHaveValue('"5"');
  const add = async (n: number, typed: string) => {
    await form(page).getByRole('button', { name: 'is: new' }).click();
    await text(page, `is ${n}`).pressSequentially(typed);
  };
  await add(2, '10');
  await add(3, '"10"');
  await add(4, 'true');
  await add(5, 'other');
  await add(6, '-2.5');
  await saved(page).toContain('is: ["5", 10, "10", true, other, -2.5]');
  await expect(text(page, 'is 3')).toHaveValue('"10"');
});

test('R.C46 a schedule stays on “other” while it is typed, and the day chosen stays', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: end
    outcome: done
`).replace('kind: hand\n', 'kind: schedule\n    cron: 30 6 * * 5\n'));
  await open(page);
  await row(page, 'by-hand').click();
  await choice(page, 'every').selectOption('other');
  await text(page, 'written form').fill('');
  await text(page, 'written form').pressSequentially('0 22 * * 1-5');
  await expect(choice(page, 'every')).toHaveValue('other');
  await saved(page).toContain('cron: 0 22 * * 1-5');
  // Back to what was typed, after a day of the week in between.
  await choice(page, 'every').selectOption('week');
  await choice(page, 'every').selectOption('other');
  await expect(text(page, 'written form')).toHaveValue('0 22 * * 1-5');

  await choice(page, 'every').selectOption('week');
  await choice(page, 'on').selectOption('5');
  await choice(page, 'every').selectOption('day');
  await choice(page, 'every').selectOption('month');
  await choice(page, 'on').selectOption('28');
  await expect(choice(page, 'on').locator('option')).toHaveCount(28);
  await choice(page, 'every').selectOption('week');
  await expect(choice(page, 'on')).toHaveValue('5');
});

test('R.C46 a schedule of no preset stays “other” while what is typed reads as one', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: end
    outcome: done
`).replace('kind: hand\n', 'kind: schedule\n    cron: 0 22 * * 1-5\n'));
  await open(page);
  await row(page, 'by-hand').click();
  await expect(choice(page, 'every')).toHaveValue('other');
  await text(page, 'written form').fill('0 22 * * *');
  await saved(page).toContain('cron: 0 22 * * *');
  await expect(choice(page, 'every')).toHaveValue('other');
  await expect(text(page, 'written form')).toHaveValue('0 22 * * *');
});

test('R.C46 a switch turned off says so, what is none of the choices or not the command’s stays as written', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: action
    command: catalog rules
    with:
      sort: newest
      gone: 1
`).replace('starts:\n', 'parameters:\n  - name: n\n    label: n\n    type: float\n\nstarts:\n'));
  await open(page);
  await row(page, 'look').click();
  await expect(written(page, 'sort')).toContainText('newest');
  const descending = form(page).getByRole('switch', { name: 'descending' });
  await descending.check();
  await saved(page).toContain('descending: true');
  await descending.uncheck();
  await saved(page).toContain('descending: false');
  await left(page).filter({ hasText: 'gone' }).getByRole('button').click();
  await saved(page).not.toContain('gone');
  // A type that is none of them is named as it stands.
  await h1(page).getByRole('button').click();
  await expect(choice(page, 'type').locator('option:checked')).toHaveText('float');
});

test('R.C46 after and time of day each keep what was set in them', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: wait
    for: 10m
`));
  await open(page);
  await row(page, 'look').click();
  await choice(page, 'until').selectOption('until');
  await text(page, 'time of day').fill('06:00');
  await saved(page).toContain('until: "06:00"');
  await saved(page).not.toContain('for:');
  await choice(page, 'until').selectOption('for');
  await saved(page).toContain('for: 10m');
  await saved(page).not.toContain('until:');
  await choice(page, 'until').selectOption('until');
  await saved(page).toContain('until: "06:00"');
});

test('R.C46 a text of several lines keeps its breaks; a value without a name is written out', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: tell
    show:
      a: "two\\nlines"
      b: x

  - id: say
    kind: action
    command: catalog rules
    with:
      first: "{later.count}"
      rule: "{run.id}x"
`));
  await open(page);
  await row(page, 'look').click();
  const area = form(page).getByRole('textbox', { name: 'a', exact: true });
  await expect(area).toHaveValue('two\nlines');
  // At the end of the last line, whatever the key for it is here.
  await area.evaluate((el: HTMLTextAreaElement) => el.setSelectionRange(el.value.length, el.value.length));
  await area.pressSequentially('!');
  await saved(page).toMatch(/a: \|-\n +two\n +lines!\n/);
  await row(page, 'say').click();
  await expect(written(page, 'first')).toContainText('{later.count}');
});

test('R.C46 a duration and a number take whole numbers alone, and say so', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: wait
    for: 15m
`));
  await open(page);
  await row(page, 'look').click();
  await text(page, 'after').fill('1.5');
  await expect(form(page)).toContainText('value: not allowed');
  await expect(text(page, 'after')).toHaveValue('1.5');
  await text(page, 'after').fill('1234567');
  await expect(form(page)).toContainText('value: not allowed');
  await page.waitForTimeout(1300);
  expect(await code(page)).toContain('for: 15m');
  await text(page, 'after').fill('2');
  await choice(page, 'after: minutes').selectOption('h');
  await saved(page).toContain('for: 2h');
});

test('R.C46 a remark or a title the flow can’t take is said at the field, and what was typed stays', async ({ page }) => {
  const errors: string[] = [];
  page.on('pageerror', (e) => errors.push(String(e)));
  await holds(page, step(`  - id: look
    kind: end
    outcome: done
    # beside me
`));
  await open(page);
  await row(page, 'look').click();
  await text(page, 'remark').fill('col\u200fb');
  await expect(form(page)).toContainText('sign: hidden');
  await expect(text(page, 'remark')).toHaveValue('col\u200fb');
  // A title past what a flow may hold.
  const long = 'x'.repeat(300_000);
  await text(page, 'title').fill(long);
  await expect(form(page)).toContainText('flow: too large');
  expect((await text(page, 'title').inputValue()).length).toBe(long.length);
  await page.waitForTimeout(1300);
  expect(await code(page)).not.toContain('\u200f');
  expect(await code(page)).not.toContain('xxx');
  expect(errors).toEqual([]);
  // Taken out again, it is written.
  await text(page, 'title').fill('ab');
  await saved(page).toContain('title: ab');
});

test('R.C46 each press is a step of its own, typing is one', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: tell
    show:
      a: x
      b: y
      c: z
`));
  await open(page);
  await row(page, 'look').click();
  await button(page, 'c: remove').click();
  await button(page, 'b: remove').click();
  await button(page, 'undo').click();
  await saved(page).toContain('b: y');
  await saved(page).not.toContain('c: z');
  await button(page, 'undo').click();
  await saved(page).toContain('c: z');
});

test('R.C46 the focus: after a line is taken out, after a value is picked, and Escape in the list of values', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: tell
    show:
      a: x
      b: y
      c: z
`));
  await open(page);
  await row(page, 'look').click();
  await button(page, 'b: remove').click();
  await expect(form(page).getByRole('textbox', { name: 'name' }).nth(1)).toBeFocused();
  await expect(form(page).getByRole('textbox', { name: 'name' }).nth(1)).toHaveValue('c');
  await button(page, 'c: remove').click();
  await expect(button(page, 'shows: new')).toBeFocused();

  await button(page, 'a: value').click();
  await button(page, 'a: value').press('Escape');
  await expect(form(page).locator('.flow-field__values')).toHaveCount(0);
  await expect(form(page)).toBeVisible();
  await expect(button(page, 'a: value')).toBeFocused();
  await button(page, 'a: value').click();
  await form(page).locator('.flow-field__values').getByRole('button').first().press('Enter');
  await expect(text(page, 'a')).toBeFocused();
});

test('R.C46 a value picked that the field holds already: the focus goes there at once, and what is typed next stays where it is typed', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: tell
    show:
      a: "{start.term}"
`).replace('kind: hand\n', 'kind: hand\n    takes:\n      - name: term\n        label: term\n        type: text\n'));
  await open(page);
  await row(page, 'look').click();
  await button(page, 'a: value').click();
  await form(page).locator('.flow-field__values').getByRole('button', { name: 'term' }).click();
  // Looked at once, without waiting: a focus that comes with a later drawing of
  // the page is the fault.
  expect(await text(page, 'a').evaluate((el) => el === document.activeElement)).toBe(true);
  await text(page, 'title').click();
  await page.keyboard.type('xyz');
  await expect(text(page, 'title')).toBeFocused();
  await expect(text(page, 'title')).toHaveValue('xyz');
  await expect(text(page, 'a')).toHaveValue('{start.term}');
  await saved(page).toContain('title: xyz');
  await saved(page).toContain('a: "{start.term}"');
});

test('R.C46 asked for after a step: no starts, Enter in an empty search adds nothing, and another step forgets it', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: action
    command: catalog failed
    next: said

  - id: said
    kind: tell
    show:
      a: x
`));
  await open(page);
  await row(page, 'said').focus();
  await page.keyboard.press('a');
  await expect(search(page)).toBeFocused();
  await expect(palette(page).getByRole('group', { name: 'start' })).toHaveCount(0);
  await page.keyboard.press('Enter');
  await page.waitForTimeout(1300);
  expect(await code(page)).toContain('show:\n      a: x\n');
  await expect(main(page).locator('button[data-flow-id]')).toHaveCount(3);

  // Another step selected: what was asked for is forgotten, and the next goes
  // after that one, on its first exit that leads nowhere.
  await row(page, 'look').click();
  await expect(palette(page).getByRole('group', { name: 'start' })).toHaveCount(1);
  await palette(page).getByRole('button', { name: 'notice', exact: true }).click();
  await saved(page).toMatch(/next: said\n {4}late: tell/);

  // And so it is where the form is closed.
  await row(page, 'said').click();
  await page.keyboard.press('a');
  await expect(palette(page).getByRole('group', { name: 'start' })).toHaveCount(0);
  await form(page).getByRole('button', { name: 'close' }).click();
  await expect(palette(page).getByRole('group', { name: 'start' })).toHaveCount(1);
});

test('R.C46 the inputs of a command whose service didn’t answer are read, and “try again” stands at the command', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: action
    command: example items
    until-done: true
    with:
      kind: one
      first: 5
`));
  await open(page, '&palette=unanswered');
  await row(page, 'look').click();
  // Whether the command waits isn't known either: until done stays too.
  await expect(left(page)).toHaveCount(3);
  await expect(left(page).filter({ hasText: 'until done' })).toContainText('true');
  await expect(left(page).filter({ hasText: 'kind' })).toContainText('one');
  await expect(left(page).getByRole('button')).toHaveCount(0);
  await expect(form(page)).not.toContainText('input: unknown');
  await expect(form(page)).toContainText('no answer');
  await expect(form(page).getByRole('button', { name: 'try again' })).toBeVisible();
  // The command, what is said of it and the button stand apart.
  const crowded = await form(page).locator('.flow-form__said').evaluate((said) => {
    const boxes = [...said.children].map((c) => c.getBoundingClientRect());
    return boxes.length < 3 || boxes.some((box, i) => i > 0 && box.top < boxes[i - 1].bottom && box.left - boxes[i - 1].right < 4);
  });
  expect(crowded).toBe(false);
});

test('R.C46 what may be named from before: the item’s columns in an each, what it leaves after it, the run', async ({ page }) => {
  await holds(page, step(`  - id: look
    kind: action
    command: catalog failed
    next: all

  - id: all
    kind: each
    in: "{look.failed}"
    first: one
    next: after
    steps:
      - id: one
        kind: tell
        show:
          a: x

  - id: after
    kind: tell
    show:
      b: y
`));
  await open(page);
  await row(page, 'one').click();
  await button(page, 'a: value').click();
  const values = form(page).locator('.flow-field__values');
  await expect(values.getByRole('group', { name: 'run' }).getByRole('button')).toHaveText(['id', 'began']);
  await values.getByRole('button', { name: /itemTitle|title/i }).first().click();
  await saved(page).toContain('a: "{item.itemTitle}"');
  // As figure 7 writes it: of the item, not of the frame's name, a dot between.
  await expect(form(page).locator('.flow-named').first()).toHaveText(/^item\s*·\s*(?!item)\S/);
  await row(page, 'after').click();
  await button(page, 'b: value').click();
  await expect(values).toContainText('left');
  await expect(values).toContainText('results');
});

test('R.C46 what is emptied goes out, what is changed stays in its form', async ({ page }) => {
  await holds(page, `flow: 1
title: my sweep
runs:
  at-once: 2

parameters:
  - name: n
    label: n
    type: int
    default: 1

starts:
  - id: by-hand
    kind: hand
    next: look

steps:
  - id: look # beside
    kind: tell
    title: said
    show:
      a: x
`);
  await open(page);
  await row(page, 'look').click();
  await text(page, 'title').fill('');
  await text(page, 'a').fill('');
  await text(page, 'remark').fill('beside still');
  await saved(page).not.toContain('title: said');
  await saved(page).not.toMatch(/\n {4}title:/);
  await saved(page).toContain('a: ""');
  await saved(page).toContain('- id: look # beside still');
  await h1(page).getByRole('button').click();
  await text(page, 'runs at once').fill('');
  await form(page).getByRole('button', { name: 'n: remove' }).click();
  await saved(page).not.toMatch(/runs:|parameters:/);
});
