// Trying a script (R.C35, figure 16): what portal-api answers
// (server/internal/api/automationscripts.go), and the rules of the step's code
// and of the dialog. Pure, so npm test runs it under node.
import { saidOf, shown, type Refusal, type Said } from './automations.ts';
import { problemWord, words } from './automationsWords.ts';
import { type Editing, editing, left, typed } from './editing.ts';
import { own, str, type Definition } from './flow/form.ts';
import { entryOfID } from './steps.ts';

// What came of a script: of a failure reason, of an ask the run has no answer to
// ask, and neither where the step has not ended.
export interface Came {
  answer?: unknown;
  reason?: string;
  details?: string;
  line?: number;
  ask?: { kind: string; command: string; with?: unknown };
  // Of the language.
  steps?: number;
}
export interface Tried {
  run: string;
  step: string;
  // Not there where one side came to nothing yet.
  result?: 'same' | 'different';
  past: Came;
  now: Came;
}

// What one try was made with: an answer is of that and of nothing else. text is
// null where the code that ran is tried, as of an automation that is read alone.
export interface Asked {
  run: string;
  text: string | null;
}
export const sameAsk = (a: Asked, b: Asked): boolean => a.run === b.run && a.text === b.text;

export const tryBody = (run: string, step: string, text: string | null) => ({ run, step, ...(text === null ? null : { text }) });

// An empty text would try the code that ran, and pass for its answer.
export const triable = (run: string, text: string | null): boolean => run !== '' && text !== '';

// A refusal of a try in the table's words.
export function triedRefusal(r: Refusal): Said {
  if (r.code === 'no-step' || r.code === 'no-automation') return { message: words.problem[r.code], detail: r.code };
  return saidOf(words.script.try, r);
}

export interface Verdict {
  word: string;
  state: 'success' | 'warning';
  // The command an ask had no answer of.
  command?: string;
}

export function verdictOf(t: Tried): Verdict | null {
  if (t.result === 'same') return { word: words.script.same, state: 'success' };
  if (t.result === 'different') return { word: words.script.different, state: 'warning' };
  return t.now.ask ? { word: words.problem['no-answer'], state: 'warning', command: t.now.ask.command } : null;
}

const oneLine = (v: unknown): string => {
  if (Array.isArray(v)) return `[${v.map(oneLine).join(', ')}]`;
  if (typeof v !== 'object' || v === null) return JSON.stringify(v);
  return `{${Object.entries(v)
    .map(([k, x]) => `${JSON.stringify(k)}: ${oneLine(x)}`)
    .join(', ')}}`;
};

// An answer as it reads: on one line while it is short.
export function answerText(v: unknown): string {
  const line = oneLine(v);
  return shown(line.length <= 60 ? line : JSON.stringify(v, null, 2));
}

// What is wrong with a step's code, at its path: the line in the code where its
// language says one, and what the language says, which stands under details.
export function codeProblem(problems: { path: string; code: string; at?: number; details?: string }[], step: string) {
  const found = problems.find((p) => p.path === `${step}/code`);
  return found ? { word: problemWord(found.code, found.path), line: found.at || undefined, details: found.details || undefined } : null;
}

// The code of the script of that id, null where the flow has no such script.
export function scriptOf(d: Definition | null | undefined, id: string): string | null {
  const step = d ? entryOfID(d, id) : null;
  if (!step || step.start || own(step.entry, 'kind') !== 'script') return null;
  return str(own(step.entry, 'code'));
}

// The dialog's text over the draft's: what was typed and not taken is one step
// of its own, so that undo leads back to what the draft says.
export function openedText(draft: string, kept: string | null): Editing {
  const start = editing(draft);
  return kept === null ? start : left(typed(start, kept, 0));
}

// What was typed into the dialog and not taken, kept past the dialog and, in the
// tab, past the page: a sign-in that ended loads it anew. storage is null where
// the tab keeps nothing.
export type Storing = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;

export class KeptTexts {
  private held = new Map<string, string>();
  private storage: () => Storing | null;

  constructor(storage: () => Storing | null) {
    this.storage = storage;
  }

  private key = (who: string, name: string, step: string) => `portal.script.${who}/${name}/${step}`;

  get(who: string, name: string, step: string): string | null {
    const key = this.key(who, name, step);
    const held = this.held.get(key);
    if (held !== undefined) return held;
    try {
      return this.storage()?.getItem(key) ?? null;
    } catch {
      return null;
    }
  }

  set(who: string, name: string, step: string, text: string | null): void {
    const key = this.key(who, name, step);
    if (text === null) this.held.delete(key);
    else this.held.set(key, text);
    try {
      if (text === null) this.storage()?.removeItem(key);
      else this.storage()?.setItem(key, text);
    } catch {
      // Held in memory all the same.
    }
  }
}
