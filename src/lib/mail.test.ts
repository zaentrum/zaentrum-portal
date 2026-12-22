// node --test: the mail page's reading (R.C3): the form an answer fills, what a
// save sends, the refusals the page finds itself, how a refusal of
// portal-api's is shown, and whom alerts go to.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  accountUrl,
  addressProblem,
  applying,
  bodyOf,
  changed,
  formOf,
  furtherOf,
  keptOver,
  mailChanged,
  nobodyHasAnAddress,
  passwordNeeded,
  problemOf,
  problemsOf,
  recipientsOf,
  removedDoc,
  savedDoc,
  testAddress,
  withEncryption,
  type Form,
  type MailDoc,
} from './mail.ts';

const doc = (over: Partial<MailDoc> = {}): MailDoc => ({
  host: 'smtp.example.org',
  port: 587,
  encryption: 'starttls',
  from: 'zaentrum@example.org',
  fromName: 'zaentrum',
  user: 'mailer',
  alertsTo: ['ops@example.org'],
  passwordSet: true,
  setUp: true,
  ready: true,
  secretMissing: false,
  runByOperator: true,
  identity: 'bundled',
  alertMail: true,
  recipients: { admins: [{ name: 'Anna Urban', address: 'anna@example.org' }, { name: 'Ben Weber', address: '' }], further: ['ops@example.org'] },
  ...over,
});

const off = () =>
  doc({ host: '', from: '', user: '', alertsTo: [], passwordSet: false, setUp: false, ready: false, recipients: { admins: [], further: [] } });

const form = (over: Partial<Form> = {}): Form => ({ ...formOf(doc()), ...over });

test('a form never takes a password from an answer', () => {
  // Whatever an answer held, the field is empty.
  const answer = { ...doc(), password: 'from-the-server' } as MailDoc;
  assert.equal(formOf(answer).password, '');
  assert.ok(!JSON.stringify(formOf(answer)).includes('from-the-server'));
});

test('a form not set up is empty, with port 587 and STARTTLS', () => {
  assert.deepEqual(formOf(off()), { host: '', port: '587', encryption: 'starttls', from: '', fromName: '', user: '', password: '', further: '', alerts: true });
  // A name the admin kept stays, and so does the default once mail is set up.
  assert.equal(formOf({ ...off(), fromName: 'home' }).fromName, 'home');
  assert.equal(formOf(doc()).fromName, 'zaentrum');
});

test('save sends the whole setting, and no password where none was typed', () => {
  const body = bodyOf(form());
  assert.deepEqual(body, {
    host: 'smtp.example.org',
    port: 587,
    encryption: 'starttls',
    from: 'zaentrum@example.org',
    fromName: 'zaentrum',
    user: 'mailer',
    alertsTo: ['ops@example.org'],
  });
  assert.ok(!('password' in body));
  // Typed, it goes as typed, its spaces with it.
  assert.equal((bodyOf(form({ password: ' s3 cret ' })) as { password?: string }).password, ' s3 cret ');
  // A port left empty is left out: the encryption's own.
  assert.ok(!('port' in bodyOf(form({ port: ' ' }))));
});

test('the port follows the encryption only while it is the encryption’s own', () => {
  assert.equal(withEncryption(form(), 'tls').port, '465');
  assert.equal(withEncryption(form({ port: '' }), 'none').port, '25');
  assert.equal(withEncryption(form({ port: '2525' }), 'tls').port, '2525');
});

test('the further addresses: one a line or between commas, each once', () => {
  assert.deepEqual(furtherOf(' a@example.org\nb@example.org, A@Example.org;c@example.org \n'), ['a@example.org', 'b@example.org', 'c@example.org']);
  assert.deepEqual(furtherOf(''), []);
});

test('there is something to save only where a setting, the password or the switch changed', () => {
  const base = form();
  assert.equal(changed(base, { ...base }), false);
  assert.equal(changed(base, { ...base, further: ' ops@example.org\n' }), false);
  assert.equal(changed(base, { ...base, password: 'x' }), true);
  assert.equal(mailChanged(base, { ...base, alerts: false }), false);
  assert.equal(changed(base, { ...base, alerts: false }), true);
  assert.equal(changed(base, { ...base, host: 'mail.example.org' }), true);
});

