// What the editor does to a draft (R.C46): one definition, changed by the
// functions of flow/model.ts, the result kept by flow/history.ts as the
// writer's code and handed to the draft that saves itself. A step back is what
// a person did. Pure, so npm test runs it under node.
import type { Draft, DraftState } from './draft.ts';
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
  const code = write(next);
  const goesOn = group !== null && group === e.group && now - e.at < PAUSE_MS;
  return { history: (goesOn ? amend : record)(e.history, code), group, at: now };
}

// left: the field was left; what is typed next is a step of its own.
export const left = (e: Editing): Editing => (e.group === null ? e : { ...e, group: null });
export const back = (e: Editing): Editing => ({ history: undo(e.history), group: null, at: 0 });
export const forth = (e: Editing): Editing => ({ history: redo(e.history), group: null, at: 0 });

export interface Held {
  draft: DraftState;
  editing: Editing;
}

// Session holds a draft and what was done to it on this page. Where another's
// draft is taken the history begins anew with it: undo never takes back
// another's change.
export class Session {
  readonly draft: Draft;
  private now: () => number;
  private held: Held;
  private listeners = new Set<() => void>();

  constructor(draft: Draft, now: () => number) {
    this.draft = draft;
    this.now = now;
    this.held = { draft: draft.get(), editing: editing(draft.get().code) };
    draft.subscribe(() => {
      const next = draft.get();
      const anew = next.theirs !== this.held.draft.theirs;
      this.set({ draft: next, editing: anew ? editing(next.code) : this.held.editing });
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
    this.set({ ...this.held, editing: next });
    this.draft.change(next.history.now);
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
