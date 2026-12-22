// P.C15: sign-in and security in the user menu, as the portal is built (the
// app's own dev server, with the real sign-in library): the address comes from
// /api/config, and the account page opens beside the portal. Every request is
// answered here: portal-api by the harness's mock.
import { expect, outlasting, test, type BrowserContext, type Route } from './test';

const app = `http://localhost:${Number(process.env.BROWSER_APP_PORT) || 8893}`;
const issuer = 'https://id.example.org/realms/media';
const accountPage = `${issuer}/account/`;

const jwt = (claims: object) =>
  [{ alg: 'RS256' }, claims].map((part) => Buffer.from(JSON.stringify(part)).toString('base64url')).join('.') + '.sig';

// serve plays the platform: /api/config, naming the account page or not; a
// sign-in service that signs anyone in, with its account page; and portal-api,
// the test's own, through the harness's mock.
async function serve(context: BrowserContext, mock: string, accountUrl?: string) {
  const cors = { 'access-control-allow-origin': app };
  await context.route(
    `${app}/api/config`,
    outlasting((route) => route.fulfill({ json: { oidcIssuer: issuer, oidcClientId: { portal: 'portal-web' }, accountUrl } })),
  );
  await context.route(
    `${app}/api/portal/**`,
    outlasting(async (route) => {
      const url = new URL(route.request().url());
      const headers = { ...(await route.request().allHeaders()), host: new URL(mock).host };
      return route.fulfill({ response: await route.fetch({ url: mock + url.pathname + url.search, headers }) });
    }),
  );
  const signInService = (route: Route) => {
    const url = new URL(route.request().url());
    if (url.href === accountPage) return route.fulfill({ contentType: 'text/html', body: '<h1>account</h1>' });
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
    const claims = { iss: issuer, sub: 'u1', aud: 'portal-web', exp: Math.floor(Date.now() / 1000) + 3600, name: 'Alex Example' };
    return route.fulfill({
      headers: cors,
      json: { access_token: jwt(claims), id_token: jwt(claims), refresh_token: 'one', token_type: 'Bearer', expires_in: 3600, scope: 'openid profile email' },
    });
  };
  await context.route('https://id.example.org/**', outlasting(signInService));
}

for (const [who, entries] of [
  ['admin', ['settings', 'sign-in and security', 'sign out']],
  ['viewer', ['sign-in and security', 'sign out']],
] as const) {
  test(`P.C15 the ${who}’s user menu has sign-in and security, which opens the account page in a new tab`, async ({ page, context, mock }) => {
    await serve(context, mock, accountPage);
    if (who === 'viewer') await context.addCookies([{ name: 'mock-me', value: 'viewer', url: app }]);
    await page.goto(`${app}/portal/`);
    await page.getByRole('button', { name: /user menu$/ }).click();
    await expect(page.getByRole('menuitem')).toHaveText([...entries]);

    const opened = context.waitForEvent('page');
    await page.getByRole('menuitem', { name: 'sign-in and security' }).click();
    const tab = await opened;
    await expect(tab).toHaveURL(accountPage);
    await expect(tab.getByRole('heading')).toHaveText('account');
    // The other service is handed neither the portal's window nor its address.
    expect(await tab.evaluate(() => [window.opener, document.referrer])).toEqual([null, '']);
    // The portal stays as it was.
    await expect(page).toHaveURL(`${app}/portal/`);
    await expect(page.getByRole('menu')).toHaveCount(0);
  });
}

for (const [answer, accountUrl] of [
  ['names no account page', undefined],
  ['names something that is no web address', 'javascript:alert(1)'],
] as const) {
  test(`P.C15 where the server ${answer}, the user menu leaves the entry out`, async ({ page, context, mock }) => {
    await serve(context, mock, accountUrl);
    await page.goto(`${app}/portal/`);
    await page.getByRole('button', { name: /user menu$/ }).click();
    await expect(page.getByRole('menuitem')).toHaveText(['settings', 'sign out']);
  });
}
