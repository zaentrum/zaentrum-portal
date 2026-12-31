// R.C52: what a drawing shows of a run's marks, for the server's answers and for
// runs walked here through flows of the drawing's own model.
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { keyed, visitsOf, type RunMark, type StepRow } from './automationRuns.ts';
import { drawing } from './flow/drawing.ts';
import type { Definition } from './flow/form.ts';
import { allOf, listOf } from './flowList.ts';
import { cameOf, openingStep, ownWords, readAs, redExit, sightOf } from './runDrawing.ts';

const answer = (name: string) => JSON.parse(readFileSync(new URL(`../../server/internal/api/testdata/automations/${name}.json`, import.meta.url), 'utf8')).body;

const AT = Date.parse('2026-03-01T09:00:00Z');
const time = (s: number) => new Date(AT + s * 1000).toISOString();
const mark = (step: string, more: Partial<RunMark> = {}): RunMark => ({ step, times: 1, path: `${step}:1`, state: 'done', began: time(0), ended: time(2), exits: ['next'], ...more });
const run = { start: 'by-hand', began: time(0) };

const flow: Definition = {
  flow: 1,
  starts: [
    { id: 'by-hand', kind: 'hand', next: 'a' },
    { id: 'nightly', kind: 'schedule', next: 'a' },
  ],
  steps: [
    { id: 'a', kind: 'action', command: 'x', next: 'b', failed: 'c', late: 'd' },
    { id: 'b', kind: 'wait', for: '1h', next: 'c' },
    { id: 'c', kind: 'tell', next: 'd' },
    { id: 'd', kind: 'end' },
  ],
};

test('R.C52 the answer of a run that failed: every step it came to marked, every exit it took bright', () => {
  const body = answer('run-drawing-failed');
  const drawn = drawing(body.definition);
  const { cards, taken } = sightOf(drawn, body.marks, { start: body.start, began: body.began }, AT);
  assert.deepEqual([...cards].filter(([, s]) => s.state !== 'unreached').map(([id]) => id).sort(), ['by-hand', ...body.marks.map((m: RunMark) => m.step)].sort());
  for (const c of drawn.connections) {
    const went = c.from === 'by-hand' || body.marks.find((m: RunMark) => m.step === c.from)?.exits.includes(c.exit.replace('case:', ''));
    assert.equal(taken.has(c.id), !!went, c.id);
  }
});

test('R.C52 the mark of each state: its value, and the word alone where there is none', () => {
  const of = (m: Partial<RunMark>) => sightOf(drawing(flow), [mark('a', m)], run, AT + 12_000).cards.get('a')!;
  assert.deepEqual(of({}), { state: 'done', value: '2 s' });
  assert.deepEqual(of({ state: 'failed', ended: time(1) }), { state: 'failed', value: '1 s' });
  assert.deepEqual(of({ state: 'running', ended: undefined }), { state: 'running', value: '12 s' });
  assert.match(of({ state: 'waiting', ended: undefined, until: time(300) }).value!, /^\d\d:05$/);
  assert.deepEqual(of({ state: 'waiting', ended: undefined }), { state: 'waiting' });
  assert.deepEqual(of({ state: 'stopped' }), { state: 'stopped' });
  // On the card a state whose sign isn't its own shows its word; it is heard once.
  assert.deepEqual(ownWords({ state: 'running', value: '12 s' }), { shown: 'running 12 s', heard: 'running, 12 s' });
  assert.deepEqual(ownWords({ state: 'waiting' }), { shown: 'waiting', heard: 'waiting' });
  for (const state of ['done', 'failed', 'unreached']) assert.equal(ownWords({ state, value: '2 s' }), null);
});

