// R.C3, the mail page, in a real browser: the page inside the shell as the
// harness draws it. Where a test needs what a write leads to, or what it
// sends, it answers portal-api's routes itself.
import { expect, test, type Page, type Route } from './test';

const open = (page: Page, mail = '', more = '') => page.goto(`/?view=shell&at=%2Fmail${mail ? `&mail=${mail}` : ''}${more}`);

// A form control by its label: a part of the form carries its heading's name
// too, such as server.
const field = (page: Page, name: string) => page.getByRole('main').locator('input, select, textarea').and(page.getByLabel(name, { exact: true }));
const button = (page: Page, name: string) => page.getByRole('main').getByRole('button', { name, exact: true });
// The design system's banner.
const banner = (page: Page, text: string) => page.getByRole('main').locator('.nc-strip').filter({ hasText: text });
// The page's main heading, the design system's chevron aside.
const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
// The line under the form: applying, or ready.
const state = (page: Page) => page.locator('.mail__state');
const rows = (page: Page) => page.locator('.mail__table tbody tr');

const NOT_SET_UP = 'Mail is not set up. Invite links are handed over by hand, a forgotten password needs an admin, and alerts show in the bell only.';

interface Sent {
  method: string;
  path: string;
  body: Record<string, unknown> | null;
}

// Every write the page sends, as it sends it.
function writes(page: Page): Sent[] {
  const sent: Sent[] = [];
  page.on('request', (req) => {
    if (req.method() === 'GET' || !req.url().includes('/api/portal/')) return;
    sent.push({ method: req.method(), path: new URL(req.url()).pathname, body: req.postData() ? JSON.parse(req.postData()!) : null });
  });
  return sent;
}

// A portal-api that holds where mail stands: GET answers doc, which the test
// changes, and a PUT writes into it, not ready yet. down answers nothing, as
// while portal-api starts again.
async function server(page: Page) {
  const s = {
    down: false,
    doc: {
      host: '', port: 587, encryption: 'starttls', from: '', fromName: 'zaentrum', user: '', alertsTo: [] as string[],
      passwordSet: false, setUp: false, ready: false, secretMissing: false, runByOperator: true, identity: 'bundled', alertMail: true,
      recipients: { admins: [{ name: 'Anna Urban', address: 'anna.urban@example.org' }], further: [] as string[] },
    },
  };
  await page.route('**/api/portal/mail', async (route: Route) => {
    const req = route.request();
    if (s.down) return route.abort('connectionrefused');
    if (req.method() === 'GET') return route.fulfill({ json: s.doc });
    if (req.method() === 'PUT') {
      const { password, ...body } = req.postDataJSON() as Record<string, unknown>;
      s.doc = { ...s.doc, ...body, passwordSet: s.doc.passwordSet || !!password, setUp: true, ready: false };
      return route.fulfill({ json: { generation: 2 } });
    }
    return route.continue();
  });
  return s;
}

test('R.C3 the settings space has the tile mail after operator, and it opens the page', async ({ page }) => {
  await page.goto('/?view=shell&at=%2Fspaces%2Fsettings');
  const tile = page.getByRole('main').locator('[data-nc-tile]').filter({ has: page.getByText('mail', { exact: true }) });
  await expect(tile).toContainText('Mail server, and what is sent');
  await tile.click();
  await expect(h1(page)).toHaveAccessibleName('mail');
  await expect(page.locator('.nc-topbar__app-name')).toHaveText('mail');
});

test('R.C3 the page is an admin’s: the app sends anyone else home', async ({ page }) => {
  await page.goto('/?view=app&at=%2Fmail&mail=ready');
  await expect(h1(page)).toHaveAccessibleName('mail');
  await page.goto('/?view=app&at=%2Fmail&mail=ready&me=viewer');
  await expect(h1(page)).toHaveText('apps');
});

test('R.C3 mail not set up: the information banner, the form empty with port 587 and STARTTLS, and nothing to send', async ({ page }) => {
  await open(page);
  await expect(banner(page, NOT_SET_UP)).toBeVisible();
  await expect(page.getByRole('main').getByRole('heading', { level: 2 })).toHaveText(['server', 'sender', 'what is sent', 'alerts go to']);
  for (const name of ['server', 'user', 'password', 'address', 'name', 'further addresses']) await expect(field(page, name), name).toHaveValue('');
  await expect(field(page, 'port')).toHaveValue('587');
  await expect(field(page, 'encryption')).toHaveValue('starttls');
  await expect(field(page, 'encryption').locator('option')).toHaveText(['STARTTLS', 'TLS from the start', 'none']);
  await expect(page.getByText('A password reset mail goes out unencrypted if the mail server offers no encryption. Choose TLS from the start where the server has it.')).toBeVisible();
  await expect(page.getByText('It is kept as a secret of the platform and never shown again.')).toBeVisible();
  for (const name of ['save', 'send test mail', 'remove mail settings']) await expect(button(page, name), name).toBeDisabled();
  await expect(state(page)).toHaveText('');
});

