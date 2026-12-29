// What the automations' pages make of portal-api's answers (R.C38), against the
// answers the server's own tests hold (server/internal/api/testdata).
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  actionsOf,
  approval,
  both,
  changeLines,
  clipped,
  labelsOf,
  leftOutWhy,
  mayPublish,
  newestVersion,
  newIn,
  publication,
  wasPublished,
  placeOf,
  shown,
  isLong,
  refusalOf,
  saidOf,
  scheduleText,
  sides,
  startsOf,
  stepsOf,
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

test('publishing sends back the draft’s revision and what the question showed', () => {
  const q = answer<Question>('changes-first');
  // The body the server's own test sends for it.
  const sent = (JSON.parse(readFileSync(new URL('../../server/internal/api/testdata/automations/published.json', import.meta.url), 'utf8')) as { sent: object }).sent;
  assert.deepEqual(publication(q, false, 'first'), sent);
  assert.deepEqual(publication({ ...q, person: true, outside: true }, true, ''), { revision: 2, hash: q.hash, declared: q.declared, person: true, outside: true });
});

test('a publishing whose answer was lost is known by the version it made', () => {
  const doc = answer<Doc>('published');
  const [{ note, hash }] = doc.versions;
  assert.equal(newestVersion(doc), 1);
  assert.equal(newestVersion({ versions: [] }), 0);
  const asked = { version: 1, hash: hash!, note };
  assert.equal(wasPublished(doc, asked), true);
  // Not one that was there before, of another meaning, or with another note.
  assert.equal(wasPublished(doc, { ...asked, version: 2 }), false);
  assert.equal(wasPublished(doc, { ...asked, hash: 'other' }), false);
  assert.equal(wasPublished(doc, { ...asked, note: 'other' }), false);
});

test('a note is counted by code point, and holds no more than it may', () => {
  // Three signs outside the basic plane: six units of UTF-16.
  const three = '\u{1F600}'.repeat(3);
  assert.equal(clipped(three, '', 3), three);
  assert.equal(clipped('abcd', '', 3), 'abc');
  assert.equal(clipped(`${three}x`, '', 3), three);
  // A full one takes nothing more, also in its middle.
  assert.equal(clipped('abxc', 'abc', 3), 'abc');
});

test('publish is off with a fault, a problem, something unsaved, nothing new, or no start and step', () => {
  const { definition } = answer<Question>('changes-first');
  const may = { fault: false, unsaved: false, problems: 0, drafted: true, same: false, definition };
  assert.equal(mayPublish(may), true);
  assert.equal(mayPublish({ ...may, fault: true }), false);
  assert.equal(mayPublish({ ...may, unsaved: true }), false);
  assert.equal(mayPublish({ ...may, problems: 1 }), false);
  assert.equal(mayPublish({ ...may, drafted: false }), false);
  assert.equal(mayPublish({ ...may, same: true }), false);
  assert.equal(mayPublish({ ...may, definition: null }), false);
  assert.equal(mayPublish({ ...may, definition: { ...definition!, starts: {} } }), false);
  assert.equal(mayPublish({ ...may, definition: { ...definition!, steps: {} } }), false);
});

test('the number of steps counts those in frames, and no start', () => {
  const doc = answer<Doc>('automation-waiting');
  assert.equal(stepsOf(doc.definition!), 5);
  assert.equal(startsOf(doc.definition).length, 2);
});

test('a line of what changed names the step by its id and the field, never a title', () => {
  const q = answer<Question>('changes-newer');
  const lines = changeLines(q.changes, labelsOf(q.definition));
  assert.deepEqual([lines[0].of, lines[0].field, lines[0].path], ['only', ['command'], null]);
  // Every change of an answer gets a line, in the order it came.
  const loaded = answer<Question>('changes-loaded');
  const all = changeLines(loaded.changes, labelsOf(loaded.definition));
  assert.equal(all.length, loaded.changes.length);
  assert.equal(all.every((l) => l.field.length > 0), true);
});

test('lines through frames, inputs and parameters', () => {
  const labels = new Map([['batch', 'Titles a night']]);
  const at = (path: string) => placeOf(path, labels);
  assert.deepEqual(at('steps/each/steps/inner/with/id-of'), { of: 'inner', field: ['id-of'] });
  assert.equal(at('steps/pick/branches/other/steps/inner/title').of, 'inner');
  assert.deepEqual(at('parameters/batch/default'), { of: 'Titles a night', field: ['default'] });
  // An input whose name is a field's name too keeps the word before it.
  for (const name of ['command', 'next', 'limit']) assert.deepEqual(at(`steps/a/with/${name}`).field, ['inputs', name]);
  // Names that are data stand as they are.
  assert.deepEqual(at('steps/a/takes/type/label').field, ['takes', 'type', 'label']);
  assert.deepEqual(at('steps/a/answer/value/type').field, ['answer', 'value', 'type']);
  assert.deepEqual(at('steps/a/cases/limit/next').field, ['cases', 'limit', 'next']);
  assert.deepEqual(at('steps/a/branches/takes/first').field, ['branches', 'takes', 'first step']);
});

