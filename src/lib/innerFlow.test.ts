// R.C48, R.C50: an automation inside another and a start by a failure, as the
// editor offers, adds, checks and shows them, and as a run's page leads from one
// run to the other.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { otherRunOf, reasonWord, type RunPage } from './automationRuns.ts';
import { problemWord, words } from './automationsWords.ts';
import { listOf } from './flowList.ts';
import { type Definition, type M } from './flow/form.ts';
import { parse } from './flow/read.ts';
import { write } from './flow/write.ts';
import { controlsOf, runsNow } from './forms.ts';
import { fieldAt, namer, valuesFor } from './from.ts';
import { offered, problemsOf, type Palette, type PaletteTake } from './palette.ts';
import { added, entryFor, groupsOf, kindOfItem } from './steps.ts';

const takes: PaletteTake[] = [
  { name: 'title', type: 'text', label: 'A title' },
  { name: 'count', type: 'int', default: 3, least: 1, most: 9 },
];
const palette: Palette = {
  services: [], points: [], facts: [], adapters: [], leftOut: [], noAnswer: [],
  starts: ['hand', 'schedule', 'fact', 'flow', 'failed'], steps: ['action', 'wait', 'tell', 'flow', 'end'],
  automations: [
    { name: 'own.inner', title: 'An inner one', takes, runs: [] },
    { name: 'own.self', title: 'This one', takes: [], runs: [] },
    { name: 'own.back', title: 'Back again', takes: [], runs: ['own.inner', 'own.self'] },
    { name: 'platform.plain', takes: [], runs: ['own.inner'] },
  ],
};
// A server from before them.
const older: Palette = { ...palette, starts: ['hand', 'schedule', 'fact'], steps: ['action', 'wait', 'tell', 'end'], automations: [] };

const flow = (step: M, start: M = { id: 's', kind: 'hand' }): Definition => ({ flow: 1, title: 'x', starts: [{ ...start, next: 'a' }], steps: [{ id: 'a', ...step }] });
const problems = (d: Definition, of: Palette = palette) => problemsOf(d, parse(write(d)).lines, of).map((p) => `${p.path} ${p.code}`);

test('R.C48 the palette offers the automations a step may run, none that is it or leads back to it', () => {
  assert.deepEqual(offered(palette, 'own.self').map((a) => a.name), ['own.inner', 'platform.plain']);
  assert.deepEqual(offered(older, 'own.self'), []);
  const group = (of: Palette, search = '') => groupsOf(of, search, 'own.self').find((g) => g.key === 'automations');
  assert.equal(group(palette)!.title, words.title);
  assert.deepEqual(group(palette)!.items.map((l) => [l.label, l.name]), [['An inner one', 'own.inner'], ['platform.plain', 'platform.plain']]);
  // By its title, its full name and the group's title.
  assert.deepEqual(group(palette, 'inner one')!.items.map((l) => l.name), ['own.inner']);
  assert.deepEqual(group(palette, 'platform.pl')!.items.map((l) => l.name), ['platform.plain']);
  assert.equal(group(palette, 'automations')!.items.length, 2);
  assert.equal(group(older), undefined);
  // The kind alone is not listed: a step of it is added by the automation.
  assert.ok(!groupsOf(palette).find((g) => g.key === 'flow')!.items.some((l) => l.key === 'step:flow'));
  const item = group(palette)!.items[0].item;
  assert.equal(kindOfItem(item), 'flow');
  assert.deepEqual(entryFor(flow({ kind: 'end' }), item), { id: 'inner', kind: 'flow', flow: 'own.inner' });
  assert.equal((added(flow({ kind: 'end', outcome: 'done' }), item, null).definition.steps as M[]).length, 2);
});

