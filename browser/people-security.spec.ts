// P.C14: the security tab of a person's page (chapter "People and what they
// may do", sections An admin clears a code and Sign-in and security): the
// account lock, the second factor and the password, each with its value and
// its question, and what it says where one of the two that keep them does not
// answer. Against the harness's mock, one of its own for each test.
import { expect, test, type Page } from './test';

const at = (id: string, more = '') => `/?view=shell&at=%2Fpeople%2F${id}%3Ftab%3Dsecurity${more}`;
const MIA = 'p-4';

const dialog = (page: Page) => page.getByRole('dialog');
const section = (page: Page, name: string) => page.getByRole('region', { name, exact: true });
const press = (page: Page, name: string) => page.getByRole('tabpanel').getByRole('button', { name, exact: true });
const toast = (page: Page, text: string) => page.getByRole('region', { name: 'notifications' }).getByText(text, { exact: true });

// says: a section's facts, each as its name and its value, and no other.
async function says(page: Page, name: string, ...facts: [string, string][]) {
  await expect(section(page, name).getByRole('term')).toHaveText(facts.map(([term]) => term));
  await expect(section(page, name).getByRole('definition')).toHaveText(facts.map(([, value]) => value));
}
const LOCK = 'account lock';
const FACTOR = 'second factor';
const CODE: [string, string][] = [['status', 'set'], ['since', '3 Nov 2026']];
const NO_CODE: [string, string] = ['status', 'not set'];
const UNKNOWN: [string, string] = ['status', 'unknown'];
const APP: [string, string] = ['status', 'authenticator app'];
const OFF: [string, string] = ['status', 'off'];

const CODE_CLEARED = "Mia's code cleared";
const FACTOR_REMOVED = "Mia's second factor removed";

// Every DELETE the page sends, by its path under the people.
function deletions(page: Page) {
  const sent: string[] = [];
  page.on('request', (r) => r.method() === 'DELETE' && sent.push(new URL(r.url()).pathname.replace('/api/portal/people/', '')));
  return sent;
}

const answers = (page: Page, mode: string) => page.evaluate((m) => (document.cookie = `mock-security=${m}; path=/; SameSite=Lax`), mode);

test('P.C14 the security tab says whether a code, a second factor and a password are set, and offers only what can be cleared', async ({ page }) => {
  await page.goto(at(MIA));
  await expect(page.getByRole('tabpanel').getByRole('heading', { level: 2 })).toHaveText([LOCK, FACTOR, 'password']);
  await says(page, LOCK, ...CODE);
  await says(page, FACTOR, APP);
  await says(page, 'password', ['status', 'set']);
  await expect(press(page, 'clear code')).toBeEnabled();
  await expect(press(page, 'remove second factor')).toBeEnabled();

  // A passkey, kept as two kinds, is named once.
  await page.goto(at('p-5'));
  await says(page, LOCK, NO_CODE);
  await says(page, FACTOR, ['status', 'passkey']);
  await expect(press(page, 'clear code')).toHaveCount(0);

  await page.goto(at('p-6'));
  await says(page, FACTOR, OFF);
  await says(page, 'password', ['status', 'not set']);
  await expect(press(page, 'remove second factor')).toHaveCount(0);
});

test('P.C14 clear code asks first, then clears the code and nothing else', async ({ page }) => {
  const sent = deletions(page);
  await page.goto(at(MIA));
  await press(page, 'clear code').click();
  await expect(dialog(page).getByRole('heading')).toHaveText('clear code');
  await expect(dialog(page).getByRole('listitem')).toHaveText(["Mia's account opens without a code on a shared device until Mia sets a new one."]);
  await dialog(page).getByRole('button', { name: 'cancel' }).click();
  await expect(dialog(page)).toHaveCount(0);
  expect(sent).toEqual([]);
  await says(page, LOCK, ...CODE);

  await press(page, 'clear code').click();
  await dialog(page).getByRole('button', { name: 'clear code' }).click();
  await expect(toast(page, CODE_CLEARED)).toBeVisible();
  await expect(dialog(page)).toHaveCount(0);
  await says(page, LOCK, NO_CODE);
  await says(page, FACTOR, APP);
  expect(sent).toEqual([`${MIA}/lock`]);
  await page.reload();
  await says(page, LOCK, NO_CODE);
});

