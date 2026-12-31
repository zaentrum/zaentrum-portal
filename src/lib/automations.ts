// The automations' pages (R.C38): what portal-api answers, and how the pages
// read it. Pure, so npm test runs it under node.
import type { LastRun } from './automationRuns.ts';
import { problemWord, words } from './automationsWords.ts';
import { entries, own, str, stepIDs, type Definition, type M } from './flow/form.ts';

// ─── what portal-api answers (server/internal/api/automations*.go) ───────────

export type State = keyof typeof words.state;

export interface Fault {
  line: number;
  code: string;
}
export interface PausedBy {
  by: 'admin' | 'automation' | 'restore';
  name: string;
  at: string;
}
export interface Row {
  name: string;
  title: string;
  from: string;
  fromTitle?: string;
  version: number | null;
  newer: number | null;
  draft: boolean;
  state: Exclude<State, 'left-out'>;
  fills: boolean;
  pausedBy: PausedBy[];
  approvedBy: string | null;
  approvedOn: string | null;
  fault?: Fault;
  // Neither is there from a portal-api before runs.
  lastRun?: LastRun | null;
  nextRun?: string | null;
}
export interface LeftOut {
  name: string;
  from: string;
  release: string;
  why: { code: string; line?: number; fault?: string; problems?: Found[] };
}
export interface List {
  enabled: boolean;
  automations: Row[];
  leftOut: LeftOut[];
  // Not there from a portal-api before the switch.
  pausedByRestore?: number;
  timeZone?: string;
  timeZoneRefused?: string;
  // The facts automations name whose topic isn't there.
  factsAway?: string[];
}
// What POST …/automations/resume-restored answers: those that go on, and those
// that stay paused, each with who else paused it.
export interface Resumed {
  resumed: Named[];
  paused: (Named & { pausedBy: PausedBy[] })[];
}
export interface Found {
  line: number;
  step?: string;
  path: string;
  code: string;
  // Of a script's code that can't be read: the line in it, and what its
  // language says.
  at?: number;
  details?: string;
}
export interface Called {
  name: string;
  service: string;
  offered: boolean;
  changes: boolean;
  letsGo: boolean;
}
export interface MayDo {
  commands: Called[];
  points: string[];
  facts: string[];
  automations: string[];
  models: unknown[];
  sends: string[];
  fills: boolean;
}
export interface Parameter {
  name: string;
  label: string;
  type: 'int' | 'percent' | 'duration' | 'time' | 'bool' | 'choice' | 'text';
  default: unknown;
  value: unknown;
  least?: unknown;
  most?: unknown;
  values?: string[];
}
export interface Version {
  number: number;
  by: string;
  at: string;
  note: string;
  // The meaning's hash, as the question of publishing names it.
  hash?: string;
  fault?: Fault;
}
export interface Named {
  name: string;
  title: string;
}
export interface Doc extends Row {
  release: string;
  definition: Definition | null;
  mayDo: MayDo | null;
  parameters: Parameter[];
  backToDefault: string[];
  versions: Version[];
  versionsTotal: number;
  copiedFrom: { name: string; title: string; version: number; originalNow: number | null } | null;
  pausedByOriginal?: Named[];
}
export interface KeptCommand {
  service: string;
  changes: boolean;
  // data is null where the command says nothing of it.
  data: string[] | null;
  letsGo: boolean;
  // Of an addon's command alone.
  method?: string;
  path?: string;
  document?: unknown;
  // Of an addon's command that lets something go alone: what goes into the
  // call, and its plan with what stops it and what it binds.
  inputs?: unknown[];
  plan?: unknown;
}
export interface Change {
  path: string;
  kind: 'changed' | 'new' | 'gone' | 'order' | 'script' | 'command';
  old?: unknown;
  new?: unknown;
  lines?: { kind: 'stayed' | 'went' | 'came'; text: string }[];
}
export interface Question {
  name: string;
  title: string;
  version: number | null;
  // The draft's revision, which publishing names.
  revision?: number;
  against: number | null;
  definition: Definition | null;
  fault: Fault | null;
  mayDo: MayDo | null;
  // before is what the approved version may do; null where nothing was
  // approved. values holds each parameter's value once this one is.
  before: MayDo | null;
  values: Record<string, unknown>;
  hash: string;
  declared: string;
  person: boolean;
  outside: boolean;
  changes: Change[];
  problems: Found[];
  noAnswer: string[];
}
export interface CopyAsks {
  original: Named;
  copy: Named;
  paused: Named[];
  points: string[];
}

