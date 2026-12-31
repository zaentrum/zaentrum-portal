// A flow tested (R.C51), with ?test=1: an automation of the installation's own
// with a step of each kind a test treats differently, a shipped one, their past
// runs, and a test that goes through the flow as the server's does in
// server/internal/runner/trials.go: what only reads is answered, a call that
// changes something, a question, a wait for a fact, a script's calls and
// another automation have the answer that was typed, else the past run's, else
// their path ends as not called.
//
// ?test=1 plays them as they are. Another value changes one thing:
//   old      a portal-api from before a flow is tested: no such route
//   none     no past runs
//   runs     a test goes on until it is stopped
//   slow     a test goes on until /api/portal/mock-release
//   held     a test is not answered before mock-release is asked for
//   goes-on | full | large | gone | cut | off | where | unknown | moved
//            a press is refused so
import { readFileSync } from 'node:fs';
import { parse } from '../src/lib/flow/read.ts';
import { write } from '../src/lib/flow/write.ts';
import { problemsOf } from '../src/lib/palette.ts';

const DIR = new URL('../server/internal/api/testdata/automations/', import.meta.url);
const sample = (name) => JSON.parse(readFileSync(new URL(`${name}.json`, DIR), 'utf8'));

export const testId = (n) => `7e57${String(n).padStart(28, '0')}`;
export const pastId = (n) => `9a57${String(n).padStart(28, '0')}`;
const AT = '2026-03-01T09:00:00Z';
const END = '2026-03-01T09:00:02Z';
const text = (value) => {
  const t = typeof value === 'string' ? value : JSON.stringify(value);
  return { text: t, size: t.length, cut: false };
};

const input = (name, type = 'string', required = false) => ({ name, type, required, summary: name });
const command = (name, changes, extra = {}) => ({ name, summary: name, changes, key: false, letsGo: false, data: [], plan: changes, wait: false, inputs: [input('search'), input('item')], outputs: [], ...extra });

export const FACTS = [
  {
    name: 'catalog.original.settled',
    label: 'original settled',
    service: 'catalog',
    fields: [
      { path: 'itemId', type: 'string' },
      { path: 'outcome', type: 'string', values: ['kept', 'retired'] },
      { path: 'bytes', type: 'int' },
    ],
    example: { itemId: 'title-1', outcome: 'kept', bytes: 1200 },
  },
  {
    name: 'catalog.package.ready',
    label: 'package ready',
    service: 'catalog',
    fields: [
      { path: 'itemId', type: 'string' },
      { path: 'rungs', type: 'int' },
      { path: 'hdr', type: 'bool' },
    ],
    example: { itemId: 'title-1', rungs: 3, hdr: false },
  },
];

export const PALETTE = {
  services: [{ service: 'catalog', title: 'catalog', commands: [command('catalog find', false), command('catalog queue', true), command('catalog note', true, { plan: false })] }],
  starts: ['fact', 'schedule', 'hand', 'flow', 'failed'],
  steps: ['action', 'choose', 'each', 'parallel', 'wait', 'ask', 'tell', 'script', 'flow', 'end'],
  automations: [{ name: 'own.inner', title: 'label titles', takes: [{ name: 'title', type: 'text', label: 'title' }] }],
  points: [],
  facts: FACTS,
  adapters: [],
  leftOut: [],
  noAnswer: [],
};

const call = (id, title, cmd, extra = {}) => ({ id, kind: 'action', title, command: cmd, with: { search: 'new' }, ...extra });

