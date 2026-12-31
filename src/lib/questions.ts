// The questions a run asks (R.C49), as its page reads them: which are open,
// what a card shows, and what was answered; and what a run that a fact started,
// or that waits for one, says of it. Pure, so npm test runs it under node.
import type { RunFacts, RunMark, StepRow } from './automationRuns.ts';
import { isFrame } from './flow/drawing.ts';
import { entries, own, str, type Definition } from './flow/form.ts';
import type { Palette } from './palette.ts';

// Whether the answer buttons take no press for a moment: a card that could be
// answered has left or stands elsewhere now, so another may be under the finger.
export const moved = (before: string[], now: string[]): boolean => before.some((path, i) => now[i] !== path);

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
