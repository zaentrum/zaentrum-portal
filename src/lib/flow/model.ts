// The changes an editor makes, each a function that answers a new definition and
// leaves the old one as it is. What it answers is written and reads back as the
// very same data; a change that would not is refused.
import {
  type Definition, type M, type Note, EXITS, ID, RESERVED, clone, entries, fieldsOf, isMap, join, listOf, own, put, same, seg, sorted, stepIDs, str,
} from './form.ts';
import { type Point, type Size, drawing, exitFields, exitsOf, laidAnew } from './drawing.ts';
import { parse } from './read.ts';
import { write } from './write.ts';

export type RefusedCode = 'no-step' | 'no-exit' | 'level' | 'field' | 'name' | 'reserved' | 'twice' | 'value' | 'too-large';
export class Refused extends Error {
  code: RefusedCode;
  constructor(code: RefusedCode) {
    super(code);
    this.code = code;
  }
}
const refuse = (code: RefusedCode): never => { throw new Refused(code); };

/** Where a new step goes: the top level, an each's frame, or a branch of a parallel one. */
export interface Place { frame?: string; branch?: string; at?: Point }

interface Found {
  entry: M;
  list: M[];
  index: number;
  start: boolean;
  path: string;
  frame?: M;
  branch?: M;
}

function all(d: Definition): Found[] {
  const out: Found[] = [];
  const walk = (list: unknown, at: string, start: boolean, frame?: M, branch?: M) => {
    entries(list).forEach((entry, index) => {
      const path = `${at}/${seg(str(entry.id))}`;
      out.push({ entry, list: list as M[], index, start, path, frame, branch });
      walk(own(entry, 'steps'), `${path}/steps`, false, entry);
      for (const b of entries(own(entry, 'branches'))) walk(own(b, 'steps'), `${path}/branches/${seg(str(b.name))}/steps`, false, entry, b);
    });
  };
  walk(own(d, 'starts'), 'starts', true);
  walk(own(d, 'steps'), 'steps', false);
  return out;
}
const find = (d: Definition, id: string): Found => all(d).find((f) => f.entry.id === id) ?? refuse('no-step');

/** The paths a remark can stand with, in an order two definitions of one shape share. */
function paths(d: Definition): string[] {
  const out: string[] = [];
  const walk = (type: string, o: M, path: string) => {
    for (const f of fieldsOf(type)) {
      if (!Object.hasOwn(o, f.name)) continue;
      const v = o[f.name];
      const here = join(path, f.name);
      // The name of an entry of a list is where the entry begins.
      if (type === 'flow' || type === 'runs' || type === 'retry' || type === 'progress' || (f.name !== 'id' && f.name !== 'name')) out.push(here);
      const what = f.how.split(':', 1)[0];
      if (what === 'object') walk(listOf(f.how).type, v as M, here);
      else if (what === 'map') for (const k of sorted(v as M)) out.push(`${here}/${seg(k)}`);
      else if (what === 'layout') {
        for (const k of stepIDs(d)) if (Object.hasOwn(v as M, k)) out.push(`${here}/${seg(k)}`);
      } else if (what === 'list') {
        const { type: of, name } = listOf(f.how);
        for (const e of entries(v)) {
          const p = `${here}/${seg(str(e[name]))}`;
          out.push(p);
          walk(of, e, p);
        }
      }
    }
  };
  walk('flow', d, '');
  return out;
}

/** A remark whose entry is gone goes above the closest one that is left. */
function keepRemarks(d: Definition): void {
  const notes = own(d, 'notes') as M | undefined;
  if (!notes) return;
  const there = new Set(paths(d));
  there.add('end');
  for (const path of Object.keys(notes)) {
    if (there.has(path)) continue;
    const lost = notes[path] as Note;
    delete notes[path];
    let to = path;
    while (to !== '' && !there.has(to)) to = to.slice(0, Math.max(to.lastIndexOf('/'), 0));
    to ||= 'end';
    const note = (own(notes, to) as Note | undefined) ?? {};
    note.above = [...(note.above ?? []), ...(lost.above ?? []), ...(lost.beside === undefined ? [] : [lost.beside])];
    put(notes, to, note);
  }
  if (!Object.keys(notes).length) delete d.notes;
}

