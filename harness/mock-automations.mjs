// The automations' routes (server/internal/api/automations*.go), answered from
// the answers the server's own tests hold, in server/internal/api/testdata:
// they are read from there, not copied. ?automations= picks what stands:
//
//   (none)    one that waits, an addon's, a draft, one left out
//   loaded    the same, and a platform automation nobody approved yet
//   paused    a newer version that waits, and one paused twice
//   copied    a command declared otherwise, and a copy not resumed yet
//   removed   one whose addon is gone
//   none      no automation
//   down      portal-api does not answer
//   old       a portal-api from before automations
//   slow      nothing is answered
//   runs      automations with runs (see “runs” below)
//   drawing   runs with what their drawing is made from (see below)
//   frames    runs with loops and branches, item=<frame>:<n> answered as asked
//   ask       runs that ask, wait for a fact or were started by one (mock-questions.mjs)
//
// ?inner=1, beside any of them: automations a step may run, and runs inside
// others and begun by a failure (mock-inner.mjs). ?again=1: failed runs that
// are run again (mock-again.mjs).
//
// ?automations-on=1 says that automations run; without it they are off, as the
// server answers today. The actions change what this mock holds. The answers
// hold no paused copy and no first approval in a list: those two are answers
// of their own, with their state set here.
//
// The editor's routes: a draft is held with its revision, and saved over only
// with the newest one, as the server does it; the cookie mock-who names who
// saved. The problems of a saved draft are listed by the front end's own
// check, which its tests hold to the server's answers. ?palette=unanswered|
// leftout picks what the palette says.
import { readFileSync } from 'node:fs';
import { againMock } from './mock-again.mjs';
import { AUTOMATIONS, ROWS, innerRun, serverProblems } from './mock-inner.mjs';
import { questionsMock } from './mock-questions.mjs';
import { testMock } from './mock-test.mjs';
import { parse } from '../src/lib/flow/read.ts';
import { everyOf } from '../src/lib/forms.ts';
import { write } from '../src/lib/flow/write.ts';
import { problemsOf } from '../src/lib/palette.ts';

const DIR = new URL('../server/internal/api/testdata/automations/', import.meta.url);
const answer = (name) => JSON.parse(readFileSync(new URL(`${name}.json`, DIR), 'utf8'));

const cookie = (req, name) => (req.headers.cookie ?? '').match(new RegExp(`(?:^|;\\s*)${name}=([a-z0-9-]*)`))?.[1] ?? '';

const PALETTES = { unanswered: 'steps-no-answer', leftout: 'steps-left-out' };
// The facts two services declare, as the palette holds them (R.C47).
const FACTS = [
  { name: 'catalog.original.settled', label: 'original settled', service: 'catalog', data: ['title'], fields: [{ path: 'outcome', type: 'string', values: ['kept', 'retired'] }, { path: 'bytes', type: 'int' }, { path: 'itemId', type: 'string' }] },
  { name: 'catalog.package.ready', label: 'package ready', service: 'catalog', data: ['title'], fields: [{ path: 'itemId', type: 'string' }, { path: 'rungs', type: 'int' }, { path: 'hdr', type: 'bool' }] },
];
const paletteOf = (req) => {
  const held = answer(PALETTES[cookie(req, 'mock-palette')] ?? 'steps').body;
  const body = cookie(req, 'mock-inner') ? { ...held, automations: AUTOMATIONS } : held;
  return cookie(req, 'mock-automations') === 'ask' || cookie(req, 'mock-facts') ? { ...body, facts: FACTS } : body;
};