// ─── what a page may do ──────────────────────────────────────────────────────

// The version approve asks about: the newer one that waits, else the one shown
// where it waits for an approval. None for one that can't be read.
export function waitingVersion(doc: Doc): number | null {
  if (doc.state === 'removed' || doc.fault) return null;
  return doc.newer ?? (doc.state === 'waiting' ? doc.version : null);
}

export function actionsOf(doc: Doc) {
  const live = doc.state !== 'removed';
  const published = live && doc.version !== null;
  return {
    approve: waitingVersion(doc) !== null,
    pause: published && !doc.pausedBy.some((p) => p.by === 'admin'),
    resume: published && doc.pausedBy.length > 0,
    copy: live && !doc.fault,
    withdraw: live && doc.approvedBy !== null,
    remove: live && doc.from === 'own',
  };
}

// The body of a yes: what the question showed, as it came (R.C30).
export function approval(q: Question, person: boolean) {
  return {
    version: q.version,
    hash: q.hash,
    declared: q.declared,
    ...(q.outside || q.mayDo?.models.length ? { outside: q.outside } : {}),
    ...(q.person ? { person } : {}),
  };
}

// ─── publishing ──────────────────────────────────────────────────────────────

// The body of publishing (R.C46): the yes to what the question showed, with the
// revision of the draft it was asked of, and the note where there is one.
export function publication(q: Question, person: boolean, note: string) {
  const { version: _, ...yes } = approval(q, person);
  return { revision: q.revision, ...yes, ...(note ? { note } : {}) };
}

// The number of the newest version; 0 before the first.
export const newestVersion = (doc: Pick<Doc, 'versions'>): number => doc.versions.reduce((n, v) => Math.max(n, v.number), 0);

// Whether a publishing that got no answer was done all the same: the version it
// would have made is there, of the meaning and with the note it was sent with.
export function wasPublished(doc: Pick<Doc, 'versions'>, asked: { version: number; hash: string; note: string }): boolean {
  return doc.versions.some((v) => v.number >= asked.version && v.hash === asked.hash && v.note === asked.note);
}

// What stands in a field that holds so many signs at most, counted as the
// server counts them, by code point. More than that is cut off at the end; a
// full field takes nothing more.
export function clipped(text: string, was: string, most: number): string {
  const signs = Array.from(text);
  if (signs.length <= most) return text;
  return Array.from(was).length >= most ? was : signs.slice(0, most).join('');
}

// Whether publish can be pressed. Nothing is published with a fault or a
// problem, with something not saved, without a start and a step, or where
// nothing differs from the version that runs.
export function mayPublish(s: { fault: boolean; unsaved: boolean; problems: number; drafted: boolean; same: boolean; definition: Definition | null }): boolean {
  if (s.fault || s.unsaved || s.problems > 0 || !s.drafted || s.same) return false;
  return entries(own(s.definition, 'starts')).length > 0 && entries(own(s.definition, 'steps')).length > 0;
}

// ─── refusals ────────────────────────────────────────────────────────────────

export interface Refusal {
  code: string;
  values: Record<string, unknown>;
}

// refusalOf is a refusal of an automations route: a code with its values. Its
// message is for a terminal, and the page writes its own from the code. Null
// for anything else that went wrong: an error with a message and no values is
// none of these routes'.
export function refusalOf(e: unknown): Refusal | null {
  try {
    const body = JSON.parse((e as Error).message) as { error?: unknown; values?: unknown; message?: unknown } | null;
    if (typeof body?.error !== 'string' || (body.message !== undefined && body.values === undefined)) return null;
    return { code: body.error, values: (body.values ?? {}) as Record<string, unknown> };
  } catch {
    return null;
  }
}