test('the path stands only under lines that would read the same', () => {
  const lines = changeLines(
    [
      { path: 'steps/a/show/x', kind: 'changed', old: 1, new: 2 },
      { path: 'steps/a/where/x', kind: 'changed', old: 1, new: 2 },
      { path: 'steps/a/limit', kind: 'changed', old: '1m', new: '2m' },
      { path: 'steps', kind: 'order', old: ['a', 'b'], new: ['b', 'a'] },
    ],
    new Map(),
  );
  assert.deepEqual(
    lines.map((l) => l.path),
    ['steps/a/show/x', 'steps/a/where/x', null, null],
  );
  assert.deepEqual(lines[3].field, ['steps', 'order']);
  assert.equal(lines[3].old, 'a\nb');
});

test('a command declared otherwise has a line for each thing that differs', () => {
  const was = { service: 'example', changes: true, data: null, letsGo: false, method: 'POST', path: '/sweep', document: { q: 'a' } };
  const is = { service: 'other', changes: false, data: ['title', 'log'], letsGo: true, method: 'PUT', path: '/delete', document: { q: 'b' } };
  const lines = changeLines([{ path: 'example sweep', kind: 'command', old: was, new: is }], new Map());
  assert.deepEqual(
    lines.map((l) => [l.of, l.field[0], l.old, l.now]),
    [
      ['example sweep', 'service', 'example', 'other'],
      ['example sweep', 'changes', 'yes', 'no'],
      ['example sweep', 'lets go', 'no', 'yes'],
      ['example sweep', 'data', '—', 'title facts\nstep log'],
      ['example sweep', 'method', 'POST', 'PUT'],
      ['example sweep', 'path', '/sweep', '/delete'],
      ['example sweep', 'document', '{"q":"a"}', '{"q":"b"}'],
    ],
  );
  const none = changeLines([{ path: 'x y', kind: 'command', old: { ...was, data: [] }, new: was }], new Map());
  assert.deepEqual([none.length, none[0].old, none[0].now], [1, 'none', '—']);
});

test('a command that lets something go has a line for its inputs and for its plan', () => {
  const was = { service: 'example', changes: true, data: [], letsGo: true, method: 'POST', path: '/sweep' };
  const is = {
    ...was,
    inputs: [{ name: 'all', in: 'body', type: 'bool', default: true }, { name: 'of' }],
    plan: { stop: { path: 'count', is: 0 } },
  };
  const lines = changeLines([{ path: 'example sweep', kind: 'command', old: was, new: is }], new Map());
  assert.deepEqual(
    lines.map((l) => [l.field[0], l.old, l.now]),
    [
      ['inputs', '—', '{"name":"all","in":"body","type":"bool","default":true}\n{"name":"of"}'],
      ['plan', '—', '{"stop":{"path":"count","is":0}}'],
    ],
  );
});

test('two different values never read the same', () => {
  assert.deepEqual(both(5, '5'), ['5', '"5"']);
  assert.deepEqual(both(true, 'yes'), ['true', '"yes"']);
  assert.deepEqual(both('matched ', 'matched'), ['"matched "', '"matched"']);
  assert.deepEqual(both(['x, y'], ['x', 'y']), ['x, y', 'x\ny']);
  assert.deepEqual(both(['x\ny'], ['x', 'y']), ['["x\\ny"]', '["x","y"]']);
  assert.deepEqual(both([], 'none'), ['[]', '"none"']);
  assert.deepEqual(both(undefined, '—'), ['—', '"—"']);
  assert.equal(shown('a\u200bb \u202ec\u00a0d\u2028\te\nf'), 'a\\u200bb \\u202ec\\u00a0d\\u2028\\u0009e\nf');
  assert.equal(shown('\u{e0001}'), '\\u{e0001}');
  assert.equal(valueText(['\u202edeliaf']), '\\u202edeliaf');
});

test('what is new is what the approved version may not do', () => {
  const q = answer<Question>('changes-newer');
  assert.deepEqual([...newIn(q).commands], ['catalog retry all']);
  assert.deepEqual([...newIn({ ...q, before: null }).commands], []);
  const may = q.mayDo!;
  const nothing = { ...may, commands: [], points: [], facts: [], automations: [], sends: [] };
  const all = newIn({ mayDo: { ...may, points: ['p'], facts: ['f'], automations: ['a'], sends: ['log'] }, before: nothing });
  assert.deepEqual([[...all.points], [...all.facts], [...all.automations], [...all.sends]], [['p'], ['f'], ['a'], ['log']]);
});

test('why one was left out, in words', () => {
  const why = (code: string) => leftOutWhy({ code })[0].message;
  assert.deepEqual(['checksum', 'path', 'unreadable'].map(why), ['checksum: different', 'path: not allowed', 'file: not readable']);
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
  assert.equal(valueText(['a', 'b']), 'a\nb');
  assert.equal(valueText([]), 'none');
  assert.equal(valueText(true), 'yes');
  assert.equal(valueText(0), '0');
  assert.equal(valueText(null), 'null');
  assert.equal(valueText(''), '""');
  assert.equal(valueText([{ a: 1 }]), '{"a":1}');
  assert.equal(isLong('a\nb'), false);
  assert.equal(isLong('1\n2\n3\n4\n5\n6\n7'), true);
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
