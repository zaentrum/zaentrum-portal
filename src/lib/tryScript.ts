// Trying a script (R.C35, figure 16): what portal-api answers
// (server/internal/api/automationscripts.go), and the rules of the step's code
// and of the dialog. Pure, so npm test runs it under node.
import { saidOf, shown, type Refusal, type Said } from './automations.ts';
import { problemWord, words } from './automationsWords.ts';
import { type Editing, editing, left, type Session, typed } from './editing.ts';
import { own, type Definition } from './flow/form.ts';
import { setField } from './flow/model.ts';
import { parse } from './flow/read.ts';
import { entryOfID } from './steps.ts';

// What came of a script: of a failure reason, of an ask the run has no answer to
// ask, and neither where the step has not ended. answer is as triedOf reads it.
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

// JSON with each number as it was written, which JSON.parse would round: every
// string is marked s, and every number becomes a string marked n.
const marked = (json: string): unknown =>
  JSON.parse(json.replace(/"[^"\\]*(?:\\.[^"\\]*)*"|-?\d[\d.eE+-]*/g, (t) => (t[0] === '"' ? `"s${t.slice(1)}` : `"n${t}"`)));

// The answer to a try as it was sent: what both sides answered keeps its digits.
export function triedOf(body: string): Tried {
  const tried = JSON.parse(body) as Tried;
  const kept = marked(body) as { spast: { sanswer?: unknown }; snow: { sanswer?: unknown } };
  if ('sanswer' in kept.spast) tried.past.answer = kept.spast.sanswer;
  if ('sanswer' in kept.snow) tried.now.answer = kept.snow.sanswer;
  return tried;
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

// A refusal of a try in the table's words. drafted: the draft has the step, so
// that one the server does not find is one the run never reached.
export function triedRefusal(r: Refusal, drafted = false): Said {
  if (r.code === 'no-step' && drafted) return { message: words.problem['not-reached'], detail: r.code };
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

// A value of marked, on one line, or spread over lines under pad.
function written(v: unknown, pad: string | null): string {
  if (typeof v === 'string') return v[0] === 'n' ? v.slice(1) : JSON.stringify(v.slice(1));
  if (typeof v !== 'object' || v === null) return JSON.stringify(v);
  const list = Array.isArray(v);
  const inner = pad === null ? null : `${pad}  `;
  const parts = list
    ? v.map((x) => written(x, inner))
    : Object.entries(v).map(([k, x]) => `${JSON.stringify(k.slice(1))}: ${written(x, inner)}`);
  const [open, close] = list ? ['[', ']'] : ['{', '}'];
  return inner === null || !parts.length ? `${open}${parts.join(', ')}${close}` : `${open}\n${inner}${parts.join(`,\n${inner}`)}\n${pad}${close}`;
}

// An answer as it reads: on one line while it is short.
export function answerText(v: unknown): string {
  const line = written(v, null);
  return shown(line.length <= 60 ? line : written(v, ''));
}

// What is wrong with a step's code, at its path: the line in the code where its
// language says one, and what the language says, which stands under details.
export function codeProblem(problems: { path: string; code: string; at?: number; details?: string }[], step: string) {
  const found = problems.find((p) => p.path === `${step}/code`);
  return found ? { word: problemWord(found.code, found.path), line: found.at || undefined, details: found.details || undefined } : null;
}

// A code that is no text is shown as it is written.
export const codeText = (v: unknown): string => (v === undefined || v === null ? '' : typeof v === 'object' ? JSON.stringify(v) : String(v));

// The code of the script of that id, null where the flow has no such script.
export function scriptOf(d: Definition | null | undefined, id: string): string | null {
  const step = d ? entryOfID(d, id) : null;
  if (!step || step.start || own(step.entry, 'kind') !== 'script') return null;
  return codeText(own(step.entry, 'code'));
}

// The dialog's text over the draft's: what was typed and not taken is one step
// of its own, so that undo leads back to what the draft says.
export function openedText(draft: string, kept: string | null): Editing {
  const start = editing(draft);
  return kept === null ? start : left(typed(start, kept, 0));
}

// The draft's code changed under a text that was changed itself: from is the code
// the text was begun from. Then nothing is taken until theirs or mine is chosen.
export const overtaken = (text: string, from: string, draft: string | null): boolean => draft !== null && draft !== from && text !== from && text !== draft;

// What was typed into the dialog and not taken, with the code it was begun from,
// kept past the dialog and, in the tab, past the page: a sign-in that ended loads
// it anew. storage is null where the tab keeps nothing.
export type Storing = Pick<Storage, 'getItem' | 'setItem' | 'removeItem'>;
export interface KeptText {
  text: string;
  from: string;
}

export class KeptTexts {
  // By automation, then by step.
  private held = new Map<string, Map<string, KeptText>>();
  private storage: () => Storing | null;

  constructor(storage: () => Storing | null) {
    this.storage = storage;
  }

  private key = (who: string, name: string) => `portal.script.${who}/${name}`;

  private read(key: string): Map<string, KeptText> {
    const held = this.held.get(key);
    if (held) return held;
    try {
      return new Map(JSON.parse(this.storage()?.getItem(key) ?? '[]') as [string, KeptText][]);
    } catch {
      return new Map();
    }
  }

  private write(key: string, texts: Map<string, KeptText>): void {
    if (texts.size) this.held.set(key, texts);
    else this.held.delete(key);
    try {
      if (texts.size) this.storage()?.setItem(key, JSON.stringify([...texts]));
      else this.storage()?.removeItem(key);
    } catch {
      // Held in memory all the same.
    }
  }

  get(who: string, name: string, step: string): KeptText | null {
    return this.read(this.key(who, name)).get(step) ?? null;
  }

  set(who: string, name: string, step: string, kept: KeptText | null): void {
    const key = this.key(who, name);
    const texts = this.read(key);
    if (kept) texts.set(step, kept);
    else if (!texts.delete(step)) return;
    this.write(key, texts);
  }

  // A text belongs to its step: with the step it goes, so that an id used again
  // has none.
  prune(who: string, name: string, has: (step: string) => boolean): void {
    const key = this.key(who, name);
    const texts = this.read(key);
    const gone = [...texts.keys()].filter((step) => !has(step));
    if (!gone.length) return;
    for (const step of gone) texts.delete(step);
    this.write(key, texts);
  }
}

// take from a run's page: the text into the draft that is held there, and saved.
// changed: another admin's draft stands in the way, and nothing of the text is
// in it. unsaved: the server did not take it, and the draft is put back, so that
// nothing of it is sent later. A refusal of the flow's own is thrown.
export type Took = 'taken' | 'changed' | 'unsaved';

export async function takeInto(session: Session, id: string, text: string): Promise<Took> {
  const codeNow = () => scriptOf(parse(session.draft.get().code).definition, id);
  const begun = codeNow();
  // What another saved meanwhile is read first; without an answer the save says
  // the rest.
  await session.draft.poll().catch(() => {});
  if (session.draft.get().conflict || codeNow() !== begun) return 'changed';
  // Whether nothing else of one's own waits, so that theirs may be read.
  const clean = !session.draft.unsaved;
  const was = session.get().editing;
  session.change((d) => setField(d, id, 'code', text));
  const made = session.get().editing !== was;
  // A save on its way may be of what stood before.
  await session.draft.retry();
  if (session.draft.unsaved) await session.draft.retry();
  if (!session.draft.unsaved) return 'taken';
  if (made) session.undo();
  if (!session.draft.get().conflict) return 'unsaved';
  if (clean) await session.draft.takeTheirs().catch(() => {});
  return !session.draft.get().conflict && codeNow() === begun ? 'unsaved' : 'changed';
}