// The next three times of each start by a schedule that has no problem, as the
// server writes them: by the clock of its zone, which here is an hour ahead all
// year. Counted from a fixed day, of a day, a week and a month alone.
function nextOf(definition, problems) {
  const out = {};
  for (const start of definition?.starts ?? []) {
    const at = `starts/${start.id}`;
    if (start.kind !== 'schedule' || problems.some((p) => p.path === at || p.path.startsWith(`${at}/`))) continue;
    const read = everyOf(String(start.cron));
    if (read.every === 'other') continue;
    const times = [];
    for (let n = 1; times.length < 3 && n < 400; n++) {
      const day = new Date(Date.UTC(2026, 2, 1 + n));
      if (read.every === 'week' && day.getUTCDay() !== read.on) continue;
      if (read.every === 'month' && day.getUTCDate() !== read.on) continue;
      times.push(`${day.toISOString().slice(0, 10)}T${read.time}:00+01:00`);
    }
    out[start.id] = times;
  }
  return out;
}

// The draft as the server answers it.
function draftDoc(req, name, held) {
  const { code, revision, savedBy, savedAt } = held;
  const read = code === null ? null : parse(code);
  const palette = paletteOf(req);
  const definition = read && !read.fault ? read.definition : null;
  const problems = definition ? problemsOf(definition, read.lines, palette) : [];
  if (cookie(req, 'mock-inner')) problems.push(...serverProblems(definition, read?.lines));
  return {
    name,
    revision,
    ...(code === null ? null : { savedBy, savedAt }),
    code,
    definition,
    fault: read?.fault ?? null,
    problems,
    noAnswer: code === null ? [] : palette.noAnswer,
    same: false,
    next: nextOf(definition, problems),
  };
}

// The draft of an automation as this mock first finds it.
function firstDraft(doc) {
  const file = answer('draft').body;
  if (doc.name === file.name) return { code: file.code, revision: file.revision, savedBy: file.savedBy, savedAt: file.savedAt };
  if (doc.draft && doc.definition) return { code: write(doc.definition), revision: 3, savedBy: 'first', savedAt: '2026-03-01T09:08:00Z' };
  return { code: null, revision: 1 };
}

const ROW = ['name', 'title', 'from', 'fromTitle', 'version', 'newer', 'draft', 'state', 'fills', 'pausedBy', 'approvedBy', 'approvedOn', 'lastRun', 'nextRun', 'fault'];
const rowOf = (doc) => Object.fromEntries(ROW.filter((k) => k in doc).map((k) => [k, doc[k]]));
const overlay = (doc, row) => ({ ...doc, ...Object.fromEntries(['version', 'newer', 'draft', 'state', 'pausedBy'].map((k) => [k, row[k]])) });

const ADMIN = { by: 'admin', name: '', at: '2026-12-20T10:00:00Z' };

// What each state holds: its list, and the document behind each row.
function standing(mode) {
  const base = {
    list: 'list',
    docs: { 'zaentrum.nightly-retry': 'automation-waiting', 'example.sweep': 'automation-waiting-addon', 'own.sweep': 'automation-draft' },
  };
  const of = {
    loaded: base,
    paused: { list: 'list-paused-and-waiting', docs: { 'zaentrum.set': 'automation-newer-waiting', 'own.mine': 'paused' } },
    copied: {
      list: 'list-copied',
      docs: { 'own.mine': 'automation-command-changed', 'zaentrum.set': 'automation-newer-waiting', 'own.set': 'copy-resumed' },
    },
    removed: { list: 'list-removed', docs: { ...base.docs, 'example.sweep': 'automation-removed' } },
    none: { list: 'list-none', docs: {} },
    restored: { list: 'after-a-restore', docs: {} },
  }[mode] ?? base;
  const list = answer(of.list).body;
  const docs = new Map();
  for (const [name, file] of Object.entries(of.docs)) {
    const row = list.automations.find((a) => a.name === name);
    let doc = answer(file).body;
    if (name === 'own.set') {
      // The copy as it stands before its first resume.
      delete doc.pausedByOriginal;
      doc = { ...doc, state: 'paused', pausedBy: [ADMIN] };
      Object.assign(row, rowOf(doc));
    } else if (row) doc = overlay(doc, row);
    docs.set(name, doc);
  }
  if (mode === 'loaded') {
    // Version 1 before anyone approved it: what changes?version=1 and the
    // approval in the files are about.
    const withdrawn = answer('withdrawn').body;
    const doc = { ...withdrawn, version: 1, versions: withdrawn.versions.filter((v) => v.number === 1), versionsTotal: 1 };
    docs.set(doc.name, doc);
    list.automations.unshift(rowOf(doc));
  }
  return { list, docs, drafts: new Map() };
}