test('R.C3 the password field is empty though a password is kept, and left empty a save sends none', async ({ page }) => {
  const s = await server(page);
  s.doc = { ...s.doc, host: 'smtp.example.org', from: 'zaentrum@example.org', user: 'mailer', passwordSet: true, setUp: true, ready: true };
  const sent = writes(page);
  await open(page);
  await expect(field(page, 'password')).toHaveValue('');
  await expect(field(page, 'password')).toHaveAttribute('type', 'password');
  // No browser may put the admin's own password there.
  await expect(field(page, 'password')).toHaveAttribute('autocomplete', 'new-password');
  await expect(page.getByText('A password is kept. Type a new one to replace it.')).toBeVisible();

  await field(page, 'name').fill('home');
  await button(page, 'save').click();
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0]).toEqual({
    method: 'PUT',
    path: '/api/portal/mail',
    body: { host: 'smtp.example.org', port: 587, encryption: 'starttls', from: 'zaentrum@example.org', fromName: 'home', user: 'mailer', alertsTo: [] },
  });
});

test('R.C3 a typed password goes to the server once: the field empties, and the console never shows it', async ({ page }) => {
  await server(page);
  const sent = writes(page);
  const said: string[] = [];
  page.on('console', (m) => said.push(m.text()));
  await open(page);
  await field(page, 'server').fill('smtp.example.org');
  await field(page, 'address').fill('zaentrum@example.org');
  await field(page, 'user').fill('mailer');
  await field(page, 'password').fill('Kept-Out-Of-Sight-9');
  await button(page, 'save').click();
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0].body!.password).toBe('Kept-Out-Of-Sight-9');
  await expect(field(page, 'password')).toHaveValue('');
  // It is in no other request, nowhere on the page and in no log.
  await field(page, 'name').fill('home');
  await button(page, 'save').click();
  await expect.poll(() => sent.length).toBe(2);
  expect(sent[1].body).not.toHaveProperty('password');
  expect(await page.content()).not.toContain('Kept-Out-Of-Sight-9');
  expect(await page.evaluate(() => JSON.stringify([{ ...localStorage }, { ...sessionStorage }]))).not.toContain('Kept-Out-Of-Sight-9');
  expect(said.join('\n')).not.toContain('Kept-Out-Of-Sight-9');
});

test('R.C3 save: the toast, “Applying the settings…” while portal-api starts again, then “Mail is ready.” and the test mail', async ({ page }) => {
  await page.clock.install();
  const s = await server(page);
  await open(page);
  await field(page, 'server').fill('smtp.example.org');
  await field(page, 'address').fill('zaentrum@example.org');
  await expect(page.getByText('unsaved changes', { exact: true })).toBeVisible();
  await button(page, 'save').click();
  await expect(page.getByText('Saved.', { exact: true })).toBeVisible();
  await expect(state(page)).toHaveText('Applying the settings…');
  await expect(banner(page, NOT_SET_UP)).toHaveCount(0);
  await expect(page.getByText('unsaved changes', { exact: true })).toHaveCount(0);
  await expect(button(page, 'send test mail')).toBeDisabled();

  // portal-api answers nothing while it starts again: the page stays as it is.
  s.down = true;
  await page.clock.fastForward(7000);
  await expect(state(page)).toHaveText('Applying the settings…');
  await expect(field(page, 'server')).toHaveValue('smtp.example.org');

  s.down = false;
  s.doc = { ...s.doc, ready: true };
  await page.clock.fastForward(4000);
  await expect(state(page)).toHaveText('Mail is ready.');
  await expect(button(page, 'send test mail')).toBeEnabled();
});

test('R.C3 the refusals the page finds stand under their fields, the focus on the first, and nothing is sent', async ({ page }) => {
  const sent = writes(page);
  await open(page);
  await field(page, 'port').fill('70000');
  await field(page, 'user').fill('mailer');
  await field(page, 'further addresses').fill('nobody');
  await button(page, 'save').click();
  for (const text of [
    'Type the name of the mail server.',
    'The port is a number from 1 to 65535.',
    'Type the password of this user.',
    "Type the sender's address.",
    'One of the further addresses is not an e-mail address.',
  ]) {
    await expect(page.getByText(text, { exact: true })).toBeVisible();
  }
  await expect(field(page, 'server')).toBeFocused();
  await expect(field(page, 'server')).toHaveAttribute('aria-invalid', 'true');
  expect(sent).toEqual([]);
  // Typing in a field takes its refusal away.
  await field(page, 'server').fill('s');
  await expect(page.getByText('Type the name of the mail server.', { exact: true })).toHaveCount(0);
});

test('R.C3 a save the cluster refuses: the sentence in the error banner, its own words under details, and the form stays', async ({ page }) => {
  await page.route('**/api/portal/mail', (route) =>
    route.request().method() === 'PUT'
      ? route.fulfill({ status: 422, json: { error: 'mail_write_refused', message: 'The cluster refused the mail settings.', detail: 'spec.mail.host: Invalid value' } })
      : route.continue(),
  );
  await open(page, 'ready');
  await field(page, 'server').fill('mail.example.org');
  await field(page, 'password').fill('typed-again');
  await button(page, 'save').click();
  const refused = banner(page, 'The cluster refused the mail settings.');
  await expect(refused).toBeVisible();
  await expect(refused.getByText('spec.mail.host: Invalid value')).toBeHidden();
  await refused.getByRole('button', { name: 'details' }).click();
  await expect(refused.getByText('spec.mail.host: Invalid value')).toBeVisible();
  await expect(page.getByText('Saved.', { exact: true })).toHaveCount(0);
  await expect(field(page, 'server')).toHaveValue('mail.example.org');
  await expect(field(page, 'password')).toHaveValue('typed-again');
});