test('R.C48 the check in the browser holds a step to what the automation takes now', () => {
  assert.deepEqual(problems(flow({ kind: 'flow', flow: 'own.inner', with: { title: 'x' } })), []);
  assert.deepEqual(problems(flow({ kind: 'flow', flow: 'own.inner', with: { more: 1 } })), ['steps/a/with/more no-such-input', 'steps/a/with/title missing']);
  assert.deepEqual(problems(flow({ kind: 'flow', flow: 'own.gone' })), ['steps/a/flow no-automation']);
  // A server from before them says not yet, and nothing of which there are.
  assert.deepEqual(problems(flow({ kind: 'flow', flow: 'own.gone' }), older), ['steps/a/kind not-yet']);
});

test('R.C48 a value written out is held to the input’s type, choices and range', () => {
  const of = (type: PaletteTake['type'], more: Partial<PaletteTake> = {}): PaletteTake => ({ name: 'n', type, ...more });
  const cases: [PaletteTake, unknown, ('form' | 'range' | 'missing')?][] = [
    [of('int'), 4], [of('int'), '4', 'form'], [of('int'), 1.5, 'form'], [of('int', { least: 1, most: 9 }), 10, 'range'], [of('int', { least: 1 }), 0, 'range'],
    [of('int'), 2 ** 53, 'range'],
    // As a parameter's default: out of a hundred is no percentage.
    [of('percent'), 100], [of('percent'), 101, 'form'],
    [of('bool'), false], [of('bool'), 'no', 'form'],
    [of('choice', { values: ['a', 'b'] }), 'b'], [of('choice', { values: ['a'] }), 'b', 'range'], [of('choice', { values: ['a'] }), 1, 'form'],
    [of('duration'), '2h'], [of('duration'), 'soon', 'form'], [of('duration', { most: '1h' }), '2h', 'range'],
    [of('time'), '06:00'], [of('time'), '24:00', 'form'],
    [of('text'), 'x'], [of('text'), 1, 'form'], [of('text', { most: 2 }), 'abc', 'range'], [of('text'), 'a\tb', 'range'], [of('text'), 'x'.repeat(201), 'range'],
    [of('text', { most: 4 }), '{{ab}}'], [of('int'), null, 'missing'],
    // Not written out, or a value from before: a run knows what it is.
    [of('text'), undefined, 'missing'], [of('int'), '{start.count}'], [of('text', { most: 1 }), 'of {run.id}'],
  ];
  for (const [take, value, want] of cases) {
    const one: Palette = { ...palette, automations: [{ name: 'own.one', takes: [take] }] };
    const step: M = { kind: 'flow', flow: 'own.one', ...(value === undefined ? null : { with: { n: value } }) };
    const d: Definition = { flow: 1, title: 'x', starts: [{ id: 's', kind: 'hand', next: 'a' }], steps: [{ id: 'a', ...step }] };
    const found = problemsOf(d, new Map(), one).filter((p) => p.path === 'steps/a/with/n').map((p) => p.code);
    assert.deepEqual(found, want ? [want] : [], `${take.type} ${JSON.stringify(value)}`);
  }
});

test('R.C48 R.C50 the new kinds have forms, but not with a server from before them', () => {
  const fields = ['flow', 'with', 'limit', 'retry', 'progress', 'next', 'late', 'failed', 'takes', 'of'];
  const has = (entry: M, start: boolean, of?: Palette | null) => controlsOf(entry, start, false, of).controls.filter((c) => fields.includes(c)).sort();
  assert.deepEqual(has({ kind: 'flow' }, false, palette), ['failed', 'flow', 'late', 'limit', 'next', 'progress', 'retry', 'with']);
  assert.deepEqual(has({ kind: 'flow' }, true, palette), ['next', 'takes']);
  assert.deepEqual(has({ kind: 'failed' }, true, palette), ['next', 'of']);
  // Nothing heard of the server: the forms stand.
  assert.ok(runsNow({ kind: 'flow' }, false, null) && runsNow({ kind: 'failed' }, true));
  for (const [entry, start] of [[{ kind: 'flow' }, false], [{ kind: 'flow' }, true], [{ kind: 'failed' }, true]] as [M, boolean][]) {
    assert.equal(runsNow(entry, start, older), false);
    assert.ok(!has(entry, start, older).includes('takes') && !has(entry, start, older).includes('flow'));
  }
  // What an older server can't run stands as the code has it.
  assert.deepEqual(controlsOf({ id: 'a', kind: 'flow', flow: 'own.inner' }, false, false, older).code.includes('flow'), true);
  assert.equal(runsNow({ kind: 'hand' }, true, older), true);
});

