// R.C49: a flow with facts, waits for them and questions, as the editor reads,
// shows and changes it.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { asList, keptWhere, oneOrList, whereOf } from './factForm.ts';
import { listOf } from './flowList.ts';
import { check } from './flow/check.ts';
import { entries, own, str, type Definition, type M } from './flow/form.ts';
import { setField } from './flow/model.ts';
import { parse } from './flow/read.ts';
import { write } from './flow/write.ts';
import { controlsOf, runsNow } from './forms.ts';
import { fieldAt, namer, valuesFor } from './from.ts';
import { installationOf, problemsOf, type Palette, type PaletteFact } from './palette.ts';
import { added, entryFor, groupsOf } from './steps.ts';

const settled: PaletteFact = {
  name: 'catalog.original.settled', label: 'original settled', service: 'catalog', data: ['title'],
  fields: [{ path: 'itemId', type: 'string' }, { path: 'outcome', type: 'string', values: ['kept', 'retired'] }, { path: 'bytes', type: 'int' }, { path: 'extra', type: 'map' }],
};
const ready: PaletteFact = {
  name: 'catalog.package.ready', label: 'package ready', service: 'catalog', data: ['title'],
  fields: [{ path: 'itemId', type: 'string' }, { path: 'hdr', type: 'bool' }],
};
const palette: Palette = {
  services: [{ service: 'catalog', title: 'Catalog', commands: [] }],
  starts: ['hand', 'schedule', 'fact'], steps: ['action', 'wait', 'ask', 'tell', 'end'], points: [], facts: [settled, ready], adapters: [], leftOut: [], noAnswer: [],
} as Palette;

const flow = (): Definition => ({
  flow: 1, title: 'x',
  starts: [{ id: 'f', kind: 'fact', fact: settled.name, where: { outcome: 'kept' }, next: 'w' }],
  steps: [
    { id: 'w', kind: 'wait', fact: ready.name, where: { itemId: '{start.itemId}' }, next: 'q' },
    { id: 'q', kind: 'ask', title: 'first batch', show: { title: '{start.itemId}' }, yes: 't' },
    { id: 't', kind: 'tell', show: { by: '{q.by}', at: '{q.at}', hdr: '{w.hdr}' } },
  ],
});

const at = (d: Definition, path: string) => problemsOf(d, parse(write(d)).lines, palette).filter((p) => p.path === path).map((p) => p.code);

test('R.C49 the palette gives a start and a wait for each fact, told apart by their word', () => {
  const groups = groupsOf(palette);
  assert.ok(!groups.flatMap((g) => g.items).some((l) => l.key === 'start:fact'));
  assert.deepEqual(
    groups.find((g) => g.key === 'service:catalog')!.items.map((l) => [l.label, l.word]),
    [['original settled', 'start'], ['original settled', 'wait'], ['package ready', 'start'], ['package ready', 'wait']],
  );
  assert.ok(groups.find((g) => g.key === 'flow')!.items.some((l) => l.label === 'question'));
  // By its label, its name and its service.
  const found = (s: string) => groupsOf(palette, s).flatMap((g) => g.items.map((l) => l.key));
  assert.deepEqual(found('package ready'), ['fact-start:catalog.package.ready', 'fact-wait:catalog.package.ready']);
  assert.deepEqual(found('original.settled'), ['fact-start:catalog.original.settled', 'fact-wait:catalog.original.settled']);
  assert.equal(found('catalog').length, 4);
  const titled = { ...palette, services: [{ ...palette.services[0], title: 'Media library' }] };
  assert.equal(groupsOf(titled, 'media library').flatMap((g) => g.items).length, 4);
  // A server without a start by a fact offers neither.
  assert.equal(groupsOf({ ...palette, starts: ['hand'] }).flatMap((g) => g.items).filter((l) => l.word).length, 0);
  // Added, each says its fact.
  const [start, wait] = groups.find((g) => g.key === 'service:catalog')!.items;
  assert.deepEqual(entryFor(flow(), start.item), { id: 'fact', kind: 'fact', fact: settled.name });
  assert.deepEqual(entryFor(flow(), wait.item), { id: 'wait', kind: 'wait', fact: settled.name });
  assert.equal(entries(own(added(flow(), start.item, null).definition, 'starts')).length, 2);
});

