// P.C14: the security tab of a person's page (chapter "People and what they
// may do", sections An admin clears a code and Sign-in and security): the
// account lock, the second factor and the password, each with its question,
// and what it says where one of the two that keep them does not answer.
// Against the harness's mock, one of its own for each test.
import { expect, test, type Page } from './test';

const at = (id: string, more = '') => `/?view=shell&at=%2Fpeople%2F${id}%3Ftab%3Dsecurity${more}`;
const MIA = 'p-4';

const dialog = (page: Page) => page.getByRole('dialog');
const section = (page: Page, name: string) => page.getByRole('region', { name, exact: true });
const press = (page: Page, name: string) => page.getByRole('tabpanel').getByRole('button', { name, exact: true });
const toast = (page: Page, text: string) => page.getByRole('region', { name: 'notifications' }).getByText(text, { exact: true });

const CODE = 'A code is set, since 3 Nov 2026.';
const NO_CODE = 'No code is set.';
const APP = 'On: an authenticator app.';

// Every DELETE the page sends, by its path under the people.
function deletions(page: Page) {
  const sent: string[] = [];
  page.on('request', (r) => r.method() === 'DELETE' && sent.push(new URL(r.url()).pathname.replace('/api/portal/people/', '')));
  return sent;
}

test('P.C14 the security tab says whether a code and a second factor are set, and offers only what can be cleared', async ({ page }) => {
  await page.goto(at(MIA));
  await expect(page.getByRole('tabpanel').getByRole('heading', { level: 2 })).toHaveText(['account lock', 'second factor', 'password']);
  await expect(section(page, 'account lock')).toContainText(CODE);
  await expect(section(page, 'second factor')).toContainText(APP);
  await expect(press(page, 'clear code')).toBeEnabled();
  await expect(press(page, 'remove second factor')).toBeEnabled();

  // A passkey, kept as two kinds, is named once.
  await page.goto(at('p-5'));
  await expect(section(page, 'account lock')).toContainText(NO_CODE);
  await expect(section(page, 'second factor')).toContainText('On: a passkey.');
  await expect(press(page, 'clear code')).toHaveCount(0);

  await page.goto(at('p-6'));
  await expect(section(page, 'second factor')).toContainText('Off.');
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
  await expect(section(page, 'account lock')).toContainText(CODE);

  await press(page, 'clear code').click();
  await dialog(page).getByRole('button', { name: 'clear code' }).click();
  await expect(toast(page, 'Code cleared')).toBeVisible();
  await expect(dialog(page)).toHaveCount(0);
  await expect(section(page, 'account lock')).toContainText(NO_CODE);
  await expect(section(page, 'second factor')).toContainText(APP);
  expect(sent).toEqual([`${MIA}/lock`]);
  await page.reload();
  await expect(section(page, 'account lock')).toContainText(NO_CODE);
});

test('P.C14 remove second factor asks first, then removes it and nothing else', async ({ page }) => {
  const sent = deletions(page);
  await page.goto(at(MIA));
  await press(page, 'remove second factor').click();
  await expect(dialog(page).getByRole('heading')).toHaveText('remove second factor');
  await expect(dialog(page).getByRole('listitem')).toHaveText(['Mia signs in with the password alone until Mia adds a second factor again.']);
  expect(sent).toEqual([]);
  await dialog(page).getByRole('button', { name: 'remove second factor' }).click();
  await expect(toast(page, 'Second factor removed')).toBeVisible();
  await expect(section(page, 'second factor')).toContainText('Off.');
  await expect(section(page, 'account lock')).toContainText(CODE);
  expect(sent).toEqual([`${MIA}/second-factor`]);
});

