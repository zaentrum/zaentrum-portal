// The runs of an automation as the pages read them (R.C38, R.C33): the list of
// them, one with its steps, and what a start takes. Pure, so npm test runs it
// under node.
import type { Shown } from './automationNotices.ts';
import { refusalOf, shown, type Parameter } from './automations.ts';
import { words } from './automationsWords.ts';
import { isTime } from './date.ts';
import { entries, own, str, type Definition } from './flow/form.ts';
import type { PaletteOutput } from './palette.ts';

// ─── what portal-api answers (server/internal/api/automationrunread.go) ───────

export interface LastRun {
  id: string;
  state: string;
  reason?: string;
  began: string;
  ended?: string;
}

export interface RunFacts {
  id: string;
  version: number;
  start: string;
  startKind: string;
  startedBy?: string;
  startedByLine: string;
  began: string;
  ended?: string;
  state: string;
  reason?: string;
  waitsFor?: string;
  until?: string;
  // done and of are null where the value isn't there.
  progress?: { done: unknown; of: unknown };
  progressText?: string;
  stoppedBy?: string;
  stoppedAt?: string;
  // The fact that started it.
  fact?: { name: string; eventId: string; occurredAt?: string };
  // The run it is inside, and the run whose failure began it, where that is
  // kept. automation is left out of one that is gone.
  outer?: { id: string; automation?: string; path?: string };
  failedRun?: { id: string; automation?: string };
  // Of a run again: the failed run it goes on for, and from which step. Of
  // that one: the run that goes on for it, unless it was stopped.
  againOf?: { id: string; automation?: string; step?: string };
  wentOn?: { id: string; automation?: string; state?: string; by?: string; at?: string };
}

// The run inside a step, as it is now (R.C48): state is left out of one that is
// gone, and one that waits says for what.
export interface InnerRun {
  id: string;
  automation: string;
  version: number;
  state?: string;
  reason?: string;
  waitsFor?: string;
  until?: string;
}

export interface RunList {
  runs: RunFacts[];
  total: number;
}

export interface ShownText {
  text: string;
  size: number;
  cut: boolean;
}

export interface Try {
  at: string;
  ended?: string;
  came?: string;
  code?: string;
  details?: string;
}

// One item of a loop, or one branch of a side by side: which one, from 1, and how
// many there are. n is not there of a branch where the run's code can't be read.
export interface Item {
  frame: string;
  n?: number;
  of: number;
  // Of a question alone, where no flow says them: the frame's title, and of a
  // parallel the branch's name.
  title?: string;
  branch?: string;
}

export interface StepRow {
  path: string;
  step: string;
  visit: number;
  kind: string;
  // The items and branches it stands in, from the outside in.
  items?: Item[];
  name: string;
  title?: string;
  command?: string;
  state: string;
  began: string;
  ended?: string;
  until?: string;
  exit?: string;
  reason?: string;
  field?: string;
  code?: string;
  details?: string;
  // Where in a script's code its reason is.
  line?: number;
  // Of a test (R.C51): from where the answer of a call that wasn't made was
  // taken, that a past answer is only partly kept, and the problem of the draft
  // that stopped the step.
  answerFrom?: 'typed' | 'run';
  cut?: boolean;
  problem?: string;
  // A script asked for this plan or this call: the step's own row is another.
  asked?: boolean;
  // Of a step that runs another automation: its full name, and the run inside.
  automation?: string;
  inner?: InnerRun;
  number?: number;
  tries?: Try[];
  // In a page of steps each text is its beginning; the read of one step's time
  // (?step=) has more of it.
  given?: ShownText;
  answer?: ShownText;
  // What a wait brought.
  followed?: ShownText;
  // How many came and how many there are, of a command with pages, as the
  // answer was taken; a run from before has none.
  page?: { entries: number; total?: number };
}

export interface RunPage extends RunFacts {
  automation: string;
  title: string;
  // steps are a page of the rows, newest first. total is how often a step
  // began, which limit, offset and next count; next, the offset of the page
  // after this one, is left out on the last.
  steps: StepRow[];
  total: number;
  next?: number;
  // What the run was given.
  input?: ShownText;
  // Of a test (R.C51): the draft's revision it was of, where it was of no
  // version, and then there is no version; the past run whose input it had; and
  // how many paths ended as not called.
  test?: boolean;
  revision?: number;
  fromRun?: string;
  notCalled?: number;
  // Asked for with drawing=1: the flow this run runs, null where it can't be
  // read any more; and a mark for each step the run came to, also asked for
  // alone with drawing=marks.
  definition?: Definition | null;
  marks?: RunMark[];
  // For an admin, the open questions of the run, the oldest first, at most 100,
  // and how many there are. Left out where there is none.
  questions?: RunQuestion[];
  questionsTotal?: number;
}