test('R.C49 the three kinds have forms', () => {
  assert.ok(runsNow({ kind: 'fact' }, true));
  assert.ok(runsNow({ kind: 'wait', fact: 'a.b' }, false));
  assert.ok(runsNow({ kind: 'ask' }, false));
  assert.deepEqual(controlsOf({ kind: 'wait', fact: 'a.b', where: {} }, false).controls.filter((c) => ['fact', 'where', 'limit', 'for', 'until'].includes(c)), ['fact', 'where', 'limit']);
  assert.ok(['show', 'limit', 'yes', 'no', 'late'].every((c) => controlsOf({ kind: 'ask' }, false).controls.includes(c)));
});

test('R.C49 the check in the browser holds a fact and its fields to the palette, as the server does', () => {
  assert.deepEqual(problemsOf(flow(), parse(write(flow())).lines, palette), []);
  const gone = setField(flow(), 'w', 'fact', 'catalog.gone.thing');
  assert.deepEqual(at(gone, 'steps/w/fact'), ['not-offered']);
  // A service that doesn't answer may offer it.
  assert.deepEqual(problemsOf(gone, parse(write(gone)).lines, { ...palette, noAnswer: ['other'] }).filter((p) => p.path === 'steps/w/fact'), []);
  assert.deepEqual(at(setField(flow(), 'w', 'where', { nothing: '1' }), 'steps/w/where/nothing'), ['not-offered']);
  assert.deepEqual(at(setField(flow(), 'f', 'where', { 'extra.kind': 'a' }), 'starts/f/where/extra.kind'), []);
  assert.deepEqual(at(setField(flow(), 'f', 'where', { 'a..b': 'a' }), 'starts/f/where/a..b'), ['form']);
  // A server from before facts ran says so of the wait.
  const old = { ...palette, facts: [], starts: ['hand'] };
  assert.equal(installationOf(old).facts, undefined);
  assert.ok(problemsOf(flow(), parse(write(flow())).lines, old).some((p) => p.path === 'steps/w/fact' && p.code === 'not-yet'));
});

test('R.C49 values from before: a fact’s fields, and of an answered question by and at', () => {
  const values = (id: string, field: Parameters<typeof valuesFor>[2]) => valuesFor(flow(), id, field, palette).map((v) => v.value);
  const shown = values('t', fieldAt.shown('x'));
  for (const v of ['{start.itemId}', '{start.bytes}', '{w.hdr}', '{q.by}', '{q.at}']) assert.ok(shown.includes(v), v);
  assert.ok(values('w', fieldAt.where('itemId')).includes('{start.itemId}'));
  // Who answered is a person's: no command is given it.
  const d = added(flow(), { of: 'command', command: { name: 'catalog retry', inputs: [{ name: 'id', type: 'string', required: true }], changes: true, letsGo: false, data: ['title'], outputs: [] } as never }, { id: 't' });
  const offered = { ...palette, services: [{ ...palette.services[0], commands: [{ name: 'catalog retry', inputs: [{ name: 'id', type: 'string', required: true }], changes: true, letsGo: false, data: ['title'], outputs: [] }] }] } as unknown as Palette;
  const given = valuesFor(d.definition, d.id, fieldAt.input('id'), offered).map((v) => v.value);
  assert.ok(!given.includes('{q.by}'), given.join(' '));
  assert.ok(given.includes('{q.at}'));
});

test('R.C49 the list and the drawing say a fact’s label, and what a start is held to', () => {
  const list = listOf(flow(), namer(flow(), palette));
  assert.deepEqual(list.find((e) => e.id === 'f')!.calls, ['original settled', 'where 1']);
  assert.deepEqual(list.find((e) => e.id === 'w')!.calls, ['package ready']);
  const gone = setField(flow(), 'w', 'fact', 'catalog.gone.thing');
  assert.deepEqual(listOf(gone, namer(gone, palette)).find((e) => e.id === 'w')!.calls, ['catalog.gone.thing']);
});

