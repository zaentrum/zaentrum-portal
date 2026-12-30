// The view list (R.C46): a flow's starts and steps in the order of the flow,
// each step with its number, what it calls and where its exits lead. Pure, so
// npm test runs it under node.
import { durationOf, labelsOf, placeOf, scheduleText } from './automations.ts';
import { problemWord, words } from './automationsWords.ts';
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
  // A frame's steps, and of one side by side each branch's, each with the step
  // it begins with where one is written.
  first?: string;
  steps?: Entry[];
  branches?: { name: string; first?: string; steps: Entry[] }[];
}

// ordered are the steps of a level: those the flow reaches from `from`, each
// exit followed as far as it goes before the next, a step that several lead to
// once the last of them stands before it; then the others as the code has them.
function ordered(steps: M[], from: string[]): M[] {
  const byID = new Map(steps.map((s) => [str(own(s, 'id')), s]));
  // The ways on from each step reached, without any that leads back into it.
  const ways = new Map<string, string[]>();
  const open = new Set<string>();
  const walk = (id: string) => {
    const on: string[] = [];
    ways.set(id, on);
    open.add(id);
    for (const { to } of exitsOf(byID.get(id)!, false)) {
      if (to === undefined || !byID.has(to) || open.has(to) || on.includes(to)) continue;
      on.push(to);
      if (!ways.has(to)) walk(to);
    }
    open.delete(id);
  };
  const roots = [...new Set(from.filter((id) => byID.has(id)))];
  for (const id of roots) if (!ways.has(id)) walk(id);
  // How many of the ways into a step have not been listed yet.
  const waiting = new Map<string, number>();
  for (const on of ways.values()) for (const id of on) waiting.set(id, (waiting.get(id) ?? 0) + 1);
  const todo = roots.filter((id) => !waiting.has(id)).reverse();
  const out: M[] = [];
  while (todo.length) {
    const id = todo.pop()!;
    out.push(byID.get(id)!);
    const free = ways.get(id)!.filter((next) => {
      const left = waiting.get(next)! - 1;
      waiting.set(next, left);
      return left === 0;
    });
    todo.push(...free.reverse());
  }
  return [...out, ...steps.filter((s) => !ways.has(str(own(s, 'id'))))];
}

// A value as a card shows it: one that stands alone in braces without them,
// anything else as it is written.
export function shown(v: unknown): string {
  if (Array.isArray(v)) return v.map(shown).join(', ');
  if (v === null || v === undefined) return '';
  const text = String(v);
  return /^\{[^{}]+\}$/.test(text) ? text.slice(1, -1) : text;
}

// How a field of an entry is said, where not as it is written.
export type Say = (id: string, value: unknown) => string | undefined;

// What a start or a step calls, asks or is held to, a line each.
function callsOf(s: M, start: boolean, say?: Say): string[] {
  const lines = (...values: string[]) => values.filter(Boolean);
  const kind = str(own(s, 'kind'));
  const said = (field: string) => say?.(str(own(s, 'id')), own(s, field)) ?? shown(own(s, field));
  if (start) {
    if (kind === 'schedule') return lines(isText(own(s, 'cron')) ? scheduleText(str(own(s, 'cron'))) : '');
    if (kind === 'point') return lines(said('point'));
    if (kind === 'fact') {
      const held = Object.keys((own(s, 'where') ?? {}) as M).length;
      return lines(said('fact'), held ? `${words.fieldOf.where} ${held}` : '');
    }
    return lines(shown(own(s, 'of')));
  }
  switch (kind) {
    case 'action':
      return lines(str(own(s, 'command')));
    case 'flow':
      return lines(str(own(s, 'flow')));
    case 'choose':
      return lines(said('value'));
    case 'each':
      // As written: a frame's head names the step the list is of.
      return lines(shown(own(s, 'in')));
    case 'wait': {
      if (Object.hasOwn(s, 'fact')) return lines(said('fact'));
      if (Object.hasOwn(s, 'until')) return lines(said('until'));
      const d = durationOf(own(s, 'for'));
      return lines(d ? `${d.n} ${words.unit[d.unit]}` : said('for'));
    }
    case 'end': {
      // Why a run ends is the runner's own word; an answer's is any text.
      const reason = said('reason');
      return lines(said('outcome'), Object.hasOwn(words.reason, reason) ? words.reason[reason] : reason);
    }
    case 'answer':
      return lines(said('outcome'), said('reason'));
    default:
      return [];
  }
}

export function listOf(d: Definition, say?: Say): Entry[] {
  let number = 0;
  const entry = (s: M, start: boolean): Entry => {
    const title = own(s, 'title');
    const out: Entry = {
      id: str(own(s, 'id')),
      ...(start ? null : { number: ++number }),
      start,
      kind: str(own(s, 'kind')),
      ...(isText(title) ? { title } : null),
      calls: callsOf(s, start, say),
      exits: exitsOf(s, start),
    };
    if (start || !isFrame(s)) return out;
    const inside = (holder: M) => ordered(entries(own(holder, 'steps')), [str(own(holder, 'first'))]).map((x) => entry(x, false));
    const first = (holder: M) => (isText(own(holder, 'first')) ? { first: str(own(holder, 'first')) } : null);
    if (Object.hasOwn(s, 'branches')) out.branches = entries(own(s, 'branches')).map((b) => ({ name: str(own(b, 'name')), ...first(b), steps: inside(b) }));
    else Object.assign(out, first(s), { steps: inside(s) });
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
      word: problemWord(p.code, p.path),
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