// An open question as the page of its run holds it, its text whole.
export interface RunQuestion {
  // What an answer names as its step; step is the step's title.
  path: string;
  step: string;
  items?: Item[];
  shows: Shown[];
  since: string;
  until: string;
}

// One step of a run on its drawing. path, state, began, ended, until and reason
// are those of the last time it began, times and exits of every time.
export interface RunMark {
  step: string;
  times: number;
  // What step= takes.
  path: string;
  state: string;
  began: string;
  ended?: string;
  until?: string;
  reason?: string;
  exits: string[];
  // Of a frame, of the last time it began: its items or branches, which add up
  // to total, and of a loop the item the marks of the steps in it are of. A side
  // by side that goes on in a run whose code can't be read has none of them.
  total?: number;
  done?: number;
  failed?: number;
  left?: number;
  running?: number;
  shown?: number;
  // The run inside the step, of the last time it began.
  inner?: InnerRun;
}

// ─── states and words ────────────────────────────────────────────────────────

// How many rows of runs and of steps there are at first, and "show more" adds;
// and the most one read of a run's steps answers.
export const PAGE = 50;
export const MOST_STEPS = 100;
// How long after an answer a run that goes on is read again.
export const AGAIN_MS = 5_000;

export const isOver = (state: string): boolean => state === 'done' || state === 'stopped' || state === 'failed';

// Whether a run inside one of these isn't over, though the run around it may
// be: one that is gone has no state.
export const goesInside = (of: { inner?: InnerRun }[]): boolean => of.some((x) => !!x.inner?.state && !isOver(x.inner.state));

export const stateWord = (state: string): string => (Object.hasOwn(words.run.state, state) ? words.run.state[state] : state);

export const STATE_STATUS: Record<string, 'success' | 'error' | 'information' | 'neutral'> = {
  running: 'information',
  waiting: 'information',
  paused: 'neutral',
  done: 'success',
  stopped: 'neutral',
  failed: 'error',
  // Of a step alone: done in the run this one goes on for.
  kept: 'neutral',
  // Of a step of a test.
  'not-called': 'neutral',
};

// A reason's word: why a run or a step failed, or why a run was stopped.
export function reasonWord(code: string): string {
  if (Object.hasOwn(words.reason, code)) return words.reason[code];
  return Object.hasOwn(words.run.stopped, code) ? words.run.stopped[code] : code;
}

export function kindWordOf(kind: string): string {
  if (kind === 'plan') return words.run.plan;
  return Object.hasOwn(words.kindOf, kind) ? words.kindOf[kind] : kind;
}

export const waitsWord = (what: string): string => (Object.hasOwn(words.run.waits, what) ? words.run.waits[what] : what);

// Who or what started a run: the kind's word, and for one by hand the person.
export function startedBy(run: Pick<RunFacts, 'startKind' | 'startedBy' | 'startedByLine'>): { kind: string; person?: string } {
  const kind = words.start[run.startKind] ?? (run.startKind || run.startedByLine);
  return run.startKind === 'hand' && run.startedBy ? { kind, person: run.startedBy } : { kind };
}

// The other run a run's page leads to: the one it is inside, or the one whose
// failure began it. It is there while the server names its automation; one that
// is gone is named still, without a page: by the automation that a failure's
// input holds, else by its id.
export function otherRunOf(run: RunFacts & { input?: ShownText }): { id: string; name: string; there: boolean } | null {
  const other = run.startKind === 'flow' ? run.outer : run.startKind === 'failed' ? run.failedRun : undefined;
  if (other?.automation) return { id: other.id, name: other.automation, there: true };
  const given = run.startKind === 'failed' && run.input && !run.input.cut ? parsed(run.input.text)?.v : null;
  const text = (name: string): string => {
    const value = typeof given === 'object' && given !== null && Object.hasOwn(given, name) ? (given as Record<string, unknown>)[name] : undefined;
    return typeof value === 'string' ? value : '';
  };
  const id = other?.id ?? text('run');
  const name = text('automation') || id;
  return name ? { id, name, there: false } : null;
}

