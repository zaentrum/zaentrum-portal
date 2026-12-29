// R.C53, two versions of a flow compared, and a flow as a file, in a real
// browser. The mock holds the drafts with their revisions as the server does
// (mock-automations.mjs); the code of the versions that are compared is made of
// the request on its way.
import { readFileSync } from 'node:fs';
import { expect, outlasting, test, type Page } from './test';

const main = (page: Page) => page.getByRole('main');
const button = (page: Page, name: string) => main(page).getByRole('button', { name, exact: true });
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true });
const dialog = (page: Page) => page.getByRole('dialog');
const inDialog = (page: Page, name: string) => dialog(page).getByRole('button', { name, exact: true });
const fact = (page: Page, name: string) => dialog(page).locator('.nc-facts__item').filter({ has: page.locator('.nc-facts__name').getByText(name, { exact: true }) }).locator('.nc-facts__value');
const banner = (page: Page, text: string) => page.locator('.nc-strip').filter({ hasText: text });
const versions = (page: Page) => page.getByRole('region', { name: 'versions' });
const older = (page: Page) => dialog(page).locator('.cm-merge-a');
const later = (page: Page) => dialog(page).locator('.cm-merge-b');

const address = (at: string, mode = '') => `/?view=shell&at=${encodeURIComponent(at)}&automations-on=1${mode ? `&automations=${mode}` : ''}`;
const itsPage = (page: Page, mode: string) => page.goto(address('/automations/own.mine', mode));
const draft = async (page: Page) => (await page.request.get('/api/portal/automations/own.mine/draft')).json();
async function saved(page: Page, code: string) {
  const { revision } = await draft(page);
  expect((await page.request.put('/api/portal/automations/own.mine/draft', { data: { code, revision } })).status()).toBe(200);
}
// The code of each version, by its number.
const codes = (page: Page, of: Record<number, string>) =>
  page.route(
    '**/api/portal/automations/own.mine/versions/*',
    outlasting((route) => {
      const number = Number(route.request().url().split('/').pop());
      return route.fulfill({ json: { number, code: of[number] } });
    }),
  );
async function compare(page: Page) {
  await versions(page).getByRole('button', { name: 'compare', exact: true }).click();
  await expect(dialog(page)).toHaveAccessibleName('mine');
}

// Eight notices one after the other; `last` is the title of the eighth.
const long = (last: string, places = 0) => `flow: 1
title: mine

starts:
  - id: by-hand
    kind: hand
    next: s1

steps:
${[1, 2, 3, 4, 5, 6, 7].map((n) => `  - id: s${n}\n    kind: tell\n    title: told ${n}\n    next: s${n + 1}\n`).join('\n')}
  - id: s8
    kind: tell
    title: ${last}

layout:
  by-hand: [0, ${places}]
`;

// Another flow: `only` is gone, `other` came, and the start leads to it.
const OTHER = `flow: 1
title: mine

starts:
  - id: by-hand
    kind: hand
    next: other

steps:
  - id: other
    kind: tell
    title: told
`;

test('R.C53 two versions are compared as code, side by side, without layout, equal lines folded', async ({ page }) => {
  await codes(page, { 1: long('told 8'), 2: long('told again', 40) });
  await itsPage(page, 'versions');
  await compare(page);
  // It opens on the one that runs and the one before it.
  await expect(dialog(page).getByRole('combobox', { name: 'old' })).toHaveValue('1');
  await expect(dialog(page).getByRole('combobox', { name: 'new' })).toHaveValue('2');
  await expect(fact(page, 'places')).toHaveText('left out');
  await expect(older(page).locator('.cm-changedLine')).toHaveText(['    title: told 8']);
  await expect(later(page).locator('.cm-changedLine')).toHaveText(['    title: told again']);
  // One sign for each line that differs, on either side.
  for (const [side, sign] of [[older(page), '"−"'], [later(page), '"+"']] as const) {
    const signs = await side.locator('.cm-changedLine, .cm-changedLine *').evaluateAll((all) => all.map((el) => getComputedStyle(el, '::before').content).filter((c) => c !== 'none'));
    expect(signs).toEqual([sign]);
  }
  const [a, b] = [await older(page).boundingBox(), await later(page).boundingBox()];
  expect(b!.x).toBeGreaterThanOrEqual(a!.x + a!.width - 1);
  await expect(dialog(page)).not.toContainText('layout:');
  // Equal lines are folded, and a press opens them: here from the keyboard.
  await expect(older(page)).not.toContainText('title: told 2');
  // The number of the lines folded, and no words.
  const fold = older(page).getByRole('button', { name: /^⋯ \d+$/ });
  await expect(fold).toHaveCount(1);
  // It takes the focus once it is drawn.
  await expect(fold).toHaveAttribute('tabindex', '0');
  await fold.focus();
  await expect(fold).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(older(page)).toContainText('title: told 2');
  await expect(later(page)).toContainText('title: told 2');
  await expect(older(page).locator('.cm-content')).toBeFocused();
  // Neither side is written.
  await expect(later(page).locator('.cm-content')).toHaveAttribute('contenteditable', 'false');
});

