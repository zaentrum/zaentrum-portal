// R.C38, part two, in a real browser: what automations told in the bell, the
// switch with its banner and the time zone, and what a restore paused on the
// backups page. The answers are the server's own (mock-automations.mjs); what
// no file holds is made of one on its way to the page, and says so where it is
// done.
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { expect, outlasting, test, type Locator, type Page, type Route } from './test';

test.use({ timezoneId: 'UTC' });

const answer = (name: string) => JSON.parse(readFileSync(new URL(`../server/internal/api/testdata/automations/${name}.json`, import.meta.url), 'utf8'));

const open = (page: Page, at: string, query = '') => page.goto(`/?view=shell&at=${encodeURIComponent(at)}${query}`);
const evening = (page: Page) => page.clock.install({ time: new Date('2026-03-01T10:00:00Z') });
const main = (page: Page) => page.getByRole('main');
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const button = (within: Page | Locator, name: string) => within.getByRole('button', { name, exact: true });
const dialog = (page: Page) => page.getByRole('dialog');

// Every request of the automations' routes, in order.
function asked(page: Page) {
  const sent: string[] = [];
  page.on('request', (req) => {
    const { pathname } = new URL(req.url());
    if (pathname.startsWith('/api/portal/automation')) sent.push(`${req.method()} ${pathname.slice('/api/portal/'.length)} ${req.postData() ?? ''}`.trim());
  });
  return sent;
}
const count = (sent: string[], what: string) => sent.filter((s) => s === what).length;
const NOTICES = 'GET automation-notices';
const LIST = 'GET automations';

// An answer of the mock's, changed on its way to the page.
const changed = (page: Page, url: string, change: (body: any) => void) =>
  page.route(
    url,
    outlasting(async (route: Route) => {
      if (route.request().method() !== 'GET') return route.fallback();
      const response = await route.fetch();
      const body = await response.json();
      change(body);
      await route.fulfill({ response, json: body });
    }),
  );

const hidden = (page: Page, is: boolean) =>
  page.evaluate((state) => {
    Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => state });
    document.dispatchEvent(new Event('visibilitychange'));
  }, is ? 'hidden' : 'visible');

