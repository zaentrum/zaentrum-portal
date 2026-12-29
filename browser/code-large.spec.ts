// R.C46: the view code on a flow of the largest size, 200 steps with a remark
// each. A key shows in the field at once, and what was typed is read, checked and
// drawn off the typing's way.
import { appendFileSync } from 'node:fs';
import { expect, test, type Page } from './test';

const LARGE = [
  'flow: 1\ntitle: large\n\nstarts:\n  - id: by-hand\n    kind: hand\n    next: s1\n\nsteps:\n',
  ...Array.from(
    { length: 200 },
    (_, i) =>
      `  # remark ${i + 1}\n  - id: s${i + 1}\n    title: step ${i + 1}\n    kind: action\n    command: catalog failed\n${i < 199 ? `    next: s${i + 2}\n\n` : ''}`,
  ),
].join('');

async function open(page: Page) {
  const { revision } = await (await page.request.get('/api/portal/automations/own.sweep/draft')).json();
  expect((await page.request.put('/api/portal/automations/own.sweep/draft', { data: { code: LARGE, revision } })).status()).toBe(200);
  await page.goto('/?view=shell&at=%2Fautomations%2Fown.sweep%2Fedit&automations-on=1');
}

// Types into what has the focus, and times each key in the field named up to the
// frame that shows it. Answers the times, the shortest first, and the longest
// task meanwhile.
async function typed(page: Page, field: string, text: string) {
  await page.evaluate((field) => {
    const w = window as unknown as { keys: number[]; tasks: number[]; pressed: number };
    w.keys = [];
    w.tasks = [];
    const content = document.querySelector(field)!;
    let since = 0;
    content.addEventListener('keydown', () => (w.pressed = since = performance.now()), true);
    new MutationObserver(() => {
      if (!since) return;
      const from = since;
      since = 0;
      requestAnimationFrame(() => setTimeout(() => w.keys.push(performance.now() - from)));
    }).observe(content, { subtree: true, childList: true, characterData: true });
    new PerformanceObserver((list) => w.tasks.push(...list.getEntries().map((e) => e.duration))).observe({ type: 'longtask' });
  }, field);
  for (const key of text) {
    await page.keyboard.press(key === ' ' ? 'Space' : key);
    await page.waitForTimeout(40);
  }
  return async () => {
    const { keys, tasks } = await page.evaluate(() => {
      const w = window as unknown as { keys: number[]; tasks: number[] };
      return { keys: w.keys, tasks: w.tasks };
    });
    keys.sort((a, b) => a - b);
    expect(keys.length).toBeGreaterThan(20);
    return { count: keys.length, median: keys[keys.length >> 1], most: keys[keys.length - 1], task: Math.max(0, ...tasks) };
  };
}

// The same keys in a field with nothing behind it, on the same page: what this
// browser on this machine takes to show a key at all.
async function bare(page: Page, text: string) {
  await page.evaluate(() => {
    const field = document.createElement('div');
    field.id = 'bare';
    field.contentEditable = 'true';
    field.style.cssText = 'position:fixed;top:0;left:0;width:400px;height:24px;contain:strict;z-index:99;white-space:pre';
    document.body.append(field);
    field.focus();
  });
  const times = await (await typed(page, '#bare', text))();
  await page.evaluate(() => document.getElementById('bare')!.remove());
  return times;
}

test('R.C46 a flow of 200 steps with 200 remarks: a key costs the editor under 40 ms, and is read and drawn after', async ({ page }, info) => {
  test.setTimeout(90_000);
  await open(page);
  await page.getByRole('tab', { name: 'both', exact: true }).click();
  await expect(page.locator('.react-flow__node')).toHaveCount(201, { timeout: 30_000 });
  const field = page.getByRole('textbox', { name: 'code', exact: true });
  const text = ' typed, one key after another';
  await page.waitForTimeout(1500);
  const floor = await bare(page, text);
  // The line of the first step's title, at the top of the field.
  await field.locator('.cm-line').filter({ hasText: /^ {4}title: step 1$/ }).click();
  await page.keyboard.press('End');
  await page.waitForTimeout(500);
  // Each change of the card that is typed into, by the time since the key
  // before it.
  await page.evaluate(() => {
    const w = window as unknown as { since: number[]; pressed: number };
    w.since = [];
    const card = document.querySelector('.react-flow__node[data-nc-card="s1"]')!;
    new MutationObserver(() => w.since.push(performance.now() - w.pressed)).observe(card, { subtree: true, childList: true, characterData: true });
  });
  const times = await typed(page, '.cm-content', text);
  // Until the card says it: the time after the keys' rest of 300 ms.
  const drawn = await page.evaluate(async () => {
    const w = window as unknown as { pressed: number };
    const card = () => document.querySelector('.react-flow__node[data-nc-card="s1"]')!.textContent!.includes('one key after another');
    while (!card()) await new Promise((r) => requestAnimationFrame(r));
    await new Promise((r) => requestAnimationFrame(() => setTimeout(r)));
    return performance.now() - w.pressed - 300;
  });
  const keys = await times();
  const numbers = `keys ${keys.count}: median ${keys.median.toFixed(1)} ms, most ${keys.most.toFixed(1)} ms, in a bare field ${floor.median.toFixed(1)} ms; read, checked and drawn ${drawn.toFixed(0)} ms after the rest; longest task ${keys.task.toFixed(0)} ms`;
  info.annotations.push({ type: 'numbers', description: numbers });
  console.log(numbers);
  // Where asked for, kept in a file too.
  if (process.env.NUMBERS) appendFileSync(process.env.NUMBERS, `${numbers}\n`);
  // The card was drawn anew only once the keys rested: no key waits for it.
  const since = await page.evaluate(() => (window as unknown as { since: number[] }).since);
  expect(since.length).toBeGreaterThan(0);
  expect(Math.min(...since)).toBeGreaterThan(290);
  // Held against the bare field, so that a busy machine doesn't decide it.
  expect(keys.median - floor.median).toBeLessThan(40);
});