test('an address is one bare address in ASCII letters, and no placeholder', () => {
  for (const ok of ['a@example.org', "o'brien+x@mail.example.co"]) assert.equal(addressProblem(ok), null, ok);
  for (const no of ['', 'a', 'a@b', 'a@@example.org', 'Anna <a@example.org>', 'a b@example.org', '.a@example.org', 'a@-x.example.org', 'a@192.0.2.1',`${'a'.repeat(250)}@example.org`]) {
    assert.equal(addressProblem(no), 'not', no);
  }
  assert.equal(addressProblem('jürg@example.org'), 'letters');
  assert.equal(addressProblem('a@bücher.example'), 'letters');
  assert.equal(addressProblem('admin@Zaentrum.local'), 'placeholder');
});

test('the refusals of save, each under its field, in the chapter’s words', () => {
  const empty = formOf(off());
  assert.deepEqual(problemsOf(empty, false), { host: 'Type the name of the mail server.', from: "Type the sender's address." });
  assert.deepEqual(problemsOf(form({ host: 'smtp.example.org:25', port: '0', from: 'nobody', fromName: 'x'.repeat(61) }), true), {
    host: 'The server is not a host name or an IP address.',
    port: 'The port is a number from 1 to 65535.',
    from: "The sender's address is not an e-mail address.",
    fromName: "The sender's name has at most 60 characters.",
  });
  assert.deepEqual(problemsOf(form({ host: '[2001:db8::1]', port: '' }), true), {});
  assert.equal(problemsOf(form({ port: '65536' }), true).port, 'The port is a number from 1 to 65535.');
  assert.equal(problemsOf(form({ further: 'ops@example.org, nobody' }), true).further, 'One of the further addresses is not an e-mail address.');
  const eleven = Array.from({ length: 11 }, (_, i) => `a${i}@example.org`).join('\n');
  assert.equal(problemsOf(form({ further: eleven }), true).further, 'There are more than 10 further addresses. Keep up to 10.');
  assert.equal(problemsOf(form({ from: 'admin@zaentrum.local' }), true).from, 'This address is a placeholder: nothing is sent to it. Type another.');
  assert.equal(problemsOf(form({ further: 'jürg@example.org' }), true).further, 'Addresses with accented or non-Latin letters are not supported.');
  // A user needs a password, typed or kept.
  assert.deepEqual(problemsOf(form(), false), { password: 'Type the password of this user.' });
  assert.deepEqual(problemsOf(form({ password: 'x' }), false), {});
  assert.deepEqual(problemsOf(form({ user: '' }), false), {});
});

test('what was edited stays while the mail settings are the same, the switch of its own', () => {
  const was = { host: 'smtp.example.org', port: '587', encryption: 'starttls', from: 'zaentrum@example.org', fromName: 'zaentrum', user: 'mailer', password: '', further: '', alerts: true } as const;
  const edited = { ...was, further: 'ops@example.org' };
  assert.deepEqual(keptOver(was, edited, was), edited);
  // The switch was changed elsewhere, and not here.
  assert.deepEqual(keptOver(was, edited, { ...was, alerts: false }), { ...edited, alerts: false });
  // Switched here: that stays.
  assert.equal(keptOver(was, { ...edited, alerts: false }, was)?.alerts, false);
  assert.equal(keptOver(was, edited, { ...was, host: 'mail.example.org' }), null);
  // A port and a name left empty are what the answer fills in.
  assert.deepEqual(keptOver({ ...was, port: '', fromName: '' }, edited, was), edited);
  // A server or a port that is wrong in itself is no new server.
  for (const wrong of [{ port: '58x' }, { port: '0' }, { host: 'smtp example org' }, { host: '' }]) {
    assert.equal(passwordNeeded(was, { ...was, ...wrong }, true), false, JSON.stringify(wrong));
  }
});

test('a kept password is needed again for another server, port or user, or a weaker encryption', () => {
  const base = form({ encryption: 'tls', port: '465' });
  const needed = (over: Partial<Form>) => passwordNeeded(base, { ...base, ...over }, true);
  for (const over of [
    { host: 'mail.example.org' }, { port: '587' }, { user: 'other' }, { user: 'Mailer' },
    { encryption: 'starttls' as const }, { encryption: 'none' as const },
  ]) {
    assert.equal(needed(over), true, JSON.stringify(over));
  }
  // The name's case and last dot, a port left to the encryption and what is
  // not the server's change nothing; without a user nobody signs in.
  for (const over of [
    {}, { host: ' SMTP.Example.org. ' }, { port: '' }, { from: 'media@example.org', fromName: 'Media', further: '' }, { alerts: false },
    { user: '', host: 'mail.example.org', encryption: 'none' as const },
  ]) {
    assert.equal(needed(over), false, JSON.stringify(over));
  }
  const plain = form({ encryption: 'none', port: '25' });
  assert.equal(passwordNeeded(plain, { ...plain, encryption: 'tls' }, true), false, 'a stronger encryption');
  // Nothing kept: the refusal is the one of a user without a password.
  assert.equal(passwordNeeded(base, { ...base, host: 'mail.example.org' }, false), false);
  // save refuses it under the field, and takes a typed one.
  const moved = { ...base, host: 'mail.example.org' };
  assert.deepEqual(problemsOf(moved, true, base), { password: 'needed for a new server' });
  assert.deepEqual(problemsOf({ ...moved, password: 'x' }, true, base), {});
  assert.deepEqual(problemsOf(moved, false, base), { password: 'Type the password of this user.' });
});