test('R.C3 send test mail asks for an address, the admin’s own filled in, and sends to it; by keyboard', async ({ page }) => {
  const sent = writes(page);
  await open(page, 'ready');
  await expect(state(page)).toHaveText('Mail is ready.');
  await button(page, 'send test mail').focus();
  await page.keyboard.press('Enter');
  const dialog = page.getByRole('dialog', { name: 'send test mail' });
  await expect(dialog.getByLabel('to', { exact: true })).toHaveValue('anna.urban@example.org');
  await expect(dialog.getByLabel('to', { exact: true })).toBeFocused();
  // Esc closes it, the focus back on the button, and nothing went.
  await page.keyboard.press('Escape');
  await expect(dialog).toHaveCount(0);
  await expect(button(page, 'send test mail')).toBeFocused();
  expect(sent).toEqual([]);

  await page.keyboard.press('Enter');
  await page.keyboard.press('Enter');
  await expect(page.getByText('A test mail was sent to anna.urban@example.org.', { exact: true })).toBeVisible();
  await expect(dialog).toHaveCount(0);
  expect(sent).toEqual([{ method: 'POST', path: '/api/portal/mail/test', body: { to: 'anna.urban@example.org' } }]);
});

test('R.C3 a test mail the server refuses: the reason in the error banner', async ({ page }) => {
  await open(page, 'testfail');
  await button(page, 'send test mail').click();
  await page.getByRole('dialog').getByRole('button', { name: 'send', exact: true }).click();
  await expect(banner(page, 'The mail server refused the user or the password.')).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(page.getByText(/A test mail was sent/)).toHaveCount(0);
});

test('R.C3 no test mail goes while the form holds what isn’t saved', async ({ page }) => {
  await open(page, 'ready');
  await expect(button(page, 'send test mail')).toBeEnabled();
  await field(page, 'password').fill('new');
  await expect(button(page, 'send test mail')).toBeDisabled();
  await field(page, 'password').fill('');
  await expect(button(page, 'send test mail')).toBeEnabled();
});

test('R.C3 remove mail settings asks first, and removing empties the form', async ({ page }) => {
  const sent = writes(page);
  const s = await server(page);
  s.doc = { ...s.doc, host: 'smtp.example.org', from: 'zaentrum@example.org', passwordSet: true, setUp: true, ready: true };
  await page.route('**/api/portal/mail', async (route) => {
    if (route.request().method() !== 'DELETE') return route.fallback();
    s.doc = { ...s.doc, host: '', from: '', passwordSet: false, setUp: false, ready: false };
    return route.fulfill({ json: { generation: 3 } });
  });
  await open(page);
  await button(page, 'remove mail settings').click();
  const dialog = page.getByRole('dialog', { name: 'remove mail settings?' });
  await expect(dialog).toContainText(
    'The platform stops sending mail: no invite, no password reset link and no alert leaves it. The settings and the password are deleted.',
  );
  await dialog.getByRole('button', { name: 'cancel' }).click();
  expect(sent).toEqual([]);

  await button(page, 'remove mail settings').click();
  await expect(dialog.getByRole('button', { name: 'remove', exact: true })).toHaveClass(/nc-btn--danger/);
  await dialog.getByRole('button', { name: 'remove', exact: true }).click();
  await expect(banner(page, NOT_SET_UP)).toBeVisible();
  await expect(field(page, 'server')).toHaveValue('');
  await expect(button(page, 'remove mail settings')).toBeDisabled();
  expect(sent).toEqual([{ method: 'DELETE', path: '/api/portal/mail', body: null }]);
});

test('R.C3 the switch mail alerts is saved by save, and alone it writes no mail settings', async ({ page }) => {
  const sent = writes(page);
  await open(page, 'ready');
  const alerts = page.getByRole('switch', { name: 'mail alerts' }).or(page.getByRole('checkbox', { name: 'mail alerts' }));
  await expect(alerts).toBeChecked();
  await alerts.press('Space');
  await expect(alerts).not.toBeChecked();
  expect(sent).toEqual([]);
  await button(page, 'save').click();
  await expect(page.getByText('Saved.', { exact: true })).toBeVisible();
  expect(sent).toEqual([{ method: 'PATCH', path: '/api/portal/alerts/settings', body: { mail: false } }]);
});

test('R.C3 the encryption none warns under the field, and the port follows the encryption', async ({ page }) => {
  await open(page);
  const warning = 'Without encryption the password and every mail cross the network readable.';
  await expect(banner(page, warning)).toHaveCount(0);
  await field(page, 'encryption').selectOption('none');
  await expect(banner(page, warning)).toBeVisible();
  await expect(field(page, 'port')).toHaveValue('25');
  await expect(page.getByText(/A password reset mail goes out unencrypted/)).toHaveCount(0);
  await field(page, 'encryption').selectOption('tls');
  await expect(field(page, 'port')).toHaveValue('465');
  await field(page, 'port').fill('2525');
  await field(page, 'encryption').selectOption('starttls');
  await expect(field(page, 'port')).toHaveValue('2525');
});

test('R.C3 the password’s Secret is missing: an error banner, and a password to type', async ({ page }) => {
  await open(page, 'missing');
  await expect(banner(page, "The mail server's password is missing. Type it again.")).toBeVisible();
  await expect(page.getByText('A password is kept. Type a new one to replace it.')).toHaveCount(0);
  await expect(state(page)).toHaveText('');
  await field(page, 'name').fill('home');
  await button(page, 'save').click();
  await expect(page.getByText('Type the password of this user.', { exact: true })).toBeVisible();
});