test('R.C52 a start: the one that began the run shows when, its connection bright once a step began', () => {
  const none = sightOf(drawing(flow), [], run, AT);
  assert.equal(none.cards.get('by-hand')!.state, 'done');
  assert.match(none.cards.get('by-hand')!.value!, /^\d\d:00$/);
  assert.equal(none.cards.get('nightly')!.state, 'unreached');
  assert.equal(none.taken.size, 0);
  assert.deepEqual([...sightOf(drawing(flow), [mark('a', { exits: [] })], run, AT).taken], ['by-hand:next']);
});

test('R.C52 a mark of no step and an exit no step has draw nothing', () => {
  const { cards, taken } = sightOf(drawing(flow), [mark('gone'), mark('a', { exits: ['otherwise'] })], run, AT);
  assert.equal(cards.has('gone'), false);
  assert.deepEqual([...taken], ['by-hand:next']);
  assert.deepEqual([redExit('failed'), redExit('late'), redExit('next')], [true, true, false]);
});

test('R.C52 a row of the flow’s list: its card’s mark, how often past once, and the exits the run took', () => {
  const entries = allOf(listOf(flow));
  const marks = [mark('a', { exits: ['late'] }), mark('b', { times: 3, state: 'failed', exits: [] })];
  const sight = sightOf(drawing(flow), marks, run, AT);
  const of = (id: string) => {
    const { exits, ...rest } = cameOf(entries.find((e) => e.id === id)!, sight, marks, run);
    return { ...rest, exits: exits.map((x) => x.name) };
  };
  assert.deepEqual(of('a'), { state: 'done', value: '2 s', exits: ['late'] });
  assert.deepEqual(of('b'), { state: 'failed', value: '2 s', times: 3, exits: [] });
  assert.deepEqual(of('c'), { state: 'unreached', exits: [] });
  assert.equal(of('by-hand').state, 'done');
  // A loop's row has its counts.
  const body = answer('run-each-stopped');
  const listed = cameOf(allOf(listOf(body.definition)).find((e) => e.id === 's1')!, sightOf(drawing(body.definition), body.marks, run, AT), body.marks, run);
  assert.deepEqual([listed.value, listed.counted], ['1 done · 1 failed', true]);
  assert.deepEqual(of('by-hand').exits, ['next']);
  assert.deepEqual(of('nightly'), { state: 'unreached', exits: [] });
  // Before the first step the start's exit isn't taken.
  assert.deepEqual(cameOf(entries[0], sightOf(drawing(flow), [], run, AT), [], run).exits, []);
});

test('R.C52 the step selected at the opening: the one that failed, else the one the run is at, else the last', () => {
  const row = (step: string, state: string, n: number): StepRow => ({ path: `${step}:${n}`, step, visit: n, kind: 'action', name: step, state, began: time(n) });
  // The newest first.
  const rows = (...list: StepRow[]) => keyed(visitsOf(list));
  const drawn = drawing(flow);
  const walked = rows(row('d', 'done', 3), row('b', 'failed', 2), row('a', 'done', 1));
  assert.equal(openingStep('failed', walked, drawn), 'b');
  assert.equal(openingStep('done', walked, drawn), 'd');
  assert.equal(openingStep('waiting', rows(row('b', 'waiting', 2), row('a', 'done', 1)), drawn), 'b');
  assert.equal(openingStep('done', rows(row('gone', 'done', 2), row('a', 'done', 1)), drawn), 'a');
  assert.equal(openingStep('waiting', [], drawn), null);
  // A step that is paused is where the run is, as one that waits.
  assert.equal(openingStep('paused', rows(row('d', 'done', 3), row('b', 'paused', 2)), drawn), 'b');
  // The marks have the steps a page of rows no longer reaches.
  const held = [mark('a', { state: 'failed', began: time(1) }), mark('gone', { began: time(5) }), mark('c', { began: time(3) }), mark('d', { began: time(4) })];
  assert.equal(openingStep('failed', rows(row('d', 'done', 3)), drawn, held), 'a');
  assert.equal(openingStep('done', [], drawn, held), 'd');
  assert.equal(openingStep('running', [], drawn, [mark('a', { state: 'paused' }), mark('c', { began: time(3) })]), 'a');
  // Of several that failed the newest, an end only where no other did.
  assert.equal(openingStep('failed', [], drawn, [mark('a', { state: 'failed', began: time(1) }), mark('c', { state: 'failed', began: time(2) }), mark('d', { state: 'failed', began: time(3) })]), 'c');
  assert.equal(openingStep('done', [], drawn, []), null);
});