const QUESTIONS = { 'zaentrum.set 2': 'changes-newer', 'zaentrum.set 1': 'changes-loaded', 'own.mine 1': 'changes-command' };

const same = (a, b) => JSON.stringify(a, Object.keys(a ?? {}).sort()) === JSON.stringify(b, Object.keys(b ?? {}).sort());

// ─── runs ────────────────────────────────────────────────────────────────────
// ?automations=runs: the automations whose runs the server's answer files hold,
// each with its runs, a run with its steps, stop and a start by hand. What a
// start answers is the run that the files hold as ended.
// Each file under the id it holds.
const RUN_FILES = [
  'run-done',
  'run-going',
  'run-waiting-place',
  'run-waiting-time',
  'run-waiting-action',
  'run-paused',
  'run-failed',
  'run-failed-no-answer',
  'run-cut-answer',
  'run-short-texts',
  'run-plan-failed',
  'run-late',
  'run-by-schedule',
  'run-withdrawn',
];
const runId = (n) => String(n).padStart(32, '0');
const factsOf = ({ automation, title, input, steps, total, ...facts }) => facts;

// ?automations=drawing: the runs whose drawing the server's answer files hold,
// each file under the id it holds. As the server does, a run's page carries the
// flow with drawing=1 alone, and the marks with drawing.
const DRAWING_FILES = ['failed', 'going', 'waiting', 'removed', 'start', 'unread'].map((f) => `run-drawing-${f}`);

function drawnPage(body, searchParams) {
  const page = runPage(body, searchParams);
  const drawing = searchParams.get('drawing');
  if (drawing !== '1') delete page.definition;
  if (!drawing) delete page.marks;
  return page;
}

// ?automations=frames: the runs with loops and branches, by the ids their files
// hold: …01 three items at once, …02 stopped at a failed item, …03 gone on
// past one, …04 a loop in a loop, …05 side by side, …06 all waiting, …07 10,000
// items.
const FRAME_FILES = ['each-going', 'each-stopped', 'each-went-on', 'each-in-each', 'parallel-failed', 'each-waiting', 'each-many'].map((f) => `run-${f}`);
// The server's answers for items that were asked for.
const ITEM_FILES = ['each-item', 'each-not-begun', 'each-in-each-item'].map((f) => `run-${f}`);

// item=<frame's id>:<n>, once for each loop.
const itemsOf = (list) => new Map(list.map((x) => [x.slice(0, x.lastIndexOf(':')), Number(x.slice(x.lastIndexOf(':') + 1))]));
const sameItems = (a, b) => a.size === b.size && [...a].every(([frame, n]) => b.get(frame) === n);

// The marks of the items asked for: a file's where one holds them, else made as
// the server makes them, from the rows of the run's log.
function itemMarks(body, searchParams) {
  const asked = itemsOf(searchParams.getAll('item'));
  if (asked.size === 0) return body.marks;
  for (const name of ITEM_FILES) {
    const held = answer(name);
    const at = new URL(held.path, 'http://mock');
    if (at.pathname.endsWith(body.id) && sameItems(itemsOf(at.searchParams.getAll('item')), asked)) return held.body.marks;
  }
  const out = [];
  const add = (mark) => {
    if (!mark.total) return out.push(mark);
    // A side by side has no items: the marks of all its branches.
    if (!mark.shown) {
      out.push(mark);
      return level(`${mark.path}/`);
    }
    const n = asked.get(mark.step) >= 1 && asked.get(mark.step) <= mark.total ? asked.get(mark.step) : mark.shown;
    out.push({ ...mark, shown: n });
    return level(`${mark.path}[${n}]/`, n);
  };
  const level = (prefix, n) => {
    const rows = body.steps.filter((r) => r.path.startsWith(prefix) && !r.path.slice(prefix.length).includes('/'));
    const inner = [...new Map(rows.map((r) => [r.step, r])).values()].reverse();
    // Of 10,000 items the file has the rows of the last alone: the others are
    // done.
    if (!inner.length && body.total > 1000 && n <= (body.marks.find((m) => m.total)?.done ?? 0)) {
      for (const m of body.marks.filter((x) => x.path.includes('/'))) out.push({ ...m, path: `${prefix}${m.step}:1`, state: 'done', exits: m.exits.length ? m.exits : ['next'] });
      return;
    }
    for (const r of inner) {
      const held = body.marks.find((m) => m.step === r.step);
      const mark = { step: r.step, times: 1, path: r.path, state: r.state, began: r.began, ended: r.ended, until: r.until, reason: r.reason, exits: r.exit ? [r.exit] : [], inner: r.inner };
      add(held?.total ? { ...held, path: r.path } : mark);
    }
  };
  for (const mark of body.marks.filter((m) => !m.path.includes('/'))) add(mark);
  return out;
}