test('R.C3 alerts go to every admin and the further addresses, and the admin’s account page changes an address', async ({ page }) => {
  await open(page, 'ready');
  await expect(page.locator('.mail__table th')).toHaveText(['who', 'address']);
  await expect(rows(page)).toHaveCount(3);
  await expect(rows(page).nth(0).locator('td')).toHaveText(['Anna Urban', 'anna.urban@example.org']);
  await expect(rows(page).nth(1).locator('td')).toHaveText(['Ben Weber', 'no address']);
  await expect(rows(page).nth(2).locator('td')).toHaveText(['', 'ops@example.org']);
  const link = page.getByRole('link', { name: 'change your address' });
  await expect(link).toHaveAttribute('href', /\/auth\/realms\/zaentrum\/account$/);
  await expect(link).toHaveAttribute('target', '_blank');
  await expect(page.getByText('Up to 10. They get every alert mail.')).toBeVisible();
});

test('R.C3 nobody has an address: a warning in alerts go to', async ({ page }) => {
  await open(page, 'nobody');
  await expect(banner(page, "No admin has an address, so alerts are not mailed. Add yours on your account page, or others' on the people page.")).toBeVisible();
});

test('R.C3 admins that can’t be read are not shown as none', async ({ page }) => {
  await open(page, 'unread');
  await expect(rows(page).nth(0).locator('td')).toHaveText(['admins', "couldn't load"]);
});

test('R.C3 an external identity provider: it sends its own reset links, and alerts go to the further addresses alone', async ({ page }) => {
  await open(page, 'external');
  await expect(page.getByText('Your identity provider sends its own.', { exact: true })).toBeVisible();
  await expect(page.getByText('The platform cannot see who the admins are with your identity provider. Alert mail goes to the further addresses.')).toBeVisible();
  await expect(rows(page)).toHaveCount(1);
  await expect(page.getByRole('link', { name: 'change your address' })).toHaveCount(0);
  await expect(page.getByText(/A password reset mail goes out unencrypted/)).toHaveCount(0);
  await open(page, 'external-off');
  await expect(banner(page, 'Mail is not set up. Alerts show in the bell only.')).toBeVisible();
});

test('R.C3 a platform the operator does not run: the warning, the form read-only, and the test mail still goes', async ({ page }) => {
  await open(page, 'unmanaged');
  await expect(banner(page, "This platform is not run by the operator. Mail is set in its chart's values.")).toBeVisible();
  for (const name of ['server', 'port', 'user', 'password', 'address', 'name', 'further addresses']) {
    await expect(field(page, name), name).toHaveAttribute('readonly', '');
  }
  await expect(field(page, 'encryption')).toBeDisabled();
  await expect(field(page, 'password')).toHaveAttribute('placeholder', 'kept');
  await expect(page.getByText(/Type a new one to replace it|Up to 10/)).toHaveCount(0);
  await expect(page.locator('.mail__sent input')).toBeDisabled();
  await expect(button(page, 'save')).toBeDisabled();
  await expect(button(page, 'remove mail settings')).toBeDisabled();
  await expect(button(page, 'send test mail')).toBeEnabled();
});

test('R.C3 couldn’t load: the reason, the cluster’s words under details, and try again', async ({ page }) => {
  await open(page, 'forbidden');
  const main = page.getByRole('main');
  await expect(main.getByRole('heading', { name: "couldn't load mail" })).toBeVisible();
  await expect(main.getByText("The portal is not allowed to read the platform's settings. Update the operator, which gives the portal that right.")).toBeVisible();
  await expect(main.getByText(/is forbidden/)).toBeHidden();
  await main.getByRole('button', { name: 'details' }).click();
  await expect(main.getByText(/is forbidden/)).toBeVisible();
  await expect(page.locator('.mail__form')).toHaveCount(0);

  await page.route('**/api/portal/mail', (route) => route.fulfill({ status: 200, json: { ...EMPTY } }));
  await button(page, 'try again').click();
  await expect(banner(page, NOT_SET_UP)).toBeVisible();
});

const EMPTY = {
  host: '', port: 587, encryption: 'starttls', from: '', fromName: 'zaentrum', user: '', alertsTo: [], passwordSet: false, setUp: false,
  ready: false, secretMissing: false, runByOperator: true, identity: 'bundled', alertMail: true, recipients: { admins: [], further: [] },
};

test('R.C3 loading: nothing for 0.4 seconds, then grey blocks', async ({ page }) => {
  const start = new Date('2026-12-13T09:00:00Z');
  await page.clock.install({ time: start });
  await page.clock.pauseAt(new Date(start.getTime() + 1000));
  await page.route('**/api/portal/mail', () => {});
  await open(page);
  await expect(h1(page)).toHaveAccessibleName('mail');
  await page.clock.runFor(300);
  await expect(page.locator('.mail__block')).toHaveCount(0);
  await page.clock.runFor(200);
  await expect(page.locator('.mail__block').first()).toBeVisible();
});

test('R.C3 what isn’t saved stays through another page of the portal, all but the password, and a reload asks first', async ({ page }) => {
  await open(page, 'ready');
  await field(page, 'name').fill('home');
  await field(page, 'password').fill('typed');
  await expect(page.getByText('unsaved changes', { exact: true })).toBeVisible();

  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('apps');
  await page.getByRole('navigation', { name: 'spaces' }).getByRole('link', { name: 'settings', exact: true }).click();
  await page.getByRole('main').locator('[data-nc-tile]').filter({ has: page.getByText('mail', { exact: true }) }).click();
  await expect(field(page, 'name')).toHaveValue('home');
  await expect(field(page, 'password')).toHaveValue('');
  await expect(page.getByText('unsaved changes', { exact: true })).toBeVisible();

  let asked = '';
  page.on('dialog', (d) => {
    asked = d.type();
    void d.accept();
  });
  await page.reload();
  expect(asked).toBe('beforeunload');
  await expect(field(page, 'name')).toHaveValue('zaentrum');

  // With nothing to lose, a reload asks nothing.
  asked = '';
  await page.reload();
  await expect(field(page, 'name')).toHaveValue('zaentrum');
  expect(asked).toBe('');
});

