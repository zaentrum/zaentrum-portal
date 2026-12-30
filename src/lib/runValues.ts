// What the last run of an automation answered (R.C46): the paths of each step's
// answer, which stand among the values from before, and the counts of a
// command's pages. Pure, so npm test runs it under node.
import type { StepRow } from './automationRuns.ts';
import type { PalettePage } from './palette.ts';

// The most paths one step's answer lists.
export const MOST_PATHS = 100;

const SEGMENT = /^[A-Za-z0-9_-]+$/;

// A step of the draft takes what the step with its id and its command answered.
export const answerKey = (step: string, command: string): string => `${step}\n${command}`;

// The newest answer of each step and command of a run.
export type Answers = Map<string, StepRow>;

// The fact a wait was for, as its row says it was given; '' for any other.
export function factOfRow(row: StepRow): string {
  const given = row.given && !row.given.cut ? (read(row.given.text) as { fact?: unknown } | undefined) : undefined;
  return typeof given?.fact === 'string' ? given.fact : '';
}

// Of each step and command the newest row with an answer: the rows are the
// newest first, and a plan's call isn't the step's.
export function lastAnswers(rows: StepRow[]): Answers {
  const out: Answers = new Map<string, StepRow>();
  for (const row of rows) {
    const of = row.kind === 'wait' ? factOfRow(row) : row.command;
    if (!of || row.kind === 'plan' || !row.answer) continue;
    const key = answerKey(row.step, of);
    if (!out.has(key)) out.set(key, row);
  }
  return out;
}

const isObject = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v);

// The answer a text holds; undefined where it can't be read.
function read(text: string): unknown {
  try {
    return JSON.parse(text);
  } catch {
    return undefined;
  }
}

// The paths of an answer, in its order: each value and each list, the objects
// gone into, the entries of a list not. A name a value can't be written with is
// left out.
export function pathsOf(text: string, most = MOST_PATHS): string[] {
  const out: string[] = [];
  const walk = (of: Record<string, unknown>, head: string) => {
    for (const [name, value] of Object.entries(of)) {
      if (out.length >= most) return;
      if (!SEGMENT.test(name)) continue;
      if (isObject(value)) walk(value, `${head}${name}.`);
      else out.push(head + name);
    }
  };
  const answer = read(text);
  if (isObject(answer)) walk(answer, '');
  return out;
}

// What an answer of a command with pages holds.
export interface Paged {
  entries: number;
  total?: number;
}

// What stands at a path through objects alone, "" being the whole.
const at = (answer: unknown, path: string): unknown =>
  path === '' ? answer : path.split('.').reduce((v, name) => (isObject(v) && Object.hasOwn(v, name) ? v[name] : undefined), answer);

// What a step's row counts by its command's page: as the run kept it, else
// counted from the answer's text. null where neither says: a run from before
// whose text is cut, or an answer without the list or the declared total.
export function countedOf(row: StepRow, page: PalettePage): Paged | null {
  if (row.page) return row.page;
  if (!row.answer || row.answer.cut) return null;
  const answer = read(row.answer.text);
  const list = at(answer, page.list);
  const entries = list === null ? 0 : Array.isArray(list) ? list.length : null;
  if (entries === null) return null;
  if (!page.total) return { entries };
  const total = at(answer, page.total);
  return typeof total === 'number' && Number.isInteger(total) && total >= 0 ? { entries, total } : null;
}