test('P.C14 remove second factor asks first, then removes it and nothing else', async ({ page }) => {
  const sent = deletions(page);
  await page.goto(at(MIA));
  await press(page, 'remove second factor').click();
  await expect(dialog(page).getByRole('heading')).toHaveText('remove second factor');
  await expect(dialog(page).getByRole('listitem')).toHaveText(['Mia signs in with the password alone until Mia adds a second factor again.']);
  expect(sent).toEqual([]);
  await dialog(page).getByRole('button', { name: 'remove second factor' }).click();
  await expect(toast(page, FACTOR_REMOVED)).toBeVisible();
  await says(page, FACTOR, OFF);
  await says(page, LOCK, ...CODE);
  expect(sent).toEqual([`${MIA}/second-factor`]);
});

// An older portal-api answers the two with 204 and no body.
test('P.C14 a clearing answered without a body is done, and said to be', async ({ page }) => {
  await page.route(`**/api/portal/people/${MIA}/*`, (route) => route.fulfill({ status: 204 }));
  await page.goto(at(MIA));
  for (const [action, said] of [
    ['clear code', CODE_CLEARED],
    ['remove second factor', FACTOR_REMOVED],
  ]) {
    await press(page, action).click();
    await dialog(page).getByRole('button', { name: action }).click();
    await expect(toast(page, said)).toBeVisible();
    await expect(dialog(page)).toHaveCount(0);
  }
  await says(page, LOCK, NO_CODE);
  await says(page, FACTOR, OFF);
});

test('P.C14 what someone else cleared meanwhile is not said to be cleared here', async ({ page, request, mock }) => {
  await page.goto(at(MIA));
  await expect(press(page, 'clear code')).toBeVisible();
  for (const part of ['lock', 'second-factor']) expect((await request.delete(`${mock}/api/portal/people/${MIA}/${part}`)).ok()).toBe(true);
  for (const action of ['clear code', 'remove second factor']) {
    await press(page, action).click();
    await dialog(page).getByRole('button', { name: action }).click();
    await expect(dialog(page)).toHaveCount(0);
  }
  await says(page, LOCK, NO_CODE);
  await says(page, FACTOR, OFF);
  await expect(page.getByText(/cleared|removed/)).toHaveCount(0);
});

test('P.C14 a clearing that was refused is said in its question, and nothing reads as done', async ({ page }) => {
  await page.goto(at(MIA, '&security=stays'));
  await press(page, 'remove second factor').click();
  await dialog(page).getByRole('button', { name: 'remove second factor' }).click();
  await expect(dialog(page).getByRole('alert')).toHaveText("The identity provider did not remove Mia's second factor. Try again.");
  await dialog(page).getByRole('button', { name: 'cancel' }).click();
  await says(page, FACTOR, APP);
  await expect(toast(page, FACTOR_REMOVED)).toHaveCount(0);

  // chino-api went away once the tab was read: whether there is a code is then
  // unknown, not that there is none.
  await page.goto(at(MIA));
  await expect(press(page, 'clear code')).toBeVisible();
  await answers(page, 'nolock');
  await press(page, 'clear code').click();
  await dialog(page).getByRole('button', { name: 'clear code' }).click();
  await expect(dialog(page).getByRole('alert')).toHaveText("chino-api did not clear Mia's code. Try again.");
  await dialog(page).getByRole('button', { name: 'cancel' }).click();
  await says(page, LOCK, UNKNOWN);
  await expect(toast(page, CODE_CLEARED)).toHaveCount(0);
});

test('P.C14 a removal that was refused for who the person is by now: the page shows who they are', async ({ page }) => {
  let refused = false;
  const REFUSAL = "Mia administers Keycloak itself: change this account in Keycloak's admin console.";
  await page.route(`**/api/portal/people/${MIA}/second-factor`, (route) => {
    refused = true;
    return route.fulfill({ status: 409, contentType: 'text/plain', body: REFUSAL });
  });
  await page.route('**/api/portal/people', async (route) => {
    const response = await route.fetch();
    const doc = await response.json();
    const people = doc.people.map((p: { id: string }) => (refused && p.id === MIA ? { ...p, role: 'admin', managed: 'keycloak' } : p));
    return route.fulfill({ response, json: { ...doc, people } });
  });
  await page.goto(at(MIA));
  await press(page, 'remove second factor').click();
  await dialog(page).getByRole('button', { name: 'remove second factor' }).click();
  await expect(dialog(page).getByRole('alert')).toHaveText(REFUSAL);
  await dialog(page).getByRole('button', { name: 'cancel' }).click();
  await expect(press(page, 'remove second factor')).toBeDisabled();
  await says(page, FACTOR, APP, ['remove second factor', 'administers the identity provider']);
});