test('R.C3 Enter in a field saves', async ({ page }) => {
  const sent = writes(page);
  await open(page, 'ready');
  await field(page, 'name').fill('home');
  await field(page, 'name').press('Enter');
  await expect.poll(() => sent.map((s) => s.method)).toEqual(['PUT']);
});

// A server set up and ready, or still being applied, as server() holds it.
const SET_UP = {
  host: 'smtp.example.org', from: 'zaentrum@example.org', user: 'mailer', passwordSet: true, setUp: true, ready: true,
};

// A wait a test ends when it wants to.
function gate() {
  let open = () => {};
  const passed = new Promise<void>((resolve) => (open = resolve));
  return { open, passed };
}

// Holds the answer to the next request of a method until it is let go. A GET
// answers what stood when it was asked.
async function hold(page: Page, s: Awaited<ReturnType<typeof server>> | null, method: string, path = '**/api/portal/mail') {
  const answer = gate();
  const asked = gate();
  let taken = false;
  await page.route(path, async (route) => {
    if (taken || route.request().method() !== method) return route.fallback();
    taken = true;
    const stood = s?.doc;
    asked.open();
    await answer.passed;
    return method === 'GET' ? route.fulfill({ json: stood }) : route.fallback();
  });
  return { asked: asked.passed, release: answer.open };
}

// A clock that stands still: the page asks again only when a test moves it on.
async function stoppedClock(page: Page) {
  const start = new Date('2026-12-13T09:00:00Z');
  await page.clock.install({ time: start });
  await page.clock.pauseAt(new Date(start.getTime() + 1000));
}

// Lets a held answer go, and waits until the page has had it: the whole
// answer, then a moment for the page to draw what it made of it. (The page's
// own clock may be stopped, so the moment is the test's.)
async function taken(page: Page, release: () => void) {
  const answer = page.waitForResponse('**/api/portal/mail');
  release();
  await (await answer).finished();
  await page.waitForTimeout(500);
}

// Another page of the portal, and back.
const goHome = async (page: Page) => {
  await page.getByRole('link', { name: 'zaentrum, home' }).click();
  await expect(h1(page)).toHaveText('apps');
};
const comeBack = async (page: Page) => {
  await page.getByRole('navigation', { name: 'spaces' }).getByRole('link', { name: 'settings', exact: true }).click();
  await page.getByRole('main').locator('[data-nc-tile]').filter({ has: page.getByText('mail', { exact: true }) }).click();
};

const KEPT = 'A password is kept. Type a new one to replace it.';
const NEEDED = 'needed for a new server';

test('R.C3 a password typed and saved is not sent again where another field was edited before the answer', async ({ page }) => {
  await server(page);
  const sent = writes(page);
  await open(page);
  const put = await hold(page, null, 'PUT');
  await field(page, 'server').fill('smtp.example.org');
  await field(page, 'address').fill('zaentrum@example.org');
  await field(page, 'user').fill('mailer');
  await field(page, 'password').fill('Kept-Out-Of-Sight-9');
  await button(page, 'save').click();
  await put.asked;
  await field(page, 'name').fill('home');
  put.release();
  await expect(page.getByText('Saved.', { exact: true })).toBeVisible();
  await expect(field(page, 'password')).toHaveValue('');
  await expect(field(page, 'name')).toHaveValue('home');
  await button(page, 'save').click();
  await expect.poll(() => sent.length).toBe(2);
  expect(sent[1].body).not.toHaveProperty('password');
});

test('R.C3 the settings saved and the switch refused: mail is set up, what was typed meanwhile stays, and the next save goes', async ({ page }) => {
  await page.clock.install();
  const s = await server(page);
  let refuse = true;
  await page.route('**/api/portal/alerts/settings', (route) =>
    refuse ? route.fulfill({ status: 502, json: { error: 'cluster_unexpected_answer', message: 'The cluster did not answer as expected.' } }) : route.fulfill({ json: {} }),
  );
  const sent = writes(page);
  await open(page);
  const patch = await hold(page, s, 'PATCH', '**/api/portal/alerts/settings');
  await field(page, 'server').fill('smtp.example.org');
  await field(page, 'address').fill('zaentrum@example.org');
  await field(page, 'user').fill('mailer');
  await field(page, 'password').fill('Kept-Out-Of-Sight-9');
  await page.getByRole('switch', { name: 'mail alerts' }).or(page.getByRole('checkbox', { name: 'mail alerts' })).press('Space');
  await button(page, 'save').click();
  await patch.asked;
  await field(page, 'name').fill('home');
  patch.release();

  await expect(banner(page, 'The cluster did not answer as expected.')).toBeVisible();
  await expect(banner(page, NOT_SET_UP)).toHaveCount(0);
  await expect(state(page)).toHaveText('Applying the settings…');
  await expect(field(page, 'name')).toHaveValue('home');
  await expect(field(page, 'password')).toHaveValue('');

  s.doc = { ...s.doc, ready: true };
  await page.clock.fastForward(4000);
  await expect(state(page)).toHaveText('Mail is ready.');
  refuse = false;
  await button(page, 'save').click();
  await expect.poll(() => sent.map((w) => w.method)).toEqual(['PUT', 'PATCH', 'PUT', 'PATCH']);
  expect(sent[2].body).not.toHaveProperty('password');
  expect(sent[3].body).toEqual({ mail: false });
});