let seed = 20261231;
const rnd = (n: number) => {
  seed = (seed + 0x6d2b79f5) | 0;
  let t = Math.imul(seed ^ (seed >>> 15), 1 | seed);
  t = (t + Math.imul(t ^ (t >>> 7), 61 | t)) ^ t;
  return ((t ^ (t >>> 14)) >>> 0) % n;
};
const pick = <T>(a: readonly T[]): T => a[rnd(a.length)];
const texts = ['kept', 'a: b', 'on', '010', ' x ', '{start.itemId}', 'naïve', '😀', 'true', '1e3', '#x', "it's"];
const scalar = () => pick<unknown>([true, false, 0, 7, -1.5, pick(texts)]);
const where = () => Object.fromEntries(Array.from({ length: rnd(4) }, () => [pick(['itemId', 'outcome', 'bytes', 'hdr', 'extra.kind', 'other']), rnd(3) ? scalar() : [scalar(), scalar()]]));
const fact = () => pick([settled.name, ready.name, 'catalog.gone.thing']);

function random(): Definition {
  const wait: M = { id: 'w', kind: 'wait', fact: fact(), next: 'q' };
  const start: M = { id: 'f', kind: 'fact', fact: fact(), next: 'w' };
  const ask: M = { id: 'q', kind: 'ask', show: { n: scalar(), list: [scalar()] }, yes: 'e', no: 'e' };
  for (const entry of [wait, start]) if (rnd(3)) Object.assign(entry, { where: { first: scalar(), ...where() } });
  if (rnd(2)) wait.limit = pick(['1h', '30d', '45s']);
  if (rnd(2)) ask.limit = pick(['1h', '2d', '{setting.wait}']);
  if (rnd(2)) wait.late = 'e';
  if (rnd(2)) ask.late = 'e';
  if (rnd(2)) ask.title = pick(texts);
  return { flow: 1, title: pick(texts), starts: [start], steps: [wait, ask, { id: 'e', kind: 'end', outcome: 'done' }] };
}

// What the forms write, one field of one entry at a time.
function changed(d: Definition): Definition {
  const id = pick(['f', 'w', 'q']);
  const entry = (id === 'f' ? entries(own(d, 'starts')) : entries(own(d, 'steps'))).find((e) => e.id === id)!;
  if (id === 'q') {
    return rnd(2) ? setField(d, id, 'limit', pick([undefined, '3d', '12h'])) : setField(d, id, 'show', { ...(own(entry, 'show') as M), [pick(['n', 'm'])]: pick(texts) });
  }
  const held = whereOf(entry);
  switch (rnd(4)) {
    case 0: {
      const to = pick([settled, ready]);
      const next = setField(d, id, 'fact', to.name);
      return Object.keys(held).length ? setField(next, id, 'where', keptWhere(held, to)) : next;
    }
    case 1: {
      const name = pick(['itemId', 'outcome', 'bytes']);
      return setField(d, id, 'where', { ...held, [name]: oneOrList([...(asList(held[name]) ?? []), pick(texts)]) });
    }
    case 2: {
      const rest = Object.fromEntries(Object.entries(held).slice(1));
      return setField(d, id, 'where', Object.keys(rest).length ? rest : undefined);
    }
    default:
      return id === 'w' ? setField(d, id, 'limit', pick([undefined, '3d', '12h'])) : d;
  }
}

test('R.C49 200 random flows with facts, waits and questions: read, changed in forms, written, the same flow', () => {
  for (let i = 0; i < 200; i++) {
    let d = random();
    const read = parse(write(d));
    assert.deepStrictEqual(read.definition, d, `${i}: ${write(d)}`);
    d = read.definition!;
    for (let n = rnd(6) + 1; n > 0; n--) d = changed(d);
    const text = write(d);
    assert.deepStrictEqual(parse(text).definition, d, `${i}: ${text}`);
    assert.equal(write(parse(text).definition!), text);
    check(d, installationOf(palette));
    listOf(d, namer(d, palette));
    assert.equal(str(own(d, 'title')), str(d.title));
  }
});