// A step of each kind, each in a branch of its own, so that one that wasn't
// called ends its own path alone.
export const FLOW = {
  flow: 1,
  title: 'weekly tidy',
  starts: [{ id: 'by-hand', kind: 'hand', takes: [{ name: 'count', label: 'count', type: 'int', default: 3 }], next: 'find' }],
  steps: [
    call('find', 'find titles', 'catalog find', { next: 'split' }),
    {
      id: 'split',
      kind: 'parallel',
      title: 'side by side',
      branches: [
        { name: 'queue', first: 'queue', steps: [call('queue', 'queue them', 'catalog queue', { next: 'noted' }), call('noted', 'note it', 'catalog note')] },
        { name: 'ask', first: 'sure', steps: [{ id: 'sure', kind: 'ask', title: 'all of them', show: { titles: '{find.total}' }, yes: 'yes-note' }, call('yes-note', 'note yes', 'catalog note')] },
        { name: 'wait', first: 'ready', steps: [{ id: 'ready', kind: 'wait', title: 'until packaged', fact: 'catalog.package.ready', where: { itemId: 'title-1' } }] },
        { name: 'script', first: 'sweep', steps: [{ id: 'sweep', kind: 'script', title: 'sweep', calls: ['catalog queue'], code: 'def main():\n  catalog.queue()\n  catalog.queue()\n' }] },
        { name: 'other', first: 'label', steps: [{ id: 'label', kind: 'flow', title: 'label them', flow: 'own.inner', with: { title: 'queued' } }] },
        { name: 'each', first: 'all', steps: [{ id: 'all', kind: 'each', title: 'each title', in: '{find.ids}', first: 'hold', steps: [call('hold', 'hold back', 'catalog queue')] }] },
      ],
    },
  ],
};

// Every kind of start there is, for the form.
export const STARTS = [
  FLOW.starts[0],
  { id: 'on-settled', kind: 'fact', title: 'settled', fact: 'catalog.original.settled', next: 'find' },
  { id: 'nightly', kind: 'schedule', title: 'every night', cron: '0 3 * * *', next: 'find' },
  { id: 'after-failure', kind: 'failed', title: 'after a failure', next: 'find' },
  { id: 'from-another', kind: 'flow', title: 'from another', takes: [{ name: 'title', label: 'title', type: 'text' }], next: 'find' },
];

// ─── the flow gone through ───────────────────────────────────────────────────

// The answers the services give what only reads, and what a plan answers.
const READ = { 'catalog find': { total: 2, ids: ['title-1', 'title-2'] } };
const PLAN = { queueable: { titles: 2, fingerprint: 'f1' } };
// What the past runs' steps answered, and what their scripts' calls did, in
// their order: the older run's script made the first of its two calls alone.
const PAST = { [pastId(1)]: { queue: { message: 'queued 2' }, noted: { message: 'noted' } }, [pastId(2)]: {} };
const PAST_CALLS = { [pastId(1)]: [{ message: 'past one' }] };
const SCRIPT_ASKS = ['catalog queue', 'catalog queue'];
// Where the script of the flow stands, and what a call of it is given.
export const SCRIPT_PATH = 'split:1[4]/sweep:1';
const callGiven = (n) => text({ search: `${n + 1}` });

// ─── what may be typed ───────────────────────────────────────────────────────

// As the server holds a typed answer (automationtest.go, typedAnswer.of).
const EXITS = { action: ['failed', 'late'], flow: ['failed', 'late'], ask: ['yes', 'no', 'late'], wait: ['late'], model: ['failed'], script: [], call: ['failed', 'late'] };
const FAILED_REASONS = ['refused', 'no-answer', 'selection-changed', 'answer-too-large'];

function typedOk(t, kind) {
  const exits = EXITS[kind];
  if (!exits || (kind !== 'script') !== (t.calls === undefined)) return false;
  if (Object.keys(t).some((name) => !['answer', 'exit', 'reason', 'calls'].includes(name))) return false;
  if (kind === 'script') return t.answer === undefined && !t.exit && !t.reason && t.calls.every((c) => typedOk(c, 'call'));
  if (!t.exit) return t.answer !== undefined && !t.reason && kind !== 'ask';
  if (t.answer !== undefined || !exits.includes(t.exit)) return false;
  if (t.exit !== 'failed') return !t.reason;
  if (!t.reason) return true;
  return kind === 'flow' ? /^[a-z0-9-]+$/.test(t.reason) && t.reason !== 'command-changed' : FAILED_REASONS.includes(t.reason);
}

const stepsOf = (steps) => (steps ?? []).flatMap((s) => [s, ...stepsOf(s.steps), ...(s.branches ?? []).flatMap((b) => stepsOf(b.steps))]);

