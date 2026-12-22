import { defineConfig, devices } from '@playwright/test';

// The browser tests: the real views in a real browser, against the harness's
// recorded answers (harness/README.md), with no cluster and no sign-in
// service. `npm run test:browser` starts the harness and, for the start-up's
// own tests (plain-http.spec.ts), the app's dev server; BROWSER_PORT and
// BROWSER_APP_PORT move them off their defaults. No mock portal-api is shared:
// each test starts its own (browser/test.ts).
const port = Number(process.env.BROWSER_PORT) || 8892;
const appPort = Number(process.env.BROWSER_APP_PORT) || 8893;

export default defineConfig({
  testDir: 'browser',
  forbidOnly: !!process.env.CI,
  retries: 0,
  workers: process.env.CI ? 2 : 1,
  reporter: process.env.CI ? [['list'], ['github']] : 'list',
  use: {
    baseURL: `http://localhost:${port}`,
    ...devices['Desktop Chrome'],
    viewport: { width: 1280, height: 800 },
  },
  webServer: [
    {
      command: 'npx vite --config harness/vite.config.ts --strictPort',
      // Nothing listens on port 1: a request that names no mock of its own
      // gets no answer, not that of a mock someone runs by hand.
      env: { MOCK_PORT: '1', HARNESS_PORT: String(port) },
      port,
      reuseExistingServer: false,
    },
    {
      command: `npx vite --port ${appPort} --strictPort`,
      port: appPort,
      reuseExistingServer: false,
    },
  ],
});