test('R.C3 another server, port or user, or a weaker encryption: the password is needed, not kept', async ({ page }) => {
  const s = await server(page);
  s.doc = { ...s.doc, ...SET_UP, encryption: 'tls', port: 465 };
  const sent = writes(page);
  await open(page);
  const needed = page.getByText(NEEDED, { exact: true });
  const kept = page.getByText(KEPT, { exact: true });
  await expect(kept).toBeVisible();
  for (const [name, other, own] of [
    ['server', 'mail.example.org', 'SMTP.Example.org.'],
    ['port', '2525', '465'],
    ['user', 'other', 'mailer'],
  ]) {
    await field(page, name).fill(other);
    await expect(needed, name).toBeVisible();
    await expect(kept, name).toHaveCount(0);
    await field(page, name).fill(own);
    await expect(kept, name).toBeVisible();
  }
  await field(page, 'port').fill('2525');
  await field(page, 'encryption').selectOption('starttls');
  await field(page, 'port').fill('465');
  await expect(needed).toBeVisible();
  // Without a user nobody signs in: no password is needed.
  await field(page, 'user').fill('');
  await expect(needed).toHaveCount(0);
  await field(page, 'user').fill('mailer');

  await button(page, 'save').click();
  await expect(field(page, 'password')).toHaveAttribute('aria-invalid', 'true');
  await expect(field(page, 'password')).toBeFocused();
  await expect(needed).toHaveCount(1);
  expect(sent).toEqual([]);
  await field(page, 'password').fill('typed');
  await button(page, 'save').click();
  await expect.poll(() => sent.length).toBe(1);
  expect(sent[0].body!.password).toBe('typed');
});

test('R.C3 back from another page of the portal with a new server, the password is needed', async ({ page }) => {
  const sent = writes(page);
  await open(page, 'ready');
  await field(page, 'server').fill('mail.example.org');
  await field(page, 'password').fill('typed');
  await goHome(page);
  await comeBack(page);
  await expect(field(page, 'server')).toHaveValue('mail.example.org');
  await expect(field(page, 'password')).toHaveValue('');
  await expect(page.getByText(NEEDED, { exact: true })).toBeVisible();
  await expect(page.getByText(KEPT, { exact: true })).toHaveCount(0);
  await button(page, 'save').click();
  await expect(field(page, 'password')).toHaveAttribute('aria-invalid', 'true');
  expect(sent).toEqual([]);
});

test('R.C3 while the settings apply, asking again leaves a typed space and a typed Enter', async ({ page }) => {
  await page.clock.install();
  await open(page, 'applying');
  await expect(state(page)).toHaveText('Applying the settings…');
  // Two answers: the first is surely taken by the time the second arrives.
  const askedTwice = async () => {
    for (let i = 0; i < 2; i++) {
      const answered = page.waitForResponse('**/api/portal/mail');
      await page.clock.fastForward(3500);
      await answered;
    }
  };
  await field(page, 'name').press('ControlOrMeta+a');
  await field(page, 'name').press('ArrowRight');
  await field(page, 'name').press('Space');
  await field(page, 'further addresses').press('ControlOrMeta+a');
  await field(page, 'further addresses').press('ArrowRight');
  await field(page, 'further addresses').press('Enter');
  await askedTwice();
  await expect(field(page, 'name')).toHaveValue('zaentrum ');
  await expect(field(page, 'further addresses')).toHaveValue('ops@example.org\n');
});

test('R.C3 an answer that was asked before a save doesn’t undo it', async ({ page }) => {
  await stoppedClock(page);
  const s = await server(page);
  s.doc = { ...s.doc, ...SET_UP, ready: false };
  await open(page);
  await expect(state(page)).toHaveText('Applying the settings…');
  const older = await hold(page, s, 'GET');
  await page.clock.fastForward(3500);
  await older.asked;
  await field(page, 'name').fill('home');
  await button(page, 'save').click();
  await expect(page.getByText('Saved.', { exact: true })).toBeVisible();
  await expect(button(page, 'remove mail settings')).toBeEnabled();
  await taken(page, older.release);
  await expect(field(page, 'name')).toHaveValue('home');
  await expect(page.getByText('unsaved changes', { exact: true })).toHaveCount(0);
});

test('R.C3 an answer that was asked before a removal doesn’t bring the settings back', async ({ page }) => {
  await stoppedClock(page);
  const s = await server(page);
  s.doc = { ...s.doc, ...SET_UP, ready: false };
  await page.route('**/api/portal/mail', (route) => {
    if (route.request().method() !== 'DELETE') return route.fallback();
    s.doc = { ...s.doc, host: '', from: '', user: '', passwordSet: false, setUp: false };
    return route.fulfill({ json: { generation: 3 } });
  });
  await open(page);
  await expect(state(page)).toHaveText('Applying the settings…');
  const older = await hold(page, s, 'GET');
  await page.clock.fastForward(3500);
  await older.asked;
  await button(page, 'remove mail settings').click();
  await page.getByRole('dialog').getByRole('button', { name: 'remove', exact: true }).click();
  await expect(banner(page, NOT_SET_UP)).toBeVisible();
  await taken(page, older.release);
  await expect(banner(page, NOT_SET_UP)).toBeVisible();
  await expect(field(page, 'server')).toHaveValue('');
});

