// The backups page's questions, for the tests that say how the platform stands
// while the page asks (R.C15).
import type { Request } from '@playwright/test';
import { expect, outlasting, type Page, type Route } from './test';

const DOC = '**/api/portal/backups';

// platform answers the page's questions as the test says the platform stands,
// and counts them: the ones asked and the ones whose answer is there. Until the
// test says otherwise, the mock answers.
export async function platform(page: Page) {
  const state = { asked: 0, answered: 0, stands: (route: Route): Promise<unknown> => route.fallback() };
  const mine = new Set<Request>();
  const over = (request: Request) => {
    if (mine.has(request)) state.answered++;
  };
  page.on('requestfinished', over);
  page.on('requestfailed', over);
  await page.route(
    DOC,
    outlasting((route) => {
      if (route.request().method() !== 'GET') return route.fallback();
      mine.add(route.request());
      state.asked++;
      return state.stands(route);
    }),
  );
  return state;
}

// tick moves the page's clock on, a second at a time, until the page has asked
// once more and has its answer. The page's own limit on how long it waits for
// one runs on this clock too: a larger step gives up on a request under way.
export async function tick(page: Page, state: { asked: number; answered: number }) {
  const before = state.asked;
  await expect(async () => {
    await page.clock.runFor(1_000);
    expect(state.asked).toBeGreaterThan(before);
  }).toPass({ timeout: 10_000, intervals: [50] });
  await expect.poll(() => state.answered).toBeGreaterThanOrEqual(state.asked);
}
