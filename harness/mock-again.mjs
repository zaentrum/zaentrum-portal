// A failed run run again from a step (R.C50), with ?again=1: failed runs, what
// a look at running one again answers, and a press, as
// server/internal/api/automationagain.go answers them. The server's answer
// files hold none. A press is held to what the look told, and one run runs
// again once: a second press is told whose it was.
//
// ?again=1 plays them as they are. Another value changes one thing:
//   old        a portal-api from before runs are run again: no such route
//   forbidden  someone without administrator's rights
//   changed    what was told is another by the time of the first press
//   not-told   the first press is told that it was not told

export const againId = (n) => String(n).padStart(32, '0');
const at = (s) => `2026-03-01T09:00:${String(s).padStart(2, '0')}Z`;
const text = (value) => {
  const t = JSON.stringify(value);
  return { text: t, size: t.length, cut: false };
};

const call = (id, title, command, next) => ({ id, kind: 'action', title, command, with: { id: 't1' }, ...(next ? { next } : null) });
const FLOW = {
  flow: 1,
  starts: [{ id: 'by-hand', kind: 'hand', next: 'find' }],
  steps: [call('find', 'find titles', 'catalog find', 'queue'), call('queue', 'queue them', 'catalog queue', 'hold'), call('hold', 'hold back', 'catalog hold')],
};

// The automations: the one that is on has a newer version than the runs had.
const doc = (name, title, state, version = 2) => ({
  name,
  title,
  from: 'own',
  version,
  newer: null,
  draft: false,
  state,
  fills: [],
  pausedBy: state === 'paused' ? [{ by: 'admin', name: '', at: at(0) }] : [],
  approvedBy: state === 'waiting' ? null : 'first',
  approvedOn: state === 'waiting' ? null : at(0),
});
const DOCS = {
  'own.night': doc('own.night', 'nightly holds', 'on'),
  'own.still': doc('own.still', 'still holds', 'paused'),
  'own.gone': doc('own.gone', 'past holds', 'removed'),
  'own.draft': doc('own.draft', 'new holds', 'waiting'),
  'own.same': doc('own.same', 'same holds', 'on', 1),
};

const row = (id, n, facts) => {
  const step = FLOW.steps.find((s) => s.id === id);
  return { path: `${id}:1`, step: id, visit: 1, kind: 'action', name: step.title, title: step.title, command: step.command, state: 'done', began: at(n), ended: at(n + 1), exit: 'next', number: 1, ...facts };
};
const failed = (reason, details) => ({ state: 'failed', reason, details, exit: undefined });
const rows = (reason, details) => [row('hold', 5, failed(reason, details)), row('queue', 3), row('find', 1)];

const run = (n, automation, facts) => ({
  automation,
  title: DOCS[automation].title,
  id: againId(n),
  version: 1,
  start: 'by-hand',
  startKind: 'hand',
  startedBy: 'first',
  startedByLine: 'first',
  began: at(0),
  ended: at(30),
  state: 'failed',
  reason: 'no-answer',
  input: text({}),
  steps: rows('no-answer', 'the service did not answer'),
  ...facts,
});

const repeated = (step, result, facts) => ({
  run: againId(201),
  automation: 'own.night',
  path: `${step}:1`,
  command: FLOW.steps.find((s) => s.id === step)?.command,
  key: `${againId(201)}/${step}:1/1`,
  at: at(step === 'hold' ? 5 : 3),
  result,
  ...facts,
});
const missing = (step, value, facts) => ({ run: againId(201), automation: 'own.night', step, value, ...facts });
// Forty calls of one step, three of them without an answer, the last first.
const many = () => [
  ...Array.from({ length: 40 }, (_, i) => repeated('queue', i >= 37 ? 'unknown' : 'done', { path: `each:1[${i + 1}]/queue:1`, key: `k${i}` })),
  repeated('hold', 'done'),
];
const cleared = {
  run: againId(290),
  automation: 'own.copy',
  path: 'hold:1',
  at: at(5),
  result: 'unknown',
  cleared: true,
};
const BESIDE = { id: againId(299), state: 'running', at: at(40) };

