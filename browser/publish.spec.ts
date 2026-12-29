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
  const before = await field.innerText();
  await field.click();
  await page.keyboard.press('End');
  await page.keyboard.type('x');
  await page.keyboard.press('Tab');
  await page.keyboard.press('Enter');
  expect(await field.innerText()).toBe(before);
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

// ─── take as draft ───────────────────────────────────────────────────────────

const take = (page: Page) => button(page, 'take as draft: version 1');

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