// ─── publishing ──────────────────────────────────────────────────────────────
// ?automations=publish-first: a draft of the installation's own that was never
// published; publish-next: a published one with a draft that changes a step;
// versions: the same once both are published. What the question of the draft and
// publishing answer is what the files hold.
function publishingStanding(mode) {
  const first = answer('changes-first').body;
  const next = answer('changes-next').body;
  const published = answer('published').body;
  const version = (number, note) => ({ ...published.versions[0], number, note, hash: number === 1 ? first.hash : next.hash });
  const doc =
    mode === 'publish-first'
      ? { ...published, version: null, versions: [], versionsTotal: 0, state: 'draft', draft: true, approvedBy: null, approvedOn: null, hash: '', definition: first.definition }
      : mode === 'publish-next'
        ? { ...published, draft: true }
        : { ...published, version: 2, versions: [version(2, ''), version(1, published.versions[0].note)], versionsTotal: 2, hash: next.hash, definition: next.definition };
  const saved = { savedBy: 'first', savedAt: '2026-03-01T09:08:00Z' };
  const draft =
    mode === 'versions'
      ? { code: null, revision: 5 }
      : { code: write((mode === 'publish-first' ? first : next).definition), revision: (mode === 'publish-first' ? first : next).revision, ...saved };
  const list = answer('list-none').body;
  return {
    list: { ...list, automations: [rowOf(doc)] },
    docs: new Map([[doc.name, doc]]),
    drafts: new Map([[doc.name, draft]]),
    question: mode === 'publish-first' ? 'changes-first' : 'changes-next',
    codes: { 1: write(first.definition), 2: write(next.definition) },
  };
}

// The automation once its draft is its newest version.
function publishedDoc(doc, asked, body) {
  const file = answer('published').body;
  const number = (doc.versions[0]?.number ?? 0) + 1;
  const versions = [{ ...file.versions[0], number, note: body.note ?? '', hash: asked.hash }, ...doc.versions];
  return {
    ...doc,
    version: number,
    versions,
    versionsTotal: versions.length,
    draft: false,
    state: doc.pausedBy.length ? 'paused' : 'on',
    approvedBy: file.approvedBy,
    approvedOn: file.approvedOn,
    definition: asked.definition,
    mayDo: asked.mayDo,
    hash: asked.hash,
  };
}

// The documents behind the list: the one the files hold, and others made from
// it, each with its row, two that start by hand otherwise.
function runsStanding() {
  const list = answer('list-runs').body;
  const held = answer('automation-runs').body;
  const hand = (starts) => ({ ...held.definition, starts });
  const docs = new Map(list.automations.map((row) => [row.name, { ...held, ...row }]));
  docs.set('own.done', held);
  const plain = (id, title) => ({ kind: 'hand', id, ...(title ? { title } : null), next: 's0' });
  if (docs.has('own.long')) docs.set('own.long', { ...docs.get('own.long'), definition: hand([plain('by-hand')]) });
  docs.set('own.two', { ...held, name: 'own.two', title: 'two starts', lastRun: null, nextRun: null, definition: hand([plain('all', 'everything'), plain('one', 'one title')]) });
  return { list, docs, drafts: new Map() };
}