// What a look at a run comes to, by the step it goes on from and the version.
// refused is what stands in its place.
function comesTo(n, step, version) {
  const before = step !== 'hold';
  switch (n) {
    // A call without an answer; the version that runs now names a value the
    // older run doesn't have.
    case 201:
      return { repeated: [...(before ? [repeated('queue', 'done')] : []), repeated('hold', 'unknown')], missing: version === 'now' ? [missing('hold', 'label')] : [] };
    // Refused by the service: nothing is repeated from the step that failed.
    case 202:
      if (version === 'its-own' && step === 'find') return { refused: ['not-approved', { commands: ['catalog find'] }] };
      if (version === 'now' && step === 'queue') return { refused: ['no-step', { step }] };
      return { repeated: before ? [repeated('queue', 'done'), repeated('hold', 'done')] : [], missing: [] };
    case 203:
      return {
        repeated: [cleared, repeated('hold', 'unknown', { run: againId(291), automation: 'own.copy', path: 'note:1', command: 'catalog note' })],
        missing: [missing('hold', 'batch'), missing('note', 'item', { run: againId(291), automation: 'own.copy' })],
        beside: BESIDE,
      };
    case 213:
      return { repeated: [repeated('hold', 'unknown', { run: againId(213) })], missing: [] };
    // Inside a frame: where each of its items goes on.
    case 214:
      return { repeated: [], missing: [], inside: [...[2, 3, 5, 7, 11, 13].map((item) => `hold:1[${item}]/queue:1`), 'hold:1[17]/each:1[4]/find:2'] };
    // More places than the server names.
    case 216:
      return { repeated: [], missing: [], inside: Array.from({ length: 130 }, (_, i) => `hold:1[${i + 1}]/queue:1`) };
    case 204:
      return { repeated: many(), missing: [] };
    case 205:
      return { refused: ['log-gone'] };
    default:
      return { repeated: [], missing: [] };
  }
}

const AUTOMATION_OF = { 207: 'own.still', 208: 'own.gone', 209: 'own.draft', 212: 'own.same' };
const STEPS = ['find', 'queue', 'hold'];

