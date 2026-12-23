// The diagnostics pages at the largest text (#72): a consumer's badge is shown
// whole, and the export's names, values and labels break between words.
import { expect, test, type Page } from './test';

const app = (at: string) => `/?view=app&at=${encodeURIComponent(at)}`;
const large = (page: Page) => page.addStyleTag({ content: 'html { font-size: 200% }' });

const topology = {
  available: true,
  brokers: ['broker-0:9092'],
  groups: ['analyzer-consumer'],
  topics: [{ topic: 'media.scanned', partitions: 6, consumers: ['analyzer-consumer'], seen: 12 }],
};

// the words that stand on more than one line.
const brokenWords = (selector: string) => {
  const broken: string[] = [];
  for (const root of document.querySelectorAll(selector)) {
    const walk = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
    for (let node = walk.nextNode(); node; node = walk.nextNode()) {
      for (const word of (node.textContent ?? '').matchAll(/[\p{L}]+/gu)) {
        const range = document.createRange();
        range.setStart(node, word.index);
        range.setEnd(node, word.index + word[0].length);
        const lines = new Set(Array.from(range.getClientRects(), (r) => Math.round(r.y)));
        if (lines.size > 1) broken.push(word[0]);
      }
    }
  }
  return broken;
};

for (const width of [390, 320]) {
  test(`at ${width} px and 200 % a consumer's badge is shown whole`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.route('**/api/portal/debug/**', (route) =>
      route.fulfill({ json: route.request().url().includes('topology') ? topology : [] }),
    );
    await page.goto(app('/events'));
    const badge = page.locator('.kaf__consumers .nc-badge');
    await expect(badge).toBeVisible();
    await large(page);
    // Inside every box that cuts off what is wider than itself.
    await expect
      .poll(() =>
        badge.evaluate((el) => {
          const right = el.getBoundingClientRect().right;
          for (let box = el.parentElement; box; box = box.parentElement) {
            if (getComputedStyle(box).overflowX !== 'visible' && right > box.getBoundingClientRect().right + 0.5) return box.className;
          }
          return el.scrollWidth > el.clientWidth + 1 ? 'the badge' : '';
        }),
      )
      .toBe('');
  });

  test(`at ${width} px and 200 % the export's words are not broken`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    await page.goto(app('/export'));
    await expect(page.getByRole('button', { name: 'download bundle' })).toBeVisible();
    await large(page);
    await expect.poll(() => page.evaluate(brokenWords, '.exp .nc-facts, .exp__rowtext, .exp__foot')).toEqual([]);
    // The button's label stays inside the button.
    const button = page.getByRole('button', { name: 'download bundle' });
    expect(await button.evaluate((el) => el.scrollWidth - el.clientWidth)).toBeLessThanOrEqual(1);
    expect(await button.evaluate((el) => el.scrollHeight - el.clientHeight)).toBeLessThanOrEqual(1);
  });
}

test('the export says what it takes out of the bundle', async ({ page }) => {
  await page.goto(app('/export'));
  const main = page.locator('.exp');
  await expect(main.getByText('secrets', { exact: true })).toBeVisible();
  await expect(main.getByText('scrubbed', { exact: true })).toBeVisible();
});
