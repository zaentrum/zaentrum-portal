// The drawing's model: from a definition the cards, their exits, the
// connections and the frames with what stands in them, and where each is. The
// design system's canvas (patterns/Canvas) takes these; nothing here imports it.
import { type Definition, type M, EXITS, entries, fieldsOf, isText, own, put, str } from './form.ts';

export interface Point { x: number; y: number }
export interface Size { width: number; height: number }

/**
 * A way out. `id` is the field's name, or `case:<name>`; `name` is the field's
 * or the case's. The head's one, `next`, is drawn without a name.
 */
export interface Exit { id: string; name: string; head: boolean; to?: string }

export interface Card {
  id: string;
  kind: string;
  title?: string;
  start: boolean;
  /** Top left corner: on the canvas, or in its frame. */
  position: Point;
  frame?: string;
  /** The branch of a parallel frame it stands in. */
  branch?: string;
  exits: Exit[];
}
export interface Frame extends Card {
  size: Size;
  /** The names of a parallel frame's branches. */
  branches?: string[];
  /**
   * Where each branch's name stands in the frame, in the order of the branches:
   * above the first of what stands in it, or above the room of one card where
   * nothing does.
   */
  rows?: { name: string; top: number }[];
}
export interface Connection { id: string; from: string; exit: string; to: string }
export interface Drawing { cards: Card[]; frames: Frame[]; connections: Connection[] }

// The canvas's own units.
export const CARD_WIDTH = 168;
export const CARD_HEIGHT = 62;
export const EXIT_LINE = 18;
// Inside a frame: so much at the sides, so far down the first card, so much
// below the lowest one before the rows of the frame's own exits, and between
// two branches.
const FRAME_SIDE = 16;
const FRAME_HEAD = 48;
const FRAME_FOOT = 8;
const BRANCH_GAP = 24;
/** So far above the first card of a branch its name stands. */
export const CAPTION = 18;
/** What stands in a frame stands at least so far right and down, as the canvas keeps a card dragged there. */
export const INSIDE: Point = { x: 8, y: 34 };
const EMPTY_FRAME: Size = { width: 216, height: 118 };
const GAP_X = 48;
const GAP_Y = 24;

/** The exit fields a kind has, in the order they are drawn. */
export function exitFields(kind: string, start: boolean): string[] {
  if (start) return ['next'];
  const fields = fieldsOf('step');
  return EXITS.filter((e) => fields.find((f) => f.name === e)!.takes.split(' ').includes(kind));
}

/** The exits of a start or a step: those of its kind, those of its cases, and any it names besides. */
export function exitsOf(entry: M, start: boolean): Exit[] {
  const of = exitFields(str(own(entry, 'kind')), start);
  const out: Exit[] = [];
  const add = (id: string, name: string, to: unknown) =>
    out.push({ id, name, head: id === 'next', ...(isText(to) ? { to } : null) });
  const field = (e: string) => { if (of.includes(e) || Object.hasOwn(entry, e)) add(e, e, own(entry, e)); };
  for (const e of ['next', 'yes', 'no']) field(e);
  for (const c of entries(own(entry, 'cases'))) add(`case:${str(c.name)}`, str(c.name), own(c, 'next'));
  for (const e of ['otherwise', 'late', 'failed']) field(e);
  return out;
}

export const isFrame = (s: M) => own(s, 'kind') === 'each' || own(s, 'kind') === 'parallel' || Object.hasOwn(s, 'steps') || Object.hasOwn(s, 'branches');

interface Node { id: string; size: Size; to: string[] }

/**
 * A level laid anew: a column for each step of the longest way to it, ways back
 * left out, and in a column the order they are reached in. Whole numbers.
 */