test('R.C52 a step is read anew only where its path, state, end or count changed', () => {
  const a = mark('a');
  assert.equal(readAs(a), readAs({ ...a, reason: 'refused', until: time(9), exits: ['late'] }));
  for (const other of [{ path: 'a:2' }, { state: 'failed' }, { ended: time(3) }, { times: 2 }]) assert.notEqual(readAs(a), readAs({ ...a, ...other }));
  // Of the run inside it, how it stands and what it waits for.
  const inner = { id: 'i', automation: 'own.copy', version: 1, state: 'waiting', waitsFor: 'place' };
  for (const other of [{ state: 'done' }, { waitsFor: 'fact' }]) assert.notEqual(readAs({ ...a, inner }), readAs({ ...a, inner: { ...inner, ...other } }));
});

// A seeded source, so that a run that fails here fails again.
function random(seed: number) {
  return (n: number) => {
    seed = (seed * 48271) % 2147483647;
    return seed % n;
  };
}

test('R.C52 200 random runs: the steps marked and the connections bright are those of the log', () => {
  let brightAll = 0;
  for (let seed = 1; seed <= 200; seed++) {
    const next = random(seed * 7919);
    const count = 2 + next(12);
    const to = () => (next(5) === 0 ? undefined : `s${next(count)}`);
    const steps = Array.from({ length: count }, (_, i) => {
      if (next(3) === 0) return { id: `s${i}`, kind: 'choose', value: '1', cases: [{ name: 'again', least: 1, next: to() }], otherwise: to() };
      return { id: `s${i}`, kind: 'action', command: 'x', next: to(), failed: to(), late: to() };
    });
    const definition: Definition = { flow: 1, starts: [{ id: 'by-hand', kind: 'hand', next: 's0' }, { id: 'nightly', kind: 'schedule', next: 's0' }], steps };
    const drawn = drawing(definition);
    // The log of a walk: which step was entered, and the exit it left by.
    const log: { step: string; exit?: string }[] = [];
    let at: string | undefined = next(8) === 0 ? undefined : 's0';
    while (at && log.length < 30) {
      const step = steps.find((s) => s.id === at)! as Record<string, unknown>;
      const ways: [string, unknown][] =
        step.kind === 'choose' ? [['again', (step.cases as { next?: string }[])[0].next], ['otherwise', step.otherwise]] : [['next', step.next], ['failed', step.failed], ['late', step.late]];
      const [exit, target] = ways[next(ways.length)];
      const last = log.length === 29 || next(10) === 0;
      log.push({ step: at, ...(last ? null : { exit }) });
      at = last ? undefined : (target as string | undefined);
    }
    const marks = [...new Set(log.map((l) => l.step))].map((step) =>
      mark(step, { times: log.filter((l) => l.step === step).length, exits: [...new Set(log.filter((l) => l.step === step).flatMap((l) => l.exit ?? []))] }),
    );
    const { cards, taken } = sightOf(drawn, marks, run, AT);
    for (const s of steps) assert.equal(cards.get(s.id)!.state !== 'unreached', log.some((l) => l.step === s.id), `seed ${seed} ${s.id}`);
    for (const c of drawn.connections) {
      const went = c.from === 'by-hand' ? log.length > 0 : log.some((l) => l.step === c.from && l.exit === c.exit.replace('case:', ''));
      assert.equal(taken.has(c.id), went, `seed ${seed} ${c.id}`);
      if (went) brightAll++;
    }
  }
  assert.ok(brightAll > 200);
});
