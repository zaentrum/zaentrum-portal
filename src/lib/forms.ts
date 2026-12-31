// What the forms of the editor read of a definition. Pure, so npm test runs it
// under node.
import { durationOf, typedValue, type Parameter } from './automations.ts';
import { exitsOf } from './flow/drawing.ts';
import { entries, fieldsOf, own, seg, str, type Definition, type M } from './flow/form.ts';
import { write } from './flow/write.ts';
import type { PaletteTake } from './palette.ts';

interface Spot {
  path: string;
  // level: the steps an exit of this entry may lead to, itself among them.
  level: M[];
}

function spotOf(d: Definition, id: string): Spot | null {
  const top = entries(own(d, 'steps'));
  const start = entries(own(d, 'starts')).find((s) => own(s, 'id') === id);
  if (start) return { path: `starts/${seg(id)}`, level: top };
  const walk = (level: M[], at: string): Spot | null => {
    for (const s of level) {
      const here = `${at}/${seg(str(own(s, 'id')))}`;
      if (own(s, 'id') === id) return { path: here, level };
      const within = walk(entries(own(s, 'steps')), `${here}/steps`);
      if (within) return within;
      for (const b of entries(own(s, 'branches'))) {
        const found = walk(entries(own(b, 'steps')), `${here}/branches/${seg(str(own(b, 'name')))}/steps`);
        if (found) return found;
      }
    }
    return null;
  };
  return walk(top, 'steps');
}

// The path of a start's or a step's problems and remark.
export const pathOf = (d: Definition, id: string): string => spotOf(d, id)?.path ?? '';

// The steps an exit of it may lead to: those of its level but itself, each by
// its title, else its id.
export function levelOf(d: Definition, id: string): { id: string; title: string }[] {
  return (spotOf(d, id)?.level ?? [])
    .filter((s) => own(s, 'id') !== id)
    .map((s) => ({ id: str(own(s, 'id')), title: str(own(s, 'title')) || str(own(s, 'id')) }));
}

// A schedule as its form reads it: every day, week or month at one time; any
// other stands in its written form.
export type Every =
  | { every: 'day'; time: string }
  | { every: 'week'; time: string; on: number }
  | { every: 'month'; time: string; on: number }
  | { every: 'other' };

const two = (n: number) => String(n).padStart(2, '0');

export function everyOf(cron: string): Every {
  const m = /^([0-9]|[1-5][0-9]) ([0-9]|1[0-9]|2[0-3]) (\*|[1-9]|1[0-9]|2[0-8]) \* (\*|[0-6])$/.exec(cron);
  if (!m) return { every: 'other' };
  const [, minute, hour, day, weekday] = m;
  const time = `${two(Number(hour))}:${two(Number(minute))}`;
  if (day === '*' && weekday === '*') return { every: 'day', time };
  if (day === '*') return { every: 'week', time, on: Number(weekday) };
  if (weekday === '*') return { every: 'month', time, on: Number(day) };
  return { every: 'other' };
}

export function cronOf({ every, time, on }: { every: 'day' | 'week' | 'month'; time: string; on: number }): string {
  const [hour, minute] = time.split(':').map(Number);
  return `${minute} ${hour} ${every === 'month' ? on : '*'} * ${every === 'week' ? on : '*'}`;
}

const MONTH = new Intl.DateTimeFormat('en-GB', { month: 'long', timeZone: 'UTC' });

// A time as portal-api wrote it, by the clock of the zone it wrote it in and
// not by the browser's: “30 December 2026, 03:00”. What is no time stays as it
// is.
export function zonedText(iso: string): string {
  const m = /^(\d{4})-(\d\d)-(\d\d)T(\d\d:\d\d)/.exec(iso);
  if (!m) return iso;
  const [, year, month, day, time] = m;
  return `${Number(day)} ${MONTH.format(Date.UTC(2000, Number(month) - 1, 1))} ${year}, ${time}`;
}

// The entries of a map with one under another name, where it stood.
export const renamed = (map: M, from: string, to: string): M => Object.fromEntries(Object.entries(map).map(([k, v]) => [k === from ? to : k, v]));

// The number as the code writes one (form 1).
const NUMBER = /^-?(0|[1-9][0-9]*)(\.[0-9]*[1-9])?$/;

// What a typed line says, read as it would be in the code: a number, true or
// false where it is written as one, a text in quotes where it is in quotes, and
// a text else.
export function readScalar(typed: string): unknown {
  if (typed.length >= 2 && typed.startsWith('"') && typed.endsWith('"')) return typed.slice(1, -1);
  if (typed === 'true') return true;
  if (typed === 'false') return false;
  const n = Number(typed);
  return NUMBER.test(typed) && String(n) === typed && Math.abs(n) <= Number.MAX_SAFE_INTEGER ? n : typed;
}

// A value as its line shows it: a text that would else be read as something
// other, in quotes.
export const showScalar = (v: unknown): string => (typeof v === 'string' ? (readScalar(v) === v ? v : `"${v}"`) : String(v));

// The kinds a server says what it runs.
export interface Run {
  starts: string[];
  steps: string[];
}

