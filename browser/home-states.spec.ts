// H.C15 and H.C16, the ends of the home page's states: the state takes what
// the shell leaves under its top bar, however high the bar is; an answer with
// nothing in it is a failure, not a wait; a sign-in service that can't be
// reached ends in the state for no connection; a duplicated tab signs in
// again; and a failure above a held answer is a warning banner, read out,
// with try again.
import { expect, test, type BrowserContext, type Page } from '@playwright/test';

const LAUNCHPAD = '**/api/portal/launchpad';
const title = (page: Page) => page.getByRole('heading', { name: "couldn't load your apps" });
const tryAgain = (page: Page) => page.getByRole('button', { name: 'try again' });
const details = (page: Page) => page.getByRole('button', { name: 'details' });
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const banner = (page: Page) => page.getByRole('alert').filter({ hasText: "couldn't load your apps" });
const lineSays = (reason: string) => `warning: couldn't load your apps. ${reason}`;
const noSpaces = { status: 200, contentType: 'application/json', body: '{"spaces":[]}' };

function lines(context: BrowserContext) {
  const said: string[] = [];
  context.on('console', (m) => said.push(m.text()));
  return said;
}
const signedIn = (said: string[]) => said.filter((s) => s.startsWith('harness: signinRedirect'));

// To a console inside the shell, and home again: the home page asks anew.
async function toConsole(page: Page) {
  await page.getByRole('button', { name: /user menu$/ }).click();
  await page.getByRole('menuitem', { name: 'settings' }).click();
  await page.getByRole('main').locator('[data-nc-tile]').filter({ has: page.getByText('operator', { exact: true }) }).click();
  await expect(page.locator('.nc-topbar__app-name')).toHaveText('operator');
}
const home = (page: Page) => page.getByRole('link', { name: 'zaentrum, home' }).click();

for (const [what, route, state] of [
  ['couldn’t load', { status: 500 }, "couldn't load your apps"],
  ['nothing to open', noSpaces, 'no apps to open'],
] as const) {
  test(`H.C15 H.C16 ${what} under a top bar of 81 px: the state takes the rest of the window, and nothing scrolls`, async ({ page }) => {
    await page.route(LAUNCHPAD, (r) => r.fulfill(route));
    await page.goto('/?view=shell&me=ops');
    await expect(page.getByRole('heading', { name: state })).toBeVisible();
    // A bar as high as one whose account name wraps.
    await page.addStyleTag({ content: '.sh__head { min-height: 81px; }' });
    const at = await page.evaluate(() => {
      const box = (s: string) => document.querySelector(s)!.getBoundingClientRect();
      return {
        window: window.innerHeight,
        page: document.documentElement.scrollHeight,
        bar: box('.sh__top').bottom,
        state: { top: box('.lp-couldnt').top, bottom: box('.lp-couldnt').bottom },
        below: parseFloat(getComputedStyle(document.querySelector('.sh__main')!).paddingBottom),
        above: parseFloat(getComputedStyle(document.querySelector('.sh__main')!).paddingTop),
      };
    });
    expect(at.bar).toBe(81);
    expect(at.page).toBe(at.window);
    expect(at.state.top).toBeCloseTo(at.bar + at.above, 0);
    expect(at.state.bottom).toBeCloseTo(at.window - at.below, 0);
  });
}

for (const [what, body] of [
  ['an empty body', ''],
  ['null', 'null'],
] as const) {
  test(`H.C15 an answer of 200 with ${what} is a problem on the server, not a wait`, async ({ page }) => {
    await page.route(LAUNCHPAD, (route) => route.fulfill({ status: 200, contentType: 'application/json', body }));
    await page.goto('/?view=shell');
    await expect(title(page)).toBeVisible();
    await expect(page.getByText('The server ran into a problem.', { exact: true })).toBeVisible();
    await expect(tryAgain(page)).toBeFocused();
    await expect(details(page)).toHaveCount(0);
    await expect(page.locator('.lp-loading')).toHaveCount(0);
  });
}

for (const [what, body] of [
  ['an empty body', ''],
  ['null', 'null'],
] as const) {
  test(`H.C15 who is signed in answered with ${what} is a problem on the server, not a wait; try again asks again`, async ({ page }) => {
    const ME = '**/api/portal/me';
    await page.route(ME, (route) => route.fulfill({ status: 200, contentType: 'application/json', body }));
    await page.goto('/?view=shell');
    await expect(title(page)).toBeVisible();
    await expect(page.getByText('The server ran into a problem.', { exact: true })).toBeVisible();
    await expect(details(page)).toHaveCount(0);
    await expect(page.locator('.lp-loading')).toHaveCount(0);

    await page.unroute(ME);
    await tryAgain(page).click();
    await expect(h1(page)).toHaveText('apps');
    await expect(title(page)).toHaveCount(0);
  });
}

