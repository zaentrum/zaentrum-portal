// R.C46, publishing a flow and reading another's, in a real browser. What the
// server says of a draft and of publishing it is what its own tests hold
// (server/internal/api/testdata); the mock plays them with their revisions
// (mock-automations.mjs). What it can't play is made of the request on its way.
import { readFileSync } from 'node:fs';
import { expect, outlasting, test, type Page } from './test';

const answer = (name: string) => JSON.parse(readFileSync(new URL(`../server/internal/api/testdata/automations/${name}.json`, import.meta.url), 'utf8'));

const main = (page: Page) => page.getByRole('main');
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true });
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const state = (page: Page) => main(page).locator('.flow__heading .nc-status');
const banner = (page: Page, text: string) => page.locator('.nc-strip').filter({ hasText: text });
const dialog = (page: Page) => page.getByRole('dialog');
// A fact of the question: its name and what stands beside it.
const fact = (page: Page, name: string) => dialog(page).locator('.nc-facts__item').filter({ has: page.locator('.nc-facts__name').getByText(name, { exact: true }) }).locator('.nc-facts__value');
const publish = (page: Page) => button(page, 'publish');
const yes = (page: Page) => dialog(page).getByRole('button', { name: 'publish', exact: true });
const note = (page: Page) => dialog(page).getByRole('textbox', { name: 'note', exact: true });
const DRAFT = '**/api/portal/automations/*/draft*';
const PUBLISH = '**/api/portal/automations/*/publish';
// The harness keeps its address: which page stands is read off it. The
// automation's page has edit, the editor has its views.
const onItsPage = (page: Page) => expect(button(page, 'edit')).toBeVisible();
const inEditor = (page: Page) => expect(tab(page, 'drawing')).toBeVisible();

