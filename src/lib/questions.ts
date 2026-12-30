// The questions a run asks (R.C49), as its page reads them: which are open,
// what a card shows, and what was answered; and what a run that a fact started,
// or that waits for one, says of it. Pure, so npm test runs it under node.
import type { Question, Shown } from './automationNotices.ts';
import { isOver, type Item, type RunFacts, type RunMark, type StepRow } from './automationRuns.ts';
import { isFrame } from './flow/drawing.ts';
import { entries, own, str, type Definition } from './flow/form.ts';
import type { Palette } from './palette.ts';

// The questions of one run, from the bell's list of all open ones. complete says
// the list holds every open one: where it doesn't, the run's own steps have to
// say which of them still wait.
export interface AskedOf {
  mine: Question[];
  complete: boolean;
}

export function askedOf(run: string, list: { questions: Question[]; questionsTotal: number }): AskedOf {
  return { mine: list.questions.filter((q) => q.run === run), complete: list.questions.length >= list.questionsTotal };
}

// Whether a flow has a step that asks, at any depth.
export function asks(d: Definition | null | undefined): boolean {
  const level = (holder: unknown): boolean =>
    entries(holder).some(
      (s) => str(own(s, 'kind')) === 'ask' || (isFrame(s) && (level(own(s, 'steps')) || entries(own(s, 'branches')).some((b) => level(own(b, 'steps'))))),
    );
  return !!d && level(own(d, 'steps'));
}

export interface OpenQuestion {
  path: string;
  since: string;
}

const waits = (r: StepRow) => r.kind === 'ask' && r.state === 'waiting';

// The open questions of a run, the oldest first. A run that ended has none, a
// paused one keeps them.
export function openQuestions(state: string, asked: AskedOf | null | undefined, rows: StepRow[]): OpenQuestion[] {
  if (!asked || isOver(state)) return [];
  const out: OpenQuestion[] = asked.mine.map((q) => ({ path: q.path, since: q.since }));
  if (!asked.complete) {
    const has = new Set(out.map((q) => q.path));
    for (const r of rows) if (waits(r) && !has.has(r.path)) out.push({ path: r.path, since: r.began });
  }
  return out.sort((a, b) => Date.parse(a.since) - Date.parse(b.since));
}

// What a step was given, as the names and values a card shows, where no list of
// open questions says them.
export function shownOf(row: StepRow | undefined): Shown[] {
  if (!row?.given) return [];
  try {
    const v: unknown = JSON.parse(row.given.text);
    if (typeof v !== 'object' || v === null || Array.isArray(v)) return [];
    return Object.entries(v).map(([name, value]) => ({ name, value }));
  } catch {
    return [];
  }
}

export interface QuestionCard {
  path: string;
  // The step's title.
  title: string;
  shows: Shown[];
  until?: string;
  // The items and branches it stands in.
  items?: Item[];
}

export function cardOf(path: string, asked: AskedOf | null | undefined, row: StepRow | undefined): QuestionCard | null {
  const q = asked?.mine.find((x) => x.path === path);
  if (!q && !row) return null;
  return {
    path,
    title: q?.step || row?.title || row?.step || '',
    shows: q?.shows ?? shownOf(row),
    until: q?.until ?? row?.until,
    items: row?.items,
  };
}

export interface Answered {
  answer: 'yes' | 'no';
  by?: string;
  at?: string;
}

// What was answered to a question, as its row says it: the exit, and who and
// when from the step's answer.
export function answeredOf(row: StepRow | undefined): Answered | null {
  if (!row || row.kind !== 'ask' || (row.exit !== 'yes' && row.exit !== 'no')) return null;
  let v: unknown;
  try {
    v = row.answer && JSON.parse(row.answer.text);
  } catch {
    v = undefined;
  }
  const said = (name: string) => {
    const x = typeof v === 'object' && v !== null ? (v as Record<string, unknown>)[name] : undefined;
    return typeof x === 'string' ? x : undefined;
  };
  return { answer: row.exit, ...(said('by') ? { by: said('by') } : null), ...(said('at') ? { at: said('at') } : null) };
}

// ─── facts ───────────────────────────────────────────────────────────────────

// A fact's label as the palette has it, its name where no service offers it.
export const factLabel = (palette: Palette | null | undefined, name: string): string => palette?.facts?.find((f) => f.name === name)?.label || name;

// How long after a fact occurred a run may begin without saying when.
const LATE_MS = 60_000;

// When the fact that started a run occurred, where that is more than a minute
// before the run began.
export function occurredBefore(run: Pick<RunFacts, 'fact' | 'began'>): string | null {
  const at = run.fact?.occurredAt;
  if (!at) return null;
  return Date.parse(run.began) - Date.parse(at) > LATE_MS ? at : null;
}

// The facts a run waits for: those of its waits that wait, by the marks of the
// drawing and the rows of the steps, each fact once.
export function factsWaited(d: Definition | null | undefined, marks: RunMark[] | undefined, rows: StepRow[]): string[] {
  if (!d) return [];
  const facts = new Map<string, string>();
  const level = (holder: unknown) => {
    for (const s of entries(holder)) {
      const fact = own(s, 'fact');
      if (str(own(s, 'kind')) === 'wait' && typeof fact === 'string') facts.set(str(own(s, 'id')), fact);
      if (!isFrame(s)) continue;
      level(own(s, 'steps'));
      for (const b of entries(own(s, 'branches'))) level(own(b, 'steps'));
    }
  };
  level(own(d, 'steps'));
  const waiting = [...(marks ?? []).filter((m) => m.state === 'waiting'), ...rows.filter((r) => r.state === 'waiting')];
  return [...new Set(waiting.map((w) => facts.get(w.step)).filter((f): f is string => f !== undefined))];
}
