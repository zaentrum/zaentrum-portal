// R.C49: the question on a run's page and in the bell, and a run that a fact
// started, in a real browser. The runs are made by the mock (mock-questions.mjs,
// ?automations=ask): the server's answer files hold none that asks.
import { createRequire } from 'node:module';
import { expect, test, type Locator, type Page } from './test';

test.use({ timezoneId: 'UTC' });

const id = (n: number) => String(n).padStart(32, '0');
const RUNS = { one: id(61), each: id(62), paused: id(63), fact: id(64), ended: id(66) };
const address = (at: string, query = '') => `/?view=shell&at=${encodeURIComponent(at)}&automations=ask&automations-on=1${query}`;
const openRun = (page: Page, run: string, query = '') => page.goto(address(`/automations/own.ask/runs/${run}`, query));
const evening = (page: Page) => page.clock.install({ time: new Date('2026-03-01T10:00:00Z') });

const main = (page: Page) => page.getByRole('main');
const cards = (page: Page) => main(page).locator('.automations__question');
const button = (page: Page, name: string, n = 0) => cards(page).nth(n).getByRole('button', { name, exact: true });
const state = (page: Page) => main(page).locator('.automations__heading .nc-status');
const heard = (page: Page) => main(page).locator('.automations__heard');
const bell = (page: Page) => page.getByRole('button', { name: /notices|alerts/i }).first();
const panel = (page: Page) => page.getByRole('dialog', { name: 'Notices' });
const asking = (page: Page) => panel(page).locator('.nb__row--asks');

function sent(page: Page) {
  const out: { path: string; body: unknown }[] = [];
  page.on('request', (req) => {
    const { pathname } = new URL(req.url());
    if (req.method() === 'POST' && pathname.startsWith('/api/portal/automation')) out.push({ path: pathname.slice('/api/portal/'.length), body: req.postDataJSON() });
  });
  return out;
}