test('R.C53 two that differ in their places alone are the same', async ({ page }) => {
  await codes(page, { 1: long('told 8'), 2: long('told 8', 40) });
  await itsPage(page, 'versions');
  await compare(page);
  await expect(dialog(page).getByText('same', { exact: true })).toBeVisible();
  await expect(dialog(page).locator('.cm-editor')).toHaveCount(0);
  await expect(tab(page, 'drawing')).toHaveCount(0);
});

test('R.C53 under 1,024 pixels the two stand one after the other', async ({ page }) => {
  await page.setViewportSize({ width: 900, height: 800 });
  await codes(page, { 1: long('told 8'), 2: long('told again') });
  await itsPage(page, 'versions');
  await compare(page);
  await expect(dialog(page).locator('.cm-editor')).toHaveCount(1);
  await expect(dialog(page).locator('.cm-deletedChunk')).toContainText('title: told 8');
  await expect(dialog(page).locator('.cm-changedLine')).toHaveText('    title: told again');
});

test('R.C53 on the drawing the later one is marked new and changed, and what is gone is listed with its exits', async ({ page }) => {
  await itsPage(page, 'versions');
  await saved(page, OTHER);
  await page.reload();
  await compare(page);
  await expect(dialog(page).getByRole('combobox', { name: 'new' })).toHaveValue('draft');
  await expect(dialog(page).getByRole('combobox', { name: 'old' })).toHaveValue('2');
  await tab(page, 'drawing').click();
  const card = (id: string) => dialog(page).locator(`.react-flow__node[data-nc-card="${id}"]`);
  await expect(card('other')).toContainText('new');
  await expect(card('by-hand')).toContainText('changed');
  const gone = dialog(page).getByRole('region', { name: 'gone' });
  await expect(gone).toContainText('only');
  await expect(gone.locator('.nc-facts__item').filter({ hasText: 'next' })).toContainText('—');
  // Chosen the other way round, what came is what is gone.
  await dialog(page).getByRole('combobox', { name: 'old' }).selectOption('draft');
  await dialog(page).getByRole('combobox', { name: 'new' }).selectOption('2');
  await expect(card('only')).toContainText('new');
  // Gone is `other` now, which the list says by its title.
  await expect(gone).toContainText('told');
  await expect(gone).not.toContainText('only');
});

test('R.C53 below 768 pixels there is the code and no drawing', async ({ page }) => {
  await page.setViewportSize({ width: 700, height: 800 });
  await codes(page, { 1: long('told 8'), 2: long('told again') });
  await itsPage(page, 'versions');
  await compare(page);
  await expect(dialog(page).locator('.cm-changedLine')).toHaveText('    title: told again');
  await expect(tab(page, 'drawing')).toHaveCount(0);
});

test('R.C53 another’s save is compared with what stands on the page, before one is taken', async ({ page }) => {
  await page.goto(address('/automations/own.mine/edit', 'publish-next'));
  await tab(page, 'list').click();
  const { code } = await draft(page);
  await saved(page, code.replace('title: mine', 'title: theirs'));
  const row = main(page).locator('button[data-flow-id="only"]');
  await row.focus();
  await page.keyboard.press('Delete');
  const asks = banner(page, 'changed by harness');
  await expect(asks.getByRole('button')).toHaveText(['compare', 'take theirs', 'keep mine']);
  await asks.getByRole('button', { name: 'compare' }).click();
  await expect(fact(page, 'old')).toHaveText('changed by harness');
  await expect(fact(page, 'new')).toHaveText('not saved');
  await expect(older(page)).toContainText('title: theirs');
  await expect(older(page)).toContainText('id: only');
  await expect(later(page)).toContainText('title: mine');
  await expect(later(page)).not.toContainText('id: only');
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
  await expect(asks).toBeVisible();
});

