// What compare (R.C53) reads out of two flows: their code without `layout`, and
// which starts and steps of the later one are new or changed and which of the
// older one are gone. A flow as a file (export, import) is here too. Pure, so
// npm test runs it under node.
import { normalized, layoutFold } from './codeText.ts';
import { exitsOf } from './flow/drawing.ts';
import { entries, isText, own, same, str, type Definition, type M } from './flow/form.ts';

// The code as it is compared: without the places, and ending in one line feed.
export function withoutLayout(code: string): string {
  const text = normalized(code);
  const lines = text.split('\n');
  const fold = layoutFold(text);
  if (fold) lines.splice(fold.first - 1, fold.last - fold.first + 1);
  const out = lines.join('\n').replace(/\n+$/, '');
  return out === '' ? '' : `${out}\n`;
}

// A start or a step as it is compared: its own fields, without the steps a frame
// holds, and where it stands.
interface Held {
  id: string;
  start: boolean;
  entry: M;
  fields: M;
  // The frame and the branch it stands in, "" for the flow itself.
  frame: string;
  branch: string;
}

function held(d: Definition): Map<string, Held> {
  const out = new Map<string, Held>();
  const add = (entry: M, start: boolean, frame: string, branch: string) => {
    const id = str(own(entry, 'id'));
    const { steps: _, ...fields } = entry;
    if (Object.hasOwn(fields, 'branches')) fields.branches = entries(fields.branches).map(({ steps: _, ...named }) => named);
    out.set(id, { id, start, entry, fields, frame, branch });
    for (const inner of entries(own(entry, 'steps'))) add(inner, false, id, '');
    for (const b of entries(own(entry, 'branches'))) for (const inner of entries(own(b, 'steps'))) add(inner, false, id, str(own(b, 'name')));
  };
  for (const start of entries(own(d, 'starts'))) add(start, true, '', '');
  for (const step of entries(own(d, 'steps'))) add(step, false, '', '');
  return out;
}

// A start or a step the later flow no longer has, with where its exits led.
export interface Gone {
  id: string;
  start: boolean;
  kind: string;
  title: string;
  // to: the title or the id of what the exit led to, "" for nowhere.
  exits: { name: string; to: string }[];
}

export interface Differences {
  // By id, of the later flow: what stands at it on the drawing.
  marks: Map<string, 'new' | 'changed'>;
  gone: Gone[];
}

export function differences(older: Definition, later: Definition): Differences {
  const before = held(older);
  const after = held(later);
  const marks = new Map<string, 'new' | 'changed'>();
  for (const [id, now] of after) {
    const was = before.get(id);
    if (!was) marks.set(id, 'new');
    else if (was.start !== now.start || was.frame !== now.frame || was.branch !== now.branch || !same(was.fields, now.fields)) marks.set(id, 'changed');
  }
  const called = (id: string) => str(own(before.get(id)?.entry, 'title')) || id;
  const gone = [...before.values()]
    .filter((was) => !after.has(was.id))
    .map((was) => ({
      id: was.id,
      start: was.start,
      kind: str(own(was.entry, 'kind')),
      title: str(own(was.entry, 'title')),
      exits: exitsOf(was.entry, was.start).map((e) => ({ name: e.name, to: isText(e.to) ? called(e.to) : '' })),
    }));
  return { marks, gone };
}

// ─── the file ────────────────────────────────────────────────────────────────

export const MOST_FILE = 1 << 20;

export const fileName = (name: string): string => `${name}.yaml`;

// What a chosen file holds: its text, or why it is not taken.
export type FileRead = { code: string } | { refused: 'too-large' | 'unreadable' };

export function fileText(bytes: Uint8Array): FileRead {
  if (bytes.length > MOST_FILE) return { refused: 'too-large' };
  try {
    const code = new TextDecoder('utf-8', { fatal: true }).decode(bytes);
    return code.includes('\0') ? { refused: 'unreadable' } : { code };
  } catch {
    return { refused: 'unreadable' };
  }
}