// Why a run ended, or is about to, with who stopped it. A run that came to its
// end by itself has no stop, also where one was asked for.
export function reasonOf(run: RunFacts): { word: string; person?: string } | null {
  if (run.state === 'done') return null;
  if (run.state === 'failed') return run.reason ? { word: reasonWord(run.reason) } : null;
  const code = run.reason ?? (run.stoppedBy ? 'by-admin' : null);
  if (!code) return null;
  return { word: reasonWord(code), ...(code === 'by-admin' && run.stoppedBy ? { person: run.stoppedBy } : null) };
}

// stop may be asked for while the run goes on and nobody has.
export const mayStop = (run: RunFacts): boolean => !isOver(run.state) && !run.stoppedAt && !run.stoppedBy;

// ─── times and sizes ─────────────────────────────────────────────────────────

const two = (n: number) => String(n).padStart(2, '0');

// clockText is the time of day, “13:01”, in the browser's time zone.
export function clockText(iso: string): string {
  const d = new Date(iso);
  return Number.isNaN(d.getTime()) ? iso : `${two(d.getHours())}:${two(d.getMinutes())}`;
}

const MONTH = new Intl.DateTimeFormat('en-GB', { month: 'long' });

// The time of a step: the time of day alone on the day the run began, else the
// date before it, “23 December, 13:01”. The date is one word to break at.
export function stepTime(iso: string, runBegan: string): string {
  const d = new Date(iso);
  const began = new Date(runBegan);
  if (Number.isNaN(d.getTime()) || Number.isNaN(began.getTime()) || d.toDateString() === began.toDateString()) return clockText(iso);
  return `${d.getDate()}\u00a0${MONTH.format(d)}, ${clockText(iso)}`;
}

// How long a run took: “1 s”, “11 min”, “3 h 12 min”. Null while it goes on.
export function tookText(began: string, ended: string | undefined): string | null {
  const ms = ended ? Date.parse(ended) - Date.parse(began) : NaN;
  if (Number.isNaN(ms)) return null;
  const s = Math.max(0, Math.floor(ms / 1000));
  if (s < 60) return `${s} s`;
  const min = Math.floor(s / 60);
  if (min < 60) return `${min} min`;
  const [big, small] = min < 48 * 60 ? [`${Math.floor(min / 60)} h`, min % 60 ? `${min % 60} min` : ''] : [`${Math.floor(min / 1440)} d`, Math.floor((min % 1440) / 60) ? `${Math.floor((min % 1440) / 60)} h` : ''];
  return small ? `${big} ${small}` : big;
}

const RELATIVE = new Intl.RelativeTimeFormat('en', { numeric: 'always' });

// How long ago a time was, or how long it is until then: “9 hours ago”, “in 9
// hours”. What is no time stays as it is.
export function relativeText(iso: string, now: number): string {
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return iso;
  const s = (t - now) / 1000;
  const size = Math.abs(s);
  const [unit, of]: [Intl.RelativeTimeFormatUnit, number] =
    size < 60 ? ['second', 1] : size < 3600 ? ['minute', 60] : size < 48 * 3600 ? ['hour', 3600] : ['day', 86400];
  const n = Math.floor(size / of);
  return RELATIVE.format(s < 0 ? (n === 0 ? -0 : -n) : n, unit);
}

export const countText = (n: number): string => n.toLocaleString('en-US');

