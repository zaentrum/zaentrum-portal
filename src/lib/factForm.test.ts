// R.C49: the form of a start by a fact and of a wait for one.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { asList, controlOf, factGroups, keptWhere, lineFields, newLine, oneOrList } from './factForm.ts';
import type { Palette, PaletteFact } from './palette.ts';

const fact = (name: string, service: string, fields: PaletteFact['fields']): PaletteFact => ({ name, label: name, service, data: [], fields });
const settled = fact('catalog.original.settled', 'catalog', [{ path: 'outcome', type: 'string', values: ['kept', 'retired'] }, { path: 'bytes', type: 'int' }, { path: 'tags', type: 'map' }]);
const unknown = fact('other.thing.done', 'other', []);
const palette = { services: [{ service: 'catalog', title: 'Catalog', commands: [] }], facts: [unknown, settled] } as unknown as Palette;

test('R.C49 the facts stand by service, one without commands after the others', () => {
  assert.deepEqual(
    factGroups(palette).map((g) => [g.title, g.facts.map((f) => f.name)]),
    [['Catalog', ['catalog.original.settled']], ['other', ['other.thing.done']]],
  );
  assert.deepEqual(factGroups(null), []);
});

test('R.C49 another fact keeps the lines whose field it has', () => {
  const where = { outcome: 'kept', itemId: '7', 'tags.kind': 'a', 'bytes.more': 1 };
  assert.deepEqual(keptWhere(where, settled), { outcome: 'kept', 'tags.kind': 'a' });
  assert.equal(keptWhere({ itemId: '7' }, settled), undefined);
  // Nothing is known of its fields: nothing is taken out.
  assert.deepEqual(keptWhere(where, unknown), where);
});

test('R.C49 a line per field, each field once', () => {
  assert.equal(newLine(settled, {}), 'outcome');
  assert.equal(newLine(settled, { outcome: 'kept' }), 'bytes');
  assert.equal(newLine(settled, { outcome: 1, bytes: 1, tags: 1 }), null);
  assert.deepEqual(lineFields(settled, { outcome: 'kept', bytes: 1 }, 'bytes'), ['bytes', 'tags']);
  // A fact without known fields takes a name to be typed over.
  assert.equal(newLine(unknown, {}), 'field');
  assert.equal(newLine(unknown, { field: '' }), 'field-2');
});

test('R.C49 one value stands alone, several as a list', () => {
  assert.equal(oneOrList(['a']), 'a');
  assert.deepEqual(oneOrList(['a', 'b']), ['a', 'b']);
  assert.equal(oneOrList([]), '');
  assert.deepEqual(asList('a'), ['a']);
  assert.deepEqual(asList(0), [0]);
  // A new line has one place to type in.
  assert.deepEqual(asList(''), ['']);
  assert.equal(asList(undefined), undefined);
});

test('R.C49 the control of a field by what is declared of it', () => {
  assert.equal(controlOf({ path: 'a', type: 'string', values: ['x'] }), 'choices');
  assert.equal(controlOf({ path: 'a', type: 'bool' }), 'switch');
  assert.equal(controlOf({ path: 'a', type: 'string' }), 'text');
  assert.equal(controlOf({ path: 'a', type: 'int' }), 'scalar');
  assert.equal(controlOf(undefined), 'scalar');
});
