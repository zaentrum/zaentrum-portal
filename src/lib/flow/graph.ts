// The flow as a graph of its steps: which answer a step can read, and where the
// data in a value comes from (server/internal/flow/values.go).
import { type Definition, type M, EXITS, entries, isMap, isText, items, own, sorted, str } from './form.ts';

/** The steps that stand side by side: of the flow, of an each or of a branch. */
export interface Level {
  ids: string[];
  has: Set<string>;
  to: Map<string, string[]>; // the exits of each
  frame: string; // the step they stand in, "" for the flow's own
}

export interface Spot {
  step: M;
  level: Level;
  each: string; // the closest each it stands in
}

/** Where a value is read from: a step of a level, or, with no step, after all of it. */
export interface Place {
  level: Level;
  at: string;
  self?: boolean; // the step reads its own answer, as its progress does
}

/** One value in braces: what it begins with and the path behind. */
export interface Ref { head: string; rest: string[] }

const TOKEN = /\{\{|\}\}|\{([a-z0-9][a-z0-9-]*)((?:\.[A-Za-z0-9_-]+)*)\}|[{}]/g;
export const ALONE = /^\{[^{}]*\}$/;

/** The values a text names, and null where a brace stands alone. */
export function refs(s: string): Ref[] | null {
  const out: Ref[] = [];
  for (const m of s.matchAll(TOKEN)) {
    if (m[1] !== undefined) out.push({ head: m[1], rest: m[2] ? m[2].slice(1).split('.') : [] });
    else if (m[0].length === 1) return null;
  }
  return out;
}

export function exits(s: M): string[] {
  const l: string[] = [];
  for (const e of EXITS) if (isText(own(s, e))) l.push(str(s[e]));
  for (const c of entries(own(s, 'cases'))) if (isText(own(c, 'next'))) l.push(str(c.next));
  return l;
}

/** The steps of a level that the exits lead to from those of from, these among them. */
export function reached(l: Level, from: string[]): Set<string> {
  const seen = new Set<string>();
  const todo = [...from];
  while (todo.length) {
    const x = todo.pop()!;
    if (seen.has(x) || !l.has.has(x)) continue;
    seen.add(x);
    for (const y of l.to.get(x) ?? []) todo.push(y);
  }
  return seen;
}

/** A flow's steps by id, with the levels they stand in. */
export class Graph {
  ids: string[] = []; // of the steps, in the order of the code
  at = new Map<string, Spot>();
  inner = new Map<string, Level>(); // of an each by its id, of a branch by id/name
  top: Level;
  starts: M[];
  private after = new Map<string, Set<string>>(); // what is reached after a step
  texts = new Map<string, Set<string>>(); // of a model step: the parts it writes
  private parsed = new Map<string, Ref[] | null>(); // the values each text names
  models = false; // the flow has a step that asks a model
  count = 0;
  deepest = 0;

  constructor(d: Definition) {
    this.starts = entries(own(d, 'starts'));
    this.top = this.lay(entries(own(d, 'steps')), '', '', 0);
  }

  /** Each text of a flow is read once, however often it is looked at. */
  refs(s: string): Ref[] | null {
    let p = this.parsed.get(s);
    if (p === undefined) this.parsed.set(s, (p = refs(s)));
    return p;
  }

  private lay(steps: M[], frame: string, each: string, deep: number): Level {
    const l: Level = { ids: [], has: new Set(), to: new Map(), frame };
    for (const s of steps) {
      l.ids.push(str(s.id));
      l.has.add(str(s.id));
    }
    this.deepest = Math.max(this.deepest, deep);
    for (const s of steps) {
      const id = str(s.id);
      this.count++;
      this.ids.push(id);
      this.at.set(id, { step: s, level: l, each });
      if (own(s, 'kind') === 'model') {
        this.models = true;
        const parts = new Set<string>();
        for (const part of entries(own(s, 'answer'))) if (own(part, 'type') === 'text') parts.add(str(part.name));
        this.texts.set(id, parts);
      }
      l.to.set(id, exits(s));
      const within = own(s, 'kind') === 'each' ? id : each;
      // Past four frames the flow is too large and nothing more is looked at.
      if (deep > 64) continue;
      if (Object.hasOwn(s, 'steps')) this.inner.set(id, this.lay(entries(s.steps), id, within, deep + 1));
      for (const b of entries(own(s, 'branches'))) {
        this.inner.set(`${id}/${str(b.name)}`, this.lay(entries(own(b, 'steps')), id, within, deep + 1));
      }
    }
    return l;
  }

