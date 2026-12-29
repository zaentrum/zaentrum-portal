// The browser tests' `test`: each test has a mock portal-api of its own, so
// what one adds or changes there, no other sees, however many run side by
// side and in whatever order. The harness sends a page's requests to the mock
// named in the x-mock-port header (harness/vite.config.ts), which every
// request of the test carries. Every file here takes `test` from this one.
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { fileURLToPath } from 'node:url';
import { createInterface } from 'node:readline';
import { test as base, type Route } from '@playwright/test';

export { expect, type APIRequestContext, type BrowserContext, type Page, type Route } from '@playwright/test';

const server = fileURLToPath(new URL('../harness/mock-server.mjs', import.meta.url));

// outlasting wraps a route handler that may still be at work when its test ends,
// as one that fetches may: what it fails with then, the page being gone, is no
// failure of the test, and anything else it throws still is. So a test unroutes
// nothing at its end: that asks the browser for a change and waits for it, and
// no answer may come while the page is on its way elsewhere.
export const outlasting = (handler: (route: Route) => unknown) => async (route: Route) => {
  try {
    await handler(route);
  } catch (error) {
    if (!/Test ended|has been closed|context disposed|response has been disposed/i.test(String(error))) throw error;
  }
};

export const test = base.extend<{ mock: string }>({
  // mock: where this test's mock answers, for what a test asks of it itself.
  mock: async ({}, use) => {
    // Port 0 is a free one, which the mock says once it listens.
    const child = spawn(process.execPath, [server], { env: { ...process.env, MOCK_PORT: '0' }, stdio: ['ignore', 'pipe', 'inherit'] });
    const gone = once(child, 'exit');
    const port = await new Promise<string>((resolve, reject) => {
      // The lines are read to the end: a full pipe would stop the mock.
      createInterface({ input: child.stdout }).on('line', (line) => {
        const at = /^mock portal-api on :(\d+)$/.exec(line);
        if (at) resolve(at[1]);
      });
      void gone.then(() => reject(new Error('the mock ended before it listened')));
    });
    await use(`http://localhost:${port}`);
    child.kill();
    await gone;
  },
  extraHTTPHeaders: async ({ mock }, use) => {
    await use({ 'x-mock-port': new URL(mock).port });
  },
});
