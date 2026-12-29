// What a form is given: the flow, the entry it is of, and how it is changed.
import { own, type Definition, type M } from '../../lib/flow/form';
import { setField, setFlowField } from '../../lib/flow/model';
import { fieldAt, valuesFor, type Given } from '../../lib/from';
import { pathOf } from '../../lib/forms';
import type { Palette } from '../../lib/palette';
import { words } from '../../lib/automationsWords';

export type Change = (change: (d: Definition) => Definition, group?: string) => void;

export interface Editor {
  definition: Definition;
  palette: Palette | null;
  problems: { path: string; code: string }[];
  change: Change;
  leftField: () => void;
  onRenamed: (to: string) => void;
  onNewStep: (exit: string) => void;
}

export interface Bound {
  value: unknown;
  onSet: (value: unknown) => void;
  onLeave: () => void;
  error: string | undefined;
  values?: () => Given[];
}

export interface Form extends Editor {
  id: string;
  entry: M;
  start: boolean;
  // set writes a field of the entry; group names the one typed in.
  set: (name: string, value: unknown, group?: string) => void;
  // field is a field of the entry as a control takes it; from: where it may
  // name a value from before.
  field: (name: string, from?: boolean) => Bound;
  // error is the word of the first problem at a path below the entry.
  error: (at: string) => string | undefined;
}

// The word of the first problem at a path.
export const wordAt = (problems: { path: string; code: string }[], path: string): string | undefined => {
  const found = problems.find((p) => p.path === path);
  return found && (Object.hasOwn(words.problem, found.code) ? words.problem[found.code] : found.code);
};

export function formOf(editor: Editor, id: string, entry: M, start: boolean): Form {
  const path = pathOf(editor.definition, id);
  const error = (at: string) => wordAt(editor.problems, at === '' ? path : `${path}/${at}`);
  const set = (name: string, value: unknown, group = name) => editor.change((d) => setField(d, id, name, value), `${id}:${group}`);
  return {
    ...editor,
    id,
    entry,
    start,
    set,
    error,
    field: (name, from = false) => ({
      value: own(entry, name),
      onSet: (value) => set(name, value),
      onLeave: editor.leftField,
      error: error(name),
      ...(from ? { values: () => valuesFor(editor.definition, id, fieldAt.own(name), editor.palette) } : null),
    }),
  };
}

export const flowField = (editor: Editor, name: string): Bound => ({
  value: own(editor.definition, name),
  onSet: (value) => editor.change((d) => setFlowField(d, name, value), `flow:${name}`),
  onLeave: editor.leftField,
  error: wordAt(editor.problems, name),
});