// The refusal of the first answer that can't be taken, else null.
export function refusedAnswer(definition, answers = {}) {
  for (const [id, typed] of Object.entries(answers)) {
    const step = stepsOf(definition.steps).find((s) => s.id === id);
    if (!step) return { error: 'not-declared', values: { step: id } };
    if (!typedOk(typed, step.kind)) return { error: 'value', values: { step: id } };
  }
  return null;
}

export function testRows(definition, asked) {
  const rows = [];
  const marks = new Map();
  const answers = asked.answers ?? {};
  const past = PAST[asked.run] ?? {};
  let notCalled = 0;
  let failed = null;

  const mark = (id, row, exit) => {
    const held = marks.get(id) ?? { step: id, times: 0, exits: [] };
    held.times += row.path === held.path ? 0 : 1;
    Object.assign(held, { path: row.path, state: row.state, began: row.began, ended: row.ended, ...(row.reason ? { reason: row.reason } : null), ...(row.answerFrom ? { answerFrom: row.answerFrom } : null) });
    if (exit && !held.exits.includes(exit)) held.exits.push(exit);
    marks.set(id, held);
  };
  const push = (step, at, facts) => {
    const row = {
      path: at.prefix + `${step.id}:1`,
      step: step.id,
      visit: 1,
      kind: step.kind,
      name: step.command ?? step.flow ?? step.title,
      title: step.title,
      ...(step.command ? { command: step.command } : null),
      ...(at.items.length ? { items: at.items } : null),
      state: 'done',
      began: AT,
      ended: END,
      ...facts,
    };
    rows.unshift(row);
    return row;
  };
  // The answer of what isn't called: the typed one, else the past run's.
  const taken = (id) => {
    const typed = answers[id];
    if (typed?.exit) return { from: 'typed', exit: typed.exit, reason: typed.reason ?? (typed.exit === 'failed' ? 'refused' : 'no-answer') };
    if (typed?.answer !== undefined) return { from: 'typed', answer: typed.answer };
    return past[id] !== undefined ? { from: 'run', answer: past[id] } : null;
  };
  const notMade = (step, at, facts) => {
    notCalled++;
    mark(step.id, push(step, at, { state: 'not-called', ...facts }));
  };
  const ended = (step, at, is, facts, exit = 'next') => {
    if (is.exit === 'failed' || is.exit === 'late') {
      failed = is.reason;
      mark(step.id, push(step, at, { ...facts, state: 'failed', exit: is.exit, reason: is.reason, answerFrom: is.from }), is.exit);
      return false;
    }
    mark(step.id, push(step, at, { ...facts, exit, ...(is.from ? { answerFrom: is.from } : null), ...(is.answer === undefined ? null : { answer: text(is.answer) }) }), exit);
    return true;
  };

  // Goes through a list of steps from its first, by their exits.
  function walk(steps, at) {
    let id = steps[0]?.id;
    while (id) {
      const step = steps.find((s) => s.id === id);
      if (!step) return;
      id = step.next;
      if (step.kind === 'action') {
        const given = text(step.with ?? {});
        if (step.command === 'catalog find') {
          mark(step.id, push(step, at, { number: 1, given, answer: text(READ[step.command]), exit: 'next' }), 'next');
          continue;
        }
        if (step.command === 'catalog queue') push({ ...step, kind: 'plan' }, at, { number: 1, answer: text(PLAN) });
        const is = taken(step.id);
        if (!is) return notMade(step, at, { given });
        if (!ended(step, at, is, { number: 1, given })) return;
      } else if (step.kind === 'ask') {
        const is = answers[step.id];
        if (!is?.exit) return notMade(step, at, {});
        const exit = is.exit;
        mark(step.id, push(step, at, { exit, answerFrom: 'typed', answer: text({ by: 'harness', at: AT }) }), exit);
        id = step[exit];
      } else if (step.kind === 'wait') {
        const given = text({ fact: step.fact, where: step.where });
        const is = answers[step.id] ? taken(step.id) : null;
        const meets = is && (is.exit || Object.entries(step.where ?? {}).every(([name, value]) => is.answer?.[name] === value));
        if (!meets) return notMade(step, at, { given });
        if (!ended(step, at, is, { given })) return;
      } else if (step.kind === 'script') {
        const calls = answers[step.id]?.calls ?? [];
        for (let n = 0; n < SCRIPT_ASKS.length; n++) {
          const asks = { id: step.id, kind: 'action', title: step.title, command: SCRIPT_ASKS[n] };
          const facts = { asked: true, number: n + 1, given: callGiven(n) };
          // The typed one, else what the past run's script got at this call.
          const before = PAST_CALLS[asked.run]?.[n];
          const one = calls[n] ?? (before === undefined ? null : { answer: before, from: 'run' });
          if (!one) {
            push(asks, { ...at, prefix: at.prefix }, { ...facts, state: 'not-called' });
            return notMade(step, at, {});
          }
          push(asks, at, { ...facts, answerFrom: one.from ?? 'typed', ...(one.exit ? { state: 'failed', exit: one.exit, reason: one.reason ?? 'refused' } : { answer: text(one.answer) }) });
          if (one.exit) {
            failed = one.reason ?? 'refused';
            return mark(step.id, push(step, at, { state: 'failed', exit: 'failed', reason: failed }), 'failed');
          }
        }
        mark(step.id, push(step, at, { exit: 'next' }), 'next');
      } else if (step.kind === 'flow') {
        const facts = { automation: step.flow, name: step.flow, given: text(step.with ?? {}) };
        const is = taken(step.id);
        if (!is) return notMade(step, at, facts);
        if (!ended(step, at, is, facts)) return;
      } else if (step.kind === 'each') {
        for (let n = 1; n <= 2; n++) walk(step.steps, { prefix: `${at.prefix}${step.id}:1[${n}]/`, items: [...at.items, { frame: step.id, n, of: 2 }] });
        mark(step.id, push(step, at, { exit: 'next' }), 'next');
        Object.assign(marks.get(step.id), { total: 2, done: 2, failed: 0, left: 0, running: 0, shown: 1 });
      } else if (step.kind === 'parallel') {
        step.branches.forEach((branch, i) => walk(branch.steps, { prefix: `${at.prefix}${step.id}:1[${i + 1}]/`, items: [...at.items, { frame: step.id, n: i + 1, of: step.branches.length }] }));
        mark(step.id, push(step, at, { exit: 'next' }), 'next');
        Object.assign(marks.get(step.id), { total: step.branches.length, done: step.branches.length, failed: 0, left: 0, running: 0 });
      }
    }
  }
  walk(definition.steps ?? [], { prefix: '', items: [] });
  return { rows, marks: [...marks.values()], notCalled, failed };
}

