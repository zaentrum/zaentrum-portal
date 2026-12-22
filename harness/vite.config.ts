import { defineConfig } from 'vite';
import react from '@vitejs/plugin-react';
import { resolve } from 'node:path';

// HARNESS_PORT and MOCK_PORT move the harness and the mock it proxies to off
// their defaults, when those are taken.
const port = Number(process.env.HARNESS_PORT) || 8792;
const mock = Number(process.env.MOCK_PORT) || 8791;

export default defineConfig({
  root: resolve(__dirname),
  // Its own cache of prepared dependencies: the browser tests also run the
  // app's dev server, which prepares a different set, and in one folder the
  // second would replace the first's and leave these pages blank.
  cacheDir: resolve(__dirname, '../node_modules/.vite-harness'),
  plugins: [react()],
  resolve: {
    alias: {
      'react-oidc-context': resolve(__dirname, 'oidc-stub.tsx'),
      'virtual:__federation__': resolve(__dirname, 'federation-stub.ts'),
    },
  },
  server: { port, proxy: { '/api/portal': `http://localhost:${mock}` } },
});