test('R.C3 a reload from another page of the portal asks first while something is not saved', async ({ page }) => {
  await open(page, 'ready');
  await field(page, 'name').fill('home');
  await goHome(page);
  let asked = '';
  page.on('dialog', (d) => {
    asked = d.type();
    void d.accept();
  });
  await page.reload();
  expect(asked).toBe('beforeunload');

  // Taken back, nothing is left to ask about.
  await field(page, 'name').fill('home');
  await field(page, 'name').fill('zaentrum');
  await goHome(page);
  asked = '';
  await page.reload();
  await expect(field(page, 'name')).toHaveValue('zaentrum');
  expect(asked).toBe('');
});

test('R.C3 the test mail’s dialog is filled with the admin’s own address every time', async ({ page }) => {
  await open(page, 'ready');
  await button(page, 'send test mail').click();
  const to = page.getByRole('dialog').getByLabel('to', { exact: true });
  await to.fill('other@example.org');
  await page.getByRole('dialog').getByRole('button', { name: 'send', exact: true }).click();
  await expect(page.getByText('A test mail was sent to other@example.org.', { exact: true })).toBeVisible();
  await button(page, 'send test mail').click();
  await expect(to).toHaveValue('anna.urban@example.org');
});

// Another user signs in without the page loading anew.
const signInAs = (page: Page, sub: string) =>
  page.evaluate((who) => (window as unknown as { harnessSignInAs: (sub: string) => void }).harnessSignInAs(who), sub);

test('R.C3 another user signs in without a reload: what was typed is gone', async ({ page }) => {
  await page.goto('/?view=app&at=%2Fmail&mail=ready');
  await field(page, 'name').fill('home');
  await field(page, 'password').fill('typed');
  await signInAs(page, 'another-admin');
  await expect(field(page, 'name')).toHaveValue('zaentrum');
  await expect(field(page, 'password')).toHaveValue('');

  // And what was kept while the admin was on another page.
  await field(page, 'name').fill('home');
  await goHome(page);
  await signInAs(page, 'a-third-admin');
  let asked = '';
  page.on('dialog', (d) => {
    asked = d.type();
    void d.accept();
  });
  await comeBack(page);
  await expect(field(page, 'name')).toHaveValue('zaentrum');
  await goHome(page);
  await page.reload();
  expect(asked).toBe('');
});

test('R.C3 the first user’s save that ends on the next user’s page is read there, not taken as typed', async ({ page }) => {
  const s = await server(page);
  s.doc = { ...s.doc, ...SET_UP };
  await page.goto('/?view=app&at=%2Fmail');
  const put = await hold(page, null, 'PUT');
  await field(page, 'name').fill('home');
  await button(page, 'save').click();
  await put.asked;
  await signInAs(page, 'another-admin');
  await expect(field(page, 'name')).toHaveValue('zaentrum');
  await taken(page, put.release);
  await expect(field(page, 'name')).toHaveValue('home');
  await expect(page.getByText('unsaved changes', { exact: true })).toHaveCount(0);
  await expect(button(page, 'save')).toBeDisabled();
});

// Whether the browser asks before the page is loaded anew.
async function reloadAsks(page: Page) {
  let asked = false;
  page.once('dialog', (d) => {
    asked = d.type() === 'beforeunload';
    void d.accept();
  });
  await page.reload();
  return asked;
}

const unsaved = (page: Page) => page.getByText('unsaved changes', { exact: true });

test('R.C3 a save that ends on another page of the portal leaves nothing to ask about', async ({ page }) => {
  const s = await server(page);
  s.doc = { ...s.doc, ...SET_UP };
  await open(page);
  const put = await hold(page, null, 'PUT');
  await field(page, 'name').fill('home');
  await button(page, 'save').click();
  await put.asked;
  await goHome(page);
  await taken(page, put.release);
  expect(await reloadAsks(page)).toBe(false);
});

test('R.C3 back on the page while its save is on the way: saved once it ends, and read again', async ({ page }) => {
  const s = await server(page);
  s.doc = { ...s.doc, ...SET_UP };
  await open(page);
  const put = await hold(page, null, 'PUT');
  await field(page, 'name').fill('home');
  await button(page, 'save').click();
  await put.asked;
  await goHome(page);
  await comeBack(page);
  await expect(field(page, 'name')).toHaveValue('home');
  await expect(unsaved(page)).toBeVisible();
  put.release();
  await expect(unsaved(page)).toHaveCount(0);
  await expect(field(page, 'name')).toHaveValue('home');
  await expect(button(page, 'save')).toBeDisabled();
  // Read again: the platform applies the settings.
  await expect(state(page)).toHaveText('Applying the settings…');
  expect(await reloadAsks(page)).toBe(false);
});

test('R.C3 mail alerts switched elsewhere leaves what was typed', async ({ page }) => {
  const s = await server(page);
  s.doc = { ...s.doc, ...SET_UP };
  await open(page);
  await field(page, 'name').fill('home');
  await field(page, 'further addresses').fill('ops@example.org');
  await goHome(page);
  s.doc = { ...s.doc, alertMail: false };
  await comeBack(page);
  await expect(field(page, 'name')).toHaveValue('home');
  await expect(field(page, 'further addresses')).toHaveValue('ops@example.org');
  await expect(page.getByRole('switch', { name: 'mail alerts' }).or(page.getByRole('checkbox', { name: 'mail alerts' }))).not.toBeChecked();
});