// A run's page: the steps in pages that count how often a step began, with next
// on all but the last; ?step= the rows of one time, with more of their texts.
function runPage(body, searchParams) {
  const step = searchParams.get('step');
  if (step !== null) {
    const whole = answer('run-step').body;
    return { ...body, steps: body.id === whole.id && step === 's0:1' ? whole.steps : body.steps.filter((r) => r.path === step) };
  }
  const visits = [];
  for (const row of body.steps) {
    if (visits.at(-1)?.[0].path === row.path) visits.at(-1).push(row);
    else visits.push([row]);
  }
  const limit = Number(searchParams.get('limit') ?? 50);
  const offset = Number(searchParams.get('offset') ?? 0);
  return { ...body, steps: visits.slice(offset, offset + limit).flat(), ...(offset + limit < visits.length ? { next: offset + limit } : null) };
}

function runsOf(name) {
  if (name === 'own.done') return answer('runs').body;
  const runs = RUN_FILES.map((f) => answer(f).body)
    .filter((b) => b.automation === name)
    .map(factsOf);
  return { runs, total: runs.length };
}

// ─── what is told, the switch and after a restore ────────────────────────────
// ?told=some: what automations told, as the server's file holds it; old: a
// portal-api from before it; down: no answer of use. Without it nothing was
// told, so that the bell's other states stay as they were. ?switch=unrun|
// forbidden|refused|cluster: the switch is refused. ?automations=restored: two
// automations a restore paused, one of them paused by an admin too.
const SWITCH_REFUSALS = {
  unrun: 'settings-not-operated',
  forbidden: 'settings-write-forbidden',
  refused: 'settings-write-refused',
  cluster: 'settings-cluster-failed',
};

function toldMock(asking) {
  const states = new Map();
  return (req, pathname, send) => {
    const at = /^\/api\/portal\/automation-notices(?:\/([^/]+))?(?:\/(read))?$/.exec(pathname);
    if (!at) return false;
    const mode = cookie(req, 'mock-told');
    if (mode === 'old') return send(404, { error: 'not-found' });
    if (mode === 'down') return send(502, { error: 'cluster-failed' });
    if (!states.has(mode)) states.set(mode, answer(mode === 'some' ? 'notices' : 'notices-none').body);
    const held = states.get(mode);
    const unseen = () => held.notices.filter((n) => !n.seen).length;
    if (req.method === 'GET') {
      const open = cookie(req, 'mock-automations') === 'ask' ? asking.list(Number(cookie(req, 'mock-questions') || 0)) : null;
      return send(200, { ...held, ...open, unseen: unseen() });
    }
    if (at[1] === 'read-all') {
      const read = unseen();
      for (const n of held.notices) n.seen = true;
      return send(200, { read, unseen: 0 });
    }
    const notice = held.notices.find((n) => n.id === at[1]);
    if (!notice) return send(404, { error: 'no-notice' });
    notice.seen = true;
    return send(200, { unseen: unseen() });
  };
}

// The list once the restore's pause is lifted from every automation.
function resumeRestored(list) {
  const said = answer('resume-restored').body;
  list.automations = list.automations.map((row) => {
    const pausedBy = row.pausedBy.filter((p) => p.by !== 'restore');
    return { ...row, pausedBy, state: row.state === 'paused' && pausedBy.length === 0 ? 'on' : row.state };
  });
  list.pausedByRestore = 0;
  return said;
}