test('H.C15 a 401 with the sign-in service out of reach: the state for no connection, and try again tries the sign-in again', async ({ page, context }) => {
  const said = lines(context);
  await page.route(LAUNCHPAD, (route) => route.fulfill({ status: 401 }));
  await page.goto('/?view=app&signin=unreachable');
  await expect(title(page)).toBeVisible();
  await expect(page.getByText("Can't reach the server.", { exact: true })).toBeVisible();
  await expect(tryAgain(page)).toBeFocused();
  await expect(details(page)).toHaveCount(0);
  await expect(page.locator('.lp-loading')).toHaveCount(0);
  await expect(page.getByText(/sign-in failed/)).toHaveCount(0);
  await expect(page.getByRole('banner')).toBeVisible();
  expect(signedIn(said)).toHaveLength(1);

  // A sign-in that failed leaves no mark behind: a reload signs in again,
  // rather than read the 401 as a request the server doesn't accept.
  await page.reload();
  await expect.poll(() => signedIn(said)).toHaveLength(2);
  await expect(page.getByText("Can't reach the server.", { exact: true })).toBeVisible();

  // Still out of reach: the sign-in is tried once more, and the state comes
  // back with the focus on try again.
  await tryAgain(page).click();
  await expect.poll(() => signedIn(said)).toHaveLength(3);
  await expect(title(page)).toBeVisible();
  await expect(tryAgain(page)).toBeFocused();

  // In reach again: try again signs in, and the page comes back.
  await page.evaluate(() => void (window.harnessSignIn = 'reachable'));
  await tryAgain(page).click();
  await expect.poll(() => signedIn(said)).toHaveLength(4);
});

test('H.C15 a 401 above a held answer with the sign-in service out of reach: the answer stays, with the banner for no connection', async ({ page, context }) => {
  const said = lines(context);
  let status = 200;
  await page.route(LAUNCHPAD, (route) => (status === 200 ? route.fallback() : route.fulfill({ status })));
  await page.goto('/?view=app&signin=unreachable');
  await expect(h1(page)).toHaveText('apps');
  status = 401;
  await toConsole(page);
  await home(page);
  await expect(banner(page)).toHaveText(lineSays("Can't reach the server."));
  await expect(h1(page)).toHaveText('apps');
  await expect(page.getByText(/sign-in failed/)).toHaveCount(0);
  await expect(details(page)).toHaveCount(0);
  await expect.poll(() => signedIn(said)).not.toHaveLength(0);
  const asked = signedIn(said).length;

  await tryAgain(page).click();
  await expect.poll(() => signedIn(said).length).toBeGreaterThan(asked);
  await expect(banner(page)).toBeVisible();

  // The service answers again: the banner goes.
  status = 200;
  await tryAgain(page).click();
  await expect(banner(page)).toHaveCount(0);
  await expect(h1(page)).toHaveText('apps');
});

// The browser's Back from the sign-in page brings the document back as it
// was left, and the sign-in's promise resolves then too.
test('H.C15 Back from the sign-in page is no failure of the sign-in: the page is loaded anew', async ({ page, context }) => {
  const said = lines(context);
  let status = 401;
  await page.route(LAUNCHPAD, (route) => (status === 200 ? route.fallback() : route.fulfill({ status })));
  await page.goto('/?view=shell&signin=away');
  await expect.poll(() => signedIn(said)).toHaveLength(1);

  status = 200;
  await page.evaluate(() => {
    (window as unknown as { left?: boolean }).left = true;
    window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true }));
  });
  await expect(h1(page)).toHaveText('apps');
  await expect(page.getByText("Can't reach the server.")).toHaveCount(0);
  expect(await page.evaluate(() => (window as unknown as { left?: boolean }).left)).toBeUndefined();
});

test('H.C15 a duplicated tab signs in again at its first 401: it does not carry the other tab’s try', async ({ page, context }) => {
  const said = lines(context);
  await context.route(LAUNCHPAD, (route) => route.fulfill({ status: 401 }));
  await page.goto('/?view=shell');
  // Signed in again once, and refused right after: the state.
  await expect(title(page)).toBeVisible();
  expect(signedIn(said)).toHaveLength(1);

  // The browser's duplicate is a tab with a copy of this one's session
  // storage, which window.open makes too.
  const [copy] = await Promise.all([context.waitForEvent('page'), page.evaluate(() => void window.open('/?view=shell'))]);
  await expect.poll(() => signedIn(said)).toHaveLength(2);
  await expect(title(copy)).toBeVisible();
});

test('H.C15 the next good answer ends it in the same document too: a later 401 signs in again', async ({ page, context }) => {
  const said = lines(context);
  let status = 401;
  await page.route(LAUNCHPAD, (route) => (status === 200 ? route.fallback() : route.fulfill({ status })));
  await page.goto('/?view=shell');
  await expect(title(page)).toBeVisible();
  status = 200;
  await tryAgain(page).click();
  await expect(h1(page)).toHaveText('apps');
  status = 401;
  await toConsole(page);
  await home(page);
  await expect.poll(() => signedIn(said)).toHaveLength(2);
});