test('R.C53 compare at a script of the question opens the whole flow, and leaves the question as it was', async ({ page }) => {
  await page.route(
    '**/api/portal/automations/own.mine/changes',
    outlasting(async (route) => {
      const body = await (await route.fetch()).json();
      const script = { path: 'steps/only/code', kind: 'script', lines: [{ kind: 'went', text: 'a = 1' }, { kind: 'came', text: 'a = 2' }] };
      await route.fulfill({ json: { ...body, changes: [...body.changes, script] } });
    }),
  );
  await page.goto(address('/automations/own.mine/edit', 'publish-next'));
  await button(page, 'publish').click();
  await dialog(page).getByRole('textbox', { name: 'note' }).fill('kept');
  await inDialog(page, 'compare').click();
  await expect(fact(page, 'old')).toHaveText('version 1');
  await expect(fact(page, 'new')).toHaveText('draft');
  await expect(older(page)).toContainText('catalog retry all');
  await expect(later(page)).toContainText('catalog failed');
  await expect(dialog(page)).toHaveCount(1);
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveAccessibleName('publish mine');
  await expect(dialog(page).getByRole('textbox', { name: 'note' })).toHaveValue('kept');
  await expect(inDialog(page, 'compare')).toBeFocused();
});

// ─── the file ────────────────────────────────────────────────────────────────

async function downloaded(page: Page, press: () => Promise<unknown>) {
  const [file] = await Promise.all([page.waitForEvent('download'), press()]);
  return { name: file.suggestedFilename(), code: readFileSync(await file.path(), 'utf8') };
}
const file = (code: string | Buffer) => ({ name: 'flow.yaml', mimeType: 'application/yaml', buffer: Buffer.from(code) });
const chooser = (page: Page) => dialog(page).getByLabel('file');
const menu = async (page: Page, of: string, item: string) => {
  await button(page, of).click();
  await page.getByRole('menuitem', { name: item, exact: true }).click();
};

test('R.C53 export writes the version that runs, or a side of the comparison, to <name>.yaml', async ({ page }) => {
  await codes(page, { 1: long('told 8'), 2: long('told again', 40) });
  await itsPage(page, 'versions');
  // With its places: the file is the code as the server gives it.
  expect(await downloaded(page, () => menu(page, 'automation: mine', 'export'))).toEqual({ name: 'own.mine.yaml', code: long('told again', 40) });
  await compare(page);
  expect(await downloaded(page, () => inDialog(page, 'export: version 1').click())).toEqual({ name: 'own.mine.yaml', code: long('told 8') });
});

test('R.C53 by keyboard alone: compare, export a side, and back to where it was asked', async ({ page }) => {
  await codes(page, { 1: long('told 8'), 2: long('told again') });
  await itsPage(page, 'versions');
  const asks = versions(page).getByRole('button', { name: 'compare', exact: true });
  await asks.focus();
  await page.keyboard.press('Enter');
  await expect(older(page)).toContainText('title: told 8');
  const out = inDialog(page, 'export: version 1');
  for (let i = 0; i < 20 && !(await out.evaluate((el) => el === document.activeElement)); i++) await page.keyboard.press('Tab');
  await expect(out).toBeFocused();
  expect((await downloaded(page, () => page.keyboard.press('Enter'))).code).toBe(long('told 8'));
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toHaveCount(0);
  await expect(asks).toBeFocused();
});

// What leaves the window, or is cut off. The code and the drawing move inside
// their own boxes.
const overflow = (page: Page) =>
  page.evaluate(() => {
    const wide = document.documentElement.clientWidth;
    const out = [...document.querySelectorAll<HTMLElement>('.automations__dialog, .automations__dialog *')]
      .filter((el) => {
        const box = el.getBoundingClientRect();
        if (box.width <= 1 || el.parentElement?.closest('.cm-editor, .nc-canvas')) return false;
        return box.right > wide + 0.5 || box.left < -0.5 || (el.scrollWidth > el.clientWidth + 1 && el.clientWidth > 0 && getComputedStyle(el).overflowX === 'hidden');
      })
      .map((el) => `${el.tagName}.${el.getAttribute('class')} ${el.textContent?.slice(0, 20)}`);
    if (document.documentElement.scrollWidth > wide) out.push('the page scrolls sideways');
    return out;
  });