test('a refusal of portal-api’s is its sentence, the cluster’s words under details', () => {
  const body = { error: 'mail_write_refused', message: 'The cluster refused the mail settings.', detail: 'spec.mail.port: Invalid value' };
  const e = Object.assign(new Error(JSON.stringify(body)), { status: 422 });
  assert.deepEqual(problemOf(e), { message: 'The cluster refused the mail settings.', detail: 'spec.mail.port: Invalid value' });
});

test('any other failure is told by its cause, the status and the server’s text under details', () => {
  const plain = Object.assign(new Error('internal error'), { status: 500 });
  assert.deepEqual(problemOf(plain), { message: 'The server ran into a problem.', detail: 'HTTP 500 Internal Server Error\ninternal error' });
  const page = Object.assign(new Error('<html><body>502 Bad Gateway</body></html>'), { status: 502 });
  assert.deepEqual(problemOf(page), { message: 'The server ran into a problem.', detail: 'HTTP 502 Bad Gateway' });
  assert.deepEqual(problemOf(new TypeError('Failed to fetch')), { message: "Can't reach the server." });
});

test('applying: saved on an operator’s platform, and not ready yet', () => {
  assert.equal(applying(doc()), false);
  assert.equal(applying(doc({ ready: false })), true);
  assert.equal(applying(doc({ ready: false, secretMissing: true })), false);
  assert.equal(applying(doc({ ready: false, runByOperator: false })), false);
  assert.equal(applying(off()), false);
});

test('right after a save mail is set up and not ready, after removing it is not set up', () => {
  const saved = savedDoc(off(), formOf(doc()));
  assert.equal(saved.setUp && !saved.ready && !saved.passwordSet, true);
  assert.equal(savedDoc(doc({ secretMissing: true }), form({ password: 'x' })).secretMissing, false);
  const gone = removedDoc(doc());
  assert.deepEqual([gone.host, gone.port, gone.encryption, gone.passwordSet, gone.setUp, gone.recipients.further], ['', 587, 'starttls', false, false, []]);
});

test('alerts go to every admin, then the further addresses', () => {
  assert.deepEqual(
    recipientsOf(doc()).map((r) => [r.who, r.address]),
    [['Anna Urban', 'anna@example.org'], ['Ben Weber', ''], ['', 'ops@example.org']],
  );
  assert.deepEqual(recipientsOf(doc({ identity: 'external' })).map((r) => r.address), ['ops@example.org']);
  assert.deepEqual(recipientsOf(doc({ recipients: { admins: null, further: [] } })).map((r) => [r.who, r.address]), [['admins', null]]);
});

test('nobody has an address: no admin with one and no further address', () => {
  const none = { admins: [{ name: 'Ben Weber', address: '' }], further: [] };
  assert.equal(nobodyHasAnAddress(doc({ recipients: none })), true);
  assert.equal(nobodyHasAnAddress(doc()), false);
  assert.equal(nobodyHasAnAddress(doc({ recipients: { ...none, further: ['ops@example.org'] } })), false);
  assert.equal(nobodyHasAnAddress(doc({ recipients: { admins: null, further: [] } })), false);
  assert.equal(nobodyHasAnAddress(doc({ identity: 'external', recipients: { admins: [], further: [] } })), false);
});

test('the account page and the test mail’s address', () => {
  assert.equal(accountUrl('https://id.example.org/auth/realms/zaentrum/'), 'https://id.example.org/auth/realms/zaentrum/account');
  assert.equal(testAddress('anna@example.org'), 'anna@example.org');
  assert.equal(testAddress('admin@zaentrum.local'), '');
  assert.equal(testAddress(undefined), '');
});