const address = (at: string, mode = '') => `/?view=shell&at=${encodeURIComponent(at)}&automations-on=1${mode ? `&automations=${mode}` : ''}`;
const edit = (page: Page, mode: string, name = 'own.mine') => page.goto(address(`/automations/${name}/edit`, mode));
const api = (page: Page, path: string) => page.request.get(`/api/portal/automations/${path}`).then((r) => r.json());
// The bodies and keys of the calls that publish.
function published(page: Page) {
  const calls: { body: Record<string, unknown>; key: string }[] = [];
  page.on('request', (r) => {
    if (r.method() === 'POST' && r.url().endsWith('/publish')) calls.push({ body: r.postDataJSON() as Record<string, unknown>, key: r.headers()['idempotency-key'] ?? '' });
  });
  return calls;
}
// Another admin's save of the draft, with its revision.
async function saved(page: Page, code: string) {
  const { revision } = await api(page, 'own.mine/draft');
  expect((await page.request.put('/api/portal/automations/own.mine/draft', { data: { code, revision } })).status()).toBe(200);
}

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
`;

test('R.C46 a first version is asked about, with a note, and published', async ({ page }) => {
  const calls = published(page);
  await edit(page, 'publish-first');
  await publish(page).click();
  await expect(dialog(page)).toHaveAccessibleName('publish mine');
  await expect(fact(page, 'version')).toHaveText('1');
  await expect(fact(page, 'approved version')).toHaveCount(0);
  // What it may do, in the rows of the approval's question.
  await expect(dialog(page).getByRole('row').filter({ hasText: 'catalog retry all' }).first()).toBeVisible();
  await expect(dialog(page)).not.toContainText('changes: none');
  await expect(banner(page, 'question: outdated')).toHaveCount(0);

  await note(page).fill('  first ');
  await yes(page).click();
  await onItsPage(page);
  await expect(dialog(page)).toHaveCount(0);
  await expect.poll(() => api(page, 'own.mine').then((d) => [d.version, d.draft, d.versions[0].note])).toEqual([1, false, 'first']);
  // What the question showed and the draft's revision: what the server's own
  // test sends for it.
  expect(calls.map((c) => c.body)).toEqual([answer('published').sent]);
  expect(calls[0].key).toMatch(/.{8,}/);
});

test('R.C46 a changed version shows its changes beside the approved one, and becomes the newest', async ({ page }) => {
  await edit(page, 'publish-next');
  await publish(page).click();
  await expect(fact(page, 'version')).toHaveText('2');
  await expect(fact(page, 'approved version')).toHaveText('1');
  await expect(dialog(page).getByRole('row').filter({ hasText: 'catalog failed' }).first()).toBeVisible();
  await yes(page).click();
  await expect(dialog(page)).toHaveCount(0);
  await expect.poll(() => api(page, 'own.mine').then((d) => [d.version, d.versions.map((v: { number: number }) => v.number)])).toEqual([2, [2, 1]]);
});

test('R.C46 a draft of the approved meaning says changes: none, and can be published', async ({ page }) => {
  await page.route('**/api/portal/automations/own.mine/changes', outlasting(async (route) => {
    const body = await (await route.fetch()).json();
    await route.fulfill({ json: { ...body, changes: [] } });
  }));
  await edit(page, 'publish-next');
  await publish(page).click();
  await expect(fact(page, 'changes')).toHaveText('none');
  await expect(yes(page)).toBeEnabled();
});

test('R.C46 publish is off with a problem, a fault, an unsaved change, or no step', async ({ page }) => {
  await edit(page, 'publish-first');
  await expect(publish(page)).toBeEnabled();

  await saved(page, FLOW.replace('command: catalog failed', 'command: catalog unknown'));
  await page.reload();
  await expect(state(page)).toHaveText(/problems 1$/);
  await expect(publish(page)).toBeDisabled();

  await saved(page, FLOW.replace('next: look', 'next: [look'));
  await page.reload();
  await expect(state(page)).toHaveText(/fault$/);
  await expect(publish(page)).toBeDisabled();

  await saved(page, FLOW.slice(0, FLOW.indexOf('steps:')).replace('\n    next: look', ''));
  await page.reload();
  await expect(tab(page, 'list')).toBeVisible();
  await expect(publish(page)).toBeDisabled();

  // A change that doesn't reach the server.
  await saved(page, FLOW);
  await page.reload();
  await expect(publish(page)).toBeEnabled();
  await page.route(DRAFT, outlasting((route) => (route.request().method() === 'PUT' ? route.fulfill({ status: 500, body: 'no' }) : route.fallback())));
  await tab(page, 'list').click();
  await main(page).locator('button[data-flow-id="look"]').click();
  await main(page).getByRole('textbox', { name: 'title', exact: true }).fill('looked');
  await expect(publish(page)).toBeDisabled();
});

test('R.C46 another’s save under the question: outdated, the question as it is now, then published', async ({ page }) => {
  const calls = published(page);
  await edit(page, 'publish-first');
  await publish(page).click();
  await expect(fact(page, 'version')).toHaveText('1');
  await saved(page, FLOW);
  await yes(page).click();
  await expect(banner(page, 'question: outdated')).toBeVisible();
  await expect(banner(page, 'changed by harness')).toBeVisible();
  await expect.poll(() => api(page, 'own.mine').then((d) => d.version)).toBeNull();
  await yes(page).click();
  await expect(dialog(page)).toHaveCount(0);
  expect(calls.map((c) => c.body.revision)).toEqual([2, 3]);
  expect(calls[1].key).not.toBe(calls[0].key);
});

test('R.C46 an answer that was lost doesn’t make a second version', async ({ page }) => {
  const calls = published(page);
  let lost = 1;
  await page.route(PUBLISH, outlasting(async (route) => {
    if (lost-- <= 0) return route.fallback();
    await route.fetch();
    await route.abort();
  }));
  await edit(page, 'publish-first');
  await publish(page).click();
  await note(page).fill('first');
  await yes(page).click();
  await onItsPage(page);
  await expect(dialog(page)).toHaveCount(0);
  expect(calls.map((c) => c.key)).toEqual([calls[0].key, calls[0].key]);
  expect((await api(page, 'own.mine')).versions).toHaveLength(1);
});

test('R.C46 a refusal of publishing stands on the question, which stays', async ({ page }) => {
  let refusal = 'publish-problems';
  await page.route(PUBLISH, outlasting((route) => route.fulfill({ status: answer(refusal).status, json: answer(refusal).body })));
  await edit(page, 'publish-first');
  await publish(page).click();
  await yes(page).click();
  await expect(banner(page, 'not offered')).toBeVisible();
  refusal = 'publish-no-answer';
  await yes(page).click();
  await expect(banner(page, 'catalog')).toBeVisible();
  await expect(yes(page)).toBeEnabled();
  await expect(dialog(page)).toBeVisible();
});

test('R.C46 a copy’s first version starts paused, and the page says so', async ({ page }) => {
  await page.route(PUBLISH, outlasting(async (route) => {
    const made = await (await route.fetch()).json();
    await page.route('**/api/portal/automations/own.mine', outlasting((r) => r.fulfill({ json: answer('paused').body })));
    await route.fulfill({ json: { ...made, state: 'paused', pausedBy: answer('paused').body.pausedBy } });
  }));
  await edit(page, 'publish-first');
  await publish(page).click();
  await yes(page).click();
  await expect(main(page).locator('.nc-status').filter({ hasText: 'paused' }).first()).toBeVisible();
});

test('R.C46 by keyboard alone: publish, the note, and yes', async ({ page }) => {
  await edit(page, 'publish-first');
  await publish(page).focus();
  await page.keyboard.press('Enter');
  await expect(yes(page)).toBeEnabled();
  await note(page).focus();
  await page.keyboard.type('by keys');
  // From the note to the yes, inside the dialog.
  for (let i = 0; i < 30 && !(await yes(page).evaluate((el) => el === document.activeElement)); i++) await page.keyboard.press('Tab');
  await expect(yes(page)).toBeFocused();
  await page.keyboard.press('Enter');
  await onItsPage(page);
  await expect(dialog(page)).toHaveCount(0);
  await expect(h1(page)).toBeFocused();
  expect((await api(page, 'own.mine')).versions[0].note).toBe('by keys');
});

// ─── what a field holds and the draft didn't take ────────────────────────────

const form = (page: Page) => main(page).locator('aside.flow__form');
const field = (page: Page, name: string) => form(page).getByRole('textbox', { name, exact: true });
const closeForm = (page: Page) => form(page).getByRole('button', { name: 'close', exact: true }).click();
async function openRow(page: Page, id: string) {
  await tab(page, 'list').click();
  await main(page).locator(`button[data-flow-id="${id}"]`).click();
  await expect(form(page)).toBeVisible();
}

test('R.C46 publish is off while a field holds what the draft didn’t take, and on once it is gone', async ({ page }) => {
  await edit(page, 'publish-first');
  await saved(page, FLOW);
  await page.reload();
  await expect(publish(page)).toBeEnabled();

  // A number, a number of a command's input, and a duration.
  for (const [name, typed] of [['times', '5x'], ['offset', '1x'], ['first pause', '1x']]) {
    await openRow(page, 'look');
    await field(page, name).fill(typed);
    await expect(form(page)).toContainText('value: not allowed');
    await expect(publish(page)).toBeDisabled();
    // Cleared, there is nothing left that wasn't taken.
    await field(page, name).fill('');
    await expect(publish(page)).toBeEnabled();
    // So it is once the form closes and the text is gone.
    await field(page, name).fill(typed);
    await expect(publish(page)).toBeDisabled();
    await closeForm(page);
    await expect(publish(page)).toBeEnabled();
  }

  // An id that can't be had, refused once the field is left.
  await openRow(page, 'look');
  await field(page, 'id').fill('by-hand');
  await field(page, 'id').press('Tab');
  await expect(publish(page)).toBeDisabled();
  await closeForm(page);
  await expect(publish(page)).toBeEnabled();
  expect((await api(page, 'own.mine/draft')).code).toBe(FLOW);
});

test('R.C46 publish is off while a line’s name is refused', async ({ page }) => {
  await edit(page, 'publish-first');
  await saved(page, `${FLOW}    next: said\n  - id: said\n    kind: tell\n    show:\n      a: one\n      b: two\n`);
  await page.reload();
  await expect(publish(page)).toBeEnabled();
  await openRow(page, 'said');
  const name = form(page).getByRole('textbox', { name: 'name', exact: true }).nth(1);
  await name.fill('a');
  await name.press('Tab');
  await expect(form(page)).toContainText('name: taken');
  await expect(publish(page)).toBeDisabled();
  await closeForm(page);
  await expect(publish(page)).toBeEnabled();
});

test('R.C46 publish is off where nothing is changed', async ({ page }) => {
  // No draft: the version that runs.
  await edit(page, 'versions');
  await expect(tab(page, 'drawing')).toBeVisible();
  await expect(publish(page)).toBeDisabled();
  // A draft that the server says is the same as that version.
  await page.route(DRAFT, outlasting(async (route) => {
    const body = await (await route.fetch()).json();
    await route.fulfill({ json: { ...body, same: true } });
  }));
  await edit(page, 'publish-next');
  await expect(tab(page, 'drawing')).toBeVisible();
  await expect(publish(page)).toBeDisabled();
  await page.unroute(DRAFT);
  await page.reload();
  await expect(publish(page)).toBeEnabled();
});

// ─── the question ────────────────────────────────────────────────────────────

const tick = (page: Page) => dialog(page).getByRole('checkbox', { name: 'data about a person: send' });
const strips = (page: Page) => dialog(page).locator('.nc-strip');

test('R.C46 a question that was outdated asks about the person anew', async ({ page }) => {
  await page.route('**/api/portal/automations/own.mine/changes', outlasting(async (route) => {
    const body = await (await route.fetch()).json();
    await route.fulfill({ json: { ...body, person: true } });
  }));
  await edit(page, 'publish-first');
  await publish(page).click();
  await expect(yes(page)).toBeDisabled();
  await tick(page).check();
  await saved(page, FLOW);
  await yes(page).click();
  await expect(banner(page, 'question: outdated')).toBeVisible();
  await expect(tick(page)).not.toBeChecked();
  await expect(yes(page)).toBeDisabled();
});

test('R.C46 a question opened on a page that is behind says so', async ({ page }) => {
  await edit(page, 'publish-first');
  await expect(publish(page)).toBeEnabled();
  // The page's own reads of the draft stay at what it has.
  const held = await api(page, 'own.mine/draft');
  await page.route(DRAFT, outlasting((route) => (route.request().method() === 'GET' ? route.fulfill({ json: held }) : route.fallback())));
  await saved(page, FLOW);
  await publish(page).click();
  await expect(banner(page, 'question: outdated')).toBeVisible();
  await expect(yes(page)).toBeEnabled();
});

test('R.C46 a draft that was dropped under the question is said as outdated, and nothing else', async ({ page }) => {
  await page.route(PUBLISH, outlasting((route) => route.fulfill({ status: answer('publish-no-draft').status, json: answer('publish-no-draft').body })));
  await edit(page, 'publish-first');
  await publish(page).click();
  await expect(yes(page)).toBeEnabled();
  const { revision } = await api(page, 'own.mine/draft');
  expect((await page.request.delete(`/api/portal/automations/own.mine/draft?revision=${revision}`)).status()).toBe(200);
  await yes(page).click();
  await expect(banner(page, 'question: outdated')).toBeVisible();
  await expect(yes(page)).toBeDisabled();
  await expect(strips(page)).toHaveCount(1);
});

test('R.C46 the question stays while it is sent', async ({ page }) => {
  let release = () => {};
  const held = new Promise<void>((done) => (release = done));
  await page.route(PUBLISH, outlasting(async (route) => {
    await held;
    await route.fallback();
  }));
  await edit(page, 'publish-first');
  await publish(page).click();
  await yes(page).click();
  await expect(dialog(page).getByRole('button', { name: 'cancel', exact: true })).toBeDisabled();
  await page.keyboard.press('Escape');
  await dialog(page).locator('.nc-modal__close').click();
  await expect(dialog(page)).toBeVisible();
  release();
  await expect(dialog(page)).toHaveCount(0);
  await onItsPage(page);
});

test('R.C46 below 768 pixels only the button goes: the question stays, and ends in its answer', async ({ page }) => {
  let release = () => {};
  const held = new Promise<void>((done) => (release = done));
  await page.route(PUBLISH, outlasting(async (route) => {
    await held;
    await route.fallback();
  }));
  await edit(page, 'publish-first');
  await publish(page).click();
  await note(page).fill('kept');
  await page.setViewportSize({ width: 700, height: 800 });
  await expect(publish(page)).toHaveCount(0);
  await expect(note(page)).toHaveValue('kept');
  await yes(page).click();
  await page.setViewportSize({ width: 767, height: 800 });
  release();
  await expect(dialog(page)).toHaveCount(0);
  await page.setViewportSize({ width: 1280, height: 800 });
  await onItsPage(page);
  expect((await api(page, 'own.mine')).versions[0].note).toBe('kept');
});

test('R.C46 a publishing that failed after it was done is found on the second press', async ({ page }) => {
  const calls = published(page);
  let fail = 1;
  await page.route(PUBLISH, outlasting(async (route) => {
    if (fail-- <= 0) return route.fallback();
    await route.fetch();
    await route.fulfill({ status: 500, body: 'no' });
  }));
  await edit(page, 'publish-first');
  await publish(page).click();
  await yes(page).click();
  await expect(banner(page, 'publish:')).toBeVisible();
  await yes(page).click();
  await onItsPage(page);
  await expect(dialog(page)).toHaveCount(0);
  expect(calls).toHaveLength(2);
  expect((await api(page, 'own.mine')).versions).toHaveLength(1);
});

test('R.C46 the note holds 120 signs as the server counts them', async ({ page }) => {
  // A sign outside the basic plane: two units of UTF-16.
  const sign = '\u{1F600}';
  await edit(page, 'publish-first');
  await publish(page).click();
  await note(page).fill(sign.repeat(121));
  await expect(note(page)).toHaveValue(sign.repeat(120));
  await yes(page).click();
  await onItsPage(page);
  expect((await api(page, 'own.mine')).versions[0].note).toBe(sign.repeat(120));
});

// ─── reading another's ───────────────────────────────────────────────────────

test('R.C46 the flow of one that isn’t the installation’s own opens in the three views, to read alone', async ({ page }) => {
  const writes: string[] = [];
  page.on('request', (r) => {
    if (r.url().includes('/api/portal/automations') && r.method() !== 'GET') writes.push(`${r.method()} ${r.url()}`);
  });
  await page.goto(address('/automations/zaentrum.nightly-retry'));
  await button(page, 'open').click();
  await expect(h1(page)).toHaveAccessibleName('nightly retry');
  for (const name of ['drawing', 'list', 'code']) await expect(tab(page, name)).toBeVisible();
  await expect(tab(page, 'both')).toHaveCount(0);
  await expect(main(page).locator('.react-flow__node')).not.toHaveCount(0);
  for (const name of ['publish', 'undo', 'redo']) await expect(button(page, name)).toHaveCount(0);
  await expect(main(page).locator('.flow__steps, .flow__starts')).toHaveCount(0);
  // No state of a draft stands there: there is none.
  await expect(state(page)).toHaveCount(0);

  await tab(page, 'code').click();
  const field = main(page).getByRole('textbox', { name: 'code', exact: true });
  await expect(field).toContainText('flow: 1');
  await field.click();
  await page.keyboard.press('End');
  await page.keyboard.type('qzqz');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Enter');
  // What was typed is nowhere. The whole text can't be compared: the field
  // draws more of its lines as it measures itself.
  await expect(field).toContainText('flow: 1');
  await expect(field).not.toContainText('qzqz');
  expect(writes).toEqual([]);
});

test('R.C46 a form of one to read alone has its values as text, and nothing to change', async ({ page }) => {
  await page.goto(address('/automations/zaentrum.nightly-retry/edit'));
  await tab(page, 'list').click();
  const rows = main(page).locator('button.flow-list__row');
  await expect(rows).toHaveCount(7);
  const form = main(page).locator('aside.flow__form');
  const ids = await rows.evaluateAll((all) => all.map((el) => el.getAttribute('data-flow-id')));
  for (const id of ids) {
    await main(page).locator(`button[data-flow-id="${id}"]`).click();
    await expect(form).toBeVisible();
    // Its id as text, and no field, choice or box of any form.
    await expect(form.locator('.flow-form__facts').first()).toBeVisible();
    await expect(form.locator('input, select, textarea, [role="combobox"], [role="switch"]')).toHaveCount(0);
    for (const name of ['add', 'remove']) await expect(form.getByRole('button', { name, exact: true })).toHaveCount(0);
  }
  await expect(main(page).getByRole('button', { name: /^remove/ })).toHaveCount(0);
});

// Every kind of start and step, and every field there is.
const EVERY = readFileSync(new URL('./vectors/every-field.yaml', import.meta.url), 'utf8');
const WRITABLE = 'input, select, textarea, [contenteditable="true"], [role="combobox"], [role="switch"], [role="checkbox"]';

test('R.C46 read alone, no kind’s form and no card can change anything, and no draft is asked for', async ({ page }) => {
  const asked: string[] = [];
  page.on('request', (r) => {
    if (r.url().includes('/api/portal/automations') && (r.url().includes('/draft') || r.method() !== 'GET')) asked.push(`${r.method()} ${r.url()}`);
  });
  await page.route(
    '**/api/portal/automations/zaentrum.nightly-retry/versions/*',
    outlasting((route) => route.fulfill({ json: { number: 1, code: EVERY } })),
  );
  await page.clock.install();
  await page.goto(address('/automations/zaentrum.nightly-retry/edit'));
  await tab(page, 'list').click();
  const rows = main(page).locator('button.flow-list__row');
  await expect(rows.first()).toBeVisible();
  const ids = await rows.evaluateAll((all) => all.map((el) => el.getAttribute('data-flow-id')!));
  expect(ids.length).toBeGreaterThanOrEqual(19);

  // The form's one button closes it. A script step has try beside it, which
  // changes nothing; its code is no field to write in.
  const nothingToChange = async (script = false) => {
    await expect(form(page)).toBeVisible();
    await expect(form(page).locator(WRITABLE)).toHaveCount(0);
    await expect(form(page).getByRole('button')).toHaveCount(script ? 2 : 1);
    await expect(form(page).getByRole('button', { name: 'close', exact: true })).toBeVisible();
    if (script) await expect(form(page).getByRole('button', { name: 'try', exact: true })).toBeVisible();
  };
  for (const id of ids) {
    await main(page).locator(`button[data-flow-id="${id}"]`).press('Enter');
    await expect(form(page).locator('.flow-form__facts').first()).toBeVisible();
    await nothingToChange(id === 'two');
    await page.keyboard.press('Delete');
  }
  await h1(page).getByRole('button').click();
  await expect(form(page)).toContainText('parameters');
  await nothingToChange();
  await expect(rows).toHaveCount(ids.length);
  await closeForm(page);

  await tab(page, 'drawing').click();
  const cards = main(page).locator('.react-flow__node');
  await expect(cards.first()).toBeVisible();
  const count = await cards.count();
  await expect(main(page).getByRole('button', { name: /tidy|new|remove|add/ })).toHaveCount(0);
  await expect(main(page).locator('.react-flow__handle.connectable')).toHaveCount(0);
  // Where one card stands from another, before and after a drag of it.
  const apart = async () => {
    const [a, b] = await Promise.all(['look', 'some'].map((id) => main(page).locator(`.react-flow__node[data-nc-card="${id}"]`).boundingBox()));
    return [Math.round(a!.x - b!.x), Math.round(a!.y - b!.y)];
  };
  const before = await apart();
  const box = (await main(page).locator('.react-flow__node[data-nc-card="look"]').boundingBox())!;
  await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width / 2 + 90, box.y + box.height / 2 + 90, { steps: 6 });
  await page.mouse.up();
  expect(await apart()).toEqual(before);
  await main(page).locator('.react-flow__node[data-nc-card="look"]').focus();
  await page.keyboard.press('Delete');
  await page.keyboard.press('Backspace');
  await expect(cards).toHaveCount(count);
  // Long after the editor would have read a draft again.
  await page.clock.runFor(30_000);
  expect(asked).toEqual([]);
});

// ─── take as draft ───────────────────────────────────────────────────────────

const take = (page: Page) => button(page, 'take as draft: version 1');
const versions = (page: Page) => page.getByRole('region', { name: 'versions' });

test('R.C46 an older version is taken as the draft, and the editor opens on it', async ({ page }) => {
  await page.goto(address('/automations/own.mine', 'versions'));
  // The newest is the one a draft begins from: no button on it.
  await expect(take(page)).toBeVisible();
  await expect(main(page).getByRole('button', { name: /^take as draft/ })).toHaveCount(1);
  await take(page).click();
  await inEditor(page);
  await expect(dialog(page)).toHaveCount(0);
  await expect(publish(page)).toBeVisible();
  const [draft, version] = await Promise.all([api(page, 'own.mine/draft'), api(page, 'own.mine/versions/1')]);
  expect(draft.code).toBe(version.code);
});

test('R.C46 take as draft asks where a draft would be lost', async ({ page }) => {
  await page.goto(address('/automations/own.mine', 'versions'));
  await expect(take(page)).toBeVisible();
  await saved(page, FLOW);
  await take(page).click();
  await expect(dialog(page)).toContainText('harness');
  await expect(fact(page, 'version')).toHaveText('1');
  await dialog(page).getByRole('button', { name: 'cancel', exact: true }).click();
  expect((await api(page, 'own.mine/draft')).code).toBe(FLOW);
  await take(page).click();
  await dialog(page).getByRole('button', { name: 'take as draft', exact: true }).click();
  await inEditor(page);
  await expect.poll(() => api(page, 'own.mine/draft').then((d) => d.code)).not.toBe(FLOW);
});

test('R.C46 take as draft is not offered on an addon’s automation or the platform’s', async ({ page }) => {
  let from = '';
  await page.route('**/api/portal/automations/own.mine', outlasting(async (route) => {
    const body = await (await route.fetch()).json();
    await route.fulfill({ json: { ...body, from, fromTitle: from } });
  }));
  for (const of of ['platform', 'example']) {
    from = of;
    await page.goto(address('/automations/own.mine', 'versions'));
    await expect(versions(page)).toContainText('1');
    await expect(main(page).getByRole('button', { name: /^take as draft/ })).toHaveCount(0);
  }
});

test('R.C46 take as draft is not offered below 768 pixels', async ({ page }) => {
  await page.setViewportSize({ width: 767, height: 800 });
  await page.goto(address('/automations/own.mine', 'versions'));
  await expect(main(page).locator('.nc-status').first()).toBeVisible();
  await expect(main(page)).toContainText('version');
  await expect(main(page).getByRole('button', { name: /^take as draft/ })).toHaveCount(0);
});

// ─── widths ──────────────────────────────────────────────────────────────────

// What this change draws that leaves the window, or is cut off.
const overflow = (page: Page) =>
  page.evaluate(() => {
    const wide = document.documentElement.clientWidth;
    const out = [...document.querySelectorAll<HTMLElement>('.automations__dialog, .automations__dialog *, aside.flow__form, aside.flow__form *, .flow__do, .flow__do *')]
      .filter((el) => {
        const box = el.getBoundingClientRect();
        // What a table or a script scrolls sideways is inside its own box.
        if (box.width <= 1 || el.parentElement?.closest('.nc-datatable, .automations__code')) return false;
        return box.right > wide + 0.5 || box.left < -0.5 || (el.scrollWidth > el.clientWidth + 1 && el.clientWidth > 0 && getComputedStyle(el).overflowX === 'hidden');
      })
      .map((el) => `${el.tagName}.${el.getAttribute('class')} ${el.textContent?.slice(0, 20)}`);
    if (document.documentElement.scrollWidth > wide) out.push('the page scrolls sideways');
    return out;
  });

for (const width of [768, 1024, 1200, 1920]) {
  for (const text of ['100%', '200%']) {
    test(`R.C46 at ${width} px and ${text} text the question and a form to read cut nothing off`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await edit(page, 'publish-next');
      await page.addStyleTag({ content: `html { font-size: ${text} }` });
      await publish(page).click();
      await expect(yes(page)).toBeEnabled();
      await expect(yes(page)).toBeInViewport();
      await expect.poll(() => overflow(page)).toEqual([]);

      await page.goto(address('/automations/zaentrum.nightly-retry/edit'));
      await page.addStyleTag({ content: `html { font-size: ${text} }` });
      await tab(page, 'list').click();
      const rows = main(page).locator('button.flow-list__row');
      await expect(rows).toHaveCount(7);
      // By keys: at 200% an open form stands over the rows.
      for (const i of [0, 1, 6]) {
        await rows.nth(i).press('Enter');
        await expect(main(page).locator('aside.flow__form')).toBeVisible();
        await expect.poll(() => overflow(page)).toEqual([]);
        await page.keyboard.press('Escape');
      }
    });
  }
}
