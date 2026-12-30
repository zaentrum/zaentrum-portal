// A value from before (R.C46), over the server's palette: what is listed for a
// field may stand in it, by the check itself.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { check } from './flow/check.ts';
import { clone, type Definition, type M } from './flow/form.ts';
import { fieldAt, namedBy, namer, stepsBefore, valuesFor, type Field } from './from.ts';
import { installationOf, type Palette } from './palette.ts';
import { lastAnswers } from './runValues.ts';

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

test('a card is told a value from before by its step and path, and a decision point by its title', () => {
  const say = namer(flow, palette);
  const listed = valuesFor(flow, 'hold', fieldAt.input('name'), palette).find((v) => v.group === 'steps')!;
  assert.equal(say('hold', listed.value), `read the failed · ${listed.label}`);
  assert.equal(say('hold', '{start.term}'), 'search term');
  // As written where nothing of that name is there, and for any other text.
  assert.equal(say('hold', '{gone.thing}'), undefined);
  assert.equal(say('hold', 'plain'), undefined);
  // A start: the point's title where the palette has one.
  const points = [{ service: 'catalog', name: 'before-encode', label: 'before the first encode' }];
  assert.equal(namer(flow, { ...palette, points })('at-point', 'catalog.before-encode'), 'before the first encode');
  assert.equal(say('at-point', 'catalog.before-encode'), undefined);
});

test('what may not stand there is not listed', () => {
  // What the step itself or a later one answers.
  assert.ok(values('look', fieldAt.input('limit')).includes('{setting.floor}'));
  assert.ok(!values('look', fieldAt.input('limit')).some((v) => v.startsWith('{hold.') || v.startsWith('{look.')));
  // Why a step failed, only after its failed exit.
  assert.ok(values('said', fieldAt.shown('what')).includes('{look.reason}'));
  assert.ok(!values('hold', fieldAt.input('name')).includes('{look.reason}'));
});

// A list walked: what its command answers, with the columns it declares.
const walked: Definition = {
  flow: 1,
  title: 'x',
  starts: [{ id: 'by-hand', kind: 'hand', next: 'look' }],
  steps: [
    { id: 'look', kind: 'action', command: 'catalog failed', next: 'all' },
    {
      id: 'all', kind: 'each', in: '{look.failed}', first: 'one', next: 'after', steps: [
        { id: 'one', kind: 'tell', show: { what: 'x' } },
      ],
    },
    { id: 'after', kind: 'tell', show: { what: 'x' } },
  ],
};

test('inside an each its item and the item’s columns are listed, after it what it leaves', () => {
  const command = palette.services.flatMap((s) => s.commands).find((c) => c.name === 'catalog failed')!;
  const columns = command.outputs.find((o) => o.path === 'failed')!.columns!;
  assert.ok(columns.length > 0);
  const inside = valuesFor(walked, 'one', fieldAt.shown('what'), palette);
  for (const c of columns) assert.ok(inside.some((v) => v.value === `{item.${c.path}}` && v.label === (c.label || c.path)), c.path);
  // A column is the item's; the item itself and its number stand alone.
  assert.ok(inside.filter((v) => v.value.startsWith('{item.')).every((v) => v.of === 'item'));
  assert.deepEqual(inside.filter((v) => v.value === '{item}' || v.value === '{index}').map((v) => v.of), ['', '']);
  assert.ok(!inside.some((v) => /\{all\.(results|done)\}/.test(v.value)));
  const outside = valuesFor(walked, 'after', fieldAt.shown('what'), palette).map((v) => v.value);
  for (const value of ['{all.results}', '{all.done}', '{all.failed}', '{all.left}']) assert.ok(outside.includes(value), value);
  assert.ok(!outside.some((v) => v.startsWith('{item') || v === '{index}'), outside.join(' '));
});