export interface Said {
  message: string;
  detail?: string;
}

// saidOf is an action's refusal in the table's words. A code the table has no
// word for is the action that failed, with the code under details.
export function saidOf(action: string, r: Refusal): Said {
  const v = r.values;
  const detail = [r.code, ...Object.entries(v).map(([name, x]) => `${name}: ${typeof x === 'object' ? JSON.stringify(x) : String(x)}`)].join('\n');
  const fallback = `${action}: ${words.runFailed}`;
  const say = (message: string | undefined) => ({ message: message ?? fallback, detail });
  switch (r.code) {
    case 'changed-meanwhile':
      return say(v.by ? `${words.changedBy} ${String(v.by)}` : words.approve.outdated);
    case 'name-taken':
      return say(words.nameTaken);
    case 'name':
      return say(words.problem.name);
    case 'title':
      return say(words.problem.form);
    case 'value':
      // A start's refusal names a range that isn't there as null.
      return say(v.least == null || v.most == null ? words.problem.form : words.range(String(v.least), String(v.most)));
    // A start and a stop (automationstart.go).
    case 'automations-off':
      return say(words.off);
    case 'paused':
      return say(words.state.paused);
    case 'removed':
      return say(words.state.removed);
    case 'not-approved':
      return say(words.reason['not-approved']);
    case 'not-declared':
      return say(words.reason['not-declared']);
    case 'value-missing':
      return say(words.problem.missing);
    case 'no-run':
      return say(words.run.gone);
    case 'no-hand-start':
      return say(words.start['no-hand']);
    case 'fault':
      return say(words.fault[String(v.code)]);
    case 'problems': {
      const first = (v.problems as Found[] | undefined)?.[0];
      return say(first && problemWord(first.code, first.path));
    }
    case 'no-answer':
      return say(words.service(String(v.service)));
    case 'too-large':
      return say(words.fault['too-large']);
    default:
      return say(undefined);
  }
}

// ─── values ──────────────────────────────────────────────────────────────────

// What can't be seen, or turns the direction of what follows: control and
// format characters, line and paragraph separators, and every space but the
// plain one. The line break is left.
const UNSEEN = /(?![ \n])[\p{Cc}\p{Cf}\p{Zl}\p{Zp}\p{Zs}]/gu;

// shown is a text with each such sign written as its code, so that two texts
// that differ don't look alike.
export function shown(text: string): string {
  return text.replace(UNSEEN, (c) => {
    const n = c.codePointAt(0)!;
    return n > 0xffff ? `\\u{${n.toString(16)}}` : `\\u${n.toString(16).padStart(4, '0')}`;
  });
}

function plain(v: unknown): string {
  if (typeof v === 'string') return v === '' ? '""' : v;
  if (typeof v === 'boolean') return v ? words.approve.yes : words.approve.no;
  if (v === null || v === undefined) return 'null';
  // A list's entries stand each on a line of its own.
  if (Array.isArray(v)) return v.length === 0 ? words.approve.none : v.map((x) => (typeof x === 'object' && x !== null ? JSON.stringify(x) : plain(x))).join('\n');
  if (typeof v === 'object') return Object.keys(v).length === 0 ? words.approve.none : JSON.stringify(v);
  return String(v);
}

// valueText is a value of a definition as the question writes it: nothing is
// left out of it.
export const valueText = (v: unknown): string => shown(plain(v));

// both are the old and the new of a change as they are written. Where the two
// would read the same, as 5 and "5", they stand in JSON.
export function both(old: unknown, now: unknown, text: (v: unknown) => string = valueText): [string, string] {
  const write = (v: unknown, as: (v: unknown) => string) => (v === undefined ? '—' : as(v));
  const [a, b] = [write(old, text), write(now, text)];
  if (a.trim() !== b.trim()) return [a, b];
  const json = (v: unknown) => shown(JSON.stringify(v));
  return [write(old, json), write(now, json)];
}

