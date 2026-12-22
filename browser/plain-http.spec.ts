// N.C4, the portal on plain http, in a real browser: the portal as it is built
// (not the harness), opened under a plain-http address that isn't localhost,
// where the browser offers no crypto.subtle. Every request to that address is
// answered here: the pages by the app's own dev server, the server's
// configuration and a stand-in sign-in by this file, portal-api by the
// harness's mock. The stand-in checks the sign-in's check value (PKCE) as the
// identity provider does.
import { createHash } from 'node:crypto';
import { expect, outlasting, test, type Page, type Route } from './test';

const app = `http://localhost:${Number(process.env.BROWSER_APP_PORT) || 8893}`;

const HOME = 'http://192.168.1.50';
const ELSEWHERE = 'http://media.example.org';
const issuer = `${HOME}/auth/realms/zaentrum`;

const jwt = (claims: object) =>
  [{ alg: 'RS256' }, claims].map((part) => Buffer.from(JSON.stringify(part)).toString('base64url')).join('.') + '.sig';

// serveAs answers every request to `origin`, and says what was asked. An answer
// it fetches goes with the request context, so a test calls `over` last: what
// is under way is passed on first, and nothing is fetched after it.
async function serveAs(page: Page, origin: string, mock: string) {
  const asked: string[] = [];
  const signIn = { challenge: '', method: '', checked: false };
  const underway = new Set<Promise<void>>();
  let ended = false;
  const answer = async (route: Route) => {
    if (ended) return route.abort();
    const request = route.request();
    const url = new URL(request.url());
    asked.push(url.pathname);
    if (url.pathname === '/api/config') return route.fulfill({ json: { oidcIssuer: issuer } });
    if (url.pathname.endsWith('/.well-known/openid-configuration')) {
      return route.fulfill({
        json: {
          issuer,
          authorization_endpoint: `${issuer}/auth`,
          token_endpoint: `${issuer}/token`,
          end_session_endpoint: `${issuer}/logout`,
        },
      });
    }
    if (url.pathname === '/auth/realms/zaentrum/auth') {
      signIn.challenge = url.searchParams.get('code_challenge') ?? '';
      signIn.method = url.searchParams.get('code_challenge_method') ?? '';
      const back = `${url.searchParams.get('redirect_uri')}?code=one&state=${url.searchParams.get('state')}`;
      return route.fulfill({ contentType: 'text/html', body: `<script>location.replace(${JSON.stringify(back)})</script>` });
    }
    if (url.pathname === '/auth/realms/zaentrum/token') {
      const verifier = new URLSearchParams(request.postData() ?? '').get('code_verifier') ?? '';
      signIn.checked = createHash('sha256').update(verifier).digest('base64url') === signIn.challenge;
      if (!signIn.checked) return route.fulfill({ status: 400, json: { error: 'invalid_grant' } });
      const exp = Math.floor(Date.now() / 1000) + 3600;
      const claims = { iss: issuer, sub: 'u1', aud: 'zaentrum-web', exp, name: 'Admin Example' };
      return route.fulfill({
        json: { access_token: jwt(claims), id_token: jwt(claims), token_type: 'Bearer', expires_in: 3600, scope: 'openid profile email' },
      });
    }
    const from = url.pathname.startsWith('/api/') ? mock : app;
    const response = await route.fetch({
      url: from + url.pathname + url.search,
      headers: { ...request.headers(), host: new URL(from).host },
    });
    return route.fulfill({ response });
  };
  const passOn = outlasting(answer);
  await page.route(`${origin}/**`, async (route) => {
    const answered = passOn(route);
    underway.add(answered);
    await answered;
    underway.delete(answered);
  });
  const over = async () => {
    ended = true;
    await Promise.all(underway);
  };
  return { asked, signIn, over };
}

test('N.C4 at a home address on plain http the portal signs in, with its own SHA-256 for the check value', async ({ page, mock }) => {
  const { signIn, over } = await serveAs(page, HOME, mock);
  await page.goto(`${HOME}/portal/`);
  await expect(page.getByRole('link', { name: 'zaentrum, home' })).toBeVisible();
  expect(signIn).toMatchObject({ method: 'S256', checked: true });
  expect(page.url()).toBe(`${HOME}/portal/`);
  // The page is one a browser gives nothing secure: the digest is the app's.
  expect(await page.evaluate(() => [window.isSecureContext, Object.keys(crypto.subtle)])).toEqual([false, ['digest']]);
  await over();
});

for (const [name, path] of [
  ['the home page', '/portal/'],
  ['the invite page, which takes a password without a sign-in,', '/portal/invite/0123456789abcdef'],
]) {
  test(`N.C4 on plain http at no home address ${name} says can't sign in here, and nothing is asked`, async ({ page, mock }) => {
    const { asked, over } = await serveAs(page, ELSEWHERE, mock);
    await page.goto(`${ELSEWHERE}${path}`);
    await expect(page.getByRole('heading', { name: "can't sign in here" })).toBeVisible();
    await expect(page.getByText('no https at this address', { exact: true })).toBeVisible();
    await expect(page.getByRole('button')).toHaveCount(0);
    await expect(page.getByRole('link')).toHaveCount(0);
    await expect(page.locator('input')).toHaveCount(0);
    expect(asked.filter((p) => p.startsWith('/api/') || p.startsWith('/auth/'))).toEqual([]);
    await over();
  });
}