test('P.C14 a clearing that was refused is said in its question, and nothing reads as done', async ({ page }) => {
  await page.goto(at(MIA, '&security=stays'));
  await press(page, 'remove second factor').click();
  await dialog(page).getByRole('button', { name: 'remove second factor' }).click();
  await expect(dialog(page).getByRole('alert')).toHaveText("The identity provider did not remove Mia's second factor. Try again.");
  await dialog(page).getByRole('button', { name: 'cancel' }).click();
  await expect(section(page, 'second factor')).toContainText(APP);
  await expect(toast(page, 'Second factor removed')).toHaveCount(0);

  // chino-api went away once the tab was read: the tab then says that it could
  // not ask, not that there is no code.
  await page.goto(at(MIA));
  await expect(press(page, 'clear code')).toBeVisible();
  await page.evaluate(() => (document.cookie = 'mock-security=nolock; path=/; SameSite=Lax'));
  await press(page, 'clear code').click();
  await dialog(page).getByRole('button', { name: 'clear code' }).click();
  await expect(dialog(page).getByRole('alert')).toHaveText("chino-api did not clear Mia's code. Try again.");
  await dialog(page).getByRole('button', { name: 'cancel' }).click();
  await expect(section(page, 'account lock')).toContainText("Couldn't ask whether a code is set.");
  await expect(page.getByText(NO_CODE)).toHaveCount(0);
  await expect(toast(page, 'Code cleared')).toHaveCount(0);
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
  await expect(section(page, 'second factor')).toContainText('On: an authenticator app, a passkey.');
  await press(page, 'remove second factor').click();
  await dialog(page).getByRole('button', { name: 'remove second factor' }).click();
  await expect(dialog(page).getByRole('alert')).toBeVisible();
  await dialog(page).getByRole('button', { name: 'cancel' }).click();
  await expect(section(page, 'second factor')).toContainText('On: a passkey.');
});

test('P.C14 chino-api did not say: the lock says so with try again, and the rest of the tab shows', async ({ page }) => {
  await page.goto(at(MIA, '&security=nolock'));
  await expect(section(page, 'account lock')).toContainText("Couldn't ask whether a code is set.");
  await expect(press(page, 'clear code')).toHaveCount(0);
  await expect(section(page, 'second factor')).toContainText(APP);
  await expect(section(page, 'password')).toBeVisible();

  // Still away: said again, and the button has the focus back.
  await press(page, 'try again').click();
  await expect(press(page, 'try again')).toBeEnabled();
  await expect(press(page, 'try again')).toBeFocused();

  await page.evaluate(() => (document.cookie = 'mock-security=; path=/; SameSite=Lax'));
  await press(page, 'try again').click();
  await expect(section(page, 'account lock')).toContainText(CODE);
  await expect(page.getByRole('heading', { name: 'account lock' })).toBeFocused();
});

test('P.C14 a person who can’t be read: why, with try again, and the password still shows', async ({ page }) => {
  await page.goto(at(MIA, '&security=down'));
  await expect(page.getByRole('tabpanel')).toContainText('The server ran into a problem.');
  await expect(page.getByText(/No code is set|Off\./)).toHaveCount(0);
  await expect(section(page, 'password').getByRole('button', { name: 'new invite link' })).toBeEnabled();
  await page.evaluate(() => (document.cookie = 'mock-security=; path=/; SameSite=Lax'));
  await press(page, 'try again').click();
  await expect(section(page, 'account lock')).toContainText(CODE);
});

test('P.C14 a second factor is not removed of the admin’s own account, nor of one that administers the identity provider; a code is cleared of either', async ({ page }) => {
  const OWN = 'You cannot remove your own second factor here: another admin can, or you change it under sign-in and security.';
  await page.goto(at('user-harness'));
  await expect(section(page, 'second factor')).toContainText(APP);
  await expect(press(page, 'remove second factor')).toBeDisabled();
  await expect(press(page, 'remove second factor')).toHaveAccessibleDescription(OWN);
  await expect(section(page, 'second factor')).toContainText(OWN);

  await page.goto(at('user-owner'));
  await expect(press(page, 'remove second factor')).toBeDisabled();
  await expect(press(page, 'remove second factor')).toHaveAccessibleDescription(/This account administers the identity provider itself\./);
  await press(page, 'clear code').click();
  await dialog(page).getByRole('button', { name: 'clear code' }).click();
  await expect(section(page, 'account lock')).toContainText(NO_CODE);
});

test('P.C14 an account that went meanwhile: the page says so', async ({ page, request, mock }) => {
  await page.goto(at('p-6').replace('%3Ftab%3Dsecurity', ''));
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Opa Hans');
  expect((await request.delete(`${mock}/api/portal/people/p-6`)).ok()).toBe(true);
  await page.getByRole('tab', { name: 'security', exact: true }).click();
  await expect(page.getByText("this person isn't here anymore")).toBeVisible();
});