// Past this a value is cut, with a way to see it whole.
export const LONG = 80;
const LINES = 6;
export const isLong = (text: string) => text.length > LONG || text.split('\n').length > LINES;
export const cut = (text: string) => `${text.split('\n', 1)[0].slice(0, LONG)}…`;

// ─── what changed ────────────────────────────────────────────────────────────

const unseg = (s: string) => s.replaceAll('~1', '/').replaceAll('~0', '~');

// labelsOf are the labels of a definition's parameters by their names.
export function labelsOf(d: Definition | null): Map<string, string> {
  return new Map(entries(own(d, 'parameters')).map((p) => [str(own(p, 'name')), str(own(p, 'label'))]));
}

// stepsOf counts a definition's steps, those in frames too.
export const stepsOf = (d: Definition): number => stepIDs(d).length - entries(own(d, 'starts')).length;

export interface Line {
  key: string;
  // of: the step's or the start's id, the parameter's label, or the command's
  // name; none for a field of the flow itself. No title: a title is no part of
  // the approval.
  of: string;
  // field: the field's words, or the name data gives it (an input, a case).
  field: string[];
  old: string;
  now: string;
  // path stands under a line whose two words another line has too.
  path: string | null;
}

// What holds names that data gave: what stands under one is that name.
const NAMED = new Set(['with', 'show', 'where', 'titles', 'labels', 'takes', 'answer']);
const WRAPPED = new Set([...NAMED, 'cases', 'branches']);

const fieldWord = (name: string) => (Object.hasOwn(words.fieldOf, name) ? words.fieldOf[name] : Object.hasOwn(words.exit, name) ? words.exit[name] : null);

// placeOf is the entry a path is in and the field's words.
export function placeOf(path: string, labels: Map<string, string>): { of: string; field: string[] } {
  const parts = path.split('/').map(unseg);
  let of = '';
  let i = 0;
  // Through the frames to the innermost step.
  while (i + 1 < parts.length && (parts[i] === 'steps' || parts[i] === 'starts')) {
    of = parts[i + 1];
    i += 2;
    if (parts[i] === 'branches' && parts[i + 2] === 'steps') i += 2;
  }
  if (i === 0 && parts[0] === 'parameters' && parts.length > 1) {
    of = labels.get(parts[1]) ?? parts[1];
    i = 2;
  }
  const rest = parts.slice(i);
  const field: string[] = [];
  let data = false;
  for (let j = 0; j < rest.length; j++) {
    const name = rest[j];
    // A name data gave is never translated, and nothing under it is taken for
    // a holder of names.
    field.push(data ? name : (fieldWord(name) ?? name));
    data = !data && WRAPPED.has(name);
  }
  // The name of an input says more than the word “inputs” before it, unless it
  // is the name of a field too: then it would be taken for that field.
  const n = rest.length;
  if (n > 1 && NAMED.has(rest[n - 2]) && !(n > 2 && WRAPPED.has(rest[n - 3])) && fieldWord(rest[n - 1]) === null) field.splice(n - 2, 1);
  return { of, field };
}

const yesNo = (v: unknown) => (v ? words.approve.yes : words.approve.no);
const kindsText = (v: unknown) => {
  if (!Array.isArray(v)) return '—';
  return v.length === 0 ? words.approve.none : v.map((k) => words.kind[String(k)] ?? shown(String(k))).join('\n');
};

// What an approval keeps of a command, each with its word.
const KEPT: [keyof KeptCommand, () => string, (v: unknown) => string][] = [
  ['service', () => words.approve.service, valueText],
  ['changes', () => words.approve.changes, yesNo],
  ['letsGo', () => words.approve.letsGo, yesNo],
  ['data', () => words.approve.data, kindsText],
  ['method', () => words.approve.method, valueText],
  ['path', () => words.approve.path, valueText],
  ['document', () => words.approve.document, valueText],
  ['inputs', () => words.approve.inputs, valueText],
  ['plan', () => words.approve.plan, valueText],
];