function layered(nodes: Node[]): Map<string, Point> {
  const byID = new Map(nodes.map((n) => [n.id, n]));
  const led = new Set(nodes.flatMap((n) => n.to.filter((t) => t !== n.id)));
  const state = new Map<string, 1 | 2>(); // on the way, done
  const order: string[] = [];
  const post: string[] = [];
  const forward = new Map<string, string[]>(nodes.map((n) => [n.id, []]));
  for (const root of [...nodes.filter((n) => !led.has(n.id)), ...nodes]) {
    if (state.has(root.id)) continue;
    const todo: [Node, number][] = [[root, 0]];
    state.set(root.id, 1);
    order.push(root.id);
    while (todo.length) {
      const top = todo[todo.length - 1];
      const [n] = top;
      const t = n.to[top[1]++];
      if (t === undefined) {
        state.set(n.id, 2);
        post.push(n.id);
        todo.pop();
        continue;
      }
      const next = byID.get(t);
      if (!next || state.get(t) === 1) continue;
      forward.get(n.id)!.push(t);
      if (!state.has(t)) {
        state.set(t, 1);
        order.push(t);
        todo.push([next, 0]);
      }
    }
  }
  const column = new Map<string, number>();
  for (let i = post.length - 1; i >= 0; i--) {
    const at = column.get(post[i]) ?? 0;
    for (const t of forward.get(post[i])!) column.set(t, Math.max(column.get(t) ?? 0, at + 1));
  }
  const widths: number[] = [];
  for (const n of nodes) {
    const c = column.get(n.id) ?? 0;
    widths[c] = Math.max(widths[c] ?? 0, n.size.width);
  }
  const lefts: number[] = [];
  let x = 0;
  for (let c = 0; c < widths.length; c++) {
    lefts[c] = x;
    x += (widths[c] ?? CARD_WIDTH) + GAP_X;
  }
  const bottoms: number[] = [];
  const out = new Map<string, Point>();
  for (const id of order) {
    const c = column.get(id) ?? 0;
    const y = bottoms[c] ?? 0;
    out.set(id, { x: lefts[c], y });
    bottoms[c] = y + byID.get(id)!.size.height + GAP_Y;
  }
  return out;
}

interface Stands { card: Card; size: Size; placed: boolean }

/** Down from a point until nothing that stands there is in the way. */
function room(standing: Stands[], size: Size, from: Point): Point {
  let { y } = from;
  const inTheWay = () =>
    standing.find(
      ({ card: { position: p }, size: s }) =>
        from.x < p.x + s.width && p.x < from.x + size.width && y < p.y + s.height + GAP_Y && p.y < y + size.height + GAP_Y,
    );
  for (let s = inTheWay(); s; s = inTheWay()) y = s.card.position.y + s.size.height + GAP_Y;
  return { x: from.x, y };
}

/**
 * On a level laid by hand, what has no place stands free: right of the one
 * that leads to it, in the first room downwards. What nothing leads to starts
 * from where tidy would put it.
 */
function standFree(made: Stands[]): void {
  const standing = made.filter((m) => m.placed);
  if (!standing.length) return;
  const waiting = new Map(made.filter((m) => !m.placed).map((m) => [m.card.id, m]));
  const queue = [...standing];
  const put = (m: Stands, from: Point) => {
    m.card.position = room(standing, m.size, from);
    standing.push(m);
    queue.push(m);
    waiting.delete(m.card.id);
  };
  for (let i = 0; i < queue.length || waiting.size; i++) {
    if (i === queue.length) {
      const [first] = waiting.values();
      put(first, first.card.position);
    }
    const { card, size } = queue[i];
    for (const e of card.exits) {
      const next = e.to === undefined ? undefined : waiting.get(e.to);
      if (next) put(next, { x: card.position.x + size.width + GAP_X, y: card.position.y });
    }
  }
}

/**
 * The drawing. A start or step stands where the layout says. On a level where
 * it says nothing all stand as tidy would put them; where it places some, the
 * others stand free beside them. A frame is as large as what it holds, or as
 * the layout says where that is larger. With anew the layout is not read.
 */
