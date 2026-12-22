import { defineConfig, type Plugin } from 'vite';
import react from '@vitejs/plugin-react';
import { request } from 'node:http';
import { resolve } from 'node:path';

// HARNESS_PORT and MOCK_PORT move the harness and the mock it proxies to off
// their defaults, when those are taken.
const port = Number(process.env.HARNESS_PORT) || 8792;
const mock = Number(process.env.MOCK_PORT) || 8791;

// Each browser test has a mock of its own (browser/test.ts) and names its port
// in the x-mock-port header: such a request goes to that one, any other to the
// mock at MOCK_PORT, through the proxy below.
const mockOfTheRequest: Plugin = {
  name: 'mock-of-the-request',
  configureServer(server) {
    server.middlewares.use('/api/portal', (req, res, next) => {
      const own = Number(req.headers['x-mock-port']);
      if (!own) return next();
      const to = request({ host: 'localhost', port: own, method: req.method, path: req.originalUrl, headers: req.headers }, (answer) => {
        res.writeHead(answer.statusCode!, answer.headers);
        answer.pipe(res);
      });
      // A mock that is gone, its test being over, is no answer.
      to.on('error', () => res.destroy());
      res.on('close', () => to.destroy());
      req.pipe(to);
    });
  },
};

export default defineConfig({
  root: resolve(__dirname),
  // Its own cache of prepared dependencies: the browser tests also run the
  // app's dev server, which prepares a different set, and in one folder the
  // second would replace the first's and leave these pages blank.
  cacheDir: resolve(__dirname, '../node_modules/.vite-harness'),
  plugins: [react(), mockOfTheRequest],
  resolve: {
    alias: {
      'react-oidc-context': resolve(__dirname, 'oidc-stub.tsx'),
      'virtual:__federation__': resolve(__dirname, 'federation-stub.ts'),
    },
  },
  server: { port, proxy: { '/api/portal': `http://localhost:${mock}` } },
});