// A good answer can come while a sign-in is still open, with no press of try
// again before it: the next 401 starts a sign-in of its own.
test('H.C15 a good answer while a sign-in is open ends it: a later 401 signs in again', async ({ page, context }) => {
  const said = lines(context);
  let status = 200;
  // The space the notice leads to is left out of the mock's answer: another
  // file adds it to the same mock while its own tests run, beside these.
  await page.route(LAUNCHPAD, async (route) => {
    if (status !== 200) return route.fulfill({ status });
    const { spaces } = await (await route.fetch()).json();
    return route.fulfill({ json: { spaces: spaces.filter((s: { key: string }) => s.key !== 'extra') } });
  });
  await page.goto('/?view=shell&me=ops&notices=space&signin=away');
  await expect(h1(page)).toHaveText('apps');
  // A notice's link to a space the held answer doesn't have: the page asks
  // again without being opened anew.
  const askAgain = async () => {
    const answered = page.waitForResponse((r) => r.url().endsWith('/api/portal/launchpad'));
    await page.getByRole('button', { name: /^Notices/ }).click();
    await page.getByText('A space of its own', { exact: true }).click();
    await answered;
    await expect(h1(page)).toHaveText('apps');
  };

  status = 401;
  await askAgain();
  await expect.poll(() => signedIn(said)).toHaveLength(1);
  status = 200;
  await askAgain();
  status = 401;
  await askAgain();
  await expect.poll(() => signedIn(said)).toHaveLength(2);
});

test('H.C15 a try again that brought the page asks no focus of a later banner', async ({ page }) => {
  let status = 500;
  await page.route(LAUNCHPAD, (route) => (status === 200 ? route.fallback() : route.fulfill({ status })));
  await page.goto('/?view=shell&me=ops&notices=space');
  await expect(title(page)).toBeVisible();
  status = 200;
  await tryAgain(page).click();
  await expect(h1(page)).toHaveText('apps');
  status = 503;
  // A notice's link to a space the held answer doesn't have: the page asks
  // again without being opened anew.
  await page.getByRole('button', { name: /^Notices/ }).click();
  await page.getByText('A space of its own', { exact: true }).click();
  await expect(banner(page)).toBeVisible();
  await expect(tryAgain(page)).not.toBeFocused();
});

test('H.C15 a refresh that failed above a held answer: a warning banner, read out, with try again and the status under details', async ({ page }) => {
  let status = 200;
  let release = () => {};
  let held: Promise<void> | null = null;
  await page.route(LAUNCHPAD, async (route) => {
    if (held) await held;
    return status === 200 ? route.fallback() : route.fulfill({ status });
  });
  await page.goto('/?view=shell');
  await expect(h1(page)).toHaveText('apps');
  await expect(banner(page)).toHaveCount(0);
  status = 503;
  await toConsole(page);
  await home(page);

  // An alert is read out when it appears.
  await expect(banner(page)).toHaveText(lineSays('The server ran into a problem.'));
  await expect(page.locator('.nc-strip')).toHaveAttribute('data-state', 'warning');
  // It takes no focus by itself.
  await expect(tryAgain(page)).not.toBeFocused();
  await expect(page.getByText('HTTP 503 Service Unavailable', { exact: true })).toBeHidden();
  await details(page).click();
  await expect(page.getByText('HTTP 503 Service Unavailable', { exact: true })).toBeVisible();

  // try again asks once more, and the banner stays while it does, its button
  // off, with a status a screen reader is told.
  const told = page.locator('.lp > [role="status"]');
  await expect(told).toHaveText('');
  held = new Promise<void>((r) => (release = r));
  await tryAgain(page).click();
  await expect(told).toHaveText('Loading your apps');
  await expect(banner(page)).toHaveText(lineSays('The server ran into a problem.'));
  await expect(tryAgain(page)).toBeDisabled();
  await expect(h1(page)).toHaveText('apps');
  // Failed again: the banner's button is back on, with the focus, and the
  // status says so.
  release();
  await expect(tryAgain(page)).toBeEnabled();
  await expect(tryAgain(page)).toBeFocused();
  await expect(told).toHaveText("couldn't load your apps");

  // And a good answer ends it, with the focus on the first tile.
  held = null;
  status = 200;
  await tryAgain(page).click();
  await expect(banner(page)).toHaveCount(0);
  await expect(h1(page)).toHaveText('apps');
  await expect(page.locator('[data-nc-tile]').first()).toBeFocused();
});

test('H.C15 a good answer after the banner’s try again takes the focus from nothing else', async ({ page }) => {
  let status = 200;
  let release = () => {};
  let held: Promise<void> | null = null;
  await page.route(LAUNCHPAD, async (route) => {
    if (held) await held;
    return status === 200 ? route.fallback() : route.fulfill({ status });
  });
  await page.goto('/?view=shell');
  await expect(h1(page)).toHaveText('apps');
  status = 503;
  await toConsole(page);
  await home(page);
  await expect(banner(page)).toBeVisible();

  held = new Promise<void>((r) => (release = r));
  status = 200;
  await tryAgain(page).click();
  const link = page.getByRole('link', { name: 'zaentrum, home' });
  await link.focus();
  release();
  await expect(banner(page)).toHaveCount(0);
  await expect(link).toBeFocused();
});
