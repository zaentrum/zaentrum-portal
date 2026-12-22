import { defineConfig, devices } from '@playwright/test';

// The browser tests: the real views in a real browser, against the harness's
// recorded answers (harness/README.md), with no cluster and no sign-in
// service. `npm run test:browser` starts the mock portal-api, the harness and,
// for the start-up's own tests (plain-http.spec.ts), the app's dev server;
// BROWSER_MOCK_PORT, BROWSER_PORT and BROWSER_APP_PORT move them off their
// defaults.
const mock = Number(process.env.BROWSER_MOCK_PORT) || 8891;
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
      command: 'node harness/mock-server.mjs',
      env: { MOCK_PORT: String(mock) },
      port: mock,
      reuseExistingServer: false,
    },
    {
      command: 'npx vite --config harness/vite.config.ts --strictPort',
      env: { MOCK_PORT: String(mock), HARNESS_PORT: String(port) },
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
