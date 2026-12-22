// R.C4: a person's address on the people page (chapter "Running the platform",
// section People and addresses): the field email of add person and of the
// account tab. Against the harness's mock, one of its own for each test.
import { expect, test, type APIRequestContext, type Page } from './test';

const console_ = '/?view=shell&at=%2Fpeople';
const at = (id: string, more = '') => `/?view=shell&at=%2Fpeople%2F${id}${more}`;

const h1 = (page: Page) => page.getByRole('heading', { level: 1 });
const dialog = (page: Page) => page.getByRole('dialog');
const button = (page: Page, name: string) => page.getByRole('button', { name, exact: true });
const toast = (page: Page, text: string) => page.getByRole('region', { name: 'notifications' }).getByText(text, { exact: true });
const tab = (page: Page, name: string) => page.getByRole('tab', { name, exact: true });
const field = (page: Page, label: string) => page.getByRole('tabpanel').getByLabel(label, { exact: true });

const HINT = 'For their invite, and for a forgotten password. Optional.';
const TAKEN = 'Another account already has this address.';
const NOT_ONE = 'This is not an e-mail address.';

async function add(request: APIRequestContext, mock: string, username: string, displayName: string, rest: { email?: string; role?: string; maxRating?: number } = {}) {
  const made = await request.post(`${mock}/api/portal/people`, { data: { username, displayName, ...rest } });
  expect(made.status()).toBe(201);
  return (await made.json()).person.id as string;
}

// What the page sends to portal-api, to read what a save or an add carries.
function sent(page: Page, method: 'POST' | 'PATCH') {
  const bodies: Record<string, unknown>[] = [];
  page.on('request', (r) => {
    if (r.method() === method && r.url().includes('/api/portal/people')) bodies.push(r.postDataJSON() ?? {});
  });
  return bodies;
}

test('R.C4 add person has the field email: a taken address and one that is none are said at the field, and nobody is added', async ({ page }) => {
  const posts = sent(page, 'POST');
  await page.goto(console_);
  await button(page, 'add person').click();
  const form = dialog(page);
  const email = form.getByLabel('email', { exact: true });
  await expect(form.getByText(HINT, { exact: true })).toBeVisible();
  await form.getByLabel('Name', { exact: true }).fill('Nora');
  await form.getByLabel('Username', { exact: true }).fill('nora');

  await email.fill('nora');
  await form.getByRole('button', { name: 'add person' }).click();
  await expect(form.getByText(NOT_ONE, { exact: true })).toBeVisible();
  await expect(email).toHaveAttribute('aria-invalid', 'true');
  await expect(email).toBeFocused();
  expect(posts).toEqual([]);

  // Another account's: portal-api's refusal, at the field and not over the form.
  await email.fill('mia@example.org');
  await form.getByRole('button', { name: 'add person' }).click();
  await expect(form.getByText(TAKEN, { exact: true })).toBeVisible();
  await expect(email).toHaveAttribute('aria-invalid', 'true');
  await expect(email).toBeFocused();
  await expect(form.getByRole('alert').filter({ hasText: TAKEN })).toHaveCount(0);
  await expect(form.getByLabel('Name', { exact: true })).toHaveValue('Nora');

  // Another address: the refusal goes with the one it was of.
  await email.fill('nora@example.org');
  await expect(form.getByText(TAKEN, { exact: true })).toHaveCount(0);
  await form.getByRole('button', { name: 'add person' }).click();
  await expect(toast(page, 'Nora added')).toBeVisible();
  expect(posts.at(-1)).toMatchObject({ username: 'nora', email: 'nora@example.org' });
  await dialog(page).getByRole('button', { name: 'done' }).click();
  await expect(field(page, 'email')).toHaveValue('nora@example.org');
});

test('R.C4 the account tab keeps the address: it is sent only where it was changed, and an empty one removes it', async ({ page, request, mock }) => {
  const id = await add(request, mock, 'ada', 'Ada', { email: 'ada@example.org' });
  const patches = sent(page, 'PATCH');
  await page.goto(at(id));
  const email = field(page, 'email');
  const save = button(page, 'save changes');
  await expect(email).toHaveValue('ada@example.org');

  // A change of the role names no address, and one of the address no role.
  await field(page, 'Role').selectOption('admin');
  await save.click();
  await expect(toast(page, 'Changes saved')).toBeVisible();
  expect(patches.at(-1)).toEqual({ role: 'admin', ifRole: 'user' });
  await email.fill('king@example.org');
  await expect(page.getByRole('tabpanel').getByText('unsaved changes', { exact: true })).toBeVisible();
  await save.click();
  await expect.poll(() => patches.at(-1)).toEqual({ email: 'king@example.org' });

  // Another account's: said at the field, the form kept as typed.
  await email.fill('mia@example.org');
  await save.click();
  await expect(page.getByRole('tabpanel').getByText(TAKEN, { exact: true })).toBeVisible();
  await expect(email).toBeFocused();
  await expect(email).toHaveAttribute('aria-invalid', 'true');
  await expect(email).toHaveValue('mia@example.org');
  await expect(page.getByRole('tabpanel').getByRole('alert').filter({ hasText: TAKEN })).toHaveCount(0);
  // It is still said after a look at another tab.
  await tab(page, 'rights').click();
  await tab(page, 'account').click();
  await expect(page.getByRole('tabpanel').getByText(TAKEN, { exact: true })).toBeVisible();

  // What is no address is not sent.
  const before = patches.length;
  await email.fill('king');
  await save.click();
  await expect(page.getByRole('tabpanel').getByText(NOT_ONE, { exact: true })).toBeVisible();
  await expect(email).toBeFocused();
  expect(patches.length).toBe(before);

  await email.fill('');
  await save.click();
  await expect.poll(() => patches.at(-1)).toEqual({ email: '' });
  await expect(page.getByRole('tabpanel').getByText('unsaved changes', { exact: true })).toHaveCount(0);
  await page.reload();
  await expect(field(page, 'email')).toHaveValue('');
  await expect(h1(page)).toHaveText('Ada');
});