/** Holds a changed definition to what its code can say. */
function finish(next: Definition): Definition {
  let read;
  try {
    const layout = own(next, 'layout') as M | undefined;
    if (layout) {
      const there = new Set(stepIDs(next));
      for (const k of Object.keys(layout)) if (!there.has(k)) delete layout[k];
    }
    keepRemarks(next);
    read = parse(write(next));
  } catch {
    return refuse('value');
  }
  if (read.fault) return refuse(read.fault.code === 'too-large' ? 'too-large' : 'value');
  if (!same(read.definition, next)) return refuse('value');
  return read.definition;
}

const whole = (v: number) => Math.round(v) + 0; // never -0; what is no number stays none

function place(d: Definition, id: string, values: number[]): void {
  let layout = own(d, 'layout') as M | undefined;
  if (!layout) d.layout = layout = {};
  put(layout, id, values);
}

/** An id that no start or step has: base, else base-2, base-3 and on. */
export function freeID(d: Definition, base: string): string {
  const taken = new Set([...stepIDs(d), ...RESERVED]);
  const stem = base.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '').slice(0, 36).replace(/-$/, '') || 'step';
  let id = stem;
  for (let n = 2; taken.has(id); n++) id = `${stem}-${n}`;
  return id;
}

function unused(d: Definition, id: unknown): void {
  if (typeof id !== 'string' || !ID.test(id)) refuse('name');
  if (RESERVED.includes(id as string)) refuse('reserved');
  if (stepIDs(d).includes(id as string)) refuse('twice');
}

/** Adds a start, behind the others. */
export function addStart(d: Definition, start: M, at?: Point): Definition {
  const out = clone(d);
  unused(out, start.id);
  out.starts = [...entries(own(out, 'starts')), clone(start)];
  if (at) place(out, str(start.id), [whole(at.x), whole(at.y)]);
  return finish(out);
}

/** Adds a step, connected to nothing. A frame or branch without a first step begins with it. */
export function addStep(d: Definition, step: M, where: Place = {}): Definition {
  const out = clone(d);
  unused(out, step.id);
  const s = clone(step);
  if (s.kind === 'each') s.steps ??= [];
  if (s.kind === 'parallel') s.branches ??= [];
  if (where.frame === undefined) out.steps = [...entries(own(out, 'steps')), s];
  else {
    const frame = find(out, where.frame).entry;
    let holder = frame;
    if (frame.kind === 'parallel') {
      const name = where.branch ?? refuse('level');
      const branches = entries(own(frame, 'branches'));
      holder = branches.find((b) => b.name === name) ?? { name };
      if (!branches.includes(holder)) frame.branches = [...branches, holder];
    } else if (frame.kind !== 'each' || where.branch !== undefined) refuse('level');
    holder.steps = [...entries(own(holder, 'steps')), s];
    holder.first ??= s.id;
  }
  if (where.at) place(out, str(s.id), [whole(where.at.x), whole(where.at.y)]);
  return finish(out);
}

/** Sets or takes away the step an exit names, in a definition that is being changed. */
function lead(entry: M, start: boolean, exit: string, to: string | undefined): void {
  let at = entry;
  let field = exit;
  if (exit.startsWith('case:')) {
    at = entries(own(entry, 'cases')).find((c) => c.name === exit.slice(5)) ?? refuse('no-exit');
    field = 'next';
  // An exit the kind lacks may still be changed where the entry holds it.
  } else if (!EXITS.includes(exit) || (!exitFields(str(entry.kind), start).includes(exit) && !Object.hasOwn(entry, exit))) refuse('no-exit');
  if (to === undefined) delete at[field];
  else at[field] = to;
}

/** Leads an exit to a step of the same level. */
export function connect(d: Definition, from: string, exit: string, to: string): Definition {
  const out = clone(d);
  const a = find(out, from), b = find(out, to);
  // Starts stand beside the steps of the top level, and nothing leads to one.
  if (b.start || a.frame !== b.frame || a.branch !== b.branch) refuse('level');
  lead(a.entry, a.start, exit, to);
  return finish(out);
}

export function disconnect(d: Definition, from: string, exit: string): Definition {
  const out = clone(d);
  const a = find(out, from);
  lead(a.entry, a.start, exit, undefined);
  return finish(out);
}

/** The level a start or a step stands on: the top one, a frame or a branch. */
export function placeOf(d: Definition, id: string): Place {
  const f = find(d, id);
  return {
    frame: f.frame === undefined ? undefined : str(f.frame.id),
    branch: f.branch === undefined ? undefined : str(f.branch.name),
  };
}

