// What the automations' pages make of portal-api's answers (R.C38), against the
// answers the server's own tests hold (server/internal/api/testdata).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  actionsOf,
  approval,
  lineOf,
  newOnes,
  refusalOf,
  saidOf,
  scheduleText,
  sides,
  startsOf,
  stepsOf,
  titlesOf,
  typedValue,
  valueText,
  waitingVersion,
  type Doc,
  type Parameter,
  type Question,
} from './automations.ts';
import { AUTOMATIONS_TILE, holdsConsoles, withAutomations } from './automationsTile.ts';
import type { Launchpad } from './api.ts';

const answer = <T>(name: string): T =>
  (JSON.parse(readFileSync(new URL(`../../server/internal/api/testdata/automations/${name}.json`, import.meta.url), 'utf8')) as { body: T }).body;

test('what each automation may have done to it', () => {
  const waiting = actionsOf(answer<Doc>('automation-waiting'));
  assert.deepEqual(waiting, { approve: true, pause: true, resume: false, copy: true, withdraw: false, remove: false });
  const newer = answer<Doc>('automation-newer-waiting');
  assert.equal(waitingVersion(newer), 2);
  assert.equal(actionsOf(newer).withdraw, true);
  const removed = actionsOf(answer<Doc>('automation-removed'));
  assert.equal(Object.values(removed).some(Boolean), false);
  const draft = actionsOf(answer<Doc>('automation-draft'));
  assert.equal(draft.approve || draft.pause || draft.resume, false);
  assert.equal(draft.remove, true);
  // An admin's pause takes pause away; a pause of another kind leaves it.
  const paused = answer<Doc>('paused');
  assert.equal(actionsOf(paused).pause, false);
  assert.equal(actionsOf(paused).resume, true);
  assert.equal(actionsOf({ ...paused, pausedBy: [{ by: 'restore', name: '', at: '' }] }).pause, true);
  // One that can't be read waits, and can't be approved or copied.
  const faulty = { ...answer<Doc>('automation-waiting'), fault: { line: 3, code: 'tab' } };
  assert.equal(actionsOf(faulty).approve, false);
  assert.equal(actionsOf(faulty).copy, false);
});

test('a yes sends back what the question showed', () => {
  const q = answer<Question>('changes-newer');
  assert.deepEqual(approval(q, false), { version: 2, hash: q.hash, declared: q.declared });
  assert.deepEqual(approval({ ...q, person: true }, true), { version: 2, hash: q.hash, declared: q.declared, person: true });
  assert.deepEqual(approval({ ...q, outside: true }, false), { version: 2, hash: q.hash, declared: q.declared, outside: true });
});

test('the number of steps counts those in frames, and no start', () => {
  const doc = answer<Doc>('automation-waiting');
  assert.equal(stepsOf(doc.definition!), 5);
  assert.equal(startsOf(doc.definition).length, 2);
});

test('a line of what changed names the step and the field, and keeps the path', () => {
  const q = answer<Question>('changes-newer');
  const titles = titlesOf(q.definition);
  const line = lineOf(q.changes[0], titles);
  assert.equal(line.path, 'steps/only/command');
  assert.deepEqual(line.field, ['command']);
  // A step without a title is named by its id.
  assert.equal(line.of, titles.ids.get('only') ?? 'only');
  // Every change of an answer gets a line, in the order it came.
  const loaded = answer<Question>('changes-loaded');
  const lines = loaded.changes.map((c) => lineOf(c, titlesOf(loaded.definition)));
  assert.deepEqual(
    lines.map((l) => l.path),
    loaded.changes.map((c) => c.path),
  );
  assert.equal(lines.every((l) => l.field.length > 0), true);
});

test('lines through frames, inputs and parameters', () => {
  const titles = { ids: new Map([['inner', 'Inner step']]), parameters: new Map([['batch', 'Batch']]) };
  assert.deepEqual(lineOf({ path: 'steps/each/steps/inner/with/limit', kind: 'changed' }, titles).field, ['limit']);
  assert.equal(lineOf({ path: 'steps/each/steps/inner/with/limit', kind: 'changed' }, titles).of, 'Inner step');
  assert.equal(lineOf({ path: 'steps/pick/branches/other/steps/inner/title', kind: 'changed' }, titles).of, 'Inner step');
  assert.equal(lineOf({ path: 'parameters/batch/default', kind: 'changed' }, titles).of, 'Batch');
  assert.deepEqual(lineOf({ path: 'steps', kind: 'order' }, titles).field, ['steps', 'order']);
});

