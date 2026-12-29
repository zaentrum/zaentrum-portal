// What the forms of the editor read of a definition. Pure, so npm test runs it
// under node.
import { entries, own, seg, str, type Definition, type M } from './flow/form.ts';
import { write } from './flow/write.ts';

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

// The entries of a map with one under another name, where it stood.
export const renamed = (map: M, from: string, to: string): M => Object.fromEntries(Object.entries(map).map(([k, v]) => [k === from ? to : k, v]));

// What a typed line is held against as: a number or a yes and no where it is
// written as one is, and a text that stood there before stays a text.
export function scalarOf(typed: string, before: unknown): unknown {
  if (typeof before === 'string') return typed;
  if (typed === 'true') return true;
  if (typed === 'false') return false;
  return typed !== '' && String(Number(typed)) === typed ? Number(typed) : typed;
}

const OWN = ['id', 'kind', 'title', 'next', 'yes', 'no', 'otherwise', 'late', 'failed', 'takes', 'steps', 'branches'];

// The fields of an entry the forms have no control for, as the code has them,
// to be read: a kind's the platform doesn't run yet.
export function codeOf(entry: M): string {
  const rest = Object.fromEntries(Object.entries(entry).filter(([name]) => !OWN.includes(name)));
  const lines = write({ flow: 1, title: 'x', starts: [], steps: [{ id: 'x', kind: entry.kind, ...rest }] }).split('\n');
  const at = lines.findIndex((l) => l.startsWith('  - id:'));
  return lines
    .slice(at + 1)
    .filter((l) => l.startsWith('    ') && !l.startsWith('    kind:'))
    .map((l) => l.slice(4))
    .join('\n');
}