/** The exit of a step of this kind by which what came before it goes on; none of an answer or an end. */
export const onwardOf = (kind: unknown): string | undefined => ['next', 'otherwise', 'yes'].find((e) => exitFields(str(kind), false).includes(e));

/**
 * Adds a step on an exit: after another, or where a connection was let go
 * (`at`). Without an exit it takes the first one that leads nowhere. Where the
 * exit led somewhere, the new step stands between. One that leads nowhere on
 * takes no exit's place: it stands by itself, and what was reached still is.
 */
export function addAfter(d: Definition, from: string, step: M, on: { exit?: string; at?: Point } = {}): Definition {
  const a = find(d, from);
  const ways = exitsOf(a.entry, a.start);
  const way = on.exit === undefined ? ways.find((e) => e.to === undefined) ?? ways[0] : ways.find((e) => e.id === on.exit);
  if (!way) return refuse('no-exit');
  let out = addStep(d, step, { ...placeOf(d, from), at: on.at });
  const onward = onwardOf(step.kind);
  if (way.to !== undefined && !onward) return out;
  const id = str(step.id);
  out = connect(out, from, way.id, id);
  if (way.to === undefined || !onward) return out;
  // The old target moves over as it is, gone or of another level: the check says so.
  const moved = clone(out);
  lead(find(moved, id).entry, false, onward, way.to);
  return finish(moved);
}

/** Takes entries out: their places and remarks with them, and every way to them. */
function drop(d: Definition, gone: Found[]): void {
  const ids = new Set(gone.map((f) => str(f.entry.id)));
  const notes = own(d, 'notes') as M | undefined;
  if (notes) {
    const under = [...gone.map((f) => f.path), ...[...ids].map((id) => `layout/${id}`)];
    for (const path of Object.keys(notes)) if (under.some((p) => path === p || path.startsWith(p + '/'))) delete notes[path];
  }
  for (const f of all(d)) {
    for (const e of exitsOf(f.entry, f.start)) if (e.to !== undefined && ids.has(e.to)) lead(f.entry, f.start, e.id, undefined);
  }
}

/** Takes a start or a step out, with what stands in it. */
export function removeStep(d: Definition, id: string): Definition {
  const out = clone(d);
  const f = find(out, id);
  const onward = own(f.entry, 'next');
  drop(out, all(out).filter((x) => x.path === f.path || x.path.startsWith(f.path + '/')));
  f.list.splice(f.index, 1);
  const holder = f.branch ?? f.frame;
  if (holder && holder.first === id) {
    const first = f.list.some((s) => s.id === onward) ? onward : f.list[0]?.id;
    if (first === undefined) delete holder.first;
    else holder.first = first;
  }
  return finish(out);
}

export function removeBranch(d: Definition, frame: string, branch: string): Definition {
  const out = clone(d);
  const f = find(out, frame);
  const branches = entries(own(f.entry, 'branches'));
  const at = branches.findIndex((b) => b.name === branch);
  if (at < 0) refuse('no-step');
  const path = `${f.path}/branches/${seg(branch)}`;
  drop(out, all(out).filter((x) => x.path.startsWith(path + '/')));
  const notes = own(out, 'notes') as M | undefined;
  for (const p of Object.keys(notes ?? {})) if (p === path || p.startsWith(path + '/')) delete notes![p];
  branches.splice(at, 1);
  return finish(out);
}

/** Another branch of a side by side, behind the others. */
export function addBranch(d: Definition, frame: string, branch: M): Definition {
  const out = clone(d);
  const f = find(out, frame).entry;
  if (own(f, 'kind') !== 'parallel') refuse('field');
  const branches = entries(own(f, 'branches'));
  if (typeof branch.name !== 'string' || branch.name === '') refuse('name');
  if (branches.some((b) => b.name === branch.name)) refuse('twice');
  f.branches = [...branches, clone(branch)];
  return finish(out);
}

/** Another name for a branch; its remarks and those in it go with it. */
export function renameBranch(d: Definition, frame: string, from: string, to: string): Definition {
  const out = clone(d);
  const f = find(out, frame);
  const branches = entries(own(f.entry, 'branches'));
  const branch = branches.find((b) => b.name === from) ?? refuse('no-step');
  if (from === to) return d;
  if (to === '') refuse('name');
  if (branches.some((b) => b.name === to)) refuse('twice');
  const before = `${f.path}/branches/${seg(from)}`;
  const after = `${f.path}/branches/${seg(to)}`;
  const notes = own(out, 'notes') as M | undefined;
  for (const path of Object.keys(notes ?? {})) {
    if (path !== before && !path.startsWith(before + '/')) continue;
    put(notes!, after + path.slice(before.length), notes![path]);
    delete notes![path];
  }
  branch.name = to;
  return finish(out);
}

