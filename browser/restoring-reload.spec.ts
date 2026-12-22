// R.C15: a page loaded again while the platform restores, as the portal is
// built (the app's own dev server, with the real sign-in library), where the
// identity provider is another than this origin's. The sign-in service is
// stopped with the platform, and so is what serves /api/config; the access
// token has run out. Every request is answered here: portal-api by the
// harness's mock.
import { platform, tick } from './asked';
import { expect, test, type Page, type Route } from './test';

const app = `http://localhost:${Number(process.env.BROWSER_APP_PORT) || 8893}`;
const issuer = 'https://id.example.org/realms/media';

const jwt = (claims: object) =>
  [{ alg: 'RS256' }, claims].map((part) => Buffer.from(JSON.stringify(part)).toString('base64url')).join('.') + '.sig';

// serve plays the platform: up.config and up.signIn say whether /api/config and
// the sign-in service answer; portal-api is the test's, through asked.ts.
async function serve(page: Page, mock: string) {
  const up = { config: true, signIn: true, api: true };
  const stopped = (route: Route) => route.fulfill({ status: 503, body: 'Service Unavailable' });
  const cors = { 'access-control-allow-origin': app };
  await page.route(`${app}/api/config`, (route) =>
    up.config ? route.fulfill({ json: { oidcIssuer: issuer, oidcClientId: { portal: 'portal-web' } } }) : stopped(route),
  );
  await page.route(`${app}/api/portal/**`, async (route) => {
    if (!up.api) return stopped(route);
    const url = new URL(route.request().url());
    const headers = { ...route.request().headers(), host: new URL(mock).host };
    return route.fulfill({ response: await route.fetch({ url: mock + url.pathname + url.search, headers }) });
  });
  await page.route('https://id.example.org/**', (route) => {
    if (!up.signIn) return route.abort();
    const url = new URL(route.request().url());
    if (url.pathname.endsWith('/.well-known/openid-configuration')) {
      const at = (path: string) => `${issuer}/${path}`;
      return route.fulfill({
        headers: cors,
        json: { issuer, authorization_endpoint: at('auth'), token_endpoint: at('token'), end_session_endpoint: at('logout') },
      });
    }
    if (url.pathname.endsWith('/auth')) {
      const back = `${url.searchParams.get('redirect_uri')}?code=one&state=${url.searchParams.get('state')}`;
      return route.fulfill({ contentType: 'text/html', body: `<script>location.replace(${JSON.stringify(back)})</script>` });
    }
    // A code is taken; a renewal is not, as the sign-in went with the restore.
    if (new URLSearchParams(route.request().postData() ?? '').get('grant_type') !== 'authorization_code') {
      return route.fulfill({ status: 400, headers: cors, json: { error: 'invalid_grant' } });
    }
    const claims = { iss: issuer, sub: 'u1', aud: 'portal-web', exp: Math.floor(Date.now() / 1000) + 3600, name: 'Admin Example' };
    return route.fulfill({
      headers: cors,
      json: { access_token: jwt(claims), id_token: jwt(claims), refresh_token: 'one', token_type: 'Bearer', expires_in: 3600, scope: 'openid profile email' },
    });
  });
  return up;
}

const title = (page: Page) => page.getByRole('heading', { level: 1 });

// The access token the tab holds runs out.
const expire = (page: Page) =>
  page.evaluate(() => {
    for (const key of Object.keys(localStorage).filter((k) => k.startsWith('oidc.user:'))) {
      localStorage.setItem(key, JSON.stringify({ ...JSON.parse(localStorage.getItem(key)!), expires_at: 1 }));
    }
  });

// A request still being answered when a test ends is no failure of the test.
test.afterEach(({ page }) => page.unrouteAll({ behavior: 'ignoreErrors' }));

test('R.C15 a page loaded again with the sign-in service and its configuration stopped shows the restoring page, and signs in where it did', async ({ page, mock }) => {
  await page.clock.install();
  const up = await serve(page, mock);
  const state = await platform(page);
  await page.goto(`${app}/portal/backups`);
  await page.getByRole('table').getByRole('button', { name: /^restore / }).nth(1).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox').fill('media.example.org');
  await dialog.getByRole('button', { name: 'restore', exact: true }).click();
  await expect(title(page)).toHaveText('restoring');

  Object.assign(up, { config: false, signIn: false, api: false });
  state.stands = (route) => route.fulfill({ status: 503, body: 'Service Unavailable' });
  await expire(page);
  await page.reload();
  await expect(title(page)).toHaveText('restoring');
  await tick(page, state);
  await expect(title(page)).toHaveText('restoring');
  await expect(page.getByText(/sign-in failed/)).toHaveCount(0);

  // portal-api and the sign-in service are back; what serves /api/config is not.
  Object.assign(up, { signIn: true, api: true });
  state.stands = (route) => route.fulfill({ status: 401, body: '' });
  await tick(page, state);
  await expect(page.locator('.bkp--restoring')).toContainText('The restore has ended. Sign in to see how it went.');
  const asked = page.waitForRequest((r) => r.url().startsWith(`${issuer}/auth?`));
  await page.getByRole('button', { name: 'sign in' }).click();
  expect(new URL((await asked).url()).searchParams.get('client_id')).toBe('portal-web');
});
