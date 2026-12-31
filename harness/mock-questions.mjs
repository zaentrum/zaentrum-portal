// Runs that ask the admins, wait for a fact or were started by one (R.C49),
// ?automations=ask. The server's answer files hold no such run: these are made
// here, in the form of automationrunread.go, automationquestions.go and
// automationanswer.go. ?questions=<n> puts n more open questions into the
// bell's list, 100 of them in it; ?answer=taken has another admin answer just
// before each answer of the page's arrives.
const id = (n) => String(n).padStart(32, '0');
export const ASK_RUNS = { one: id(61), each: id(62), paused: id(63), fact: id(64), waiting: id(65), ended: id(66) };

const at = (hour, minute = 0) => `2026-03-01T${String(hour).padStart(2, '0')}:${String(minute).padStart(2, '0')}:00Z`;
const text = (v) => {
  const t = JSON.stringify(v);
  return { text: t, size: t.length, cut: false };
};
const shows = (of) => Object.entries(of).map(([name, value]) => ({ name, value }));

const hand = [{ id: 'by-hand', kind: 'hand', next: 'first-batch' }];
const end = { id: 'done', kind: 'end', outcome: 'done' };
const askStep = (more) => ({ id: 'first-batch', kind: 'ask', title: 'first batch', show: { frees: '412 GB', kept: 0, titles: 20 }, ...more });

const FLOWS = {
  one: { flow: 1, title: 'retire originals', starts: hand, steps: [askStep({ yes: 'done', no: 'done' }), end] },
  each: {
    flow: 1,
    title: 'retire originals',
    starts: [{ id: 'by-hand', kind: 'hand', next: 'batches' }],
    steps: [{ id: 'batches', kind: 'each', title: 'batches', in: '{start.list}', 'at-once': 2, first: 'first-batch', steps: [askStep({})] }],
  },
  fact: {
    flow: 1,
    title: 'kept originals',
    starts: [{ id: 'settled', kind: 'fact', fact: 'catalog.original.settled', next: 'packaged' }],
    steps: [{ id: 'packaged', kind: 'wait', title: 'packaged', fact: 'catalog.package.ready', next: 'done' }, end],
  },
};

const SHOWN = { frees: '412 GB', kept: 0, titles: 20 };
const UNTIL = '2026-03-31T09:00:00Z';

const askRow = (path, more = {}) => ({
  path,
  step: 'first-batch',
  visit: 1,
  kind: 'ask',
  name: 'first batch',
  title: 'first batch',
  state: 'waiting',
  began: at(9),
  until: UNTIL,
  given: text(SHOWN),
  ...more,
});

// What each run holds. asks are the paths that ask, with the item of each.
function runs() {
  const run = (key, flow, more) => ({ key, id: ASK_RUNS[key], flow, automation: 'own.ask', version: 1, start: 'by-hand', startKind: 'hand', startedBy: 'first', startedByLine: 'first', began: at(9), state: 'waiting', waitsFor: 'person', asks: [], ...more });
  return new Map(
    [
      run('one', 'one', { asks: [{ path: 'first-batch:1' }] }),
      run('paused', 'one', { state: 'paused', asks: [{ path: 'first-batch:1' }] }),
      run('ended', 'one', { state: 'stopped', reason: 'by-admin', stoppedBy: 'first', ended: at(9, 30), asks: [{ path: 'first-batch:1', stopped: true }] }),
      run('each', 'each', {
        asks: [
          { path: 'batches:1[15]/first-batch:1', n: 15, began: at(9, 1) },
          { path: 'batches:1[14]/first-batch:1', n: 14, began: at(9) },
        ],
      }),
      run('fact', 'fact', {
        automation: 'own.kept',
        start: 'settled',
        startKind: 'fact',
        startedBy: undefined,
        startedByLine: 'fact',
        waitsFor: 'fact',
        until: UNTIL,
        fact: { name: 'catalog.original.settled', eventId: 'e-1', occurredAt: at(8) },
      }),
    ].map((r) => [r.id, r]),
  );
}

