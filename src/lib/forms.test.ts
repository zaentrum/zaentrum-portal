import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import test from 'node:test';
import { entries, fieldsOf, type Definition, type M } from './flow/form.ts';
import { parse } from './flow/read.ts';
import { codeOf, controlsOf, cronOf, everyOf, FLOW_CONTROLS, leftOver, levelOf, lineControls, pathOf, readScalar, renamed, runsNow, showScalar, zonedText } from './forms.ts';

const nested: Definition = {
  flow: 1,
  title: 'x',
  starts: [{ id: 'by-hand', kind: 'hand', next: 'loop' }],
  steps: [
    { id: 'loop', kind: 'each', title: 'every one', steps: [{ id: 'inner', kind: 'tell' }, { id: 'after', kind: 'end' }] },
    { id: 'both', kind: 'parallel', branches: [{ name: 'left', steps: [{ id: 'one', kind: 'tell' }] }] },
  ],
};

test('a time of the server’s is said by the clock it was written in', () => {
  // Not the browser’s zone, and the hour a browser’s own clocks skip too.
  assert.equal(zonedText('2026-03-02T03:00:00+01:00'), '2 March 2026, 03:00');
  assert.equal(zonedText('2026-03-29T02:30:00+05:30'), '29 March 2026, 02:30');
  assert.equal(zonedText('2026-12-31T23:05:00Z'), '31 December 2026, 23:05');
  assert.equal(zonedText('soon'), 'soon');
});

test('a start and a step have the path their problems and remarks use', () => {
  assert.equal(pathOf(nested, 'by-hand'), 'starts/by-hand');
  assert.equal(pathOf(nested, 'loop'), 'steps/loop');
  assert.equal(pathOf(nested, 'inner'), 'steps/loop/steps/inner');
  assert.equal(pathOf(nested, 'one'), 'steps/both/branches/left/steps/one');
  assert.equal(pathOf(nested, 'nowhere'), '');
});

test('an exit may lead to the other steps of its level, a start to the top ones', () => {
  assert.deepEqual(levelOf(nested, 'by-hand'), [{ id: 'loop', title: 'every one' }, { id: 'both', title: 'both' }]);
  assert.deepEqual(levelOf(nested, 'inner'), [{ id: 'after', title: 'after' }]);
  assert.deepEqual(levelOf(nested, 'loop'), [{ id: 'both', title: 'both' }]);
});

test('every day, week and month at one time is read, and written the same', () => {
  for (const [cron, every] of [
    ['0 3 * * *', { every: 'day', time: '03:00' }],
    ['30 23 * * 1', { every: 'week', time: '23:30', on: 1 }],
    ['5 0 28 * *', { every: 'month', time: '00:05', on: 28 }],
  ] as const) {
    assert.deepEqual(everyOf(cron), every);
    assert.equal(cronOf({ on: 0, ...every } as Parameters<typeof cronOf>[0]), cron);
  }
});

test('any other written schedule is other', () => {
  for (const cron of ['*/5 * * * *', '0 3 * 1 *', '0 3 1 * 1', '0 24 * * *', '0 3 29 * *', '0 3 * * 7', '', '0 3 * *']) {
    assert.deepEqual(everyOf(cron), { every: 'other' }, cron);
  }
});

test('a renamed entry of a map stays where it stood', () => {
  assert.deepEqual(Object.keys(renamed({ a: 1, b: 2, c: 3 }, 'b', 'z')), ['a', 'z', 'c']);
});

test('a typed line is a number or a yes and no where the code would write it so, a text in quotes a text', () => {
  for (const [typed, value] of [
    ['12', 12], ['-1.5', -1.5], ['0', 0], ['true', true], ['false', false],
    ['007', '007'], ['1e3', '1e3'], ['1.50', '1.50'], ['-0', '-0'], ['', ''], ['90000000000000000', '90000000000000000'],
    ['"12"', '12'], ['"true"', 'true'], ['""a""', '"a"'], ['"', '"'], ['say "hi"', 'say "hi"'],
  ] as const) assert.equal(readScalar(typed), value, typed);
});

test('a value shows as it reads back: a text that would else be another in quotes', () => {
  for (const [value, line] of [[5, '5'], ['5', '"5"'], [true, 'true'], ['false', '"false"'], ['abc', 'abc'], ['', ''], ['"a"', '""a""'], ['1.50', '1.50']] as const) {
    assert.equal(showScalar(value), line);
    assert.equal(readScalar(line), value, line);
  }
});

// Every field of the table, on every kind that there is and one that isn't: it
// has a control, is read as code, or stands below to be taken out.
const holding = (type: string, kind: string): M => ({ ...Object.fromEntries(fieldsOf(type).map((f) => [f.name, 'x'])), kind });
const kindsOf = (type: string) => [...fieldsOf(type).find((f) => f.name === 'kind')!.form.slice('word:'.length).split('|'), 'made-up'];