  /** Where the step id reads its values from: itself and the frames it stands in. */
  places(id: string): Place[] {
    const out: Place[] = [];
    for (let x = id; x !== ''; x = this.at.get(x)!.level.frame) out.push({ level: this.at.get(x)!.level, at: x });
    return out;
  }

  /**
   * Why the answer of the step y can't be read from here: "later", "inside", or
   * "" where it can. It goes from y outwards to the first level the reader
   * stands in too.
   */
  unread(y: string, here: Place[]): '' | 'later' | 'inside' {
    const named = y;
    for (;;) {
      const level = this.at.get(y)!.level;
      for (const p of here) {
        if (p.level !== level) continue;
        if (p.at === '') return '';
        // Both stand in this frame, and not on one level of it: a branch beside,
        // which is never before.
        if (y !== named && p.at === y) return 'later';
        let after = this.after.get(y);
        if (!after) this.after.set(y, (after = reached(p.level, p.level.to.get(y) ?? [])));
        return after.has(p.at) ? '' : 'later';
      }
      const f = level.frame;
      if (own(this.at.get(f)!.step, 'kind') === 'each') return 'inside';
      y = f;
    }
  }
}

/** Where data comes from: a command's answer, or, as the empty name, something the catalog says, or, as a space, who answered an ask. */
export type Origin = string;
const FACT: Origin = '';
export const PERSON: Origin = ' ';

export interface Node { id: string; part: string }
/** What stands in a node itself: the data that comes in there, a text a model wrote there, and the nodes its values name. */
export interface Edges { from: Set<Origin>; text: boolean; to: Node[] }
/** What is in a value, followed to its end. */
export interface Flows { from: Set<Origin>; text: boolean }

const noEdges = (): Edges => ({ from: new Set(), text: false, to: [] });

/**
 * Follows values back to where their data comes from, or, with wrote, to a text
 * a model wrote. Each step is read once, and each node is followed once. Data of
 * a command the installation does not offer is left out.
 */
export class Tracer {
  private g: Graph;
  private known: M | undefined;
  private wrote: boolean;
  private start = new Set<Origin>(); // what started the run
  private read = new Map<Node, Edges>();
  private done = new Map<Node, Flows>();
  private nodes = new Map<string, Map<string, Node>>(); // each node is one object

  constructor(g: Graph, known: M | undefined, wrote: boolean) {
    this.g = g;
    this.known = known;
    this.wrote = wrote;
    for (const s of g.starts) {
      for (const k of ['fact', 'point']) if (own(s, 'kind') === k) this.fact(this.start, str(own(s, k)));
    }
  }

  private one(id: string, part: string): Node {
    let of = this.nodes.get(id);
    if (!of) this.nodes.set(id, (of = new Map()));
    let n = of.get(part);
    if (!n) of.set(part, (n = { id, part }));
    return n;
  }

  private fact(into: Set<Origin>, name: string): void {
    if (name.startsWith('catalog.')) into.add(FACT);
  }

  command(into: Set<Origin>, name: string): void {
    if (this.known && Object.hasOwn(this.known, name)) into.add(name);
  }

  /** The node a value names by a step and the path behind, or null where it holds nothing that is followed. */
  private node(id: string, rest: string[]): Node | null {
    const s = this.g.at.get(id);
    const first = rest[0] ?? '';
    // Why a step failed is the runner's own word and holds nothing.
    if (!s || first === 'reason') return null;
    switch (own(s.step, 'kind')) {
      case 'each':
        if (first === 'item') return this.one(id, 'item');
        return first === '' || first === 'results' ? this.one(id, 'results') : null;
      case 'ask':
        // It says who answered, which is a person's, and when.
        return first === '' || first === 'by' ? this.one(id, '') : null;
      case 'model':
        // What a model wrote is its text parts; all it was asked is in each.
        if (this.wrote) return first === '' || this.g.texts.get(id)!.has(first) ? this.one(id, first) : null;
    }
    return this.one(id, '');
  }