export function questionsMock() {
  const held = runs();
  const answers = new Map(); // by run and path: { answer, by, at }
  const key = (run, path) => `${run.id} ${path}`;
  const over = (run) => ['done', 'stopped', 'failed'].includes(run.state);

  const open = (run) => (over(run) ? [] : run.asks.filter((a) => !answers.has(key(run, a.path))));

  // An open question as the run's page and the bell hold it.
  const asked = (run, a) => ({
    path: a.path,
    step: 'first batch',
    ...(a.n && { items: [{ frame: 'batches', n: a.n, of: 20, title: 'batches' }] }),
    shows: shows(SHOWN),
    since: a.began ?? run.began,
    until: UNTIL,
  });

  const questions = () =>
    [...held.values()]
      .flatMap((run) =>
        open(run).map((a) => ({ automation: run.automation, title: FLOWS[run.flow].title, run: run.id, ...asked(run, a) })),
      )
      .sort((a, b) => Date.parse(a.since) - Date.parse(b.since));

  const rows = (run) => {
    if (run.flow === 'fact') {
      return [{ path: 'packaged:1', step: 'packaged', visit: 1, kind: 'wait', name: 'packaged', title: 'packaged', state: 'waiting', began: at(9), until: UNTIL }];
    }
    return run.asks.map((a) => {
      const said = answers.get(key(run, a.path));
      const items = a.n ? [{ frame: 'batches', n: a.n, of: 20 }] : undefined;
      const row = askRow(a.path, { began: a.began ?? run.began, ...(items && { items }) });
      // A paused run's log doesn't say the answer yet: it is laid onto the
      // row, which stays paused.
      const answered = said && { exit: said.answer, answer: text({ by: said.by, at: said.at }) };
      if (run.state === 'paused') return { ...row, state: 'paused', ...answered };
      if (said) return { ...row, state: 'done', until: undefined, ended: said.at, ...answered };
      return a.stopped ? { ...row, state: 'stopped', until: undefined, ended: run.ended } : row;
    });
  };

  function page(run, params) {
    const { key: _, flow, asks: __, ...facts } = run;
    const step = params.get('step');
    const all = rows(run).filter((r) => !step || r.path === step);
    const open_ = open(run).length;
    const state = run.state === 'waiting' && run.asks.length > 0 && open_ === 0 ? { state: 'done', waitsFor: undefined, ended: at(10) } : {};
    const out = { title: FLOWS[flow].title, ...facts, ...state, steps: all, total: all.length };
    const waiting = open(run)
      .map((a) => asked(run, a))
      .sort((a, b) => Date.parse(a.since) - Date.parse(b.since));
    if (waiting.length) Object.assign(out, { questions: waiting.slice(0, 100), questionsTotal: waiting.length });
    if (params.get('drawing')) {
      const mark = (r) => ({ step: r.step, times: 1, path: r.path, state: r.state, began: r.began, until: r.until, ended: r.ended, exits: r.exit ? [r.exit] : [] });
      out.marks = flow === 'each' ? [{ step: 'batches', times: 1, path: 'batches:1', state: 'running', began: at(9), exits: [], total: 20, done: 13, failed: 0, left: 5, running: 2, shown: 14 }] : [];
      out.marks.push(...rows(run).slice(-1).map(mark));
      if (params.get('drawing') === '1') out.definition = FLOWS[flow];
    }
    return out;
  }

  // The bell's list, with what stands there for ?questions=<n>.
  const list = (more) => {
    const made = Array.from({ length: more }, (_, i) => ({
      automation: 'own.ask',
      title: 'retire originals',
      step: `batch ${i + 1}`,
      shows: shows({ titles: 20 }),
      run: ASK_RUNS.one,
      path: `made-${i}:1`,
      since: at(7, i % 60),
      until: UNTIL,
    }));
    const all = [...made, ...questions()].sort((a, b) => Date.parse(a.since) - Date.parse(b.since));
    return { questions: all.slice(0, 100), questionsTotal: all.length };
  };

  async function serve(req, res, pathname, params, readBody, send, takes) {
    const at_ = /^\/api\/portal\/automation-runs\/([^/]+)(\/answer)?$/.exec(pathname);
    const run = at_ && held.get(at_[1]);
    if (!run) return false;
    if (!at_[2]) return send(200, page(run, params));
    const { step, yes } = await readBody(req);
    if (takes && !answers.has(key(run, step))) answers.set(key(run, step), { answer: 'no', by: 'second', at: at(9, 45) });
    const found = run.asks.find((a) => a.path === step);
    const said = found && answers.get(key(run, step));
    const answer = yes ? 'yes' : 'no';
    if (said) {
      if (said.answer === answer && said.by === 'harness') return send(200, page(run, new URLSearchParams()));
      return send(409, { error: 'answered', values: { by: said.by, answer: said.answer, at: said.at } });
    }
    if (over(run)) return send(409, { error: 'run-ended', values: { state: run.state } });
    if (!found) return send(409, { error: 'not-asked' });
    answers.set(key(run, step), { answer, by: 'harness', at: at(9, 45) });
    return send(200, page(run, new URLSearchParams()));
  }

  return { serve, list };
}