export function automationsMock() {
  const states = new Map();
  const asking = questionsMock();
  const serveTold = toldMock(asking);
  // What the switch was last set to, by what stands.
  const switched = new Map();
  // The runs that were stopped here.
  const stopped = new Map();
  const serveAgain = againMock();
  const serveTest = testMock();

  function serveRun(searchParams, send, file, id, stop) {
    // …15 is in the list of runs alone: shown as the run that ended.
    const name = id === runId(15) ? 'run-done' : RUN_FILES.find((f) => answer(f).body.id === id);
    if (!name) return file(stop ? 'run-stop-none' : 'run-none');
    const body = stopped.get(id) ?? { ...answer(name).body, id };
    if (!stop) return send(200, runPage(body, searchParams));
    if (['done', 'stopped', 'failed'].includes(body.state)) return file('run-stop-ended');
    if (id === runId(6)) {
      stopped.set(id, answer('run-stopped').body);
      return file('run-stop');
    }
    const next = { ...body, state: 'stopped', reason: 'by-admin', stoppedBy: 'harness', stoppedAt: new Date().toISOString(), ended: new Date().toISOString() };
    delete next.waitsFor;
    delete next.until;
    stopped.set(id, next);
    return send(200, next);
  }

  function startRun(req, doc, body, send, file) {
    if (cookie(req, 'mock-automations-on') !== '1') return file('start-off');
    if (doc.state === 'waiting') return file('start-not-approved');
    if (doc.state === 'paused') return file('start-paused');
    if (doc.state === 'removed') return file('start-removed');
    const hands = (doc.definition?.starts ?? []).filter((s) => s.kind === 'hand');
    if (hands.length === 0) return file('start-no-hand');
    if (hands.length > 1 && !body?.start) return file('start-needed');
    return send(201,{ ...answer('run-started').body, automation: doc.name, title: doc.title });
  }

  return async function serveAutomations(req, res, pathname, searchParams, readBody) {
    if (cookie(req, 'mock-test') && (await serveTest(req, res, pathname, searchParams, readBody, cookie(req, 'mock-test')))) return true;
    if (cookie(req, 'mock-again') && (await serveAgain(req, res, pathname, searchParams, readBody, cookie(req, 'mock-again')))) return true;
    // An answer's route stands beside a run's.
    const answers = /^\/api\/portal\/automation-runs\/[^/]+\/answer$/.test(pathname);
    const at = /^\/api\/portal\/automations(?:\/([^/]+))?(?:\/([a-z]+))?(?:\/(\d+))?$/.exec(pathname);
    const run = /^\/api\/portal\/automation-runs\/([^/]+)(\/stop)?$/.exec(pathname);
    const palette = pathname === '/api/portal/automation-steps';
    const told = pathname.startsWith('/api/portal/automation-notices');
    if (!at && !palette && !run && !told && !answers) return false;
    const mode = cookie(req, 'mock-automations');
    const send = (status, body) => {
      res.writeHead(status, { 'Content-Type': 'application/json' });
      res.end(body === null ? '' : JSON.stringify(body));
      return true;
    };
    const file = (name) => {
      const a = answer(name);
      return send(a.status, a.body);
    };
    // Told before the automations' own states: the bell reads it on every page.
    if (told) return serveTold(req, pathname, send);
    if (mode === 'down') {
      res.writeHead(502, { 'Content-Type': 'text/plain' });
      res.end('bad gateway');
      return true;
    }
    if (mode === 'old') {
      res.writeHead(404, { 'Content-Type': 'text/plain' });
      res.end('404 page not found');
      return true;
    }
    if (mode === 'slow') return true;
    if (palette) return send(200, paletteOf(req));
    const within = run && cookie(req, 'mock-inner') && innerRun(decodeURIComponent(run[1]));
    if (within) return send(200, drawnPage({ ...within, marks: itemMarks(within, searchParams) }, searchParams));
    if ((run || answers) && mode === 'ask') {
      const served = await asking.serve(req, res, pathname, searchParams, readBody, send, cookie(req, 'mock-answer') === 'taken');
      return served || file('run-none');
    }
    if (run && mode === 'drawing') {
      const found = DRAWING_FILES.map((f) => answer(f).body).find((b) => b.id === decodeURIComponent(run[1]));
      return found ? send(200, drawnPage(found, searchParams)) : file('run-none');
    }
    if (run && mode === 'frames') {
      const found = FRAME_FILES.map((f) => answer(f).body).find((b) => b.id === decodeURIComponent(run[1]));
      return found ? send(200, drawnPage({ ...found, marks: itemMarks(found, searchParams) }, searchParams)) : file('run-none');
    }
    if (run) return serveRun(searchParams, send, file, decodeURIComponent(run[1]), !!run[2]);

    const publishes = ['publish-first', 'publish-next', 'versions'].includes(mode);
    if (!states.has(mode)) states.set(mode, mode === 'runs' ? runsStanding() : publishes ? publishingStanding(mode) : standing(mode));
    const { list, docs, drafts, question: asksOfDraft, codes } = states.get(mode);
    const name = at[1] && decodeURIComponent(at[1]);
    const action = at[2];
    if (name === 'settings' && req.method === 'PATCH') {
      const refusal = SWITCH_REFUSALS[cookie(req, 'mock-switch')];
      if (refusal) return file(refusal);
      const { enabled } = await readBody(req);
      switched.set(mode, enabled);
      return send(200, { enabled, runsKeptDays: 90 });
    }
    if (name === 'resume-restored' && req.method === 'POST') return send(200, resumeRestored(list));
    const saved = () => ({ savedBy: cookie(req, 'mock-who') || 'harness', savedAt: new Date().toISOString() });
    if (!name && req.method === 'POST') {
      // With code where it is imported.
      const sent = await readBody(req);
      const { title, key } = sent;
      if (!/^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/.test(key)) return file('made-name-refused');
      if (docs.has(`own.${key}`)) return file('made-name-taken');
      if (!title?.trim() || [...title].length > 40) return send(400, { error: 'title' });
      const code = sent.code ?? write({ flow: 1, title, starts: [], steps: [] });
      const { body } = answer('automation-draft');
      const made = { ...body, name: `own.${key}`, title, version: null, definition: parse(code).definition ?? null, versions: [], versionsTotal: 0 };
      docs.set(made.name, made);
      list.automations.push(rowOf(made));
      drafts.set(made.name, { code, revision: 1, ...saved() });
      return send(201, draftDoc(req, made.name, drafts.get(made.name)));
    }
    if (!name) {
      // The fact nobody sends, where one is named.
      // A fact's name has dots.
      const away = /(?:^|;\s*)mock-away=([a-z0-9.-]+)/.exec(req.headers.cookie ?? '')?.[1];
      return send(200, {
        ...list,
        ...(away ? { factsAway: [away] } : null),
        enabled: switched.get(mode) ?? cookie(req, 'mock-automations-on') === '1',
        automations: [...list.automations.map((row) => (docs.has(row.name) ? { ...row, ...rowOf(docs.get(row.name)) } : row)), ...(cookie(req, 'mock-inner') ? ROWS : [])],
      });
    }
    const doc = docs.get(name);
    if (!doc) return file('automation-none');
    const keep = (next, status = 200) => {
      docs.set(next.name, next);
      return send(status, next);
    };
    if (action === 'draft') {
      if (doc.from !== 'own') return file('draft-not-own');
      if (!drafts.has(name)) drafts.set(name, firstDraft(doc));
      const held = drafts.get(name);
      if (req.method === 'GET') return send(200, draftDoc(req, name, held));
      const body = req.method === 'PUT' ? await readBody(req) : { revision: Number(searchParams.get('revision')) };
      if (body.revision !== held.revision) return send(409, { error: 'changed-meanwhile', values: { by: held.savedBy ?? '', at: held.savedAt ?? '' } });
      const next = { code: req.method === 'PUT' ? body.code : null, revision: held.revision + 1, ...saved() };
      drafts.set(name, next);
      const answered = draftDoc(req, name, next);
      docs.set(name, { ...doc, draft: next.code !== null, ...(doc.version === null && answered.definition ? { definition: answered.definition } : null) });
      return send(200, answered);
    }
    if (req.method === 'GET' && action === 'versions') {
      if (at[3] === undefined) return send(200, { versions: doc.versions.slice(Number(searchParams.get('offset') ?? 0)), total: doc.versionsTotal });
      const { body } = answer('version');
      const code = codes?.[at[3]] ?? write(doc.definition);
      return send(200, { ...body, number: Number(at[3]), code, definition: parse(code).definition });
    }
    if (req.method === 'GET' && !action) return send(200, doc);
    if (req.method === 'GET' && action === 'changes') {
      if (searchParams.get('version') === null && asksOfDraft) {
        const held = drafts.get(name);
        if (held.code === null) return file('publish-no-draft');
        return send(200, { ...answer(asksOfDraft).body, revision: held.revision });
      }
      const question = QUESTIONS[`${name} ${searchParams.get('version')}`];
      return question ? file(question) : send(404, { error: 'no-version' });
    }
    if (req.method === 'POST' && action === 'publish') {
      const body = await readBody(req);
      const held = drafts.get(name);
      // The revision first, as the server holds it: a second try after a lost
      // answer finds another.
      if (body.revision !== held?.revision) return send(409, { error: 'changed-meanwhile', values: { by: held?.savedBy ?? '', at: held?.savedAt ?? '' } });
      if (held.code === null) return file('publish-no-draft');
      const next = publishedDoc(doc, answer(asksOfDraft).body, body);
      docs.set(name, next);
      drafts.set(name, { code: null, revision: held.revision + 1, ...saved() });
      return send(200, next);
    }
    if (req.method === 'DELETE' && !action) {
      docs.delete(name);
      list.automations = list.automations.filter((a) => a.name !== name);
      return send(204, null);
    }
    if (action === 'runs') return send(200, mode === 'runs' ? runsOf(name) : answer('runs-none').body);
    const body = await readBody(req);
    if (action === 'start') return startRun(req, doc, body, send, file);
    if (action === 'approve') {
      if (doc.state !== 'waiting' && doc.newer === null) return file('approve-not-waiting');
      const approved = answer('approved');
      if (name === approved.body.name && same(body, approved.sent)) return keep(approved.body);
      return keep({
        ...doc,
        version: body.version,
        newer: null,
        state: doc.pausedBy.length ? 'paused' : 'on',
        approvedBy: 'harness',
        approvedOn: new Date().toISOString(),
        commandsChanged: [],
      });
    }
    if (action === 'pause') return keep({ ...doc, state: 'paused', pausedBy: [...doc.pausedBy, ADMIN] });
    if (action === 'resume') {
      const firstOfCopy = name === 'own.set' && doc.copiedFrom && !doc.resumed;
      if (firstOfCopy && body?.pauseOriginal === undefined) return file('copy-asks');
      if (firstOfCopy) {
        const resumed = answer('copy-resumed').body;
        if (!body.pauseOriginal) delete resumed.pausedByOriginal;
        return keep({ ...resumed, resumed: true });
      }
      return keep({ ...doc, state: doc.approvedBy ? 'on' : 'waiting', pausedBy: [] });
    }
    if (action === 'withdraw') {
      if (!doc.approvedBy) return file('withdraw-not-approved');
      const withdrawn = answer('withdrawn').body;
      return keep(name === withdrawn.name ? withdrawn : { ...doc, state: 'waiting', approvedBy: null, approvedOn: null });
    }
    if (action === 'settings') {
      const sent = body?.parameters ?? {};
      const saved = answer('parameters-saved');
      if (name === saved.body.name && same(sent, saved.sent.parameters)) return keep(saved.body);
      if (sent.batch > 200) return file('parameters-refused');
      return keep({ ...doc, parameters: doc.parameters.map((p) => (p.name in sent ? { ...p, value: sent[p.name] } : p)) });
    }
    if (action === 'copy') {
      if (docs.has(`own.${body.key}`)) return file('copy-name-taken');
      const copied = answer('copied').body;
      const copy = { ...copied, name: `own.${body.key}`, title: body.title, copiedFrom: { ...copied.copiedFrom, name, title: doc.title } };
      docs.set(copy.name, copy);
      list.automations.push(rowOf(copy));
      return send(201, copy);
    }
    return send(404, { error: 'no-automation' });
  };
}