test('a command is new only where no step called it before', () => {
  const q = answer<Question>('changes-newer');
  assert.deepEqual([...newOnes(q, 'command')], ['catalog retry all']);
  assert.deepEqual([...newOnes({ ...q, against: null }, 'command')], []);
  // Called by a step that did not change as well: not new.
  const steps = [...(q.definition!.steps as object[]), { id: 'more', command: 'catalog retry all' }];
  assert.deepEqual([...newOnes({ ...q, definition: { ...q.definition!, steps } }, 'command')], []);
});

test('a script stands old beside new', () => {
  const [old, now] = sides([
    { kind: 'stayed', text: 'a' },
    { kind: 'went', text: 'b' },
    { kind: 'came', text: 'c' },
  ]);
  assert.deepEqual(old, [
    { n: 1, text: 'a', mark: null },
    { n: 2, text: 'b', mark: 'went' },
  ]);
  assert.deepEqual(now, [
    { n: 1, text: 'a', mark: null },
    { n: 2, text: 'c', mark: 'came' },
  ]);
});

test('values are written whole', () => {
  assert.equal(valueText(['a', 'b']), 'a, b');
  assert.equal(valueText([]), 'none');
  assert.equal(valueText(true), 'yes');
  assert.equal(valueText(0), '0');
  assert.equal(valueText(null), 'null');
  assert.equal(valueText(''), '""');
  assert.equal(valueText([{ a: 1 }]), '[{"a":1}]');
});

test('refusals are said in the table’s words, the rest under details', () => {
  const taken = refusalOf(new Error('{"error":"name-taken"}'))!;
  assert.equal(saidOf('copy', taken).message, 'name: taken');
  const range = refusalOf(new Error('{"error":"value","values":{"least":1,"most":200,"parameter":"batch"}}'))!;
  assert.equal(saidOf('save', range).message, 'allowed: 1 to 200');
  const unknown = saidOf('pause', { code: 'something-new', values: { n: 1 } });
  assert.equal(unknown.message, 'pause: failed');
  assert.equal(unknown.detail, 'something-new\nn: 1');
  assert.equal(refusalOf(new Error('<html>502</html>')), null);
  assert.equal(refusalOf(new Error('{"error":"forbidden","message":"admins only"}')), null);
});

test('schedules in words, or as written', () => {
  assert.equal(scheduleText('0 3 * * *'), 'every day, 03:00');
  assert.equal(scheduleText('30 4 * * 1'), 'Monday, 04:30');
  assert.equal(scheduleText('0 5 2 * *'), 'day 2 of the month, 05:00');
  assert.equal(scheduleText('*/5 * * * *'), '*/5 * * * *');
});

test('a parameter’s value outside its range is not taken', () => {
  const p = (type: Parameter['type'], least?: unknown, most?: unknown) => ({ name: 'n', label: 'n', type, default: 0, value: 0, least, most });
  assert.equal(typedValue(p('int', 1, 200), '50'), 50);
  assert.equal(typedValue(p('int', 1, 200), '500'), null);
  assert.equal(typedValue(p('int', 1, 200), '1.5'), null);
  assert.equal(typedValue(p('percent'), '101'), null);
  assert.equal(typedValue(p('duration', '1m', '1h'), '90s'), '90s');
  assert.equal(typedValue(p('duration', '1m', '1h'), '2h'), null);
});

test('the tile stands where automations run, in the settings space alone', () => {
  const launchpad = {
    spaces: [
      { key: 'home', tiles: [] },
      { key: 'settings', tiles: [{ key: 'settings.registry' }, { key: 'settings.storage' }, { key: 'settings.export' }] },
    ],
  } as unknown as Launchpad;
  assert.equal(holdsConsoles(launchpad), true);
  assert.equal(withAutomations(launchpad, false), launchpad);
  const shown = withAutomations(launchpad, true)!;
  assert.deepEqual(
    shown.spaces[1].tiles.map((t) => t.key),
    ['settings.registry', 'settings.storage', AUTOMATIONS_TILE.key, 'settings.export'],
  );
  assert.equal(shown.spaces[0].tiles.length, 0);
  assert.equal(holdsConsoles({ spaces: [{ key: 'home', tiles: [] }] } as unknown as Launchpad), false);
});