const axe = createRequire(import.meta.url).resolve('axe-core/axe.min.js');
async function violations(page: Page) {
  await page.addScriptTag({ path: axe });
  return page.evaluate(async () => {
    type Run = (of: unknown) => Promise<{ violations: { id: string; nodes: { html: string }[] }[] }>;
    const { run } = (window as unknown as { axe: { run: Run } }).axe;
    // The shell's own user menu is the design system's, and is checked there.
    const found = await run({ exclude: ['.nc-usermenu__trigger'] });
    return found.violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html.slice(0, 80)).join(' | ')}`);
  });
}

// What of this change's own sticks out, and its words that are broken inside.
// The page's width as a whole is left out: with some typefaces the list's
// table, which this does not draw, ends a pixel past the smallest phone.
const misfits = (page: Page, within: string) =>
  page.evaluate((selector) => {
    const found: string[] = [];
    const width = document.documentElement.clientWidth;
    const roots = document.querySelectorAll(selector);
    if (roots.length === 0) found.push('nothing to measure');
    for (const root of roots) {
      for (const el of [root, ...root.querySelectorAll('*')]) {
        const box = el.getBoundingClientRect();
        if (box.width > 1 && (box.right > width + 0.5 || box.left < -0.5)) found.push(`out: ${el.tagName}.${el.getAttribute('class')} ${box.left.toFixed(1)}..${box.right.toFixed(1)}`);
      }
      const texts = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
      for (let text = texts.nextNode(); text; text = texts.nextNode()) {
        for (const word of text.textContent!.matchAll(/[\p{L}]+/gu)) {
          const range = document.createRange();
          range.setStart(text, word.index);
          range.setEnd(text, word.index + word[0].length);
          const lines = new Set([...range.getClientRects()].filter((r) => r.width > 0).map((r) => Math.round(r.top)));
          if (lines.size > 1) found.push(`broken: ${word[0]}`);
        }
      }
    }
    return found;
  }, within);

// Text twice as large, and the page's direction.
const large = (page: Page, dir: 'ltr' | 'rtl') =>
  page.evaluate((d) => {
    document.documentElement.style.fontSize = '200%';
    document.documentElement.dir = d;
  }, dir);

// ─── the bell ───────────────────────────────────────────────────────────────

const bell = (page: Page) => page.getByRole('button', { name: /^Notices(, \d+ unread)?$/ });
const panel = (page: Page) => page.getByRole('dialog', { name: 'Notices' });
const entries = (page: Page) => panel(page).getByRole('list', { name: 'notices' }).getByRole('listitem');
const told = (page: Page) => entries(page).filter({ has: page.locator('.nb__told') });
const QUIET = '&told=some&notices=none';

test('R.C38 the bell holds what automations told: step, automation, names with values, and the further ones by their number', async ({ page }) => {
  await evening(page);
  await open(page, '/', QUIET);
  await expect(bell(page)).toHaveAccessibleName('Notices, 2 unread');
  await bell(page).click();
  await expect(told(page)).toHaveCount(2);
  const several = told(page).nth(0);
  await expect(several.locator('.nb__from')).toHaveText('automation');
  await expect(several.locator('.nb__age')).toHaveText('1h');
  await expect(several.locator('.nb__told > *')).toHaveText(['nightly retry zaentrum.nightly-retry', 'further notices 40']);
  const one = told(page).nth(1);
  await expect(one.locator('.nb__told > *')).toHaveText(['what was found', 'my sweep own.sweep', 'found 12', 'title —', 'words cut · 2 KiB aaaa']);
  // It can't be deleted.
  await expect(panel(page).getByRole('button', { name: /^Delete notice/ })).toHaveCount(0);
  expect(await violations(page)).toEqual([]);
});

test('R.C38 what was told stands among the person’s own notices by its time, under the alerts, and the number is the sum', async ({ page }) => {
  await evening(page);
  await changed(page, '**/api/portal/me/notices', (body) => {
    const [first] = body.notices;
    body.notices = [
      { ...first, id: 'late', title: 'newest of the own', createdAt: '2026-03-01T09:30:00Z', readAt: null },
      { ...first, id: 'early', title: 'oldest of the own', createdAt: '2026-03-01T07:00:00Z', readAt: null },
    ];
    body.unread = 2;
  });
  // The server's one alert, not seen yet.
  await page.route('**/api/portal/alerts', outlasting((route) => route.fulfill({ json: answer('alert-automation').body })));
  await page.route('**/api/portal/alerts/read-all', outlasting((route) => route.fulfill({ json: { read: 1, unseen: 0 } })));
  await open(page, '/', '&told=some');
  await expect(bell(page)).toHaveAccessibleName('Notices, 5 unread');
  await bell(page).click();
  await expect(entries(page)).toHaveCount(4);
  await expect(entries(page)).toContainText(['newest of the own', 'nightly retry', 'what was found', 'oldest of the own']);
  await expect(panel(page).locator('.nb__title')).toHaveText(['alerts', 'notices']);

  const sent: string[] = [];
  page.on('request', (req) => req.method() === 'POST' && sent.push(new URL(req.url()).pathname.slice('/api/portal/'.length)));
  await button(panel(page), 'Mark All Read').click();
  await expect(bell(page)).toHaveAccessibleName('Notices');
  expect(sent.sort()).toEqual(['alerts/read-all', 'automation-notices/read-all', 'me/notices/read-all']);
  await expect(panel(page).locator('.nb__row--unread')).toHaveCount(0);
});

test('R.C38 a press on what was told marks it read and opens the run; the further ones open the automation', async ({ page }) => {
  const sent = asked(page);
  await open(page, '/', QUIET);
  await bell(page).click();
  await told(page).nth(1).getByRole('button').press('Enter');
  await expect(panel(page)).toHaveCount(0);
  await expect.poll(() => sent).toContain('GET automation-runs/0123456789abcdef0123456789abcdef');
  expect(sent).toContain('POST automation-notices/11111111-1111-1111-1111-111111111111/read');
  await expect(bell(page)).toHaveAccessibleName('Notices, 1 unread');
  await bell(page).click();
  await expect(told(page).nth(1)).not.toHaveClass(/nb__row--unread/);
  await told(page).nth(0).getByRole('button').click();
  await expect.poll(() => sent).toContain('GET automations/zaentrum.nightly-retry');
  await expect(bell(page)).toHaveAccessibleName('Notices');
});

test('R.C38 one that was read is not counted, and is not sent as read again', async ({ page }) => {
  const sent = asked(page);
  await changed(page, '**/api/portal/automation-notices', (body) => {
    body.notices[0].seen = true;
    body.unseen = 1;
  });
  await open(page, '/', QUIET);
  await expect(bell(page)).toHaveAccessibleName('Notices, 1 unread');
  await bell(page).click();
  await told(page).nth(0).getByRole('button').click();
  await expect.poll(() => sent).toContain('GET automations/zaentrum.nightly-retry');
  expect(sent.filter((s) => s.startsWith('POST'))).toEqual([]);
});

test('R.C38 a person who is no admin is told nothing and nothing is asked for', async ({ page }) => {
  await evening(page);
  const sent = asked(page);
  await open(page, '/', '&told=some&me=viewer&notices=none');
  await bell(page).click();
  await expect(panel(page)).toContainText('No notices.');
  await page.clock.runFor(130_000);
  expect(sent).toEqual([]);
});

test('R.C38 an older portal-api is asked once, and the bell works as before', async ({ page }) => {
  await evening(page);
  const sent = asked(page);
  await open(page, '/', '&told=old');
  await expect.poll(() => count(sent, NOTICES)).toBeGreaterThan(0);
  const first = count(sent, NOTICES);
  await page.waitForTimeout(300);
  await bell(page).click();
  await expect(entries(page).first()).toBeVisible();
  await page.clock.runFor(130_000);
  await bell(page).click();
  await bell(page).click();
  await page.waitForTimeout(300);
  expect(count(sent, NOTICES)).toBe(first);
  await expect(panel(page).locator('.nb__note')).toHaveCount(0);
});

test('R.C38 the bell reads what was told every time it reads, keeps it where a read fails, and reads nothing while hidden', async ({ page }) => {
  await evening(page);
  const sent = asked(page);
  let down = false;
  await page.route(
    '**/api/portal/automation-notices',
    outlasting((route) => (down ? route.fulfill({ status: 502, body: 'bad gateway' }) : route.fallback())),
  );
  await open(page, '/', QUIET);
  await expect(bell(page)).toHaveAccessibleName('Notices, 2 unread');
  const before = count(sent, NOTICES);
  down = true;
  await page.clock.runFor(61_000);
  await expect.poll(() => count(sent, NOTICES)).toBe(before + 1);
  await expect(bell(page)).toHaveAccessibleName('Notices, 2 unread');
  await bell(page).click();
  await expect(told(page)).toHaveCount(2);
  await expect.poll(() => count(sent, NOTICES)).toBe(before + 2);
  await hidden(page, true);
  await page.clock.runFor(200_000);
  expect(count(sent, NOTICES)).toBe(before + 2);
  await hidden(page, false);
  await expect.poll(() => count(sent, NOTICES)).toBe(before + 3);
});

test('R.C38 a page opened in a hidden tab reads nothing of what was told until it is seen', async ({ page }) => {
  await page.addInitScript(() => Object.defineProperty(document, 'visibilityState', { configurable: true, get: () => 'hidden' }));
  const sent = asked(page);
  await open(page, '/', QUIET);
  await expect(bell(page)).toBeVisible();
  await page.waitForTimeout(400);
  expect(count(sent, NOTICES)).toBe(0);
  await hidden(page, false);
  await expect(bell(page)).toHaveAccessibleName('Notices, 2 unread');
});

test('R.C38 a value that is a time is drawn as a date with its time, each entry of a list by itself, and nothing else is', async ({ page }) => {
  await evening(page);
  await changed(page, '**/api/portal/automation-notices', (body) => {
    const [, one] = body.notices;
    one.shows = [
      { name: 'since', value: '2026-03-01T09:45:03Z' },
      { name: 'both', value: ['2026-03-01T08:00:00.5+01:00', 'by hand', 7] },
      { name: 'day', value: '2026-03-01' },
      { name: 'said', value: 'at 2026-03-01T09:45:03Z' },
    ];
    body.notices = [one];
    body.unseen = 1;
  });
  await open(page, '/', QUIET);
  await bell(page).click();
  const values = told(page).locator('.nb__value');
  await expect(values).toHaveText(['since 1 March 2026, 09:45', 'both 1 March 2026, 07:00 by hand 7', 'day 2026-03-01', 'said at 2026-03-01T09:45:03Z']);
  await expect(told(page).locator('.nb__value time')).toHaveCount(2);
  await expect(values.nth(0).locator('time')).toHaveAttribute('datetime', '2026-03-01T09:45:03Z');
  await expect(values.nth(1).locator('time')).toHaveAttribute('datetime', '2026-03-01T08:00:00.5+01:00');
});

test('R.C38 an entry is text in four lines at most, whatever its titles and values hold', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 800 });
  await changed(page, '**/api/portal/automation-notices', (body) => {
    const [, one] = body.notices;
    one.title = 'a title of eighty letters that goes on and on and on until the end of it is here';
    one.step = '<img src=x onerror=alert(1)>\nsecond\u202eline';
    one.shows = Array.from({ length: 20 }, (_, i) => ({ name: `name${i}`, value: i === 0 ? '<b>bold</b>\r\nand  two' : 'word '.repeat(60) }));
    body.notices = [one];
    body.unseen = 1;
  });
  await open(page, '/', QUIET);
  await bell(page).click();
  const text = told(page).locator('.nb__told');
  await expect(text.locator('.nb__ntitle')).toHaveText('<img src=x onerror=alert(1)> second\\u202eline');
  await expect(text.locator('.nb__value bdi:not(.nb__key)').first()).toHaveText('<b>bold</b> and  two', { useInnerText: true });
  await expect(panel(page).locator('img, b')).toHaveCount(0);
  const { height, line } = await text.evaluate((el) => ({ height: el.getBoundingClientRect().height, line: parseFloat(getComputedStyle(el.querySelector('.nb__value')!).lineHeight) }));
  expect(height).toBeLessThanOrEqual(line * 4 + 8);
  expect(height).toBeGreaterThan(line * 2);
  expect(await violations(page)).toEqual([]);
});

for (const width of [320, 390]) {
  for (const dir of ['ltr', 'rtl'] as const) {
    test(`R.C38 the bell at ${width} pixels with text twice as large, ${dir}: nothing sticks out, no word is broken`, async ({ page }) => {
      await page.setViewportSize({ width, height: 800 });
      // Over a page that fits by itself.
      await open(page, '/automations', QUIET);
      await bell(page).click();
      await expect(told(page)).toHaveCount(2);
      await large(page, dir);
      expect(await misfits(page, '.nb__panel')).toEqual([]);
    });
  }
}

// ─── the switch ─────────────────────────────────────────────────────────────

const theSwitch = (page: Page) => main(page).getByRole('switch', { name: 'automations', exact: true });
const banners = (page: Page) => main(page).locator('.nc-strip');
const off = (page: Page) => banners(page).filter({ hasText: 'automations off' });
const automations = (page: Page, query = '') => open(page, '/automations', query);
// A list from a portal-api that is started again: away for so long, then with
// what was written.
async function restarting(page: Page, away: number, enabled: boolean | null) {
  const state = { since: 0, reads: 0 };
  await page.route(
    '**/api/portal/automations',
    outlasting(async (route: Route) => {
      if (!state.since) return route.fallback();
      state.reads++;
      const now = await page.evaluate(() => Date.now());
      if (now - state.since < away) return route.fulfill({ status: 502, body: 'bad gateway' });
      const response = await route.fetch();
      const body = await response.json();
      if (enabled !== null) body.enabled = enabled;
      await route.fulfill({ response, json: body });
    }),
  );
  return {
    state,
    press: async (what: Locator) => {
      // Away from the press on: the first read is behind it.
      await expect(what).toBeVisible();
      state.since = await page.evaluate(() => Date.now());
      await what.click();
    },
  };
}
// The clock in steps, so that each read's answer is taken before the next.
async function pass(page: Page, ms: number) {
  for (let left = ms; left > 0; left -= 5_000) {
    await page.clock.runFor(Math.min(left, 5_000));
    await page.waitForTimeout(40);
  }
}

test('R.C38 the switch turns automations on from the banner and off again, and asks nothing', async ({ page }) => {
  await evening(page);
  const sent = asked(page);
  await automations(page);
  await expect(theSwitch(page)).not.toBeChecked();
  await expect(theSwitch(page)).toBeEnabled();
  await button(off(page), 'switch on').click();
  await expect(theSwitch(page)).toBeChecked();
  await expect(theSwitch(page)).toBeFocused();
  await expect(off(page)).toHaveCount(0);
  await expect(dialog(page)).toHaveCount(0);
  expect(sent).toContain('PATCH automations/settings {"enabled":true}');
  await pass(page, 10_000);
  const reads = count(sent, LIST);
  await pass(page, 30_000);
  // What was written is what the list says: nothing more is read.
  expect(count(sent, LIST)).toBe(reads);
  await theSwitch(page).press('Space');
  await expect(theSwitch(page)).not.toBeChecked();
  await expect(off(page)).toBeVisible();
  expect(sent).toContain('PATCH automations/settings {"enabled":false}');
});

test('R.C38 a portal-api that comes back after 90 seconds is no error at any time', async ({ page }) => {
  await evening(page);
  const portal = await restarting(page, 90_000, null);
  await automations(page);
  await expect(main(page).getByRole('link', { name: 'sweeping' }).first()).toBeVisible();
  const links = await main(page).getByRole('link').count();
  await portal.press(theSwitch(page));
  await pass(page, 60_000);
  expect(portal.state.reads).toBeGreaterThan(5);
  await expect(theSwitch(page)).toBeChecked();
  await expect(banners(page)).toHaveCount(0);
  await expect(main(page).getByRole('link')).toHaveCount(links);
  await pass(page, 45_000);
  await expect(banners(page)).toHaveCount(0);
  await expect(theSwitch(page)).toBeChecked();
  const reads = portal.state.reads;
  await pass(page, 30_000);
  expect(portal.state.reads).toBe(reads);
});

test('R.C38 a portal-api that does not come back is an error after two minutes, with its words', async ({ page }) => {
  await evening(page);
  const portal = await restarting(page, Infinity, null);
  await automations(page);
  await portal.press(theSwitch(page));
  await pass(page, 110_000);
  await expect(banners(page)).toHaveCount(0);
  await pass(page, 20_000);
  await expect(banners(page)).toContainText("couldn't load the automations");
  await banners(page).getByText('details', { exact: true }).click();
  await expect(banners(page)).toContainText('bad gateway');
  await expect(theSwitch(page)).toBeChecked();
});

test('R.C38 a runner that does not agree after two minutes is an error too', async ({ page }) => {
  await evening(page);
  const portal = await restarting(page, 0, false);
  await automations(page);
  await portal.press(theSwitch(page));
  await pass(page, 130_000);
  await expect(banners(page).filter({ hasText: 'automations: failed' })).toBeVisible();
  // What was pressed is let go then: the switch shows what the list says.
  await expect(theSwitch(page)).not.toBeChecked();
});

test('R.C38 the page left and opened again while portal-api is away shows what it showed, and no error', async ({ page }) => {
  await evening(page);
  const portal = await restarting(page, 60_000, null);
  await automations(page);
  await portal.press(theSwitch(page));
  await main(page).getByRole('link', { name: 'sweeping' }).first().click();
  await expect(h1(page)).not.toHaveText('automations');
  await page.evaluate(() => (window as unknown as { harnessGo: (by: number) => void }).harnessGo(-1));
  await pass(page, 10_000);
  await expect(theSwitch(page)).toBeChecked();
  await expect(main(page).getByRole('link', { name: 'sweeping' }).first()).toBeVisible();
  await expect(banners(page)).toHaveCount(0);
  await expect(main(page).getByText("couldn't load the automations")).toHaveCount(0);
  await pass(page, 60_000);
  await expect(banners(page)).toHaveCount(0);
});

for (const [mode, said] of [
  ['unrun', 'not-run-by-operator'],
  ['forbidden', 'write-forbidden'],
  ['refused', 'write-refused'],
  ['cluster', 'cluster-failed'],
]) {
  test(`R.C38 the switch refused as ${said} goes back, with a banner above it`, async ({ page }) => {
    await automations(page, `&switch=${mode}`);
    await theSwitch(page).click();
    const banner = banners(page).filter({ hasText: 'automations: failed' });
    await expect(banner).toBeVisible();
    await expect(theSwitch(page)).not.toBeChecked();
    await banner.getByText('details', { exact: true }).click();
    await expect(banner).toContainText(said);
    if (mode !== 'unrun') await expect(banner).toContainText('k8s');
    const [above, below] = [await banner.boundingBox(), await theSwitch(page).boundingBox()];
    expect(above!.y + above!.height).toBeLessThanOrEqual(below!.y);
  });
}

test('R.C38 without the operator the switch is shown and can’t be used', async ({ page }) => {
  await automations(page, '&alerts=unmanaged');
  await expect(theSwitch(page)).toBeDisabled();
  await expect(button(off(page), 'switch on')).toBeDisabled();
});

test('R.C38 a portal-api from before the switch has none, and the banner stays as it was', async ({ page }) => {
  await changed(page, '**/api/portal/automations', (body) => {
    delete body.pausedByRestore;
    delete body.timeZone;
  });
  await automations(page);
  await expect(off(page)).toBeVisible();
  await expect(theSwitch(page)).toHaveCount(0);
  await expect(button(main(page), 'switch on')).toHaveCount(0);
  await expect(main(page).getByText('time zone')).toHaveCount(0);
});

test('R.C38 the time zone stands under the table, and under it the name that isn’t known', async ({ page }) => {
  await changed(page, '**/api/portal/automations', (body) => {
    body.timeZone = 'UTC';
    body.timeZoneRefused = 'Europe/<Zuerich>';
  });
  await automations(page);
  const fact = main(page).locator('dt', { hasText: /^time zone$/ }).locator('xpath=following-sibling::dd[1]');
  await expect(fact).toContainText('UTC');
  await expect(fact).toContainText('Europe/<Zuerich> refused');
  const [table, zone] = [await main(page).locator('.automations__worklist').boundingBox(), await fact.boundingBox()];
  expect(zone!.y).toBeGreaterThanOrEqual(table!.y + table!.height);
});

for (const width of [320, 390]) {
  test(`R.C38 the automations page at ${width} pixels with text twice as large: nothing sticks out, no word is broken`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await automations(page);
    await expect(theSwitch(page)).toBeVisible();
    expect(await violations(page)).toEqual([]);
    for (const dir of ['ltr', 'rtl'] as const) {
      await large(page, dir);
      expect(await misfits(page, '.automations__head, .automations .nc-strip, .automations dl')).toEqual([]);
    }
  });
}

// Leaves the list by one of its links.
const leave = (page: Page) => main(page).getByRole('link', { name: 'sweeping' }).first().click();
const back = (page: Page) => page.evaluate(() => (window as unknown as { harnessGo: (by: number) => void }).harnessGo(-1));
const failed = (page: Page) => banners(page).filter({ hasText: 'automations: failed' });
// A press whose answer is kept back: refused when the test says.
async function kept(page: Page) {
  let held: Route | null = null;
  await page.route('**/api/portal/automations/settings', (route) => {
    held = route;
  });
  return async () => {
    await expect.poll(() => held !== null).toBe(true);
    const answered = page.waitForResponse('**/api/portal/automations/settings');
    await held!.fulfill({ status: 503, json: { error: 'write-forbidden', values: { details: 'said no' } } });
    await answered;
  };
}

test('R.C38 a refusal that comes after the page was left and opened again reaches the page that is open', async ({ page }) => {
  const refuse = await kept(page);
  await automations(page);
  await theSwitch(page).click();
  await leave(page);
  await back(page);
  await expect(theSwitch(page)).toBeChecked();
  await refuse();
  await expect(failed(page)).toBeVisible();
  await expect(theSwitch(page)).not.toBeChecked();
  await leave(page);
  await back(page);
  await expect(theSwitch(page)).toBeVisible();
  await expect(banners(page).filter({ hasText: 'failed' })).toHaveCount(0);
});

test('R.C38 a refusal that comes while the page is away stands on it when it is opened, once', async ({ page }) => {
  const refuse = await kept(page);
  await automations(page);
  await theSwitch(page).click();
  await leave(page);
  await refuse();
  await back(page);
  await expect(failed(page)).toBeVisible();
  await expect(theSwitch(page)).not.toBeChecked();
  await leave(page);
  await back(page);
  await expect(theSwitch(page)).toBeVisible();
  await expect(failed(page)).toHaveCount(0);
});

test('R.C38 another admin switches back: after two minutes the switch shows the list, and nothing more is read', async ({ page }) => {
  await evening(page);
  const sent = asked(page);
  const portal = await restarting(page, 0, false);
  await automations(page);
  await portal.press(theSwitch(page));
  await pass(page, 110_000);
  await expect(theSwitch(page)).toBeChecked();
  await pass(page, 20_000);
  await expect(failed(page)).toBeVisible();
  await expect(theSwitch(page)).not.toBeChecked();
  const reads = count(sent, LIST);
  await pass(page, 60_000);
  expect(count(sent, LIST)).toBe(reads);
  await expect(failed(page)).toBeVisible();
  await leave(page);
  await back(page);
  await expect(theSwitch(page)).not.toBeChecked();
  await expect(failed(page)).toHaveCount(0);
});

test('R.C38 a hidden tab reads nothing while the switch is waited for', async ({ page }) => {
  await evening(page);
  const sent = asked(page);
  const portal = await restarting(page, 0, false);
  await automations(page);
  await portal.press(theSwitch(page));
  await pass(page, 10_000);
  await hidden(page, true);
  const reads = count(sent, LIST);
  await pass(page, 60_000);
  expect(count(sent, LIST)).toBe(reads);
  await hidden(page, false);
  await expect.poll(() => count(sent, LIST)).toBeGreaterThan(reads);
});

test('R.C38 reads that hang end in the error after two minutes too', async ({ page }) => {
  await evening(page);
  let hang = false;
  await page.route('**/api/portal/automations', (route) => (hang ? undefined : route.fallback()));
  await automations(page);
  await expect(theSwitch(page)).toBeVisible();
  hang = true;
  await theSwitch(page).click();
  await pass(page, 110_000);
  await expect(banners(page)).toHaveCount(0);
  await pass(page, 20_000);
  await expect(failed(page)).toBeVisible();
});

test('R.C38 an answer asked for before an entry was marked read does not make it unread again', async ({ page }) => {
  await evening(page);
  let hold = false;
  let old: unknown = null;
  let held: Route | null = null;
  await page.route(
    '**/api/portal/automation-notices',
    outlasting(async (route: Route) => {
      if (hold) {
        held = route;
        return;
      }
      const response = await route.fetch();
      old = await response.json();
      await route.fulfill({ response, json: old });
    }),
  );
  await open(page, '/', QUIET);
  await expect(bell(page)).toHaveAccessibleName('Notices, 2 unread');
  hold = true;
  await bell(page).click();
  await expect.poll(() => held !== null).toBe(true);
  await told(page).nth(1).getByRole('button').click();
  await expect(bell(page)).toHaveAccessibleName('Notices, 1 unread');
  await held!.fulfill({ json: old });
  await page.waitForTimeout(300);
  await expect(bell(page)).toHaveAccessibleName('Notices, 1 unread');
});

test('R.C38 a mark that is refused reads the list again', async ({ page }) => {
  const sent = asked(page);
  await page.route(
    '**/api/portal/automation-notices/*/read',
    outlasting((route) => route.fulfill({ status: 500, body: 'no' })),
  );
  await open(page, '/', QUIET);
  await bell(page).click();
  await expect(told(page)).toHaveCount(2);
  const before = count(sent, NOTICES);
  await told(page).nth(1).getByRole('button').click();
  await expect.poll(() => count(sent, NOTICES)).toBeGreaterThan(before);
  await expect(bell(page)).toHaveAccessibleName('Notices, 2 unread');
});

// ─── after a restore ────────────────────────────────────────────────────────

const backups = (page: Page, query = '') => open(page, '/backups', `&automations=restored${query}`);
const paused = (page: Page) => main(page).locator('.automations__after');
const listed = (within: Page | Locator) => within.getByRole('list', { name: 'automations', exact: true }).locator('.automations__restored');
const fact = (within: Locator, name: string) => within.locator('dt', { hasText: new RegExp(`^${name}$`) }).locator('xpath=following-sibling::dd[1]');

test('R.C38 what a restore paused stands under the last restore, and the question lists each with its approval', async ({ page }) => {
  await backups(page);
  await expect(fact(paused(page), 'automations paused')).toHaveText('2');
  const [last, after] = [await main(page).locator('.bkp__last').boundingBox(), await paused(page).boundingBox()];
  expect(after!.y).toBeGreaterThanOrEqual(last!.y + last!.height);
  await button(paused(page), 'resume automations').click();
  await expect(dialog(page)).toHaveAccessibleName('resume automations');
  await expect(listed(dialog(page))).toHaveCount(2);
  const [guard, sweep] = [listed(dialog(page)).nth(0), listed(dialog(page)).nth(1)];
  await expect(guard).toContainText('guarding');
  await expect(guard).toContainText('own.guard');
  await expect(fact(guard, 'approved by')).toHaveText('first');
  await expect(fact(guard, 'approved on')).toHaveText('1 March 2026, 09:00');
  await expect(fact(guard, 'paused by')).toHaveText('admin');
  await expect(fact(sweep, 'approved by')).toHaveText('first');
  await expect(sweep.locator('dt', { hasText: 'paused by' })).toHaveCount(0);
  expect(await violations(page)).toEqual([]);
});

test('R.C38 resume automations lifts the restore’s pause, and the page says which go on and which stay paused', async ({ page }) => {
  const sent = asked(page);
  await backups(page);
  await button(paused(page), 'resume automations').click();
  await button(dialog(page), 'resume').click();
  await expect(dialog(page)).toHaveCount(0);
  expect(sent).toContain('POST automations/resume-restored');
  await expect(listed(paused(page))).toHaveCount(2);
  const [sweep, guard] = [listed(paused(page)).nth(0), listed(paused(page)).nth(1)];
  await expect(sweep).toContainText('sweeping');
  await expect(sweep.locator('.nc-status')).toHaveText(/on$/);
  await expect(guard).toContainText('guarding');
  await expect(guard.locator('.nc-status')).toHaveText(/paused$/);
  await expect(fact(guard, 'paused by')).toHaveText('admin');
  await expect(button(paused(page), 'resume automations')).toHaveCount(0);
  await expect(paused(page).locator('.automations__seen')).toBeFocused();
});

test('R.C38 the question reads the list as it opens, and is not answered before it has', async ({ page }) => {
  let later = false;
  let held: (() => void) | null = null;
  await page.route(
    '**/api/portal/automations',
    outlasting(async (route: Route) => {
      const response = await route.fetch();
      const body = await response.json();
      if (later) {
        await new Promise<void>((done) => (held = done));
        body.automations[0].approvedBy = 'second';
      }
      await route.fulfill({ response, json: body });
    }),
  );
  await backups(page);
  await expect(button(paused(page), 'resume automations')).toBeVisible();
  later = true;
  await button(paused(page), 'resume automations').click();
  await expect(listed(dialog(page))).toHaveCount(2);
  await expect.poll(() => held !== null).toBe(true);
  await expect(button(dialog(page), 'resume')).toBeDisabled();
  held!();
  await expect(fact(listed(dialog(page)).first(), 'approved by')).toHaveText('second');
  await expect(button(dialog(page), 'resume')).toBeEnabled();
});

test('R.C38 a resume that is refused says so in the question, and nothing is lifted', async ({ page }) => {
  await page.route(
    '**/api/portal/automations/resume-restored',
    outlasting((route) => route.fulfill({ status: 502, json: { error: 'cluster-failed', values: { details: 'out of order' } } })),
  );
  await backups(page);
  await button(paused(page), 'resume automations').click();
  await button(dialog(page), 'resume').click();
  await expect(dialog(page).locator('.nc-strip')).toContainText('resume automations: failed');
  // It can be pressed again.
  const again = page.waitForRequest('**/api/portal/automations/resume-restored');
  await button(dialog(page), 'resume').click();
  await again;
  await expect(dialog(page).locator('.nc-strip')).toContainText('resume automations: failed');
  await button(dialog(page), 'cancel').click();
  await expect(fact(paused(page), 'automations paused')).toHaveText('2');
});

// Every list read from now on says that the restore pauses nothing.
const lifted = (body: any) => {
  body.pausedByRestore = 0;
  for (const a of body.automations) a.pausedBy = a.pausedBy.filter((p: { by: string }) => p.by !== 'restore');
};
async function nothingLeft(page: Page) {
  await expect(dialog(page)).toHaveCount(0);
  await expect(fact(paused(page), 'automations paused')).toHaveText('0');
  await expect(button(paused(page), 'resume automations')).toHaveCount(0);
  await expect(paused(page).locator('.automations__seen')).toBeFocused();
}

test('R.C38 another admin was faster: the question closes, and none paused stands in its place', async ({ page }) => {
  let later = false;
  await changed(page, '**/api/portal/automations', (body) => later && lifted(body));
  await backups(page);
  await expect(button(paused(page), 'resume automations')).toBeVisible();
  later = true;
  await button(paused(page), 'resume automations').click();
  await nothingLeft(page);
});

test('R.C38 a resume whose answer is lost is seen all the same', async ({ page }) => {
  await page.route(
    '**/api/portal/automations/resume-restored',
    outlasting(async (route: Route) => {
      await route.fetch();
      await route.abort();
    }),
  );
  await backups(page);
  await button(paused(page), 'resume automations').click();
  await button(dialog(page), 'resume').click();
  await nothingLeft(page);
});

test('R.C38 one that doesn’t go on says its state in the question, and stays behind the others after it', async ({ page }) => {
  await changed(page, '**/api/portal/automations', (body) => {
    const one = body.automations.find((a: { pausedBy: { by: string }[] }) => a.pausedBy.some((p) => p.by === 'restore'));
    // A draft the restore paused too, and a removed one: the last isn't listed.
    body.automations.push({ ...one, name: 'own.unfinished', title: 'unfinished', state: 'draft', draft: true });
    body.automations.push({ ...one, name: 'own.gone', title: 'gone', state: 'removed' });
  });
  await backups(page);
  await button(paused(page), 'resume automations').click();
  await expect(listed(dialog(page))).toHaveCount(3);
  await expect(listed(dialog(page)).filter({ hasText: 'unfinished' }).locator('.nc-status')).toHaveText(/draft$/);
  await button(dialog(page), 'resume').click();
  await expect(listed(paused(page))).toHaveCount(3);
  await expect(listed(paused(page)).nth(2)).toContainText('unfinished');
  await expect(listed(paused(page)).nth(2).locator('.nc-status')).toHaveText(/draft$/);
});

test('R.C38 resume pressed twice is sent once', async ({ page }) => {
  const sent = asked(page);
  await page.route('**/api/portal/automations/resume-restored', () => {});
  await backups(page);
  await button(paused(page), 'resume automations').click();
  await expect(button(dialog(page), 'resume')).toBeEnabled();
  await button(dialog(page), 'resume').evaluate((b: HTMLElement) => {
    b.click();
    b.click();
  });
  await page.waitForTimeout(300);
  expect(count(sent, 'POST automations/resume-restored')).toBe(1);
});

test('R.C38 a question whose list could not be read is not answered, and try again reads it', async ({ page }) => {
  let down = false;
  await page.route(
    '**/api/portal/automations',
    outlasting((route) => (down ? route.fulfill({ status: 502, body: 'bad gateway' }) : route.fallback())),
  );
  await backups(page);
  await expect(button(paused(page), 'resume automations')).toBeVisible();
  down = true;
  await button(paused(page), 'resume automations').click();
  await expect(dialog(page).locator('.nc-strip')).toContainText("couldn't load the automations");
  await expect(button(dialog(page), 'resume')).toBeDisabled();
  down = false;
  await button(dialog(page), 'try again').click();
  await expect(button(dialog(page), 'resume')).toBeEnabled();
});

test('R.C38 where no restore’s pause stands the backups page says nothing of it, and an older portal-api is asked once', async ({ page }) => {
  const sent = asked(page);
  await open(page, '/backups');
  await expect(main(page).locator('.bkp__last')).toBeVisible();
  await expect.poll(() => count(sent, LIST)).toBeGreaterThan(0);
  await page.waitForTimeout(300);
  await expect(paused(page)).toHaveCount(0);
  await open(page, '/backups', '&automations=old');
  await expect.poll(() => sent.filter((s) => s === LIST).length).toBeGreaterThan(1);
  await page.waitForTimeout(300);
  await expect(paused(page)).toHaveCount(0);
  await expect(main(page).locator('.nc-strip')).toHaveCount(0);
});

for (const width of [320, 390]) {
  test(`R.C38 what a restore paused at ${width} pixels with text twice as large: nothing sticks out, no word is broken`, async ({ page }) => {
    await page.setViewportSize({ width, height: 800 });
    await backups(page);
    await button(paused(page), 'resume automations').click();
    await expect(listed(dialog(page))).toHaveCount(2);
    for (const dir of ['ltr', 'rtl'] as const) {
      await large(page, dir);
      expect(await misfits(page, '[role=dialog]')).toEqual([]);
    }
  });
}

// ─── a file that can't be loaded ────────────────────────────────────────────

// The app as built, with the automations' code gone, as after an update, until
// it is back; how often the portal was loaded.
async function gone(page: Page) {
  const state = { away: true, loads: 0 };
  page.on('load', () => state.loads++);
  await page.route(
    '**/automations/AutomationsPages.tsx*',
    outlasting((route) => (state.away ? route.fulfill({ status: 404 }) : route.fallback())),
  );
  return state;
}
const app = (page: Page, at: string, query = '') => page.goto(`/?view=app&at=${encodeURIComponent(at)}${query}`);
const tryAgain = (within: Page | Locator) => button(within, 'try again');
const NOT_LOADED = "couldn't load the automations";
// What the portal holds against loading itself anew over and over.
async function settled(page: Page, state: { loads: number }, loads: number) {
  await page.waitForTimeout(400);
  expect(state.loads).toBe(loads);
}

test('R.C38 the bell without its code: loaded anew once, then the panel says so and keeps the rest; a minute later anew again', async ({ page }) => {
  const state = await gone(page);
  await app(page, '/', '&told=some');
  await expect(bell(page)).toHaveAccessibleName(/unread/);
  await bell(page).click();
  await expect.poll(() => state.loads).toBe(2);
  await bell(page).click();
  await expect(panel(page)).toContainText('Notices could not be loaded just now.');
  await expect(told(page)).toHaveCount(0);
  await expect(entries(page).first()).toBeVisible();
  await settled(page, state, 2);

  await page.evaluate(() => sessionStorage.setItem('portal.reloaded', String(Date.now() - 61_000)));
  await page.reload();
  await bell(page).click();
  await expect.poll(() => state.loads).toBe(4);
  await settled(page, state, 4);

  state.away = false;
  await page.reload();
  await bell(page).click();
  await expect(told(page)).toHaveCount(2);
});

test('R.C38 the backups page without its code keeps the rest of the page, and try again draws what was paused', async ({ page }) => {
  const state = await gone(page);
  await app(page, '/backups', '&automations=restored');
  const said = banners(page).filter({ hasText: NOT_LOADED });
  await expect(said).toBeVisible();
  await expect(main(page).locator('.bkp__last')).toBeVisible();
  await settled(page, state, 2);
  await tryAgain(said).click();
  await expect.poll(() => state.loads).toBe(3);
  await expect(said).toBeVisible();
  await settled(page, state, 3);

  state.away = false;
  await tryAgain(said).click();
  await expect(fact(paused(page), 'automations paused')).toHaveText('2');
  await expect(said).toHaveCount(0);
});

test('R.C38 the automations page without its code says so under the top bar, and try again draws it', async ({ page }) => {
  const state = await gone(page);
  await app(page, '/automations');
  await expect(main(page).getByText(NOT_LOADED)).toBeVisible();
  await settled(page, state, 2);
  await bell(page).click();
  await expect(panel(page)).toBeVisible();
  await bell(page).click();

  state.away = false;
  await tryAgain(main(page)).click();
  await expect(h1(page)).toHaveText(/automations$/);
  await expect(theSwitch(page)).toBeVisible();
  await expect(main(page).getByText(NOT_LOADED)).toHaveCount(0);
});

// ─── the sixth alert ────────────────────────────────────────────────────────

test('R.C39 the alerts page without the operator shows the sixth alert alone, the banner above it', async ({ page }) => {
  const { body } = answer('alert-automation');
  await page.route('**/api/portal/alerts', outlasting((route) => route.fulfill({ json: body })));
  await open(page, '/alerts');
  await expect(main(page).locator('.nc-strip')).toContainText('This platform is not run by the operator');
  await expect(main(page).locator('tbody tr')).toHaveCount(2);
  await expect(main(page)).toContainText('An automation stopped: sweeping');
  await expect(main(page)).toContainText('run: failed · pause: by an automation');
});