test('P.C14 a removal done in part shows what is left', async ({ page }) => {
  // The first of two went, then the identity provider failed.
  let tried = false;
  await page.route(`**/api/portal/people/${MIA}/second-factor`, (route) => {
    tried = true;
    return route.fulfill({ status: 502, contentType: 'text/plain', body: 'Keycloak refused the change (HTTP 500).' });
  });
  await page.route(`**/api/portal/people/${MIA}`, async (route) => {
    const response = await route.fetch();
    const kinds = tried ? ['webauthn'] : ['otp', 'webauthn'];
    const answer = await response.json();
    return route.fulfill({ response, json: { ...answer, security: { ...answer.security, secondFactor: { set: true, kinds } } } });
  });
  await page.goto(at(MIA));
  await says(page, FACTOR, ['status', 'authenticator app, passkey']);
  await press(page, 'remove second factor').click();
  await dialog(page).getByRole('button', { name: 'remove second factor' }).click();
  await expect(dialog(page).getByRole('alert')).toBeVisible();
  await dialog(page).getByRole('button', { name: 'cancel' }).click();
  await says(page, FACTOR, ['status', 'passkey']);
});

test('P.C14 chino-api did not say: the lock is unknown, with try again, and the rest of the tab shows', async ({ page }) => {
  await page.goto(at(MIA, '&security=nolock'));
  await says(page, LOCK, UNKNOWN);
  await expect(press(page, 'clear code')).toHaveCount(0);
  await says(page, FACTOR, APP);
  await says(page, 'password', ['status', 'set']);

  // Still away: said again, and the button has the focus back.
  await press(page, 'try again').click();
  await expect(press(page, 'try again')).toBeEnabled();
  await expect(press(page, 'try again')).toBeFocused();

  await answers(page, '');
  await press(page, 'try again').click();
  await says(page, LOCK, ...CODE);
  await expect(page.getByRole('heading', { name: LOCK })).toBeFocused();
});

test('P.C14 a person who can’t be read: what couldn’t load and why, with try again, and the password unknown', async ({ page }) => {
  await page.goto(at(MIA, '&security=down'));
  await expect(page.getByRole('tabpanel').getByRole('heading', { name: "couldn't load security" })).toBeVisible();
  await expect(page.getByRole('tabpanel')).toContainText('The server ran into a problem.');
  await expect(section(page, LOCK)).toHaveCount(0);
  await expect(section(page, FACTOR)).toHaveCount(0);
  await says(page, 'password', UNKNOWN);
  await expect(section(page, 'password').getByRole('button', { name: 'new invite link' })).toBeEnabled();
  await answers(page, '');
  await press(page, 'try again').click();
  await says(page, LOCK, ...CODE);
});

test('P.C14 a second factor is not removed of the admin’s own account, nor of one that administers the identity provider; a code is cleared of either', async ({ page }) => {
  for (const [id, why] of [
    ['user-harness', 'own account'],
    ['user-owner', 'administers the identity provider'],
  ]) {
    await page.goto(at(id));
    await says(page, FACTOR, APP, ['remove second factor', why]);
    await expect(press(page, 'remove second factor')).toBeDisabled();
    await expect(press(page, 'remove second factor')).toHaveAccessibleDescription(why);
  }
  await press(page, 'clear code').click();
  await dialog(page).getByRole('button', { name: 'clear code' }).click();
  await says(page, LOCK, NO_CODE);
});

test('P.C14 an account that went meanwhile: the page says so', async ({ page, request, mock }) => {
  await page.goto(at('p-6').replace('%3Ftab%3Dsecurity', ''));
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Opa Hans');
  expect((await request.delete(`${mock}/api/portal/people/p-6`)).ok()).toBe(true);
  await page.getByRole('tab', { name: 'security', exact: true }).click();
  await expect(page.getByText("this person isn't here anymore")).toBeVisible();
});
