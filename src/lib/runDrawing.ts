// A run drawn on its flow (R.C52): what each card and each connection of the
// drawing shows of the run's marks, and which step is selected when the page
// opens. Pure, so npm test runs it under node.
import { failedRows, stateWord, stepTime, tookText, type Keyed, type RunMark } from './automationRuns.ts';
import type { Drawing, Exit } from './flow/drawing.ts';

export interface Seen {
  // A step's state, or unreached.
  state: string;
  // How long it took, how long it goes on, until when it waits, when the start
  // began; left out where the state's word is all there is.
  value?: string;
}

export interface Sight {
  cards: Map<string, Seen>;
  // The ids of the connections the run took, at any time.
  taken: Set<string>;
}

export interface Began {
  // The start that began the run.
  start: string;
  began: string;
}

const UNREACHED: Seen = { state: 'unreached' };

function seenOf(mark: RunMark, run: Began, now: number): Seen {
  const { state } = mark;
  const value =
    state === 'done' || state === 'failed'
      ? tookText(mark.began, mark.ended)
      : state === 'running'
        ? tookText(mark.began, new Date(now).toISOString())
        : state === 'waiting' && mark.until
          ? stepTime(mark.until, run.began)
          : null;
  return value === null ? { state } : { state, value };
}

// done, failed and a step not come to are the canvas's own marks, the sign with
// the value and the word read out. Every other state shows its word on the card,
// before its value: their signs are alike. It is read out once.
export function ownWords({ state, value }: Seen): { shown: string; heard: string } | null {
  if (state === 'done' || state === 'failed' || state === 'unreached') return null;
  const word = stateWord(state);
  return value === undefined ? { shown: word, heard: word } : { shown: `${word} ${value}`, heard: `${word}, ${value}` };
}

// A mark of a step the flow doesn't have, and an exit a step doesn't have, draw
// nothing.
export function sightOf(drawn: Drawing, marks: RunMark[], run: Began, now: number): Sight {
  const byStep = new Map(marks.map((m) => [m.step, m]));
  const cards = new Map<string, Seen>();
  const exits = new Map<string, string>();
  for (const card of [...drawn.cards, ...drawn.frames]) {
    const mark = card.start ? undefined : byStep.get(card.id);
    if (card.start) cards.set(card.id, card.id === run.start ? { state: 'done', value: stepTime(run.began, run.began) } : UNREACHED);
    else cards.set(card.id, mark ? seenOf(mark, run, now) : UNREACHED);
    for (const exit of card.exits) exits.set(`${card.id}:${exit.id}`, exit.name);
  }
  const starts = new Set(drawn.cards.filter((c) => c.start).map((c) => c.id));
  const taken = new Set<string>();
  for (const c of drawn.connections) {
    // The start's own connection is bright once a step began.
    const went = starts.has(c.from) ? c.from === run.start && marks.length > 0 : !!byStep.get(c.from)?.exits.includes(exits.get(c.id)!);
    if (went) taken.add(c.id);
  }
  return { cards, taken };
}

// What a row of the flow's list shows of a run: what its card shows, how often
// the step began where more than once, and of its exits those the run took.
export interface Came extends Seen {
  times?: number;
  exits: Exit[];
}

export function cameOf(entry: { id: string; start: boolean; exits: Exit[] }, sight: Sight, marks: RunMark[], run: Began): Came {
  const mark = entry.start ? undefined : marks.find((m) => m.step === entry.id);
  // The start that began the run takes its exit once a step began.
  const exits = entry.start ? (entry.id === run.start && marks.length > 0 ? entry.exits : []) : entry.exits.filter((x) => mark?.exits.includes(x.name));
  return { ...(sight.cards.get(entry.id) ?? UNREACHED), ...(mark && mark.times > 1 ? { times: mark.times } : null), exits };
}

// A connection taken by one of these is red.
export const redExit = (exit: string): boolean => exit === 'failed' || exit === 'late';

const AT = ['running', 'waiting', 'paused'];

// The step selected when the page opens: the one that failed where the run
// did, else the one the run is at, else the one that began last. The marks have
// every step the run came to; without them it is chosen from rows, the newest
// first, which a page holds only so far. Only a step the flow has is taken.
export function openingStep(state: string, rows: Keyed[], drawn: Drawing, marks?: RunMark[]): string | null {
  const there = new Map([...drawn.cards, ...drawn.frames].map((c) => [c.id, c.kind]));
  // A mark as a row: of each step the last time it began, the newest first.
  const marked = marks
    ?.slice()
    .reverse()
    .map((m) => ({ key: m.path, row: { path: m.path, step: m.step, visit: m.times, kind: there.get(m.step) ?? '', name: m.step, state: m.state, began: m.began } }))
    .sort((a, b) => Date.parse(b.row.began) - Date.parse(a.row.began));
  const its = (marked ?? rows).filter((r) => there.has(r.row.step));
  const failed = state === 'failed' ? failedRows(its)[0] : undefined;
  return (failed ?? its.find((r) => AT.includes(r.row.state)) ?? its[0])?.row.step ?? null;
}

// What a step's own read is asked anew for, and nothing else.
export const readAs = (mark: RunMark): string => [mark.path, mark.state, mark.ended ?? '', mark.times].join(' ');
