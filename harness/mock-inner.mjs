// An automation inside another (R.C48) and a start by a failure (R.C50), with
// ?inner=1: the automations a step may run, as the palette holds them, what
// the server alone says of a draft, rows of the list, and runs that are inside
// others or were begun by a failure. The server's answer files hold none.

// What a step may run: what each takes, and every automation it leads to.
export const AUTOMATIONS = [
  {
    name: 'own.copy',
    title: 'copy a title',
    runs: [],
    takes: [
      { name: 'item', type: 'text' },
      { name: 'batch', type: 'int', default: 10, least: 1, most: 200 },
      { name: 'kind', type: 'choice', values: ['movie', 'series'], default: 'movie' },
      { name: 'force', type: 'bool', default: false },
      { name: 'after', type: 'duration', default: '1h' },
    ],
  },
  { name: 'own.note', title: 'note the night', runs: [], takes: [] },
  { name: 'own.deep', title: 'a long chain', runs: ['own.note'], takes: [] },
  // Leads to the draft, so a step of it may not run this one.
  { name: 'own.back', title: 'leads back', runs: ['own.mine'], takes: [] },
];

const row = (name, title, state) => ({ name, title, from: 'own', version: 1, newer: null, draft: false, state, fills: [], pausedBy: [], approvedBy: 'first', approvedOn: '2026-03-01T09:00:00Z' });
export const ROWS = [row('own.copy', 'copy a title', 'on'), row('own.whole', 'whole night', 'on'), row('own.gone', 'gone', 'removed')];

// The server alone says a circle and a chain over five deep.
const SERVER = { 'own.back': 'goes-round', 'own.deep': 'too-deep' };
export const serverProblems = (definition, lines) =>
  (definition?.steps ?? [])
    .filter((s) => s.kind === 'flow' && SERVER[s.flow])
    .map((s) => {
      const path = `steps/${s.id}/flow`;
      return { path, code: SERVER[s.flow], line: lines?.[path] ?? 1 };
    });

// ─── runs ────────────────────────────────────────────────────────────────────
export const innerId = (n) => String(n).padStart(32, '0');
const at = (s) => `2026-03-01T09:00:${String(s).padStart(2, '0')}Z`;
const text = (value) => {
  const t = JSON.stringify(value);
  return { text: t, size: t.length, cut: false };
};
const run = (n, automation, title, facts) => ({
  automation,
  title,
  id: innerId(n),
  version: 1,
  start: 'by-hand',
  startKind: 'hand',
  startedBy: 'first',
  startedByLine: 'first',
  began: at(0),
  state: 'done',
  ended: at(30),
  input: text({}),
  ...facts,
});
const step = (id, kind, n, facts) => ({ path: `${id}:1`, step: id, visit: 1, kind, name: id, state: 'done', began: at(n), ended: at(n + 1), exit: 'next', number: n, ...facts });
const flowStep = (id, n, inner, facts) =>
  step(id, 'flow', n, { name: inner.automation, automation: inner.automation, inner, answer: text({ run: inner.id, state: inner.state }), ...facts });
const inner = (n, automation, facts) => ({ id: innerId(n), automation, version: 1, ...facts });
const waiting = { state: 'waiting', ended: undefined, exit: undefined };
const with_ = { item: 't1' };

// The flow of a run, with the steps in a row, and their marks from the rows,
// which are newest first: a mark holds what the step's newest row says, the run
// inside it among that.
const markOf = (r, times = 1) => ({ step: r.step, times, path: r.path, state: r.state, began: r.began, ended: r.ended, exits: r.exit ? [r.exit] : [], inner: r.inner });
const drawn = (body, definition) => {
  const steps = [...new Set(body.steps.map((r) => r.step))];
  return {
    ...body,
    total: body.steps.length,
    definition,
    marks: steps.map((id) => {
      const rows = body.steps.filter((r) => r.step === id);
      return markOf(rows[0], rows.length);
    }),
  };
};
const inRow = (steps) => steps.map((s, i) => (i + 1 < steps.length ? { ...s, next: steps[i + 1].id } : s));
const flowOf = (steps, starts = [{ id: 'by-hand', kind: 'hand' }]) => ({ flow: 1, starts: starts.map((s) => ({ ...s, next: steps[0].id })), steps: inRow(steps) });
const copies = (id, title) => ({ id, kind: 'flow', flow: 'own.copy', ...(title ? { title } : null), with: with_ });
const held = (id) => ({ id, kind: 'action', command: 'catalog hold', with: { id: 't1' } });
const holds = (n, facts) => step('hold', 'action', n, { name: 'catalog hold', command: 'catalog hold', ...facts });