test('R.C50 a failure’s start gives the run that failed, and a flow step its run and state', () => {
  const failed = flow({ kind: 'tell', show: { x: '' } }, { id: 's', kind: 'failed', of: ['own.inner'] });
  const start = valuesFor(failed, 'a', fieldAt.shown('x'), palette).filter((v) => v.group === 'start');
  assert.deepEqual(start.map((v) => [v.label, v.value]), [
    ['run', '{start.run}'], ['automation', '{start.automation}'], ['reason', '{start.reason}'], ['step', '{start.step}'], ['ended', '{start.ended}'],
  ]);
  // A start by hand has none of them.
  assert.deepEqual(valuesFor(flow({ kind: 'tell', show: { x: '' } }), 'a', fieldAt.shown('x'), palette).filter((v) => v.group === 'start'), []);
  const after: Definition = {
    flow: 1, title: 'x', starts: [{ id: 's', kind: 'hand', next: 'i' }],
    steps: [
      { id: 'i', kind: 'flow', title: 'inside', flow: 'own.inner', with: { title: 'x' }, next: 'a', failed: 'f' },
      { id: 'a', kind: 'tell', show: { x: '' } },
      { id: 'f', kind: 'tell', show: { x: '' } },
    ],
  };
  const of = (id: string) => valuesFor(after, id, fieldAt.shown('x'), palette).filter((v) => v.group === 'steps').map((v) => v.value);
  assert.deepEqual(of('a'), ['{i.run}', '{i.state}']);
  assert.deepEqual(of('f'), ['{i.run}', '{i.state}', '{i.reason}']);
  // The step itself has neither to count its own progress by.
  const own = valuesFor(after, 'i', fieldAt.progress('done'), palette).filter((v) => v.group === 'steps').map((v) => v.value);
  assert.deepEqual(own, []);
  // The list says the full name the step runs, and of which a failure starts.
  assert.deepEqual(listOf(after, namer(after, palette))[1].calls, ['own.inner']);
  assert.deepEqual(listOf(failed)[0].calls, ['own.inner']);
});

test('R.C48 R.C50 a run leads to the run it is inside, or to the one that failed', () => {
  const run = (over: Partial<RunPage>) => ({ startKind: 'hand', ...over }) as RunPage;
  assert.equal(otherRunOf(run({})), null);
  assert.deepEqual(otherRunOf(run({ startKind: 'flow', outer: { id: 'r1', automation: 'own.outer' } })), { id: 'r1', name: 'own.outer', there: true });
  // Gone: named, with nothing to lead to.
  assert.deepEqual(otherRunOf(run({ startKind: 'flow', outer: { id: 'r1' } })), { id: 'r1', name: 'r1', there: false });
  const input = { text: '{"run":"r2","automation":"own.fails"}', size: 36, cut: false };
  assert.deepEqual(otherRunOf(run({ startKind: 'failed', failedRun: { id: 'r2', automation: 'own.fails' }, input })), { id: 'r2', name: 'own.fails', there: true });
  assert.deepEqual(otherRunOf(run({ startKind: 'failed', failedRun: { id: 'r2' }, input })), { id: 'r2', name: 'own.fails', there: false });
  // Not kept any more: what the run was given names it.
  assert.deepEqual(otherRunOf(run({ startKind: 'failed', input })), { id: 'r2', name: 'own.fails', there: false });
  assert.equal(otherRunOf(run({ startKind: 'failed', input: { ...input, cut: true } })), null);
  // A start of another kind leads nowhere, whatever it was given.
  assert.equal(otherRunOf(run({ input })), null);
  assert.equal(reasonWord('outer-ended'), 'outer run: ended');
  assert.equal(problemWord('goes-round'), 'automation: in a circle');
  assert.equal(problemWord('too-deep'), 'automation: over five deep');
});