export function againMock() {
  // What a test's mock holds: the runs that were run again, and the presses.
  const wentOn = new Map();
  const made = new Map();
  let pressed = 0;
  // What holds by now is another than what was told.
  let moved = false;

  const runs = () => {
    const held = [
      run(201, 'own.night'),
      run(202, 'own.night', { reason: 'refused', steps: rows('refused', 'no original') }),
      run(203, 'own.night'),
      run(204, 'own.night'),
      run(205, 'own.night'),
      // Run again already, by the run …301.
      run(206, 'own.night', { wentOn: { id: againId(301), automation: 'own.night', state: 'running', by: 'second', at: at(45) } }),
      run(207, 'own.still'),
      run(208, 'own.gone'),
      run(209, 'own.draft'),
      run(210, 'own.night', { state: 'done', reason: undefined, steps: [row('hold', 5), row('queue', 3), row('find', 1)] }),
      // Failed outside its steps.
      run(211, 'own.night', { reason: 'runner-stopped', steps: [row('queue', 3), row('find', 1)] }),
      run(212, 'own.same'),
      // Inside another run: a step of that one began it. It is run again alone.
      run(213, 'own.night', { start: 'flow', startKind: 'flow', startedBy: '', startedByLine: 'own.same', outer: { id: againId(212), automation: 'own.same', path: 'hold:1' } }),
      run(214, 'own.night'),
      run(216, 'own.night'),
      goesOn(301, againId(206), 'hold'),
      ...made.values(),
    ];
    return new Map(held.map((r) => [r.id, wentOn.has(r.id) ? { ...r, wentOn: wentOn.get(r.id) } : r]));
  };

  // A run that goes on for another: the steps before stand in it as kept.
  function goesOn(n, of, step, version = 2) {
    const kept = STEPS.slice(0, STEPS.indexOf(step));
    return run(n, 'own.night', {
      version,
      state: 'running',
      reason: undefined,
      ended: undefined,
      startedBy: 'harness',
      startedByLine: 'harness',
      againOf: { id: of, automation: 'own.night', step },
      steps: [
        row(step, 7, { state: 'running', ended: undefined, exit: undefined }),
        ...kept.reverse().map((id) => row(id, id === 'queue' ? 3 : 1, { state: 'kept', kept: true })),
      ],
    });
  }

  function look(n, query) {
    const step = query.step || 'hold';
    const version = query.version === 'now' ? 'now' : 'its-own';
    const came = comesTo(n, step, version);
    if (came.refused) return { status: 409, body: { error: came.refused[0], values: came.refused[1] } };
    const list = [...came.repeated];
    if (moved) list.push(repeated('find', 'unknown', { at: at(50) }));
    return {
      status: 200,
      body: {
        run: againId(n),
        automation: AUTOMATION_OF[n] ?? 'own.night',
        version: version === 'now' ? DOCS[AUTOMATION_OF[n] ?? 'own.night'].version : 1,
        step,
        path: `${step}:1`,
        steps: STEPS,
        repeated: list,
        missing: came.missing,
        told: [n, step, version, list.length, came.missing.length].join('-'),
        ...(came.beside ? { beside: came.beside } : null),
        // The server names 100 places at most, and says how many there are.
        ...(came.inside && step === 'hold' ? { inside: came.inside.slice(0, 100), insideTotal: came.inside.length } : null),
      },
    };
  }

  const drawn = (body, searchParams) => {
    const step = searchParams.get('step');
    if (step !== null) return { ...body, steps: body.steps.filter((r) => r.path === step) };
    const drawing = searchParams.get('drawing');
    return {
      ...body,
      total: body.steps.length,
      ...(drawing === '1' ? { definition: FLOW } : null),
      ...(drawing
        ? { marks: body.steps.map((r) => ({ step: r.step, times: 1, path: r.path, state: r.state, began: r.began, ended: r.ended, reason: r.reason, exits: r.exit ? [r.exit] : [] })) }
        : null),
    };
  };

  return async function serveAgain(req, res, pathname, searchParams, readBody, mode) {
    const send = (status, body) => {
      res.writeHead(status, { 'Content-Type': 'application/json' });
      res.end(JSON.stringify(body));
      return true;
    };
    const named = /^\/api\/portal\/automations\/([^/]+)$/.exec(pathname);
    if (named && req.method === 'GET') {
      const found = DOCS[decodeURIComponent(named[1])];
      return found ? send(200, { ...found, definition: FLOW, versions: [], versionsTotal: 0, parameters: [], backToDefault: [], mayDo: null, release: '', copiedFrom: null }) : false;
    }
    const at_ = /^\/api\/portal\/automation-runs\/([^/]+)(\/again)?$/.exec(pathname);
    if (!at_) return false;
    const id = decodeURIComponent(at_[1]);
    const held = runs().get(id);
    if (!held) return false;
    const n = Number(id);
    if (!at_[2]) return send(200, drawn(held, searchParams));
    if (mode === 'old') {
      res.writeHead(404, { 'Content-Type': 'text/plain' });
      res.end('404 page not found');
      return true;
    }
    if (mode === 'forbidden') return send(403, { error: 'forbidden' });
    const first = wentOn.get(id) ?? held.wentOn;
    const taken = first && { status: 409, body: { error: 'run-again', values: { run: first.id, state: first.state, by: first.by, at: first.at } } };
    if (req.method === 'GET') {
      if (held.state !== 'failed') return send(409, { error: 'not-failed', values: { state: held.state } });
      const answer = taken || look(n, Object.fromEntries(searchParams));
      return send(answer.status, answer.body);
    }
    const body = await readBody(req);
    pressed++;
    if (taken) return send(taken.status, taken.body);
    if (mode === 'changed' && pressed === 1) moved = true;
    const holds = look(n, body);
    if (holds.status !== 200) return send(holds.status, holds.body);
    if (mode === 'not-told' && pressed === 1) return send(409, { error: 'not-told', values: { now: holds.body } });
    if (body.told !== holds.body.told) return send(409, { error: 'changed', values: { now: holds.body } });
    if (holds.body.repeated.length && !body.unknown) return send(409, { error: 'not-told', values: { now: holds.body } });
    const next = goesOn(302 + made.size, id, holds.body.step, holds.body.version);
    made.set(next.id, next);
    wentOn.set(id, { id: next.id, automation: held.automation, state: 'running', by: 'harness', at: at(55) });
    return send(201, drawn(next, new URLSearchParams()));
  };
}