// The kinds with a form of their own: those this platform runs. A step of
// another automation and the starts by one and by a failure have theirs only
// where the server, if it was heard, runs them: an older one doesn't.
export const runsNow = (entry: M, start: boolean, server?: Run | null): boolean => {
  const kind = str(own(entry, 'kind'));
  const kinds = start ? ['hand', 'schedule', 'fact', 'flow', 'failed'] : ['action', 'choose', 'each', 'parallel', 'wait', 'ask', 'tell', 'script', 'flow', 'end'];
  const newer = start ? kind === 'flow' || kind === 'failed' : kind === 'flow';
  return kinds.includes(kind) && (!newer || !server || (start ? server.starts : server.steps).includes(kind));
};

// The fields of each kind's form, beside id, kind, title and the exits; a start
// by another automation is not the step that runs one.
const FORMS: Record<string, string[]> = {
  'start:flow': ['takes'],
  flow: ['flow', 'with', 'limit', 'retry', 'progress'],
  failed: ['of'],
  hand: ['takes'],
  schedule: ['cron'],
  fact: ['fact', 'where'],
  ask: ['show', 'limit'],
  action: ['command', 'with', 'progress', 'retry', 'limit'],
  choose: ['value', 'cases'],
  each: ['in', 'at-once', 'most', 'on-failure', 'gives', 'first', 'progress'],
  // Its branches, each with its first step, are its form.
  parallel: [],
  tell: ['show'],
  script: ['calls', 'code'],
  end: ['outcome', 'reason'],
};

// What the form of a start or a step has a control for, and, of a kind with no
// form yet, what it uses, which is read as the code has it. wait: the command
// declares one, so the form offers until done. The steps and branches of a frame
// are the flow's own, in the list and the drawing.
export function controlsOf(entry: M, start: boolean, wait = false, server?: Run | null): { controls: string[]; code: string[] } {
  const kind = str(own(entry, 'kind'));
  const exits = exitsOf(entry, start).map((e) => e.id);
  const controls = ['id', 'kind', 'title', 'steps', 'branches', ...exits];
  if (runsNow(entry, start, server)) {
    controls.push(...((start ? FORMS[`start:${kind}`] : undefined) ?? FORMS[kind] ?? []));
    if (kind === 'action' && wait) controls.push('until-done');
    // One of the two: what the choice of waiting shows.
    if (kind === 'wait') controls.push(...(Object.hasOwn(entry, 'fact') ? ['fact', 'where', 'limit'] : [Object.hasOwn(entry, 'until') ? 'until' : 'for']));
    return { controls, code: [] };
  }
  const fields = fieldsOf(start ? 'start' : 'step');
  const known = fields.find((f) => f.name === 'kind')!.form.slice('word:'.length).split('|').includes(kind);
  const uses = fields.filter((f) => !known || f.takes === '' || f.takes.split(' ').includes(kind)).map((f) => f.name);
  // What a start takes, where the server runs no such start: it is left over.
  return { controls, code: uses.filter((name) => !controls.includes(name) && name !== 'takes') };
}

// What the line of a parameter, or of what a start takes, has a control for.
export function lineControls(entry: M): string[] {
  const type = str(own(entry, 'type'));
  const bounds = type === 'bool' || type === 'choice' || type === 'time' ? [] : type === 'text' ? ['most'] : ['least', 'most'];
  return ['name', 'label', 'type', 'default', ...bounds, ...(type === 'choice' ? ['values'] : [])];
}

export const FLOW_CONTROLS = ['flow', 'title', 'fills', 'runs', 'parameters', 'starts', 'steps', 'layout'];

// Why a value written out is none that an input of another automation takes now,
// as the server holds it to the input's declaration when the run begins:
// publishing doesn't, so it is said at the field. Nothing is said of a value
// from before, whose kind is known only in a run.
export function givenProblem(take: PaletteTake, value: unknown): 'form' | 'range' | undefined {
  if (value === undefined || (typeof value === 'string' && /\{[^{}]+\}/.test(value))) return undefined;
  const text = typeof value === 'string';
  if (take.type === 'bool') return typeof value === 'boolean' ? undefined : 'form';
  if (take.type === 'choice') return !text ? 'form' : take.values?.includes(value) ? undefined : 'range';
  if (take.type === 'int' || take.type === 'percent') {
    if (!Number.isInteger(value)) return 'form';
  } else if (!text || (take.type === 'duration' && !durationOf(value)) || (take.type === 'time' && !/^([01]\d|2[0-3]):[0-5]\d$/.test(value))) return 'form';
  return typedValue(take as unknown as Parameter, String(value)) === null ? 'range' : undefined;
}

// The fields of an entry of the table Every field that its form has no control
// for. Each stands below as written, to be taken out: none is lost.
export const leftOver = (type: string, entry: M, shown: readonly string[]): string[] =>
  fieldsOf(type).map((f) => f.name).filter((name) => Object.hasOwn(entry, name) && !shown.includes(name));

// The fields named, as the code has them, to be read: a kind's the platform
// doesn't run yet.
export function codeOf(entry: M, names: readonly string[]): string {
  const rest = Object.fromEntries(Object.entries(entry).filter(([name]) => names.includes(name)));
  const lines = write({ flow: 1, title: 'x', starts: [], steps: [{ id: 'x', kind: entry.kind, ...rest }] }).split('\n');
  const at = lines.findIndex((l) => l.startsWith('  - id:'));
  return lines
    .slice(at + 1)
    .filter((l) => l.startsWith('    ') && !l.startsWith('    kind:'))
    .map((l) => l.slice(4))
    .join('\n');
}
