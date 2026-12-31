// What a form is given: the flow, the entry it is of, and how it is changed.
import { hasHidden, own, type Definition, type M } from '../../lib/flow/form';
import { setField, setFlowField, type RefusedCode } from '../../lib/flow/model';
import { fieldAt, valuesFor, type Field, type Given } from '../../lib/from';
import { pathOf } from '../../lib/forms';
import type { Palette } from '../../lib/palette';
import type { Answers } from '../../lib/runValues';
import { problemWord, words } from '../../lib/automationsWords';

// A change of the definition. group names the field it is typed in, and what is
// typed there goes on as one step back; without it the change is a press, and a
// step of its own. Where the flow can't take it, nothing is changed and the
// answer says why.
export type Change = (change: (d: Definition) => Definition, group?: string) => RefusedCode | undefined;

// What a control writes: what was pressed, or with typed what is being typed.
export type Write = (value: unknown, typed?: boolean) => RefusedCode | undefined;

// An entry's map with one of its names set, or without it; none left, no map.
export function within(map: M, name: string, value: unknown): M | undefined {
  const next = { ...map };
  if (value === undefined) delete next[name];
  else next[name] = value;
  return Object.keys(next).length ? next : undefined;
}

// The word of why a flow couldn't take what was typed, as the problems have it.
export function refusal(code: RefusedCode, typed: string): string {
  if (code === 'twice') return words.nameTaken;
  if (code === 'too-large') return words.problem['too-large'];
  if (code === 'name' || code === 'reserved') return words.problem.name;
  return hasHidden(typed) ? words.problem['hidden-sign'] : words.problem.form;
}

export interface Editor {
  // The automation that is edited, by its full name.
  self: string;
  definition: Definition;
  palette: Palette | null;
  // The services that didn't answer, whether the palette couldn't be read at
  // all, whether it is being asked, and to ask again.
  silent: string[];
  unread: boolean;
  asking: boolean;
  askAgain: () => void;
  // at: the line in a script step's code, and what its language says of it.
  problems: { path: string; code: string; at?: number; details?: string }[];
  // The next times of the schedules as the server counted them for the draft
  // that is saved; none while a change is not.
  next?: Record<string, string[]>;
  // What the last run answered, once a list of values or a page asked for it.
  answers?: Answers;
  // How often another's draft has taken the place of what stood here.
  taken: number;
  change: Change;
  leftField: () => void;
  undo: () => void;
  redo: () => void;
  // The script step of that id is tried.
  onTry: (id: string) => void;
  onRenamed: (to: string) => void;
  onNewStep: (exit: string) => void;
  // A new step in the frame, or in its branch, as what it begins with.
  onNewInside: (branch?: string) => void;
}

export interface Bound {
  value: unknown;
  onSet: Write;
  onLeave: () => void;
  error: string | undefined;
  values?: () => Given[];
}

export interface Form extends Editor {
  id: string;
  entry: M;
  start: boolean;
  // set writes a field of the entry; typed names what is being typed in.
  set: (name: string, value: unknown, typed?: string) => RefusedCode | undefined;
  // field is a field of the entry as a control takes it; from: where it may
  // name a value from before.
  field: (name: string, from?: boolean) => Bound;
  // values are those from before that may stand in a field of the entry.
  values: (field: Field) => Given[];
  // error is the word of the first problem at a path below the entry, of the
  // codes that are asked for.
  error: (at: string, of?: (code: string) => boolean) => string | undefined;
}

// The word of the first problem at a path.
export const wordAt = (problems: { path: string; code: string }[], path: string): string | undefined => {
  const found = problems.find((p) => p.path === path);
  return found && problemWord(found.code, path);
};

export function formOf(editor: Editor, id: string, entry: M, start: boolean): Form {
  const path = pathOf(editor.definition, id);
  const error = (at: string, of?: (code: string) => boolean) =>
    wordAt(of ? editor.problems.filter((p) => of(p.code)) : editor.problems, at === '' ? path : `${path}/${at}`);
  const set = (name: string, value: unknown, typed?: string) => editor.change((d) => setField(d, id, name, value), typed === undefined ? undefined : `${id}:${typed}`);
  const values = (field: Field) => valuesFor(editor.definition, id, field, editor.palette, editor.answers);
  return {
    ...editor,
    id,
    entry,
    start,
    set,
    values,
    error,
    field: (name, from = false) => ({
      value: own(entry, name),
      onSet: (value, typed) => set(name, value, typed ? name : undefined),
      onLeave: editor.leftField,
      error: error(name),
      ...(from ? { values: () => values(fieldAt.own(name)) } : null),
    }),
  };
}

export const flowField = (editor: Editor, name: string): Bound => ({
  value: own(editor.definition, name),
  onSet: (value, typed) => editor.change((d) => setFlowField(d, name, value), typed ? `flow:${name}` : undefined),
  onLeave: editor.leftField,
  error: wordAt(editor.problems, name),
});