test('R.C3 after a save the focus is on the line under the form, after a removal on the heading', async ({ page }) => {
  const s = await server(page);
  s.doc = { ...s.doc, ...SET_UP };
  await page.route('**/api/portal/mail', (route) => {
    if (route.request().method() !== 'DELETE') return route.fallback();
    s.doc = { ...s.doc, host: '', from: '', user: '', passwordSet: false, setUp: false };
    return route.fulfill({ json: { generation: 3 } });
  });
  await open(page);
  await field(page, 'name').fill('home');
  await button(page, 'save').focus();
  await page.keyboard.press('Enter');
  await expect(state(page)).toHaveText('Applying the settings…');
  await expect(state(page)).toBeFocused();

  await button(page, 'remove mail settings').focus();
  await page.keyboard.press('Enter');
  await page.getByRole('dialog').getByRole('button', { name: 'remove', exact: true }).click();
  await expect(banner(page, NOT_SET_UP)).toBeVisible();
  await expect(h1(page)).toBeFocused();
});

test('R.C3 a refused save gives the focus back to save', async ({ page }) => {
  await server(page);
  await page.route('**/api/portal/mail', (route) =>
    route.request().method() === 'PUT'
      ? route.fulfill({ status: 502, json: { error: 'cluster_unexpected_answer', message: 'The cluster did not answer as expected.' } })
      : route.fallback(),
  );
  await open(page);
  await field(page, 'server').fill('smtp.example.org');
  await field(page, 'address').fill('zaentrum@example.org');
  await button(page, 'save').focus();
  await page.keyboard.press('Enter');
  await expect(banner(page, 'The cluster did not answer as expected.')).toBeVisible();
  await expect(button(page, 'save')).toBeFocused();
});

test('R.C3 a server or a port that is wrong is not also a new server', async ({ page }) => {
  const s = await server(page);
  s.doc = { ...s.doc, ...SET_UP };
  await open(page);
  const needed = page.getByText(NEEDED, { exact: true });
  for (const [name, wrong] of [
    ['port', '58x'],
    ['server', 'smtp example org'],
  ]) {
    const own = await field(page, name).inputValue();
    await field(page, name).fill(wrong);
    await expect(needed, name).toHaveCount(0);
    await button(page, 'save').click();
    await expect(field(page, name)).toHaveAttribute('aria-invalid', 'true');
    await expect(needed, name).toHaveCount(0);
    await field(page, name).fill(own);
  }
});

test('R.C3 the line under the form is there before it says anything', async ({ page }) => {
  await open(page);
  await expect(field(page, 'server')).toBeVisible();
  await expect(state(page)).toHaveText('');
  // A line that isn't drawn isn't heard when its first words come.
  expect(await state(page).evaluate((line) => getComputedStyle(line).display)).not.toBe('none');
});

test('R.C3 an older answer that comes late doesn’t replace a newer one', async ({ page }) => {
  await stoppedClock(page);
  const s = await server(page);
  s.doc = { ...s.doc, ...SET_UP, ready: false };
  await open(page);
  await expect(state(page)).toHaveText('Applying the settings…');
  const older = await hold(page, s, 'GET');
  await page.clock.fastForward(3500);
  await older.asked;
  s.doc = { ...s.doc, fromName: 'home' };
  await page.clock.fastForward(3500);
  await expect(field(page, 'name')).toHaveValue('home');
  await taken(page, older.release);
  await expect(field(page, 'name')).toHaveValue('home');
});

test.describe('R.C3 on a phone', () => {
  test.use({ viewport: { width: 360, height: 780 }, hasTouch: true });

  test('R.C3 a long unbroken address in a refusal wraps', async ({ page }) => {
    const address = `${'a'.repeat(64)}@${'b'.repeat(60)}.example.org`;
    await page.route('**/api/portal/mail/test', (route) =>
      route.fulfill({ status: 502, json: { error: 'mail_address_refused', message: `The mail server refused the address ${address}.` } }),
    );
    await open(page, 'ready');
    await button(page, 'send test mail').click();
    await page.getByRole('dialog').getByRole('button', { name: 'send', exact: true }).click();
    const refused = banner(page, address);
    await expect(refused).toBeVisible();
    expect(await refused.evaluate((b) => Math.max(b.scrollWidth - b.clientWidth, b.getBoundingClientRect().right - document.documentElement.clientWidth))).toBeLessThanOrEqual(0);
    expect(await page.getByRole('main').evaluate((m) => m.scrollWidth - m.clientWidth)).toBeLessThanOrEqual(0);
  });

  test('R.C3 nothing scrolls sideways, and a long address wraps in the table', async ({ page }) => {
    await page.route('**/api/portal/mail', (route) =>
      route.fulfill({
        json: {
          ...EMPTY, host: 'smtp.example.org', from: 'zaentrum@example.org', setUp: true, ready: true,
          recipients: { admins: [{ name: 'Alexandra Maximiliane Example', address: `${'a-very-long-address.'.repeat(4)}end@mail.example.org` }], further: [] },
        },
      }),
    );
    await open(page);
    await expect(rows(page)).toHaveCount(1);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)).toBe(0);
    expect(await page.locator('.mail__table table').evaluate((t) => t.scrollWidth - t.parentElement!.clientWidth)).toBeLessThanOrEqual(0);
    await expect(button(page, 'send test mail')).toBeVisible();
  });
});