// A for each in a for each, then a side by side.
const nested: Definition = {
  flow: 1,
  title: 'x',
  starts: [{ id: 'by-hand', kind: 'hand', takes: [{ name: 'term', label: 'search term', type: 'text' }], next: 'look' }],
  steps: [
    { id: 'look', kind: 'action', command: 'catalog failed', next: 'all' },
    {
      id: 'all', kind: 'each', title: 'each failed', in: '{look.failed}', first: 'inner', next: 'both', steps: [
        {
          id: 'inner', kind: 'each', in: '{look.failed}', first: 'again', gives: '{item}', steps: [
            { id: 'again', kind: 'action', command: 'catalog failed', next: 'one' },
            { id: 'one', kind: 'tell', show: { what: 'x' } },
          ],
        },
      ],
    },
    {
      id: 'both', kind: 'parallel', next: 'after', branches: [
        { name: 'left', first: 'l', steps: [{ id: 'l', kind: 'action', command: 'catalog failed' }] },
        { name: 'right', first: 'r', steps: [{ id: 'r', kind: 'action', command: 'catalog failed' }] },
      ],
    },
    { id: 'after', kind: 'tell', show: { what: 'x' } },
  ],
};

test('in a loop in a loop, the outer one’s item is named by the outer loop', () => {
  const inside = valuesFor(nested, 'one', fieldAt.shown('what'), palette);
  const listed = inside.map((v) => v.value);
  for (const value of ['{item}', '{index}', '{all.item}', '{all.index}', '{again.failed}']) assert.ok(listed.includes(value), `${value}: ${listed.join(' ')}`);
  assert.equal(inside.find((v) => v.value === '{all.item}')!.of, 'each failed');
});

test('an item’s parts are the list’s declared ones, then those of the last run’s first entry', () => {
  const text = JSON.stringify({ failed: [{ extra: 1, more: { deep: 2 } }, { later: 3 }] });
  const answers = lastAnswers([{ path: 'look:1', step: 'look', visit: 1, kind: 'action', name: 'x', command: 'catalog failed', state: 'done', began: '2026-03-01T02:00:00Z', answer: { text, size: text.length, cut: false } }]);
  const listed = valuesFor(nested, 'one', fieldAt.shown('what'), palette, answers).map((v) => v.value);
  for (const value of ['{item.extra}', '{item.more.deep}', '{all.item.extra}']) assert.ok(listed.includes(value), `${value}: ${listed.join(' ')}`);
  assert.ok(!listed.includes('{item.later}'));
});