/** The step a frame, or one of its branches, begins with. */
export function setFirst(d: Definition, frame: string, step: string, branch?: string): Definition {
  const out = clone(d);
  const f = find(out, frame).entry;
  const holder = branch === undefined ? f : entries(own(f, 'branches')).find((b) => b.name === branch) ?? refuse('no-step');
  if (!entries(own(holder, 'steps')).some((s) => s.id === step)) refuse('level');
  holder.first = step;
  return finish(out);
}

export function move(d: Definition, id: string, to: Point): Definition {
  return moveAll(d, [{ id, position: to }]);
}

/** Several places at once, as one change. */
export function moveAll(d: Definition, moves: { id: string; position: Point }[]): Definition {
  const out = clone(d);
  for (const { id, position } of moves) {
    find(out, id);
    const had = (own(own(out, 'layout'), id) as number[] | undefined) ?? [];
    place(out, id, [whole(position.x), whole(position.y), ...had.slice(2)]);
  }
  return finish(out);
}

export function resize(d: Definition, id: string, size: Size): Definition {
  const out = clone(d);
  find(out, id);
  const { position } = drawing(out).frames.find((f) => f.id === id) ?? refuse('field');
  place(out, id, [position.x, position.y, whole(size.width), whole(size.height)]);
  return finish(out);
}

function set(o: M, name: string, value: unknown): void {
  if (value === undefined) delete o[name];
  else o[name] = clone(value);
}

/**
 * A field of a start or a step, taken away with undefined. The id, the exits and
 * what stands in a frame have functions of their own.
 */
export function setField(d: Definition, id: string, name: string, value: unknown): Definition {
  const out = clone(d);
  const f = find(out, id);
  const type = f.start ? 'start' : 'step';
  if (['id', 'next', 'yes', 'no', 'otherwise', 'late', 'failed', 'steps', 'branches'].includes(name)
    || !fieldsOf(type).some((x) => x.name === name)) refuse('field');
  set(f.entry, name, value);
  return finish(out);
}

/** A field of the flow itself: its titles, what it fills, how many run at once, its parameters. */
export function setFlowField(d: Definition, name: string, value: unknown): Definition {
  if (['flow', 'starts', 'steps', 'layout'].includes(name) || !fieldsOf('flow').some((x) => x.name === name)) refuse('field');
  const out = clone(d);
  set(out, name, value);
  return finish(out);
}

/** Another place among those beside it, which is the order of the code. */
export function reorder(d: Definition, id: string, index: number): Definition {
  const out = clone(d);
  const f = find(out, id);
  f.list.splice(f.index, 1);
  f.list.splice(Math.max(0, Math.min(index, f.list.length)), 0, f.entry);
  return finish(out);
}

/** A parallel frame's branches in the order of names, which names every one. */
export function orderBranches(d: Definition, frame: string, names: string[]): Definition {
  const out = clone(d);
  const f = find(out, frame).entry;
  if (!Object.hasOwn(f, 'branches')) refuse('field');
  const branches = entries(own(f, 'branches'));
  if (new Set(names).size !== names.length || names.length !== branches.length) refuse('name');
  f.branches = names.map((n) => branches.find((b) => b.name === n) ?? refuse('name'));
  return finish(out);
}

const VALUE = /\{\{|\}\}|\{([a-z0-9][a-z0-9-]*)((?:\.[A-Za-z0-9_-]+)*)\}/g;

/** Writes another id into the values of the fields that hold values. */
function renameValues(type: string, o: M, from: string, to: string): void {
  const text = (v: unknown): unknown => {
    if (Array.isArray(v)) return v.map(text);
    if (typeof v !== 'string') return v;
    return v.replace(VALUE, (m: string, head?: string, rest?: string) => (head === from ? `{${to}${rest}}` : m));
  };
  for (const f of fieldsOf(type)) {
    if (!Object.hasOwn(o, f.name)) continue;
    const v = o[f.name];
    const holds = f.form === 'value' || f.form === 'values' || f.form.endsWith('+') || (f.form === 'text:80:answer' && o.kind === 'answer');
    const what = f.how.split(':', 1)[0];
    if (what === 'object') renameValues(listOf(f.how).type, v as M, from, to);
    else if (what === 'list') for (const e of entries(v)) renameValues(listOf(f.how).type, e, from, to);
    else if (!holds) continue;
    else if (what === 'map' && isMap(v)) for (const k of Object.keys(v)) put(v, k, text(v[k]));
    else o[f.name] = text(v);
  }
}