for (const width of [768, 1024, 1200, 1920]) {
  for (const text of ['100%', '200%']) {
    test(`R.C53 at ${width} px and ${text} text the comparison cuts nothing off`, async ({ page }) => {
      await page.setViewportSize({ width, height: 900 });
      await codes(page, { 1: long('told 8'), 2: long('a title that is as long as one of these may well be told') });
      await itsPage(page, 'versions');
      await page.addStyleTag({ content: `html { font-size: ${text} }` });
      await compare(page);
      await expect(dialog(page).locator('.cm-changedLine').first()).toBeVisible();
      await expect.poll(() => overflow(page)).toEqual([]);
      await tab(page, 'drawing').click();
      await expect(dialog(page).locator('.react-flow__node').first()).toBeVisible();
      await expect.poll(() => overflow(page)).toEqual([]);
    });
  }
}

test('R.C53 import makes a new one from a file, under a title and a name', async ({ page }) => {
  await page.goto(address('/automations'));
  await menu(page, 'automations', 'import');
  await expect(dialog(page)).toHaveAccessibleName('new automation');
  await dialog(page).getByLabel('title').fill('brought');
  await expect(inDialog(page, 'import')).toBeDisabled();
  await chooser(page).setInputFiles(file(OTHER));
  await inDialog(page, 'import').click();
  await expect(tab(page, 'drawing')).toBeVisible();
  expect(await (await page.request.get('/api/portal/automations/own.brought/draft')).json()).toMatchObject({ code: OTHER });
});

test('R.C53 import into one of the installation’s own says whose draft would be lost', async ({ page }) => {
  await itsPage(page, 'publish-next');
  await menu(page, 'automation: mine', 'import');
  await expect(inDialog(page, 'import')).toBeDisabled();
  await chooser(page).setInputFiles(file(OTHER));
  await expect(fact(page, 'draft')).toContainText('first');
  await inDialog(page, 'import').click();
  await expect(tab(page, 'drawing')).toBeVisible();
  await expect.poll(() => draft(page).then((d) => d.code)).toBe(OTHER);
});

test('R.C53 without a draft nothing is asked; another’s save meanwhile is refused, and asked anew', async ({ page }) => {
  await itsPage(page, 'versions');
  await menu(page, 'automation: mine', 'import');
  await chooser(page).setInputFiles(file(OTHER));
  await expect(inDialog(page, 'import')).toBeEnabled();
  await expect(fact(page, 'draft')).toHaveCount(0);
  await saved(page, long('theirs'));
  await inDialog(page, 'import').click();
  await expect(banner(page, 'changed by harness')).toBeVisible();
  await expect(fact(page, 'draft')).toContainText('harness');
  await inDialog(page, 'import').click();
  await expect.poll(() => draft(page).then((d) => d.code)).toBe(OTHER);
});

test('R.C53 a file over 1 MiB and one that is no text are refused; one with a fault is taken and says it', async ({ page }) => {
  const puts: string[] = [];
  page.on('request', (r) => r.method() === 'PUT' && puts.push(r.url()));
  await itsPage(page, 'versions');
  await menu(page, 'automation: mine', 'import');
  // One whose reading fails is not taken either; the ones after it are read.
  await page.evaluate(() => {
    const read = File.prototype.arrayBuffer;
    File.prototype.arrayBuffer = () => {
      File.prototype.arrayBuffer = read;
      return Promise.reject(new DOMException('gone', 'NotReadableError'));
    };
  });
  await chooser(page).setInputFiles(file(OTHER));
  await expect(dialog(page)).toContainText('file: not readable');
  await expect(inDialog(page, 'import')).toBeDisabled();
  for (const [bytes, word] of [
    [Buffer.alloc((1 << 20) + 1, 'a'), 'flow: too large'],
    [Buffer.from([0x66, 0xff, 0x00, 0x01]), 'file: not readable'],
  ] as const) {
    await chooser(page).setInputFiles(file(bytes));
    await expect(dialog(page)).toContainText(word);
    await expect(inDialog(page, 'import')).toBeDisabled();
  }
  expect(puts).toEqual([]);
  await chooser(page).setInputFiles(file('flow: 1\n\ttitle: x\n'));
  await expect(dialog(page)).not.toContainText('file: not readable');
  await inDialog(page, 'import').click();
  await expect(tab(page, 'code')).toBeVisible();
  await expect(main(page)).toContainText('tab: not allowed');
});

test('R.C53 one that isn’t the installation’s own has export and no import', async ({ page }) => {
  await page.goto(address('/automations/zaentrum.nightly-retry'));
  await button(page, 'automation: nightly retry').click();
  await expect(page.getByRole('menuitem', { name: 'export', exact: true })).toBeVisible();
  await expect(page.getByRole('menuitem', { name: 'import', exact: true })).toHaveCount(0);
});