// How large a text of a run's log is, as the specification writes its sizes.
export function logSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)} KiB`;
  return `${Math.round((bytes / 1024 / 1024) * 10) / 10} MiB`;
}

// ─── progress ────────────────────────────────────────────────────────────────

const numberOf = (v: unknown): number | null => (typeof v === 'number' && Number.isFinite(v) ? v : null);
const partText = (v: unknown): string => (v === null || v === undefined ? '—' : typeof v === 'number' ? countText(v) : shown(String(v)));

export function progressOf(progress: { done: unknown; of: unknown }) {
  const done = numberOf(progress.done);
  const of = numberOf(progress.of);
  return {
    text: words.run.of(partText(progress.done), partText(progress.of)),
    bar: done !== null && of !== null && of > 0 ? { value: done, max: of } : null,
  };
}

// ─── a step's answer ─────────────────────────────────────────────────────────

const parsed = (text: string): { v: unknown } | null => {
  try {
    return { v: JSON.parse(text) };
  } catch {
    return null;
  }
};

const scalar = (v: unknown): string => (v === null ? '—' : typeof v === 'boolean' ? (v ? words.approve.yes : words.approve.no) : v === '' ? '""' : shown(String(v)));

// The most a step's row says of its answer.
const LABELLED = 4;

export interface Labelled {
  path: string;
  label: string;
  value: string;
}

// labelled is what a row says of a step's answer: the paths the command's
// declaration names, each label with its value, four at most. What is a list or
// an object is left out, and so is what the answer doesn't have.
export function labelled(answer: ShownText | undefined, outputs: PaletteOutput[]): Labelled[] {
  const read = answer && !answer.cut ? parsed(answer.text) : null;
  if (!read) return [];
  const out: Labelled[] = [];
  for (const o of outputs) {
    if (!o.path || out.length === LABELLED) continue;
    let v: unknown = read.v;
    for (const part of o.path.split('.')) v = typeof v === 'object' && v !== null && !Array.isArray(v) && Object.hasOwn(v, part) ? (v as Record<string, unknown>)[part] : undefined;
    if (v === undefined || (typeof v === 'object' && v !== null)) continue;
    out.push({ path: o.path, label: o.label || o.path, value: scalar(v) });
  }
  return out;
}

// A text of a row as far as it is at hand: the list's where that is the whole,
// else the one read of its step's time, once there is one.
export const fuller = (listed: ShownText | undefined, read: ShownText | undefined): ShownText | undefined => (listed?.cut ? (read ?? listed) : listed);

// A name or a value on its line: each sign that can't be seen written out, and
// what would break the line written as JSON, so that it can't pass for the line
// of another name.
const onALine = (s: string) => shown(s.includes('\n') ? JSON.stringify(s) : s);

// What a step was given or answered, as text: an object a line for each name,
// what lies deeper written out. A text that is cut, or holds a number past what
// is exact, stands as it came.
export function asText(t: ShownText): string {
  const read = readWhole(t);
  if (!read || typeof read.v !== 'object' || read.v === null) return shown(t.text);
  if (Array.isArray(read.v)) return shown(JSON.stringify(read.v, null, 2));
  return Object.entries(read.v)
    .map(([name, v]) => `${onALine(name)}: ${typeof v === 'string' ? onALine(v) : shown(JSON.stringify(v))}`)
    .join('\n');
}

const readWhole = (t: ShownText) => (t.cut || /[:[,]\s*-?\d{16}/.test(t.text) ? null : parsed(t.text));

// What a tell step shows, its given, as asText writes it, with each time apart,
// to be drawn as a date: a value that is one, or an entry of a list.
export function toldParts(t: ShownText): (string | { at: string })[] {
  const read = readWhole(t);
  if (!read || typeof read.v !== 'object' || read.v === null || Array.isArray(read.v)) return [asText(t)];
  const time = (v: unknown): v is string => typeof v === 'string' && isTime(v);
  return Object.entries(read.v).flatMap(([name, v], i) => {
    const head = `${i > 0 ? '\n' : ''}${onALine(name)}: `;
    if (typeof v === 'string') return time(v) ? [head, { at: v }] : [head + onALine(v)];
    if (!Array.isArray(v) || !v.some(time)) return [head + shown(JSON.stringify(v))];
    return [
      `${head}[`,
      ...v.flatMap((x, n) => {
        const comma = n > 0 ? ',' : '';
        return time(x) ? [`${comma}"`, { at: x }, '"'] : [comma + shown(JSON.stringify(x))];
      }),
      ']',
    ];
  });
}

// The word of one try of a call: what came back.
export function tryWord(t: Try): string {
  if (!t.came) return words.run.state.running;
  if (t.came === 'answered') return words.run.state.done;
  if (t.came === 'silent') return words.reason['no-answer'];
  if (t.came === 'held') return reasonWord(t.code ?? '') || words.run.state.failed;
  return reasonWord(t.came);
}

// ─── the rows of the steps ───────────────────────────────────────────────────