test('no field of a start or a step is lost, whatever its kind', () => {
  for (const start of [true, false]) {
    const type = start ? 'start' : 'step';
    for (const kind of kindsOf(type)) {
      for (const wait of [true, false]) {
        const entry = holding(type, kind);
        delete entry.fact;
        const { controls, code } = controlsOf(entry, start, wait);
        const left = leftOver(type, entry, [...controls, ...code]);
        for (const name of Object.keys(entry)) assert.equal([controls, code, left].filter((list) => list.includes(name)).length, 1, `${type} ${kind}: ${name}`);
        // A control stands only for what the kind uses.
        for (const name of controls) {
          const field = fieldsOf(type).find((f) => f.name === name);
          if (!field || field.takes === '' || ['next', 'yes', 'no', 'otherwise', 'late', 'failed', 'steps', 'branches'].includes(name)) continue;
          assert.ok(field.takes.split(' ').includes(kind), `${type} ${kind}: ${name}`);
        }
        // And every field a kind with a form uses has one, but what another kind of waiting uses.
        if (runsNow(entry, start)) {
          for (const field of fieldsOf(type)) {
            if (!field.takes.split(' ').includes(kind) || (field.name === 'until-done' && !wait)) continue;
            if (kind === 'wait' && ['for', 'fact', 'where', 'limit'].includes(field.name)) continue;
            assert.ok(controls.includes(field.name), `${type} ${kind} has no control for ${field.name}`);
          }
        }
      }
    }
  }
});

// The flow the browser opens every form of holds every kind and every field.
test('the flow of every field reads without a fault and holds them all', () => {
  const read = parse(readFileSync(new URL('../../browser/vectors/every-field.yaml', import.meta.url), 'utf8'));
  assert.equal(read.fault, undefined, JSON.stringify(read.fault));
  const found = new Map<string, Set<string>>();
  const see = (type: string, o: unknown) => {
    const set = found.get(type) ?? new Set<string>();
    found.set(type, set);
    for (const name of Object.keys(o as M)) set.add(name);
  };
  const d = read.definition as Definition;
  see('flow', d);
  for (const p of entries(d.parameters)) see('parameter', p);
  for (const s of entries(d.starts)) {
    see('start', s);
    for (const t of entries(s.takes)) see('take', t);
  }
  const kinds = { start: new Set(entries(d.starts).map((s) => s.kind)), step: new Set<unknown>() };
  const walk = (list: unknown) => {
    for (const s of entries(list)) {
      see('step', s);
      kinds.step.add(s.kind);
      for (const c of entries(s.cases)) see('case', c);
      walk(s.steps);
      for (const b of entries(s.branches)) walk(b.steps);
    }
  };
  walk(d.steps);
  for (const type of ['flow', 'parameter', 'take', 'start', 'step', 'case']) {
    const names = fieldsOf(type).map((f) => f.name).filter((n) => !(type === 'flow' && n === 'layout'));
    assert.deepEqual(names.filter((n) => !found.get(type)!.has(n)), [], type);
  }
  for (const type of ['start', 'step'] as const) {
    const all = fieldsOf(type).find((f) => f.name === 'kind')!.form.slice('word:'.length).split('|');
    assert.deepEqual(all.filter((k) => !kinds[type].has(k)), [], type);
  }
});

test('what a form has no control for is left over, in the order of the table', () => {
  const entry = { id: 'a', kind: 'choose', value: 'x', limit: '1d', cases: [], gives: 'x', next: 'b' };
  const { controls } = controlsOf(entry, false);
  assert.deepEqual(leftOver('step', entry, controls), ['gives', 'limit']);
  assert.deepEqual(leftOver('step', { id: 'a', kind: 'action', command: 'c', 'until-done': true }, controlsOf({ id: 'a', kind: 'action' }, false, false).controls), ['until-done']);
  // Of a start the server doesn't run, what it takes is left over.
  assert.deepEqual(leftOver('start', { id: 'a', kind: 'flow', takes: [] }, controlsOf({ id: 'a', kind: 'flow' }, true, false, { starts: ['hand'], steps: [] }).controls), ['takes']);
  assert.deepEqual(leftOver('start', { id: 'a', kind: 'flow', takes: [] }, controlsOf({ id: 'a', kind: 'flow' }, true).controls), []);
  assert.deepEqual(leftOver('start', { id: 'a', kind: 'hand', takes: [], cron: 'x' }, controlsOf({ id: 'a', kind: 'hand' }, true).controls), ['cron']);
  assert.deepEqual(leftOver('take', { name: 'n', labels: {}, values: [] }, lineControls({ type: 'int' })), ['labels', 'values']);
  assert.deepEqual(leftOver('parameter', { name: 'n', least: 1, most: 2 }, lineControls({ type: 'bool' })), ['least', 'most']);
  assert.deepEqual(leftOver('parameter', { name: 'n', least: 1 }, lineControls({ type: 'text' })), ['least']);
  assert.deepEqual(leftOver('case', { name: 'a', is: [], set: true, next: 'b' }, ['name', 'next', 'is']), ['set']);
  assert.deepEqual(leftOver('flow', { flow: 1, title: 'x', titles: {}, campaign: true, layout: {} }, FLOW_CONTROLS), ['titles', 'campaign']);
});

test('a wait has a form for a time, a time of day and a fact', () => {
  assert.equal(runsNow({ id: 'a', kind: 'wait', for: '1m' }, false), true);
  assert.equal(runsNow({ id: 'a', kind: 'wait', until: '06:00' }, false), true);
  assert.equal(runsNow({ id: 'a', kind: 'wait', fact: 'catalog.added' }, false), true);
});

test('a kind the forms have no control for is read as the code has it', () => {
  const entry = { id: 'ok', kind: 'model', title: 'ask', next: 'x', question: 'go?', limit: '30s' };
  const lines = codeOf(entry, controlsOf(entry, false).code);
  assert.ok(lines.includes('question: '), lines);
  assert.ok(lines.includes('limit: 30s'), lines);
  assert.ok(!/\bid:|kind:|title:|next:/.test(lines), lines);
  assert.equal(codeOf({ id: 'x', kind: 'end' }, []), '');
});