const axe = createRequire(import.meta.url).resolve('axe-core/axe.min.js');
async function violations(page: Page) {
  await page.addScriptTag({ path: axe });
  return page.evaluate(async () => {
    type Run = (of: unknown) => Promise<{ violations: { id: string; nodes: { html: string }[] }[] }>;
    const { run } = (window as unknown as { axe: { run: Run } }).axe;
    const found = await run({ exclude: ['.nc-usermenu__trigger'] });
    return found.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html.slice(0, 80)).join(' | ')}`);
  });
}

// Nothing of a card or an entry sticks out of the page.
const outside = (page: Page, within: string) =>
  page.evaluate((selector) => {
    const width = document.documentElement.clientWidth;
    const found: string[] = [];
    const roots = document.querySelectorAll(selector);
    if (roots.length === 0) found.push('nothing to measure');
    for (const root of roots) {
      for (const el of [root, ...root.querySelectorAll('*')]) {
        const box = el.getBoundingClientRect();
        if (box.width > 1 && (box.right > width + 0.5 || box.left < -0.5)) found.push(`${el.tagName}.${el.getAttribute('class')}`);
      }
    }
    return found;
  }, within);

test('R.C49 a question stands above everything else, and yes answers it once', async ({ page }) => {
  await evening(page);
  const posts = sent(page);
  await openRun(page, RUNS.one);
  await expect(cards(page)).toHaveCount(1);
  const card = cards(page);
  await expect(card.getByRole('heading', { level: 2 })).toHaveText('first batch');
  await expect(card.locator('dt')).toHaveText(['frees', 'kept', 'titles', 'until']);
  await expect(card.locator('dd')).toHaveText(['412 GB', '0', '20', '31 March 2026, 09:00']);
  await expect(card.getByRole('button')).toHaveText(['no', 'yes']);
  // Above the strip, the views and the drawing.
  const top = (await card.boundingBox())!.y;
  expect((await main(page).getByRole('tablist').boundingBox())!.y).toBeGreaterThan(top);

  await button(page, 'yes').click();
  await expect(cards(page)).toHaveCount(0);
  expect(posts).toEqual([{ path: `automation-runs/${RUNS.one}/answer`, body: { step: 'first-batch:1', yes: true } }]);
  await expect(heard(page)).toHaveText('first batch yes');
  await expect(state(page)).toHaveText('done');
  await expect(main(page).locator('.automations__heading .automations__state')).toBeFocused();

  // Its row says the answer, by whom and when.
  await main(page).getByRole('tab', { name: 'steps' }).click();
  const answered = main(page).locator('.automations__steps tbody tr[data-key]').first();
  await expect(answered).toContainText('yes');
  await expect(answered).toContainText('harness');
  await expect(answered).toContainText('09:45');
});

test('R.C49 no answers it too', async ({ page }) => {
  await evening(page);
  const posts = sent(page);
  await openRun(page, RUNS.one);
  await button(page, 'no').click();
  await expect(cards(page)).toHaveCount(0);
  expect(posts.map((p) => p.body)).toEqual([{ step: 'first-batch:1', yes: false }]);
  await expect(heard(page)).toHaveText('first batch no');
});

test('R.C49 another admin was first: the answer given stands in its place, without buttons', async ({ page }) => {
  await evening(page);
  await openRun(page, RUNS.one, '&answer=taken');
  await button(page, 'yes').click();
  const card = cards(page);
  await expect(card).toHaveCount(1);
  await expect(card.getByRole('button')).toHaveCount(0);
  await expect(card.locator('dt')).toHaveText(['frees', 'kept', 'titles', 'answer']);
  await expect(card.locator('dd').last()).toContainText('no');
  await expect(card.locator('dd').last()).toContainText('second');
  await expect(card.locator('dd').last()).toContainText('09:45');
  // Until the page is left, also after it was read again.
  await page.clock.runFor(12_000);
  await expect(card).toHaveCount(1);
});

test('R.C49 two pages answer at once: one counts, the other says which', async ({ page, context }) => {
  await openRun(page, RUNS.one);
  const other = await context.newPage();
  await openRun(other, RUNS.one);
  await expect(cards(other)).toHaveCount(1);
  await expect(cards(page)).toHaveCount(1);
  await Promise.all([button(page, 'yes').click(), button(other, 'no').click()]);
  await expect.poll(async () => (await cards(page).count()) + (await cards(other).count())).toBe(1);
  const lost = (await cards(page).count()) ? page : other;
  await expect(cards(lost).getByRole('button')).toHaveCount(0);
  await expect(cards(lost).locator('dd').last()).toContainText(lost === page ? 'no' : 'yes');
});

test('R.C49 a paused run keeps its question, a run that ended has none', async ({ page }) => {
  await openRun(page, RUNS.paused);
  await expect(state(page)).toHaveText('paused');
  await expect(cards(page).getByRole('button')).toHaveText(['no', 'yes']);
  await openRun(page, RUNS.ended);
  await expect(state(page)).toHaveText('stopped');
  await expect(main(page).getByRole('tablist')).toBeVisible();
  await expect(cards(page)).toHaveCount(0);
});

test('R.C49 questions of a loop: a card each, the oldest first, with its item', async ({ page }) => {
  const posts = sent(page);
  await openRun(page, RUNS.each);
  await expect(cards(page)).toHaveCount(2);
  await expect(cards(page).nth(0)).toContainText('item 14 of 20');
  await expect(cards(page).nth(1)).toContainText('item 15 of 20');
  await button(page, 'yes', 1).click();
  await expect(cards(page)).toHaveCount(1);
  await expect(cards(page)).toContainText('item 14 of 20');
  expect(posts[0].body).toEqual({ step: 'batches:1[15]/first-batch:1', yes: true });
});

test('R.C49 the buttons are off until the answer is there, and a call ends after 30 seconds', async ({ page }) => {
  await evening(page);
  await openRun(page, RUNS.one);
  let posts = 0;
  await page.route('**/api/portal/automation-runs/*/answer', () => void posts++);
  await button(page, 'yes').click();
  await expect(button(page, 'yes')).toBeDisabled();
  await expect(button(page, 'no')).toBeDisabled();
  await page.clock.runFor(31_000);
  await expect(button(page, 'yes')).toBeEnabled();
  await expect(main(page).locator('.automations__question .nc-strip')).toContainText('answer: failed');
  expect(posts).toBe(1);
});

test('R.C49 a run that is no longer asking reads anew, and the card goes', async ({ page }) => {
  await openRun(page, RUNS.one);
  await expect(cards(page)).toHaveCount(1);
  await page.route('**/api/portal/automation-runs/*/answer', (route) => route.fulfill({ status: 409, json: { error: 'not-asked' } }));
  await button(page, 'yes').click();
  await expect(cards(page)).toHaveCount(0);
});

test('R.C49 the bell: none, one, three and 120 questions', async ({ page }) => {
  // No question: what stood there before, and no word of them.
  await page.goto(`/?view=shell&at=/`);
  await bell(page).click();
  await expect(panel(page)).toBeVisible();
  await expect(asking(page)).toHaveCount(0);

  await page.goto(address('/', ''));
  await bell(page).click();
  // Three are open: of the run that asks once, and two of the loop, with the paused one.
  await expect(asking(page)).toHaveCount(4);
  await expect(asking(page).first().locator('.nb__asks > *')).toHaveText(['first batch', 'retire originals own.ask', 'frees 412 GB', 'kept 0', 'titles 20', 'until 31 March 2026, 09:00']);
  // One press each, to the run: no yes, no no and no way to put one away.
  await expect(asking(page).getByRole('button')).toHaveCount(4);
  // A question of a loop says which item, as the run's page does.
  await expect(asking(page).filter({ hasText: 'item 14 of 20' })).toHaveCount(1);
  await expect(asking(page).filter({ hasText: 'item 15 of 20' })).toHaveCount(1);
  // With the two notices of one's own.
  await expect(bell(page)).toHaveAttribute('aria-label', 'Notices, 6 unread');
  await asking(page).first().getByRole('button').click();
  await expect(panel(page)).toBeHidden();
  await expect(cards(page).first()).toBeVisible();
});

test('R.C49 the bell says how many more there are than it holds', async ({ page }) => {
  await page.goto(address('/', '&questions=116'));
  await expect(bell(page)).toHaveAttribute('aria-label', 'Notices, 122 unread');
  await bell(page).click();
  await expect(asking(page)).toHaveCount(100);
  // Counted apart from the notices.
  await expect(panel(page).locator('.nb__list > li', { hasText: 'further questions' })).toHaveText('further questions 20');
});

// The run's answer as another server, or another moment, would give it.
async function answering(page: Page, change: (run: Record<string, any>) => void) {
  await page.route('**/api/portal/automation-runs/*?*', async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    change(json);
    await route.fulfill({ response, json });
  });
}

const middle = async (of: Locator) => {
  const box = (await of.boundingBox())!;
  return [box.x + box.width / 2, box.y + box.height / 2] as const;
};
const holds = (page: Page, at: readonly [number, number]) => page.evaluate(([x, y]) => document.elementFromPoint(x, y)?.textContent, at);

test('R.C49 a second press where the next card has come to stand answers nothing', async ({ page }) => {
  await evening(page);
  const posts = sent(page);
  await openRun(page, RUNS.each);
  await expect(cards(page)).toHaveCount(2);
  await page.clock.pauseAt(new Date('2026-03-01T10:01:00Z'));
  const at = await middle(button(page, 'yes'));
  await page.mouse.click(...at);
  await expect(cards(page)).toHaveCount(1);
  // The other card's yes stands there now.
  expect(await holds(page, at)).toBe('yes');
  await page.clock.runFor(350);
  await page.mouse.click(...at);
  await expect(button(page, 'yes')).toHaveAttribute('aria-disabled', 'true');
  await expect(button(page, 'no')).toHaveAttribute('aria-disabled', 'true');
  // It can still be reached with the keys, which press nothing either.
  await button(page, 'yes').focus();
  await expect(button(page, 'yes')).toBeFocused();
  await page.keyboard.press('Enter');
  expect(posts).toHaveLength(1);
  await page.clock.runFor(300);
  await expect(button(page, 'yes')).not.toHaveAttribute('aria-disabled', 'true');
  await page.mouse.click(...at);
  await expect(cards(page)).toHaveCount(0);
  expect(posts.map((p) => (p.body as { step: string }).step)).toEqual(['batches:1[14]/first-batch:1', 'batches:1[15]/first-batch:1']);
});

test('R.C49 a card another read takes away leaves no press behind', async ({ page }) => {
  await evening(page);
  const posts = sent(page);
  let without = false;
  await answering(page, (run) => {
    if (without) run.questions = run.questions.slice(1);
  });
  await openRun(page, RUNS.each);
  await expect(cards(page)).toHaveCount(2);
  await page.clock.pauseAt(new Date('2026-03-01T10:01:00Z'));
  const at = await middle(button(page, 'yes'));
  without = true;
  await page.clock.runFor(5_100);
  await expect(cards(page)).toHaveCount(1);
  expect(await holds(page, at)).toBe('yes');
  await page.mouse.click(...at);
  await expect(button(page, 'yes')).toHaveAttribute('aria-disabled', 'true');
  expect(posts).toEqual([]);
});

test('R.C49 30 seconds without an answer give the buttons back, also where the read after hangs', async ({ page }) => {
  await evening(page);
  await openRun(page, RUNS.one);
  await expect(cards(page)).toHaveCount(1);
  await page.route('**/api/portal/automation-runs/*/answer', () => {});
  await page.route('**/api/portal/automation-runs/*?*', () => {});
  await button(page, 'yes').click();
  await expect(button(page, 'yes')).toBeDisabled();
  await page.clock.runFor(31_000);
  await expect(button(page, 'yes')).toBeEnabled();
  await expect(button(page, 'no')).toBeEnabled();
});

test('R.C49 a paused run answered: it stays paused, and read again it says who and when', async ({ page }) => {
  await evening(page);
  const posts = sent(page);
  await openRun(page, RUNS.paused);
  await button(page, 'yes').click();
  await expect(cards(page)).toHaveCount(0);
  expect(posts).toHaveLength(1);
  await page.reload();
  await expect(state(page)).toHaveText('paused');
  await expect(main(page).getByRole('tablist')).toBeVisible();
  await expect(cards(page)).toHaveCount(0);
  await main(page).getByRole('tab', { name: 'steps' }).click();
  const row = main(page).locator('.automations__steps tbody tr[data-key]').first();
  for (const part of ['paused', 'yes', 'harness', '09:45']) await expect(row).toContainText(part);
});

test('R.C49 a paused run another admin answered first: who and when', async ({ page }) => {
  await openRun(page, RUNS.paused, '&answer=taken');
  await button(page, 'yes').click();
  await expect(cards(page).getByRole('button')).toHaveCount(0);
  for (const part of ['no', 'second', '09:45']) await expect(cards(page).locator('dd').last()).toContainText(part);
});

test('R.C49 the cards come from the run: without its steps, with a long text, a hundred of 120', async ({ page }) => {
  const long = `${'a long line of text '.repeat(150)}end`;
  await answering(page, (run) => {
    const [q] = run.questions;
    run.steps = [];
    run.questions = Array.from({ length: 100 }, (_, i) => ({ ...q, path: `made:${i}`, step: `batch ${i + 1}`, shows: i ? [] : [{ name: 'titles', value: long }] }));
    run.questionsTotal = 120;
  });
  await openRun(page, RUNS.one);
  await expect(cards(page)).toHaveCount(100);
  await expect(cards(page).first().locator('dd').first()).toHaveText(long);
  await expect(main(page).getByText('further questions 20')).toBeVisible();
});

test('R.C49 an older server: no question, and nothing of one', async ({ page }) => {
  await answering(page, (run) => {
    delete run.questions;
    delete run.questionsTotal;
  });
  await page.route('**/api/portal/automation-notices', (route) => route.fulfill({ json: { notices: [], more: false, unseen: 0 } }));
  await openRun(page, RUNS.one);
  await expect(state(page)).toHaveText('waiting');
  await expect(main(page).getByRole('tablist')).toBeVisible();
  await expect(main(page).locator('.automations__strip')).toContainText('an answer');
  await expect(cards(page)).toHaveCount(0);
  await bell(page).click();
  await expect(asking(page)).toHaveCount(0);
});

test('R.C49 a run a fact started says the fact, when it occurred, and what it waits for', async ({ page }) => {
  await openRun(page, RUNS.fact);
  const fact = (name: string) => main(page).locator('.automations__strip dt', { hasText: new RegExp(`^${name}$`) }).locator('xpath=following-sibling::dd[1]');
  await expect(fact('started by')).toContainText('a fact');
  await expect(fact('started by')).toContainText('original settled');
  await expect(fact('started by')).toContainText('08:00');
  await expect(fact('waits for')).toContainText('a fact');
  await expect(fact('waits for')).toContainText('package ready');
  await expect(fact('until')).toHaveText('31 March 2026, 09:00');
});

test('R.C49 a fact no service offers any more stands by its name', async ({ page }) => {
  await page.route('**/api/portal/automation-steps', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), facts: [] } });
  });
  await openRun(page, RUNS.fact);
  await expect(main(page).locator('.automations__strip')).toContainText('catalog.original.settled');
  await expect(main(page).locator('.automations__strip')).toContainText('catalog.package.ready');
});

for (const [width, text] of [
  [390, 100],
  [320, 200],
  [768, 200],
  [1024, 100],
  [1280, 100],
  [1920, 100],
] as const) {
  test(`R.C49 the question at ${width} pixels, text at ${text} %`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await openRun(page, RUNS.each);
    if (text !== 100) await page.addStyleTag({ content: `html { font-size: ${text}%; }` });
    await expect(cards(page)).toHaveCount(2);
    expect(await outside(page, '.automations__question')).toEqual([]);
    // Measured at one moment: the labels above may still come.
    const { no, yes, card } = await cards(page)
      .first()
      .evaluate((el) => {
        const [no, yes] = [...el.querySelectorAll('button')].map((b) => b.getBoundingClientRect().toJSON() as DOMRect);
        return { card: el.getBoundingClientRect().toJSON() as DOMRect, no, yes };
      });
    if (process.env.SHOTS) await page.screenshot({ path: `${process.env.SHOTS}/question-${width}-${text}.png` });
    expect(Math.abs(no.y - yes.y)).toBeLessThan(1);
    expect(no.x).toBeLessThan(yes.x);
    if (width < 768) {
      expect(no.height).toBeGreaterThanOrEqual(44);
      // Over the card's width, but for its padding.
      expect(no.x - card.x).toBeLessThan(48);
      expect(card.x + card.width - (yes.x + yes.width)).toBeLessThan(48);
    } else {
      expect(card.x + card.width - (yes.x + yes.width)).toBeLessThan(48);
      // At the card's end: more room before them than after.
      expect(no.x - card.x).toBeGreaterThan(2 * (card.x + card.width - (yes.x + yes.width)));
    }
    expect(await violations(page)).toEqual([]);
    await bell(page).click();
    await expect(asking(page).first()).toBeVisible();
    expect(await outside(page, '.nb__panel')).toEqual([]);
  });
}