const RUNS = [
  // Waits for the third run inside it; the first one's run is gone.
  drawn(
    run(101, 'own.whole', 'whole night', {
      state: 'waiting',
      ended: undefined,
      waitsFor: 'flow',
      steps: [
        flowStep('third', 5, inner(103, 'own.copy', { state: 'waiting', waitsFor: 'place' }), waiting),
        flowStep('second', 3, inner(102, 'own.copy', { state: 'done' }), { title: 'second copy' }),
        flowStep('first', 1, inner(199, 'own.copy', {})),
      ],
    }),
    flowOf([copies('first'), copies('second', 'second copy'), copies('third')]),
  ),
  drawn(
    run(102, 'own.copy', 'copy a title', {
      start: 'from-flow',
      startKind: 'flow',
      startedBy: undefined,
      startedByLine: 'flow',
      outer: { id: innerId(101), automation: 'own.whole', path: 'second:1' },
      steps: [holds(3)],
    }),
    flowOf([held('hold')], [{ id: 'from-flow', kind: 'flow' }]),
  ),
  run(103, 'own.copy', 'copy a title', {
    start: 'from-flow',
    startKind: 'flow',
    startedBy: undefined,
    startedByLine: 'flow',
    state: 'waiting',
    ended: undefined,
    waitsFor: 'place',
    outer: { id: innerId(101), automation: 'own.whole', path: 'third:1' },
    steps: [],
    total: 0,
  }),
  // Begun by the failure of 105.
  drawn(
    run(104, 'own.tell-failure', 'tell of a failure', {
      start: 'on-failure',
      startKind: 'failed',
      startedBy: undefined,
      startedByLine: 'failed',
      failedRun: { id: innerId(105), automation: 'own.whole' },
      input: text({ run: innerId(105), automation: 'own.whole', reason: 'flow-failed', step: 'first', ended: at(9) }),
      steps: [holds(1)],
    }),
    flowOf([held('hold')], [{ id: 'on-failure', kind: 'failed' }]),
  ),
  drawn(
    run(105, 'own.whole', 'whole night', {
      state: 'failed',
      reason: 'flow-failed',
      steps: [flowStep('first', 1, inner(107, 'own.copy', { state: 'failed', reason: 'refused' }), { state: 'failed', exit: undefined, reason: 'flow-failed' })],
    }),
    flowOf([copies('first')]),
  ),
  drawn(
    run(106, 'own.whole', 'whole night', {
      state: 'waiting',
      ended: undefined,
      waitsFor: 'flow',
      steps: [flowStep('first', 1, inner(103, 'own.copy', { state: 'paused' }), waiting)],
    }),
    flowOf([copies('first')]),
  ),
  drawn(
    run(107, 'own.copy', 'copy a title', {
      start: 'from-flow',
      startKind: 'flow',
      startedBy: undefined,
      startedByLine: 'flow',
      state: 'failed',
      reason: 'refused',
      outer: { id: innerId(105), automation: 'own.whole', path: 'first:1' },
      steps: [holds(2, { state: 'failed', exit: undefined, reason: 'refused' })],
    }),
    flowOf([held('hold')], [{ id: 'from-flow', kind: 'flow' }]),
  ),
  // The run around it is gone, and so is the one that failed.
  run(108, 'own.copy', 'copy a title', {
    start: 'from-flow',
    startKind: 'flow',
    startedBy: undefined,
    startedByLine: 'flow',
    outer: { id: innerId(198), path: 'first:1' },
    steps: [holds(1)],
    total: 1,
  }),
  run(109, 'own.tell-failure', 'tell of a failure', {
    start: 'on-failure',
    startKind: 'failed',
    startedBy: undefined,
    startedByLine: 'failed',
    failedRun: { id: innerId(197) },
    input: text({ run: innerId(197), automation: 'own.whole' }),
    steps: [holds(1)],
    total: 1,
  }),
];

// The run inside step one of 110 began long before the 60 rows that stand
// above it, so a page of its steps doesn't hold its row.
RUNS.push(
  drawn(
    run(110, 'own.whole', 'whole night', {
      steps: [
        ...Array.from({ length: 60 }, (_, i) => holds(2, { path: `hold:${60 - i}`, visit: 60 - i })),
        flowStep('first', 1, inner(103, 'own.copy', { state: 'done' })),
      ],
    }),
    flowOf([copies('first'), held('hold')]),
  ),
);

// A loop of two rounds, each with a run of its own, the second still waiting.
const round = (n, run, facts) => flowStep('copy', 1, run, { path: `each:1[${n}]/copy:1`, items: [{ frame: 'each', n, of: 2 }], ...facts });
const looped = drawn(
  run(113, 'own.whole', 'whole night', {
    state: 'waiting',
    ended: undefined,
    waitsFor: 'flow',
    steps: [
      round(2, inner(121, 'own.copy', { state: 'waiting', waitsFor: 'place' }), waiting),
      round(1, inner(120, 'own.copy', { state: 'done' })),
      step('each', 'each', 0, waiting),
    ],
  }),
  flowOf([{ id: 'each', kind: 'each', in: '{run.id}', first: 'copy', steps: [copies('copy')] }]),
);
const markNamed = (step) => looped.marks.find((m) => m.step === step);
RUNS.push({
  ...looped,
  // In a loop a mark is of one item alone.
  marks: [
    { ...markNamed('each'), total: 2, done: 1, failed: 0, left: 0, running: 1, shown: 2 },
    { ...markNamed('copy'), times: 1 },
  ],
});

// One step tried twice: a run for each try.
RUNS.push(
  drawn(
    run(114, 'own.whole', 'whole night', {
      steps: [
        flowStep('first', 3, inner(131, 'own.copy', { state: 'done' })),
        flowStep('first', 1, inner(130, 'own.copy', { state: 'failed', reason: 'refused' }), { state: 'failed', exit: undefined, reason: 'refused' }),
      ],
    }),
    flowOf([{ ...copies('first'), retry: { times: 1 } }]),
  ),
);

// Stopped, while the run inside it goes on for two more reads.
const outlived = (state) =>
  drawn(
    run(111, 'own.whole', 'whole night', {
      state: 'stopped',
      reason: 'by-admin',
      steps: [flowStep('first', 1, inner(112, 'own.copy', { state }), { state: 'stopped', exit: undefined })],
    }),
    flowOf([copies('first')]),
  );
let outlives = 2;

export const innerRun = (id) => (id === innerId(111) ? outlived(outlives-- > 0 ? 'running' : 'stopped') : RUNS.find((r) => r.id === id));
