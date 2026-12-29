// What the editor does to a draft (R.C46): one definition, changed by the
// functions of flow/model.ts, the result kept by flow/history.ts as the
// writer's code and handed to the draft that saves itself. A step back is what
// a person did. Pure, so npm test runs it under node.
import { type Draft, type DraftState, unsavedOf } from './draft.ts';
import { type Definition, same } from './flow/form.ts';
import { type History, amend, begin, record, redo, undo } from './flow/history.ts';
import { parse } from './flow/read.ts';
import { write } from './flow/write.ts';

// What is typed in one field is one step until the field is left or nothing was
// typed for this long.
export const PAUSE_MS = 1000;

export interface Editing {
  history: History;
  // group: the field whose typing goes on, null where the next change is a
  // step of its own; at: when it was last changed.
  group: string | null;
  at: number;
}

export const editing = (code: string): Editing => ({ history: begin(code), group: null, at: 0 });

export type Change = (d: Definition) => Definition;

// applied is the change made to the definition the code says. A change that
// changes nothing is none, so that hand-written code is not rewritten by it.
// group names the field the change is typed in. Throws as the change does; code
// with a fault takes no change.
export function applied(e: Editing, change: Change, now: number, group: string | null = null): Editing {
  const read = parse(e.history.now);
  if (read.fault) return e;
  const next = change(read.definition);
  if (same(next, read.definition)) return e;
  return step(e, write(next), now, group);
}

// The new code as a step of history, or as more of the last one where the same
// group goes on. Where that comes back to what was before the step, the step is
// gone and what follows is one of its own, not more of the step before it.
function step(e: Editing, code: string, now: number, group: string | null): Editing {
  const goesOn = group !== null && group === e.group && now - e.at < PAUSE_MS;
  const history = (goesOn ? amend : record)(e.history, code);
  return { history, group: history.past.length < e.history.past.length && goesOn ? null : group, at: now };
}

// left: the field was left; what is typed next is a step of its own.
export const left = (e: Editing): Editing => (e.group === null ? e : { ...e, group: null });
export const back = (e: Editing): Editing => ({ history: undo(e.history), group: null, at: 0 });
export const forth = (e: Editing): Editing => ({ history: redo(e.history), group: null, at: 0 });

// typed is the code as a person writes it in the view code, with a fault or
// without: what was typed without a pause is one step.
export function typed(e: Editing, code: string, now: number): Editing {
  return code === e.history.now ? e : step(e, code, now, TYPED);
}

// No field of a form has this name.
const TYPED = '<code>';

// What is typed in the view code is read this long after the last key.
export const READ_MS = 300;

export interface Held {
  draft: DraftState;
  editing: Editing;
  // The code the other views read: what was typed, once the keys rest; every
  // other change at once.
  read: string;
}

// Runs something after a time; the function it gives back takes that back.
export type Later = (run: () => void, ms: number) => () => void;

const later: Later = (run, ms) => {
  const timer = setTimeout(run, ms);
  return () => clearTimeout(timer);
};

// What of a session the page is drawn from. What is typed changes none of it
// until the keys rest, so that the drawing and the list are not made anew at
// every key.
export interface Seen {
  read: string;
  unsaved: boolean;
  drafted: boolean;
  savedAt: string | null;
  conflict: DraftState['conflict'];
  late: boolean;
  answer: DraftState['answer'];
  theirs: number;
  canUndo: boolean;
  canRedo: boolean;
}

// seenBy gives what is seen of a session: the same object for as long as nothing
// of it changes.
export function seenBy(session: Session): () => Seen {
  let last: Seen | null = null;
  return () => {
    const { draft, editing, read } = session.get();
    const next: Seen = {
      read,
      unsaved: unsavedOf(draft),
      drafted: draft.drafted,
      savedAt: draft.savedAt,
      conflict: draft.conflict,
      late: draft.late,
      answer: draft.answer,
      theirs: draft.theirs,
      canUndo: editing.history.past.length > 0,
      canRedo: editing.history.future.length > 0,
    };
    if (!last || (Object.keys(next) as (keyof Seen)[]).some((k) => next[k] !== last![k])) last = next;
    return last;
  };
}

// Session holds a draft and what was done to it on this page. Where another's
// draft is taken the history begins anew with it: undo never takes back
// another's change.
export class Session {
  readonly draft: Draft;
  private now: () => number;
  private after: Later;
  private held: Held;
  private reading: (() => void) | null = null;
  private listeners = new Set<() => void>();

  constructor(draft: Draft, now: () => number, after: Later = later) {
    this.draft = draft;
    this.now = now;
    this.after = after;
    const { code } = draft.get();
    this.held = { draft: draft.get(), editing: editing(code), read: code };
    draft.subscribe(() => {
      const next = draft.get();
      const anew = next.theirs !== this.held.draft.theirs;
      if (anew) this.wait(false);
      this.set({ draft: next, editing: anew ? editing(next.code) : this.held.editing, read: anew ? next.code : this.held.read });
    });
  }

  get = (): Held => this.held;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => void this.listeners.delete(listener);
  };

  private set(next: Held): void {
    this.held = next;
    for (const listener of this.listeners) listener();
  }

  private take(next: Editing): void {
    if (next === this.held.editing) return;
    this.wait(false);
    this.set({ ...this.held, editing: next, read: next.history.now });
    this.draft.change(next.history.now);
  }

  // The reading of what is typed is put off anew, or taken back.
  private wait(more: boolean): void {
    this.reading?.();
    this.reading = more ? this.after(() => this.readNow(), READ_MS) : null;
  }

  // What stands typed is read without waiting for the keys to rest.
  readNow(): void {
    this.wait(false);
    if (this.held.read !== this.held.editing.history.now) this.set({ ...this.held, read: this.held.editing.history.now });
  }

  // What stands in the view code after a person changed it there: saved as any
  // other change, and read once the keys rest.
  type(code: string): void {
    const next = typed(this.held.editing, code, this.now());
    if (next === this.held.editing) return;
    this.set({ ...this.held, editing: next });
    this.wait(true);
    this.draft.change(code);
  }

  change(change: Change, group: string | null = null): void {
    this.take(applied(this.held.editing, change, this.now(), group));
  }

  leftField(): void {
    this.take(left(this.held.editing));
  }

  undo(): void {
    this.take(back(this.held.editing));
  }

  redo(): void {
    this.take(forth(this.held.editing));
  }
}