export function drawing(d: Definition, anew = false): Drawing {
  const layout = anew ? undefined : (own(d, 'layout') as M | undefined);
  const out: Drawing = { cards: [], frames: [], connections: [] };

  /** Lays the entries of one level and answers the room they take. */
  const level = (list: { entry: M; start: boolean }[], frame: string | undefined, branch: string | undefined, origin: Point): Size => {
    const made = list.map(({ entry, start }) => {
      const id = str(entry.id);
      const exits = exitsOf(entry, start);
      const title = own(entry, 'title');
      const card: Card = {
        id, kind: str(own(entry, 'kind')), ...(isText(title) ? { title } : null), start, position: { x: 0, y: 0 },
        ...(frame === undefined ? null : { frame }), ...(branch === undefined ? null : { branch }), exits,
      };
      const rows = exits.filter((e) => !e.head).length;
      const at = own(layout, id) as number[] | undefined;
      if (start || !isFrame(entry)) {
        out.cards.push(card);
        return { card, at, size: { width: CARD_WIDTH, height: CARD_HEIGHT + rows * EXIT_LINE } };
      }
      const framed = card as Frame;
      out.frames.push(framed);
      let held: Size = { width: 0, height: 0 };
      const inside = (steps: unknown, b: string | undefined, top: number) => {
        const inner = level(entries(steps).map((s) => ({ entry: s, start: false })), id, b, { x: FRAME_SIDE, y: top });
        held = { width: Math.max(held.width, inner.width), height: Math.max(held.height, inner.height) };
      };
      if (Object.hasOwn(entry, 'branches')) {
        const branches = entries(own(entry, 'branches'));
        framed.branches = branches.map((b) => str(b.name));
        framed.rows = branches.map((b) => {
          const name = str(b.name);
          const top = held.height ? held.height - FRAME_FOOT + BRANCH_GAP : FRAME_HEAD;
          inside(own(b, 'steps'), name, top);
          const ys = [...out.cards, ...out.frames].filter((c) => c.frame === id && c.branch === name).map((c) => c.position.y);
          if (ys.length) return { name, top: Math.min(...ys) - CAPTION };
          // An empty branch keeps the room of one card.
          held = { width: Math.max(held.width, CARD_WIDTH + 2 * FRAME_SIDE), height: Math.max(held.height, top + CARD_HEIGHT + FRAME_FOOT) };
          return { name, top: top - CAPTION };
        });
      } else inside(own(entry, 'steps'), undefined, FRAME_HEAD);
      // A size the layout names is the least the frame is drawn in.
      const least = at?.length === 4 ? { width: at[2], height: at[3] } : EMPTY_FRAME;
      framed.size = {
        width: Math.max(least.width, held.width),
        height: Math.max(least.height, held.height + rows * EXIT_LINE),
      };
      return { card, at, size: framed.size };
    });
    const auto = layered(made.map(({ card, size }) => ({ id: card.id, size, to: card.exits.flatMap((e) => e.to ?? []) })));
    for (const { card, at } of made) {
      const p = auto.get(card.id)!;
      card.position = at ? { x: at[0], y: at[1] } : { x: p.x + origin.x, y: p.y + origin.y };
    }
    standFree(made.map(({ card, at, size }) => ({ card, size, placed: !!at })));
    const taken = { width: 0, height: 0 };
    const here = new Set(made.filter((m) => !m.card.start).map((m) => m.card.id));
    for (const { card, size } of made) {
      taken.width = Math.max(taken.width, card.position.x + size.width + FRAME_SIDE);
      taken.height = Math.max(taken.height, card.position.y + size.height + FRAME_FOOT);
      // No connection leads into a frame or out of it, nor between branches.
      for (const e of card.exits) {
        if (e.to !== undefined && here.has(e.to)) out.connections.push({ id: `${card.id}:${e.id}`, from: card.id, exit: e.id, to: e.to });
      }
    }
    return taken;
  };

  level([
    ...entries(own(d, 'starts')).map((entry) => ({ entry, start: true })),
    ...entries(own(d, 'steps')).map((entry) => ({ entry, start: false })),
  ], undefined, undefined, { x: 0, y: 0 });
  return out;
}

/** The layout that places every start and step anew. */
export function laidAnew(d: Definition): M {
  const { cards, frames } = drawing(d, true);
  const out: M = {};
  for (const c of cards) put(out, c.id, [c.position.x, c.position.y]);
  for (const f of frames) put(out, f.id, [f.position.x, f.position.y, f.size.width, f.size.height]);
  return out;
}