// A visit is the rows of one time a step began. The server's pages are counted
// in visits.
export interface Visit {
  path: string;
  rows: StepRow[];
}

export function visitsOf(steps: StepRow[]): Visit[] {
  const out: Visit[] = [];
  for (const row of steps) {
    const last = out.at(-1);
    if (last?.path === row.path) last.rows.push(row);
    else out.push({ path: row.path, rows: [row] });
  }
  return out;
}

// What was read anew stands first, and behind it what was held and not read
// again. Nothing that was shown is dropped. key names a visit or a run.
export function mergeNewest<T>(read: T[], held: T[], key: (x: T) => string): T[] {
  const has = new Set(read.map(key));
  return [...read, ...held.filter((x) => !has.has(key(x)))];
}

// An older page stands behind what is held.
export function appendOlder<T>(held: T[], older: T[], key: (x: T) => string): T[] {
  const has = new Set(held.map(key));
  return [...held, ...older.filter((x) => !has.has(key(x)))];
}

export const visitKey = (v: Visit): string => v.path;
export const runKey = (r: RunFacts): string => r.id;

export interface Keyed {
  key: string;
  row: StepRow;
}

// The rows of the visits, each with a key that stays while the run goes on: a
// plan comes to stand before a call's row, and a call gets its number later.
export function keyed(visits: Visit[]): Keyed[] {
  return visits.flatMap((v) => {
    const plans = v.rows.filter((r) => r.kind === 'plan').length;
    const nth = { plan: plans, step: v.rows.length - plans };
    return v.rows.map((row) => {
      const of = row.kind === 'plan' ? 'plan' : 'step';
      return { key: `${v.path} ${of} ${--nth[of]}`, row };
    });
  });
}

// The step that failed: the newest row that failed, an end only where no other
// did, and with it the other rows of that time that failed, as its plan.
export function failedRows(rows: Keyed[]): Keyed[] {
  const failed = rows.filter((r) => r.row.state === 'failed');
  const one = failed.find((r) => r.row.kind !== 'end') ?? failed[0];
  return one ? failed.filter((r) => r.row.path === one.row.path) : [];
}

// Whether a row has a text that the page of steps only began.
export const hasCut = (row: StepRow): boolean => !!(row.given?.cut || row.answer?.cut || row.followed?.cut);

// ─── a start by hand ─────────────────────────────────────────────────────────

export interface Take extends Omit<Parameter, 'value' | 'default'> {
  default?: unknown;
}

export interface HandStart {
  id: string;
  title: string;
  takes: Take[];
}

export function handStarts(d: Definition | null): HandStart[] {
  return entries(own(d, 'starts'))
    .filter((s) => str(own(s, 'kind')) === 'hand')
    .map((s) => ({
      id: str(own(s, 'id')),
      title: str(own(s, 'title')) || str(own(s, 'id')),
      takes: entries(own(s, 'takes')) as unknown as Take[],
    }));
}

// ─── one key for each press ──────────────────────────────────────────────────

export function newKey(): string {
  // Not randomUUID, which a page on plain http doesn't have.
  return Array.from(crypto.getRandomValues(new Uint8Array(16)), (b) => b.toString(16).padStart(2, '0')).join('');
}

// Nothing came back: the request broke off, ran out of time, or a proxy
// answered in portal-api's place.
export function unanswered(e: unknown): boolean {
  if (e instanceof SyntaxError) return false;
  const status = (e as { status?: unknown } | null)?.status;
  if (typeof status !== 'number') return true;
  return (status === 502 || status === 503 || status === 504) && !refusalOf(e);
}

// How often, and how far apart, a press is sent again while its first call
// still runs.
const RUNNING = 5;
export const RUNNING_MS = 2_000;

// press sends what one press asks for, with a key of its own. A press that got
// no answer is sent once more with the same key, so that what was done the
// first time is not done again.
export async function press<T>(call: (key: string) => Promise<T>, wait: (ms: number) => Promise<void>): Promise<T> {
  const key = newKey();
  try {
    return await call(key);
  } catch (e) {
    if (!unanswered(e)) throw e;
  }
  for (let again = 0; ; again++) {
    try {
      return await call(key);
    } catch (e) {
      if (again === RUNNING || refusalOf(e)?.code !== 'key-running') throw e;
      await wait(RUNNING_MS);
    }
  }
}
