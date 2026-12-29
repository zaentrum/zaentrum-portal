// The view list (R.C46): a flow's starts and steps in the order of the flow,
// each step with its number, what it calls and where its exits lead. Pure, so
// npm test runs it under node.
import { durationOf, labelsOf, placeOf, scheduleText } from './automations.ts';
import { words } from './automationsWords.ts';
import { isHint, stepOf } from './flow/check.ts';
import { exitsOf, isFrame, type Exit } from './flow/drawing.ts';
import { entries, isText, own, str, type Definition, type M } from './flow/form.ts';

export interface Entry {
  id: string;
  // A step's number in the order of the flow; a start has none.
  number?: number;
  start: boolean;
  kind: string;
  title?: string;
  // What it calls, asks or is held to, as the definition has it, a line each.
  calls: string[];
  exits: Exit[];
  // A frame's steps, and of one side by side each branch's.
  steps?: Entry[];
  branches?: { name: string; steps: Entry[] }[];
}

// ordered are the steps of a level: those the flow reaches from `from`, each
// exit followed to its end before the next, then the others as the code has
// them.
function ordered(steps: M[], from: string[]): M[] {
  const byID = new Map(steps.map((s) => [str(own(s, 'id')), s]));
  const seen = new Set<string>();
  const out: M[] = [];
  const todo = [...from].reverse();
  while (todo.length) {
    const id = todo.pop()!;
    const step = byID.get(id);
    if (!step || seen.has(id)) continue;
    seen.add(id);
    out.push(step);
    const next = exitsOf(step, false).flatMap((e) => (e.to === undefined ? [] : [e.to]));
    for (let i = next.length - 1; i >= 0; i--) todo.push(next[i]);
  }
  return [...out, ...steps.filter((s) => !seen.has(str(own(s, 'id'))))];
}

// A value as a card shows it: one that stands alone in braces without them,
// anything else as it is written.
export function shown(v: unknown): string {
  if (Array.isArray(v)) return v.map(shown).join(', ');
  if (v === null || v === undefined) return '';
  const text = String(v);
  return /^\{[^{}]+\}$/.test(text) ? text.slice(1, -1) : text;
}

// What a start or a step calls, asks or is held to, a line each.
function callsOf(s: M, start: boolean): string[] {
  const lines = (...values: string[]) => values.filter(Boolean);
  const kind = str(own(s, 'kind'));
  if (start) {
    if (kind === 'schedule') return lines(isText(own(s, 'cron')) ? scheduleText(str(own(s, 'cron'))) : '');
    return lines(shown(own(s, kind === 'point' ? 'point' : kind === 'fact' ? 'fact' : 'of')));
  }
  switch (kind) {
    case 'action':
      return lines(str(own(s, 'command')));
    case 'flow':
      return lines(str(own(s, 'flow')));
    case 'choose':
      return lines(shown(own(s, 'value')));
    case 'each':
      return lines(shown(own(s, 'in')));
    case 'wait': {
      if (Object.hasOwn(s, 'fact')) return lines(shown(own(s, 'fact')));
      if (Object.hasOwn(s, 'until')) return lines(shown(own(s, 'until')));
      const d = durationOf(own(s, 'for'));
      return lines(d ? `${d.n} ${words.unit[d.unit]}` : shown(own(s, 'for')));
    }
    case 'end':
    case 'answer':
      return lines(shown(own(s, 'outcome')), shown(own(s, 'reason')));
    default:
      return [];
  }
}

export function listOf(d: Definition): Entry[] {
  let number = 0;
  const entry = (s: M, start: boolean): Entry => {
    const title = own(s, 'title');
    const out: Entry = {
      id: str(own(s, 'id')),
      ...(start ? null : { number: ++number }),
      start,
      kind: str(own(s, 'kind')),
      ...(isText(title) ? { title } : null),
      calls: callsOf(s, start),
      exits: exitsOf(s, start),
    };
    if (start || !isFrame(s)) return out;
    const inside = (holder: M) => ordered(entries(own(holder, 'steps')), [str(own(holder, 'first'))]).map((x) => entry(x, false));
    if (Object.hasOwn(s, 'branches')) out.branches = entries(own(s, 'branches')).map((b) => ({ name: str(own(b, 'name')), steps: inside(b) }));
    else out.steps = inside(s);
    return out;
  };
  const starts = entries(own(d, 'starts'));
  return [
    ...starts.map((s) => entry(s, true)),
    ...ordered(entries(own(d, 'steps')), starts.map((s) => str(own(s, 'next')))).map((s) => entry(s, false)),
  ];
}

// Every entry of the list, in the order they are read.
export function allOf(list: Entry[]): Entry[] {
  return list.flatMap((e) => [e, ...allOf(e.steps ?? []), ...(e.branches ?? []).flatMap((b) => allOf(b.steps))]);
}

// The id of the start or the step a problem's path is in; "" for the flow's own.
export function entryOf(path: string): string {
  const parts = path.split('/');
  if (parts[0] === 'starts' && parts.length > 1) return parts[1].replaceAll('~1', '/').replaceAll('~0', '~');
  return stepOf(path);
}

// What stands against a start or a step: a problem, or a hint, of one field.
export interface Mark {
  // of: the step's title or id, "" for the flow's own.
  of: string;
  id: string;
  field: string;
  word: string;
  hint: boolean;
}

// marksOf are the problems of a definition in the table's words: the field by
// its word, and a code the table has none for as it is.
export function marksOf(d: Definition, problems: { path: string; code: string }[]): Mark[] {
  const titles = new Map(allOf(listOf(d)).map((e) => [e.id, e.title ?? e.id]));
  const labels = labelsOf(d);
  return problems.map((p) => {
    const place = placeOf(p.path, labels);
    const inEntry = p.path.startsWith('steps/') || p.path.startsWith('starts/');
    return {
      of: inEntry ? (titles.get(place.of) ?? place.of) : place.of,
      id: entryOf(p.path),
      field: place.field.join(' '),
      word: Object.hasOwn(words.problem, p.code) ? words.problem[p.code] : p.code,
      hint: isHint(p.code),
    };
  });
}

// The starts and steps that carry a remark.
export function remarksOf(d: Definition): Set<string> {
  return new Set(
    Object.keys((own(d, 'notes') ?? {}) as M)
      .map(entryOf)
      .filter(Boolean),
  );
}