test('what an each keeps names its own steps, the item and its number, and nothing from before', () => {
  const listed = valuesFor(nested, 'all', fieldAt.own('gives'), palette).map((v) => v.value);
  for (const value of ['{item}', '{index}', '{inner.results}']) assert.ok(listed.includes(value), `${value}: ${listed.join(' ')}`);
  assert.ok(!listed.some((v) => /^\{(start|setting|run|look)\./.test(v)), listed.join(' '));
});

test('after a for each come its results and counts, after a side by side the steps of its branches', () => {
  const listed = valuesFor(nested, 'after', fieldAt.shown('what'), palette).map((v) => v.value);
  for (const value of ['{all.done}', '{all.failed}', '{all.left}', '{all.results}', '{l.failed}', '{r.failed}']) assert.ok(listed.includes(value), `${value}: ${listed.join(' ')}`);
  assert.ok(!listed.some((v) => v.startsWith('{again.') || v.startsWith('{item')), listed.join(' '));
});

// A loop over what another loop left.
const over: Definition = {
  flow: 1,
  title: 'x',
  starts: [{ id: 'by-hand', kind: 'hand', takes: [{ name: 'ids', label: 'ids', type: 'text' }], next: 'one' }],
  steps: [
    { id: 'one', kind: 'each', in: '{start.ids}', gives: '{item}', first: 'a', next: 'two', steps: [{ id: 'a', kind: 'tell', show: { what: 'x' } }] },
    { id: 'two', kind: 'each', in: '{one.results}', first: 'b', steps: [{ id: 'b', kind: 'tell', show: { what: 'x' } }] },
  ],
};

test('in a loop over another’s results the parts of an entry are listed, and each may stand', () => {
  const installation = installationOf(palette);
  const listed = valuesFor(over, 'b', fieldAt.shown('what'), palette).map((v) => v.value);
  for (const value of ['{item.value}', '{item.state}', '{item.index}', '{item.reason}']) {
    assert.ok(listed.includes(value), `${value}: ${listed.join(' ')}`);
    const with_ = clone(over);
    (((with_.steps as M[])[1].steps as M[])[0].show as M).what = value;
    assert.deepEqual(check(with_, installation), check(over, installation), value);
  }
});

test('a loop is offered its counts while it goes on, never its results', () => {
  const progress = valuesFor(over, 'two', fieldAt.progress('done'), palette).map((v) => v.value);
  assert.ok(progress.includes('{two.done}'), progress.join(' '));
  assert.ok(!progress.includes('{two.results}'), progress.join(' '));
  const inside = valuesFor(over, 'b', fieldAt.shown('what'), palette).map((v) => v.value);
  assert.ok(!inside.some((v) => v.startsWith('{two.')), inside.join(' '));
});

test('the run’s id and when it began are listed, in a group of the run', () => {
  const listed = valuesFor(flow, 'said', fieldAt.shown('what'), palette);
  assert.deepEqual(listed.slice(-2).map((v) => [v.group, v.value]), [['run', '{run.id}'], ['run', '{run.began}']]);
});

test('a step’s progress may name what the step itself answers, its inputs may not', () => {
  assert.ok(values('again', fieldAt.progress('done')).some((v) => v.startsWith('{again.')));
  assert.ok(!values('again', fieldAt.input('limit')).some((v) => v.startsWith('{again.')));
});

test('what a case is held against is tried as one in a list', () => {
  const choice: Definition = {
    flow: 1,
    title: 'x',
    starts: [{ id: 'by-hand', kind: 'hand', next: 'pick' }],
    steps: [
      { id: 'pick', kind: 'choose', value: 'x', cases: [{ name: 'a', is: ['y'], next: 'look' }] },
      { id: 'look', kind: 'action', command: 'catalog failed' },
    ],
  };
  const listed = valuesFor(choice, 'pick', fieldAt.held(0, 'a', 'is'), palette).map((v) => v.value);
  assert.ok(listed.includes('{run.id}'));
  assert.ok(!listed.some((v) => v.startsWith('{look.')), listed.join(' '));
});

test('what stays with its service is not listed for another’s input', () => {
  const kept = structuredClone(palette);
  kept.services.flatMap((s) => s.commands).find((c) => c.name === 'catalog failed')!.data = ['person'];
  const listed = (p: Palette) => valuesFor(flow, 'hold', fieldAt.input('name'), p).map((v) => v.value);
  assert.ok(listed(palette).includes('{look.failed}'));
  assert.ok(!listed(kept).includes('{look.failed}'));
  assert.ok(listed(kept).includes('{run.id}'));
});

test('a step that is not there has nothing to name', () => {
  assert.deepEqual(valuesFor(flow, 'nowhere', fieldAt.input('limit'), palette), []);
});

test('without a palette the start’s and the parameters’ are listed all the same', () => {
  assert.ok(valuesFor(flow, 'hold', fieldAt.input('name'), null).some((v) => v.value === '{start.term}'));
});

// What the last run of the flow answered, by step and command.
const answered = (command: string, body: unknown, cut = false) => {
  const text = JSON.stringify(body);
  return lastAnswers([{ path: 'look:1', step: 'look', visit: 1, kind: 'action', name: command, command, state: 'done', began: '2026-03-01T02:00:00Z', answer: { text, size: text.length, cut } }]);
};
const fromLook = (answers?: ReturnType<typeof lastAnswers>) =>
  valuesFor(flow, 'hold', fieldAt.input('name'), palette, answers)
    .filter((v) => v.group === 'steps')
    .map((v) => [v.label, v.value]);

test('the last run’s paths come after the declared ones, each once, by its path', () => {
  const declared = fromLook();
  const [first] = palette.services.flatMap((s) => s.commands).find((c) => c.name === 'catalog failed')!.outputs;
  const listed = fromLook(answered('catalog failed', { [first.path]: 1, extra: { count: 2 }, 'no name': 3 }));
  assert.deepEqual(listed, [...declared, ['extra.count', '{look.extra.count}']]);
});

test('a step takes what its id and command answered, and nothing of an answer that is cut', () => {
  const declared = fromLook();
  assert.deepEqual(fromLook(answered('catalog retry', { extra: 1 })), declared);
  assert.deepEqual(fromLook(answered('catalog failed', { extra: 1 }, true)), declared);
});

test('a value may be named of the steps before, never of itself or a later one', () => {
  assert.deepEqual([...stepsBefore(flow, 'again')], ['look', 'hold']);
  assert.deepEqual([...stepsBefore(flow, 'look')], []);
  assert.deepEqual([...stepsBefore(flow, 'nowhere')], []);
});