// changeLines are the lines of what changed, in the order they came; a script
// is shown by itself. A command declared otherwise has a line for each thing of
// it that differs. Nothing is dropped and nothing summed up.
export function changeLines(changes: Change[], labels: Map<string, string>): Line[] {
  const lines: (Line & { at: string | null })[] = [];
  for (const change of changes) {
    if (change.kind === 'script') continue;
    if (change.kind === 'command') {
      const old = change.old as KeptCommand;
      const now = change.new as KeptCommand;
      for (const [thing, word, text] of KEPT) {
        if (JSON.stringify(old[thing]) === JSON.stringify(now[thing])) continue;
        const [a, b] = both(old[thing], now[thing], text);
        lines.push({ key: `command ${change.path} ${thing}`, of: change.path, field: [word()], old: a, now: b, path: null, at: null });
      }
      continue;
    }
    const { of, field } = placeOf(change.path, labels);
    if (change.kind === 'order') field.push(words.approve.order);
    const [a, b] = both(change.old, change.new);
    lines.push({ key: `${change.kind} ${change.path}`, of, field, old: a, now: b, path: null, at: change.path });
  }
  const read = (l: Line) => JSON.stringify([l.of, l.field]);
  const seen = new Map<string, number>();
  for (const l of lines) seen.set(read(l), (seen.get(read(l)) ?? 0) + 1);
  return lines.map(({ at, ...l }) => ({ ...l, path: seen.get(read(l))! > 1 ? at : null }));
}

// newIn is what the version may do that the approved one may not. Where nothing
// was approved there is nothing to be new against.
export function newIn(q: Pick<Question, 'mayDo' | 'before'>) {
  const came = (of: (m: MayDo) => string[]) => {
    const had = q.before && new Set(of(q.before));
    return new Set(had && q.mayDo ? of(q.mayDo).filter((x) => !had.has(x)) : []);
  };
  return {
    commands: came((m) => m.commands.map((c) => c.name)),
    points: came((m) => m.points),
    facts: came((m) => m.facts),
    automations: came((m) => m.automations),
    sends: came((m) => m.sends),
  };
}

// scripts are the changed lines of each script, side by side: the old ones and
// the new ones, each with its number and whether it went or came.
export function sides(lines: NonNullable<Change['lines']>) {
  const side = (mark: 'went' | 'came') =>
    lines.filter((l) => l.kind === 'stayed' || l.kind === mark).map((l, i) => ({ n: i + 1, text: l.text, mark: l.kind === mark ? mark : null }));
  return [side('went'), side('came')] as const;
}

// ─── starts, parameters, names ───────────────────────────────────────────────

const two = (n: number) => String(n).padStart(2, '0');

// scheduleText is a schedule in words where it runs every day, week or month at
// one time, else its written form.
export function scheduleText(cron: string): string {
  const m = /^(\d{1,2}) (\d{1,2}) (\*|\d{1,2}) \* (\*|[0-6])$/.exec(cron);
  if (!m) return cron;
  const [, minute, hour, day, weekday] = m;
  const time = `${two(Number(hour))}:${two(Number(minute))}`;
  if (day === '*' && weekday === '*') return words.schedule.daily(time);
  if (day === '*') return words.schedule.weekly(words.schedule.weekdays[Number(weekday)], time);
  if (weekday === '*') return words.schedule.monthly(Number(day), time);
  return cron;
}

export interface Start {
  id: string;
  kind: string;
  // held: what the start is held to; '' for one held to nothing.
  held: string;
  written: string;
  // The fact a start by one is of, and the conditions it is held to, '' for
  // none.
  fact?: string;
  where?: string;
}

