// The pages beside a terminal: what an automations route says in words is for a
// terminal, no page shows it, and each code that a page has a word for says
// that word.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readdirSync, readFileSync } from 'node:fs';
import { refusalOf, saidOf } from './automations.ts';
import { testSaid } from './automationTest.ts';
import { words } from './automationsWords.ts';
import { problemOf as backupsProblemOf } from './backups.ts';
import { causeOf, couldntLoadWords, detailsOf } from './couldntLoad.ts';
import { problemOf } from './mail.ts';
import { withoutTerminalWords } from './terminalWords.ts';

const server = new URL('../../server/internal/api/', import.meta.url);
const failed = (status: number, body: unknown) => Object.assign(new Error(JSON.stringify(body)), { status });

// Every refusal the server's samples hold.
const samples = readdirSync(new URL('testdata/automations/', server))
  .map((file) => ({ file, ...(JSON.parse(readFileSync(new URL(`testdata/automations/${file}`, server), 'utf8')) as { status: number; body: Record<string, unknown> }) }))
  .filter((s) => s.status >= 400);

test('every refusal of the samples reads on a page as it did without words', () => {
  assert.ok(samples.length >= 30, `${samples.length} refusals`);
  for (const { file, status, body } of samples) {
    assert.equal(typeof body.message, 'string', file);
    // What the route answered before it had words: no message, and values only
    // where it had some.
    const { message, values, ...rest } = body;
    const before = Object.keys(values as object).length ? { error: rest.error, values } : rest;
    const cause = causeOf({ status, unreachable: false });
    for (const read of [problemOf, backupsProblemOf]) {
      const said = read(failed(status, body));
      assert.deepEqual(said, read(failed(status, before)), file);
      assert.equal(said.message, couldntLoadWords.reasons[cause === 'signedOut' ? 'refused' : cause], file);
      assert.equal(said.detail, `${detailsOf({ status, unreachable: false })}\n${JSON.stringify(before).slice(0, 300)}`, file);
      assert.ok(!said.detail?.includes('"message"'), `${file}: ${message}`);
    }
    // The pages' own words, from the code and its values.
    const now = refusalOf(failed(status, body));
    assert.deepEqual(now, refusalOf(failed(status, before)), file);
    assert.deepEqual(saidOf('publish', now!), saidOf('publish', refusalOf(failed(status, before))!), file);
    assert.deepEqual(testSaid(failed(status, body), null).message, testSaid(failed(status, before), null).message, file);
  }
});

test('a refusal whose sentence is its page’s own keeps it', () => {
  const schedule = { error: 'backups_schedule_invalid', values: { field: 'schedule' }, message: 'Enter a schedule.' };
  assert.equal(backupsProblemOf(failed(400, schedule)).message, 'Enter a schedule.');
  assert.equal(problemOf(failed(400, schedule)).message, 'Enter a schedule.');
  const port = { error: 'mail_port_invalid', values: {}, message: 'Enter a port.' };
  assert.equal(problemOf(failed(400, port)).message, 'Enter a port.');
  // One with no values is none of the automations' routes, whatever its code.
  assert.equal(problemOf(failed(400, { error: 'password', message: 'Too short.' })).message, 'Too short.');
  for (const text of ['bad gateway', 'null', '5', '{"message":"x"}']) assert.equal(withoutTerminalWords(text), text);
});

// The words of the server's refusals (automationmessages.go).
const source = readFileSync(new URL('automationmessages.go', server), 'utf8');
const block = source.match(/var refusalWords = map\[string\]string\{\n([\s\S]*?)\n\}/)![1];
const said = Object.fromEntries([...block.matchAll(/"([a-z-]+)":\s+"([^"]*)",/g)].map((m) => [m[1], m[2]]));

// Each code a page has a word for, and that word.
const cleared = `${words.run.again.log}: ${words.run.again.cleared}`;
const changedAgain = `${words.run.again.again}: ${words.approve.changed}`;
const PAGE: Record<string, string> = {
  'answer-too-large': words.reason['answer-too-large'],
  'automations-off': words.off,
  changed: changedAgain,
  'changed-meanwhile': words.approve.outdated,
  checksum: words.leftOut.checksum,
  cut: cleared,
  'goes-round': words.problem['goes-round'],
  'log-gone': cleared,
  name: words.problem.name,
  'name-taken': words.nameTaken,
  'no-answer': words.problem['no-answer'],
  'no-automation': words.problem['no-automation'],
  'no-draft': words.edit.changed,
  'no-hand-start': words.start['no-hand'],
  'no-run': words.run.gone,
  'no-start': words.problem['no-start'],
  'no-step': words.problem['no-step'],
  'not-approved': words.reason['not-approved'],
  'not-declared': words.reason['not-declared'],
  'not-told': changedAgain,
  'not-waiting': words.approve.outdated,
  'over-limit': words.reason['over-limit'],
  path: words.leftOut.path,
  paused: words.state.paused,
  refused: words.reason.refused,
  removed: words.state.removed,
  restored: words.run.stopped.restored,
  'selection-changed': words.reason['selection-changed'],
  'start-needed': words.problem['no-start'],
  'test-goes-on': words.test.goesOn,
  'tests-full': words.test.full,
  title: `${words.copy.name}: ${words.problem.form}`,
  'too-deep': words.problem['too-deep'],
  'too-large': words.fault['too-large'],
  twice: words.leftOut.twice,
  value: words.problem.form,
  'value-missing': words.problem.missing,
};

// The codes no page has a word for: their words are the terminal's own.
const OWN = [
  'answered', 'body', 'cluster-failed', 'copy-asks', 'definition', 'enabled', 'key', 'key-broken-off', 'key-running',
  'key-used', 'no-input', 'no-notice', 'no-parameter', 'no-version', 'not-asked', 'not-copy', 'not-failed', 'not-own',
  'not-run-by-operator', 'note', 'nul', 'original-off', 'person', 'problems', 'reason', 'resumed-before', 'run-again',
  'run-ended', 'runs-kept-days', 'settings-unknown', 'step-needed', 'unavailable', 'write-forbidden', 'write-refused',
];

test('each code that a page has a word for says that word', () => {
  assert.ok(Object.keys(said).length >= 60, `${Object.keys(said).length} codes read`);
  assert.deepEqual(Object.keys(said).sort(), [...Object.keys(PAGE), ...OWN].sort(), 'every code is a page’s or the terminal’s own');
  for (const [code, word] of Object.entries(PAGE)) assert.equal(said[code], word, code);
  // What the pages say of a code from its answer is what the terminal says.
  for (const code of Object.keys(PAGE)) {
    const page = saidOf('', { code, values: {} }).message;
    // The page of a title names it with its field; the terminal in the words.
    // A service that didn't answer is named by the route's values.
    if (page !== `: ${words.runFailed}` && code !== 'no-answer') assert.ok(said[code] === page || said[code] === `${code}: ${page}`, `${code}: the page says ${page}`);
  }
});

test('where a route’s page says another word, the route says it', () => {
  const routes = ['automations.go', 'automationtest.go', 'automationapprove.go']
    .flatMap((file) => [...readFileSync(new URL(file, server), 'utf8').matchAll(/\.saying\("([^"]+)"\)/g)].map((m) => m[1]));
  assert.deepEqual([...new Set(routes)].sort(), [words.edit.changed, words.leftOut.unreadable, words.test.tooLarge, words.test.where].sort());
  assert.equal(source.match(/const questionOutdated = "([^"]+)"/)![1], words.approve.outdated);
});