  /** Adds what the values in v name to e; each is the each they are read in. */
  private values(e: Edges, v: unknown, each: string): void {
    if (Array.isArray(v)) {
      for (const y of v) this.values(e, y, each);
    } else if (isMap(v)) {
      for (const k of sorted(v)) this.values(e, v[k], each);
    } else if (typeof v === 'string') {
      for (const r of this.g.refs(v) ?? []) {
        switch (r.head) {
          case 'setting':
          case 'run':
          case 'index':
            break;
          case 'item':
            if (each !== '') e.to.push(this.one(each, 'item'));
            break;
          case 'start':
            for (const o of this.start) e.from.add(o);
            break;
          default: {
            const n = this.node(r.head, r.rest);
            if (n) e.to.push(n);
          }
        }
      }
    }
  }

  /** Reads a node, once. */
  private edges(n: Node): Edges {
    let e = this.read.get(n);
    if (e) return e;
    e = noEdges();
    const s = this.g.at.get(n.id)!;
    // A flow step has no case: its answer says nothing of what ran inside.
    switch (own(s.step, 'kind')) {
      case 'action':
        this.command(e.from, str(own(s.step, 'command')));
        break;
      case 'wait':
        this.fact(e.from, str(own(s.step, 'fact')));
        break;
      case 'ask':
        e.from.add(PERSON);
        break;
      case 'each':
        // The items are what its list is, the results what it keeps of them.
        if (n.part === 'item') this.values(e, own(s.step, 'in'), s.each);
        else this.values(e, own(s.step, 'gives'), n.id);
        break;
      case 'model':
        // An answer holds every kind its question held.
        if (this.wrote) e.text = n.part !== '' || this.g.texts.get(n.id)!.size > 0;
        else this.values(e, own(s.step, 'question'), s.each);
        break;
      case 'script':
        // What a script made is of every kind it was given and called.
        e = this.given(n.id);
        for (const call of items(own(s.step, 'calls'))) this.command(e.from, str(call));
    }
    this.read.set(n, e);
    return e;
  }

  /**
   * What a script step is handed: what started the run and the answers of the
   * steps before it. The items of the eaches it stands in are of these too, as a
   * list is read from nothing else.
   */
  given(id: string): Edges {
    const e = noEdges();
    for (const o of this.start) e.from.add(o);
    const here = this.g.places(id);
    for (const y of this.g.ids) {
      if (this.g.unread(y, here) !== '') continue;
      const n = this.node(y, []);
      if (n) e.to.push(n);
    }
    return e;
  }

  /** What is in a node and in all it names; values may name each other in a circle. */
  private follow(n: Node): Flows {
    let f = this.done.get(n);
    if (f) return f;
    f = { from: new Set(), text: false };
    const seen = new Set([n]);
    const todo = [n];
    while (todo.length) {
      const e = this.edges(todo.pop()!);
      for (const o of e.from) f.from.add(o);
      f.text ||= e.text;
      for (const m of e.to) {
        if (!seen.has(m)) {
          seen.add(m);
          todo.push(m);
        }
      }
    }
    this.done.set(n, f);
    return f;
  }

  /** What is in all that e names. */
  of(e: Edges): Flows {
    const f: Flows = { from: new Set(e.from), text: e.text };
    const seen = new Set<Node>();
    for (const n of e.to) {
      if (seen.has(n)) continue;
      seen.add(n);
      const g = this.follow(n);
      for (const o of g.from) f.from.add(o);
      f.text ||= g.text;
    }
    return f;
  }

  /** What is in the values of v, read in each. */
  value(v: unknown, each: string): Flows {
    const e = noEdges();
    this.values(e, v, each);
    return this.of(e);
  }
}

/** The service a command belongs to: its first word. */
export const service = (command: string): string => command.split(' ', 1)[0];