/** The texts a script quotes, whole; what stands behind a `#` is a remark. One pass, however the quotes fall. */
function quotedTexts(code: string): Set<string> {
  const out = new Set<string>();
  for (let i = 0; i < code.length; i++) {
    const q = code[i];
    if (q === '#') {
      while (i + 1 < code.length && code[i + 1] !== '\n') i++;
    } else if (q === '"' || q === "'" || q === '`') {
      const end = code.startsWith(q + q + q, i) ? q + q + q : q;
      let j = i + end.length;
      const from = j;
      while (j < code.length && !code.startsWith(end, j) && (end.length > 1 || code[j] !== '\n')) j += code[j] === '\\' ? 2 : 1;
      if (code.startsWith(end, j)) out.add(code.slice(from, j));
      i = j + end.length - 1;
    }
  }
  return out;
}

/**
 * The scripts whose code holds the id as a quoted text, to be named beside the
 * field when an id is changed: a script is a person's text and is not rewritten.
 * A `#` remark is not looked into; `//` is Starlark's division, not a remark.
 */
export function scriptsNaming(d: Definition, id: string): string[] {
  return all(d)
    .filter((f) => !f.start && f.entry.kind === 'script' && quotedTexts(str(own(f.entry, 'code'))).has(id))
    .map((f) => str(f.entry.id));
}

/** Another id, written into every connection, value and remark that names the step. */
export function rename(d: Definition, from: string, to: string): Definition {
  find(d, from);
  if (from === to) return d;
  unused(d, to);
  const out = clone(d);
  const before = paths(out);
  for (const f of all(out)) {
    for (const e of exitsOf(f.entry, f.start)) if (e.to === from) lead(f.entry, f.start, e.id, to);
    if (f.entry.first === from) f.entry.first = to;
    for (const b of entries(own(f.entry, 'branches'))) if (b.first === from) b.first = to;
  }
  renameValues('flow', out, from, to);
  find(out, from).entry.id = to;
  const layout = own(out, 'layout') as M | undefined;
  if (layout && Object.hasOwn(layout, from)) {
    put(layout, to, layout[from]);
    delete layout[from];
  }
  const notes = own(out, 'notes') as M | undefined;
  if (notes) {
    const after = paths(out);
    const moved = new Map(before.map((p, i) => [p, after[i]]));
    // A word of its own: not a part of a longer id.
    const word = new RegExp(`(?<![\\p{L}\\p{N}_-])${from}(?![\\p{L}\\p{N}_-])`, 'gu');
    const renamed: M = {};
    for (const [path, note] of Object.entries(notes)) {
      const n = note as Note;
      put(renamed, moved.get(path) ?? path, {
        ...(n.above ? { above: n.above.map((t) => t.replace(word, to)) } : null),
        ...(n.beside === undefined ? null : { beside: n.beside.replace(word, to) }),
      });
    }
    out.notes = renamed;
  }
  return finish(out);
}

/**
 * The remark of the entry at path, or of "end", the last lines; undefined takes
 * it away. A remark is one line, without spaces at its end.
 */
export function setRemark(d: Definition, path: string, note: Note | undefined): Definition {
  if (path !== 'end' && !paths(d).includes(path)) refuse('no-step');
  const out = clone(d);
  const notes = (own(out, 'notes') as M | undefined) ?? {};
  const trimmed = (t: string) => t.replace(/(?<! ) +$/, '');
  const above = note?.above?.map(trimmed) ?? [];
  const beside = note?.beside === undefined || path === 'end' ? undefined : trimmed(note.beside);
  if (!above.length && beside === undefined) delete notes[path];
  else put(notes, path, { ...(above.length ? { above } : null), ...(beside === undefined ? null : { beside }) });
  if (Object.keys(notes).length) out.notes = notes;
  else delete out.notes;
  return finish(out);
}

/** Places every start and step anew. */
export function tidy(d: Definition): Definition {
  const out = clone(d);
  out.layout = laidAnew(out);
  return finish(out);
}