export function startsOf(d: Definition | null): Start[] {
  return entries(own(d, 'starts')).map((s) => {
    const kind = str(own(s, 'kind'));
    const cron = str(own(s, 'cron'));
    let held = '';
    if (kind === 'schedule') held = scheduleText(cron);
    else if (kind === 'point') held = str(own(s, 'point'));
    else if (kind === 'failed') held = entries(own(s, 'of')).map(String).join(', ');
    else if (kind === 'fact') {
      const where = Object.entries((own(s, 'where') ?? {}) as M).map(([name, v]) => `${name}: ${valueText(v)}`);
      held = [str(own(s, 'fact')), ...where].join(', ');
      return { id: str(own(s, 'id')), kind: words.start[kind] ?? kind, held, written: cron, fact: str(own(s, 'fact')), where: where.join(', ') };
    }
    return { id: str(own(s, 'id')), kind: words.start[kind] ?? kind, held, written: cron };
  });
}

// An automation's action is its command without the service's name.
export function actionName(c: { name: string; service: string }): string {
  return c.name.startsWith(`${c.service} `) ? c.name.slice(c.service.length + 1) : c.name;
}

export function fromText(row: { from: string; fromTitle?: string }): string {
  return words.from[row.from] ?? row.fromTitle ?? row.from;
}

// A key the server takes, of an automation of one's own.
export const isKey = (key: string): boolean => /^[a-z0-9]([a-z0-9-]{0,30}[a-z0-9])?$/.test(key);

// The name made from a title as it is typed: what the server takes as a key.
export function keyOf(title: string): string {
  return title
    .normalize('NFKD')
    .replace(/\p{M}/gu, '')
    .toLowerCase()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+/, '')
    .slice(0, 32)
    .replace(/-+$/, '');
}

// A duration as a definition writes it, its number and its unit.
export function durationOf(v: unknown): { n: number; unit: string } | null {
  const m = /^(\d+)([smhd])$/.exec(String(v));
  return m ? { n: Number(m[1]), unit: m[2] } : null;
}
export const seconds = (v: unknown): number => {
  const d = durationOf(v);
  return d ? d.n * { s: 1, m: 60, h: 3600, d: 86400 }[d.unit as 's'] : NaN;
};

export function parameterText(p: Pick<Parameter, 'type'>, v: unknown): string {
  if (p.type === 'percent') return `${String(v)} %`;
  if (p.type === 'duration') {
    const d = durationOf(v);
    return d ? `${d.n} ${words.unit[d.unit]}` : String(v);
  }
  return valueText(v);
}

// What a parameter's value as it is typed is kept as, or null where it is
// outside its range.
export function typedValue(p: Parameter, typed: string): unknown {
  if (p.type === 'int' || p.type === 'percent') {
    if (!/^-?\d+$/.test(typed.trim())) return null;
    const n = Number(typed);
    const least = typeof p.least === 'number' ? p.least : p.type === 'percent' ? 0 : -Infinity;
    const most = typeof p.most === 'number' ? p.most : p.type === 'percent' ? 100 : Infinity;
    return n >= least && n <= most ? n : null;
  }
  if (p.type === 'duration') {
    if (!durationOf(typed)) return null;
    const n = seconds(typed);
    const least = p.least === undefined ? 0 : seconds(p.least);
    const most = p.most === undefined ? Infinity : seconds(p.most);
    return n >= least && n <= most ? typed : null;
  }
  if (p.type === 'text') return [...typed].length <= (typeof p.most === 'number' ? p.most : 200) ? typed : null;
  if (p.type === 'time') return /^([01]\d|2[0-3]):[0-5]\d$/.test(typed) ? typed : null;
  return typed;
}

// Why a code can't be read: its line and the fault.
export function faultText(f: Fault): string {
  return `${words.reasonLine(f.line)}: ${words.fault[f.code] ?? f.code}`;
}

// The reasons an automation was left out, a line each, in the words the table
// has; a reason it has none for is its code.
export function leftOutWhy(why: LeftOut['why']): Said[] {
  if (why.code === 'fault') return [{ message: words.fault[why.fault ?? ''] ?? why.fault ?? why.code, detail: words.reasonLine(why.line ?? 0) }];
  if (why.code === 'problems') {
    return (why.problems ?? []).map((p) => ({ message: problemWord(p.code, p.path), detail: words.reasonLine(p.line) }));
  }
  return [{ message: words.leftOut[why.code] ?? words.fault[why.code] ?? why.code }];
}