// ─── the automations ─────────────────────────────────────────────────────────

const doc = (name, title, from, definition, extra = {}) => ({
  name,
  title,
  from,
  version: 2,
  newer: null,
  draft: false,
  state: 'on',
  fills: [],
  pausedBy: [],
  approvedBy: 'first',
  approvedOn: AT,
  release: '',
  definition,
  mayDo: null,
  parameters: [],
  backToDefault: [],
  versions: [{ number: 2, by: 'first', at: AT, note: '' }],
  versionsTotal: 1,
  copiedFrom: null,
  ...extra,
});

// A past run, as the list of an automation's runs has it.
const past = (n, facts = {}) => ({
  id: pastId(n),
  version: 2,
  start: 'by-hand',
  startKind: 'hand',
  startedBy: 'first',
  startedByLine: 'first',
  began: `2026-02-2${n}T09:00:00Z`,
  ended: `2026-02-2${n}T09:00:05Z`,
  state: n === 1 ? 'done' : 'failed',
  ...(n === 1 ? null : { reason: 'refused' }),
  ...facts,
});

export function testMock() {
  // The draft of own.flow, once it was saved: else the version's code.
  let draft = null;
  const tests = new Map();
  let made = 0;
  // Presses that wait to be answered.
  let waiting = [];
  let pressed = 0;

  const read = (req, name) => (req.headers.cookie ?? '').match(new RegExp(`(?:^|;\\s*)${name}=([a-z0-9-]*)`))?.[1] ?? '';
  // ?starts=1: the automation has a start of every kind.
  const flowOf = (req) => (read(req, 'mock-starts') ? { ...FLOW, starts: STARTS } : FLOW);
  const held = (req) => draft ?? { code: write(flowOf(req)), revision: 3, savedBy: 'first', savedAt: AT };
  const draftDoc = (req) => {
    const d = held(req);
    const parsed = parse(d.code);
    const definition = parsed.fault ? null : parsed.definition;
    return { name: 'own.flow', ...d, definition, fault: parsed.fault ?? null, problems: definition ? problemsOf(definition, parsed.lines, PALETTE) : [], noAnswer: [], same: false };
  };
  const docs = (req) => ({
    'own.flow': doc('own.flow', 'weekly tidy', 'own', flowOf(req), { draft: true }),
    'zaentrum.tidy': doc('zaentrum.tidy', 'nightly tidy', 'platform', flowOf(req), { release: '0.8.0' }),
  });

  // The page of a test, as a run's is answered.
  function page(test, searchParams) {
    const step = searchParams.get('step');
    const limit = Number(searchParams.get('limit') ?? 50);
    const steps = step ? test.rows.filter((r) => r.path === step) : test.rows.slice(0, limit);
    const drawing = searchParams.get('drawing');
    return {
      ...test.facts,
      steps,
      total: new Set(test.rows.map((r) => r.path)).size,
      ...(drawing === '1' ? { definition: test.definition } : null),
      ...(drawing ? { marks: test.marks } : null),
    };
  }

  function begin(definition, name, body, mode) {
    const id = testId(++made);
    const starts = definition.starts;
    const start = starts.find((s) => s.id === body.start) ?? starts.find((s) => s.id === 'by-hand') ?? starts[0];
    const run = testRows(definition, body);
    const going = mode === 'runs' || mode === 'slow';
    const facts = {
      automation: name,
      title: name === 'own.flow' ? 'weekly tidy' : 'nightly tidy',
      id,
      start: start.id,
      startKind: start.kind,
      startedBy: 'harness',
      startedByLine: 'harness',
      began: AT,
      ...(going ? { state: 'running' } : { ended: END, state: run.failed ? 'failed' : 'done', ...(run.failed ? { reason: run.failed } : null) }),
      test: true,
      ...(body.version ? { version: body.version } : { revision: body.revision }),
      ...(body.run ? { fromRun: body.run } : null),
      notCalled: run.notCalled,
      input: text(body.run ? { count: 2 } : (body.input ?? {})),
    };
    const test = { facts, definition, ...run };
    tests.set(id, test);
    return test;
  }

  return async function serveTest(req, res, pathname, searchParams, readBody, mode) {
    const send = (status, body) => {
      res.writeHead(status, { 'Content-Type': 'application/json' });
      res.end(body === null ? '' : JSON.stringify(body));
      return true;
    };
    const refused = (status, error, values = {}) => send(status, { error, values });
    if (pathname === '/api/portal/mock-release') {
      for (const answer of waiting.splice(0)) answer();
      // ?test=slow: what goes on is over from now.
      if (mode === 'slow') for (const t of tests.values()) if (t.facts.state === 'running') Object.assign(t.facts, { state: 'done', ended: END });
      return send(204, null);
    }
    if (pathname === '/api/portal/automation-steps') return send(200, PALETTE);

    const run = /^\/api\/portal\/automation-runs\/([^/]+)(\/stop)?$/.exec(pathname);
    if (run) {
      const id = decodeURIComponent(run[1]);
      const test = tests.get(id);
      if (test && run[2]) {
        if (test.facts.state !== 'running') return refused(409, 'run-ended', { state: test.facts.state, reason: test.facts.reason ?? '' });
        Object.assign(test.facts, { state: 'stopped', reason: 'by-admin', stoppedBy: 'harness', stoppedAt: END, ended: END });
        return send(200, page(test, new URLSearchParams('drawing=1')));
      }
      if (test) return send(200, page(test, searchParams));
      const before = [past(1), past(2)].find((r) => r.id === id);
      if (before && !run[2]) {
        // The rows of its script's time, where one time is asked for.
        const calls = searchParams.get('step') === SCRIPT_PATH ? (PAST_CALLS[id] ?? []) : [];
        const steps = calls
          .map((answer, n) => ({ path: SCRIPT_PATH, step: 'sweep', visit: 1, kind: 'action', name: SCRIPT_ASKS[n], command: SCRIPT_ASKS[n], title: 'sweep', asked: true, number: n + 1, state: 'done', began: before.began, ended: before.ended, given: callGiven(n), answer: text(answer) }))
          .reverse();
        return send(200, { automation: 'own.flow', title: 'weekly tidy', ...before, steps, total: steps.length });
      }
      return refused(404, 'no-run');
    }

    const at = /^\/api\/portal\/automations(?:\/([^/]+))?(?:\/([a-z]+))?(?:\/(\d+))?$/.exec(pathname);
    if (!at) return false;
    const name = at[1] && decodeURIComponent(at[1]);
    const action = at[2];
    const all = docs(req);
    if (!name) {
      const rows = Object.values(all).map(({ name, title, from, version, newer, draft, state, fills, pausedBy }) => ({ name, title, from, version, newer, draft, state, fills, pausedBy }));
      return send(200, { enabled: true, runsKeptDays: 90, automations: rows, leftOut: [] });
    }
    const of = all[name];
    if (!of) return refused(404, 'no-automation');
    if (!action && req.method === 'GET') return send(200, of);
    if (action === 'versions' && at[3]) return send(200, { number: Number(at[3]), code: write(of.definition), definition: of.definition, by: 'first', at: AT, note: '' });
    if (action === 'draft') {
      if (of.from !== 'own') return refused(409, 'not-own');
      if (req.method === 'GET') return send(200, draftDoc(req));
      const body = await readBody(req);
      const d = held(req);
      if (body.revision !== d.revision) return refused(409, 'changed-meanwhile', { by: d.savedBy, at: d.savedAt });
      draft = { code: body.code, revision: d.revision + 1, savedBy: 'harness', savedAt: new Date().toISOString() };
      return send(200, draftDoc(req));
    }
    if (action === 'runs') {
      const runs = mode === 'none' ? [] : [past(2), past(1)];
      return send(200, { runs, total: runs.length });
    }
    if (action !== 'test') return false;
    if (mode === 'old') {
      res.writeHead(404, { 'Content-Type': 'text/plain' });
      res.end('404 page not found');
      return true;
    }
    if (req.method !== 'POST') {
      res.writeHead(405);
      res.end();
      return true;
    }
    const body = await readBody(req);
    pressed++;
    // The first press meets one that goes on, to be opened and stopped.
    if (mode === 'goes-on' && pressed === 1) return refused(409, 'test-goes-on', { id: begin(FLOW, name, { revision: held(req).revision }, 'runs').facts.id });
    if (mode === 'full') return send(409, { error: 'tests-full' });
    if (mode === 'large') return refused(413, 'too-large', { limit: 1048576 });
    if (mode === 'gone') return refused(404, 'no-run');
    if (mode === 'cut') return send(409, { error: 'cut' });
    if (mode === 'off') return send(409, { error: 'automations-off' });
    if (mode === 'where') return refused(400, 'value', { input: 'where' });
    if (mode === 'unknown') return refused(409, 'brand-new', { n: 1 });
    // Saved over by another just before the first press.
    if (mode === 'moved' && pressed === 1 && body.revision !== undefined) {
      const d = held(req);
      draft = { code: d.code, revision: d.revision + 1, savedBy: 'second', savedAt: new Date().toISOString() };
    }
    let definition;
    if (body.revision !== undefined) {
      const d = held(req);
      if (body.revision !== d.revision) return send(409, { ...sample('test-changed-meanwhile').body, values: { by: d.savedBy, at: d.savedAt } });
      definition = parse(d.code).definition;
    } else definition = of.definition;
    if (definition.starts.length > 1 && !body.start) return refused(400, 'start-needed', { starts: [] });
    const unfit = refusedAnswer(definition, body.answers);
    if (unfit) return send(400, unfit);
    const answer = () => {
      const test = begin(definition, name, body, mode);
      send(201, page(test, new URLSearchParams('drawing=1')));
    };
    if (mode === 'held') {
      waiting.push(answer);
      return true;
    }
    answer();
    return true;
  };
}
