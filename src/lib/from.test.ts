// A value from before (R.C46), over the server's palette: what is listed for a
// field may stand in it, by the check itself.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { check } from './flow/check.ts';
import { clone, type Definition, type M } from './flow/form.ts';
import { fieldAt, namedBy, valuesFor, type Field } from './from.ts';
import { installationOf, type Palette } from './palette.ts';

const palette = (JSON.parse(readFileSync(new URL('../../server/internal/api/testdata/automations/steps.json', import.meta.url), 'utf8')) as { body: Palette }).body;

const flow: Definition = {
  flow: 1,
  title: 'x',
  parameters: [
    { name: 'floor', label: 'floor', type: 'int', default: 5 },
    { name: 'who', label: 'who', type: 'text', default: 'own.sweep' },
  ],
  starts: [{ id: 'by-hand', kind: 'hand', takes: [{ name: 'term', label: 'search term', type: 'text' }], next: 'look' }],
  steps: [
    { id: 'look', kind: 'action', title: 'read the failed', command: 'catalog failed', next: 'hold', failed: 'said' },
    { id: 'hold', kind: 'action', command: 'portal automations pause', next: 'again' },
    { id: 'again', kind: 'action', command: 'catalog failed' },
    { id: 'said', kind: 'tell', show: { what: 'x' } },
  ],
};

const fields: [string, Field, string][] = [
  ['look', fieldAt.input('limit'), 'steps/look/with/limit'],
  ['hold', fieldAt.input('name'), 'steps/hold/with/name'],
  ['again', fieldAt.input('limit'), 'steps/again/with/limit'],
  ['said', fieldAt.shown('what'), 'steps/said/show/what'],
];

const values = (id: string, field: Field) => valuesFor(flow, id, field, palette).map((v) => v.value);

test('every value listed for a field may stand there', () => {
  const installation = installationOf(palette);
  for (const [id, field, path] of fields) {
    const listed = valuesFor(flow, id, field, palette);
    assert.ok(listed.length > 0, path);
    for (const { value } of listed) {
      const with_ = clone(flow);
      const step = (with_.steps as M[]).find((s) => s.id === id)!;
      field.put(step, value);
      assert.deepEqual(check(with_, installation).filter((p) => p.path === path), [], `${path} ${value}`);
    }
  }
});

test('the start’s and the parameters’ come first, then the steps before, each by its label', () => {
  const listed = valuesFor(flow, 'hold', fieldAt.input('name'), palette);
  assert.deepEqual(listed.slice(0, 3), [
    { group: 'start', of: '', label: 'search term', value: '{start.term}' },
    { group: 'parameters', of: '', label: 'floor', value: '{setting.floor}' },
    { group: 'parameters', of: '', label: 'who', value: '{setting.who}' },
  ]);
  const steps = listed.filter((v) => v.group === 'steps');
  assert.ok(steps.length > 0);
  assert.ok(steps.every((v) => v.of === 'read the failed' && v.value.startsWith('{look.')), JSON.stringify(steps));
  assert.equal(namedBy(listed, '{setting.who}')!.label, 'who');
  assert.equal(namedBy(listed, 'own.sweep'), undefined);
});

test('what may not stand there is not listed', () => {
  // What the step itself or a later one answers.
  assert.ok(values('look', fieldAt.input('limit')).includes('{setting.floor}'));
  assert.ok(!values('look', fieldAt.input('limit')).some((v) => v.startsWith('{hold.') || v.startsWith('{look.')));
  // Why a step failed, only after its failed exit.
  assert.ok(values('said', fieldAt.shown('what')).includes('{look.reason}'));
  assert.ok(!values('hold', fieldAt.input('name')).includes('{look.reason}'));
});

test('a step that is not there has nothing to name', () => {
  assert.deepEqual(valuesFor(flow, 'nowhere', fieldAt.input('limit'), palette), []);
});

test('without a palette the start’s and the parameters’ are listed all the same', () => {
  assert.ok(valuesFor(flow, 'hold', fieldAt.input('name'), null).some((v) => v.value === '{start.term}'));
});
