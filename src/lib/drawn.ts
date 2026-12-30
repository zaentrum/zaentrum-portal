// What a person does on the drawing (R.C46), as changes to the definition: a
// card moved, taken out or connected, what is let go on the drawing, and where
// each card stays once a place is written by hand. Pure, so npm test runs it
// under node.
import { CAPTION, INSIDE, drawing, exitsOf, sizeOf, type Card, type Drawing, type Frame, type Point } from './flow/drawing.ts';
import { own, str, type Definition, type M } from './flow/form.ts';
import { Refused, addAfter, addStart, addStep, connect, disconnect, moveAll, removeStep } from './flow/model.ts';
import { added, entryFor, entryOfID, spaced, type After, type Item } from './steps.ts';

// What has no place in the code yet, but the ones named: each at the one it is
// shown at.
function unplaced(d: Definition, but: string[] = []): { id: string; position: Point }[] {
  const layout = own(d, 'layout') as M | undefined;
  const { cards, frames } = drawing(d);
  return [...cards, ...frames].filter((c) => own(layout, c.id) === undefined && !but.includes(c.id)).map((c) => ({ id: c.id, position: c.position }));
}

// The flow with every card's place written as it is shown. A place written by
// hand moves no other card: whatever writes one takes this first.
export function pinned(d: Definition): Definition {
  const rest = unplaced(d);
  return rest.length ? moveAll(d, rest) : d;
}

// A connection's id is its start and exit; an id of the flow has no colon.
export function ofConnection(id: string): { from: string; exit: string } {
  const at = id.indexOf(':');
  return { from: id.slice(0, at), exit: id.slice(at + 1) };
}

// Where connect would take it, and nowhere else. A flow past its size is offered
// all the same: what refuses it then says so.
export function mayConnect(d: Definition, from: string, exit: string, to: string): boolean {
  if (from === to) return false;
  try {
    connect(d, from, exit, to);
    return true;
  } catch (e) {
    return e instanceof Refused && e.code === 'too-large';
  }
}

// A delete with what led from and to it.
export function removed(d: Definition, cards: string[], connections: string[]): Definition {
  let out = d;
  for (const id of connections) {
    const { from, exit } = ofConnection(id);
    if (!cards.includes(from)) out = disconnect(out, from, exit);
  }
  // A step in a frame that went with it is gone already.
  for (const id of cards) if (entryOfID(out, id)) out = removeStep(out, id);
  return out;
}

// Cards moved by hand, as one change; the others stay where they are shown. A
// card of a branch stays in its branch's row.
export function moved(d: Definition, moves: { id: string; position: Point }[]): Definition {
  return moveAll(d, [...unplaced(d, moves.map((m) => m.id)), ...kept(d, moves)]);
}

function kept(d: Definition, moves: { id: string; position: Point }[]): { id: string; position: Point }[] {
  const drawn = drawing(d);
  return moves.map((m) => {
    const card = [...drawn.cards, ...drawn.frames].find((c) => c.id === m.id);
    const frame = drawn.frames.find((f) => f.id === card?.frame);
    const row = frame?.rows?.find((r) => r.name === card?.branch);
    if (!card || !frame || !row) return m;
    const { least, most } = between(drawn, frame, row, sizeOf(card).height);
    return { id: m.id, position: { x: m.position.x, y: Math.max(least, Math.min(m.position.y, most)) } };
  });
}

// What stands on a level of a frame.
const standingIn = (drawn: Drawing, frame: string, branch?: string): Card[] => [...drawn.cards, ...drawn.frames].filter((c) => c.frame === frame && c.branch === branch);

// The heights at which a card of this height stays in a row: under the cards of
// the rows above, over the names of those below. A row without a card is in no
// one's way: it stands under all.
function between(drawn: Drawing, frame: Frame, row: Row, height: number): { least: number; most: number } {
  const others = (frame.rows ?? []).filter((r) => r.name !== row.name && standingIn(drawn, frame.id, r.name).length);
  const above = others.filter((r) => r.top < row.top).flatMap((r) => standingIn(drawn, frame.id, r.name).map((c) => c.position.y + sizeOf(c).height + CAPTION));
  const below = others.filter((r) => r.top > row.top).map((r) => r.top - height);
  return { least: Math.max(INSIDE.y, ...above), most: Math.min(...below) };
}

type Row = { name: string; top: number };

// The branch whose row a height of a side by side is in: a row reaches from its
// name to the next one's; above the first it is the first's.
function rowAt(frame: Frame, y: number): Row | undefined {
  const rows = [...(frame.rows ?? [])].sort((a, b) => a.top - b.top);
  return rows.filter((r) => r.top <= y).at(-1) ?? rows[0];
}

// A place inside a frame as it can stand there: clear of the head, and in a
// branch below its name.
const inside = (at: Point, row?: { top: number }): Point => ({ x: Math.max(INSIDE.x, at.x), y: Math.max(row ? row.top + CAPTION : INSIDE.y, at.y) });

// The place of a new card let go in a frame: where the pointer was, in a branch
// held above the next one's row. None where holding it there would lay it on a
// card: the drawing then finds it room.
function newAt(drawn: Drawing, frame: Frame, row: Row | undefined, at: Point, entry: M): Point | undefined {
  const spot = inside(at, row);
  if (!row) return spot;
  const size = sizeOf({ id: '', kind: '', start: false, position: spot, exits: exitsOf(entry, false) });
  const { most } = between(drawn, frame, row, size.height);
  if (spot.y <= most) return spot;
  const held = { x: spot.x, y: Math.max(row.top + CAPTION, most) };
  const onACard = standingIn(drawn, frame.id, row.name).some((c) => {
    const s = sizeOf(c);
    return held.x < c.position.x + s.width && c.position.x < held.x + size.width && held.y < c.position.y + s.height && c.position.y < held.y + size.height;
  });
  return onACard ? undefined : held;
}

// A frame's top left corner on the canvas; the canvas's own where none is named.
function cornerOf(drawn: Drawing, frame: string | undefined): Point {
  let x = 0;
  let y = 0;
  for (let f = drawn.frames.find((c) => c.id === frame); f; f = drawn.frames.find((c) => c.id === f!.frame)) {
    x += f.position.x;
    y += f.position.y;
  }
  return { x, y };
}

// The innermost frame a point of the canvas lies in.
function frameAt(drawn: Drawing, at: Point): Frame | undefined {
  let found: Frame | undefined;
  let deepest = -1;
  for (const frame of drawn.frames) {
    const { x, y } = cornerOf(drawn, frame.id);
    if (at.x < x || at.y < y || at.x > x + frame.size.width || at.y > y + frame.size.height) continue;
    let depth = 0;
    for (let f: Frame | undefined = frame; f?.frame !== undefined; f = drawn.frames.find((c) => c.id === f!.frame)) depth++;
    if (depth > deepest) [found, deepest] = [frame, depth];
  }
  return found;
}

// One added from the palette. Asked for with a place, by a connection drawn to
// where nothing is, it stands there where the place is in the level of the step
// it comes from.
export function addedAt(d: Definition, item: Item, after: After | null): { definition: Definition; id: string } {
  if (!after?.at) return added(d, item, after);
  const from = pinned(d);
  const { cards, frames } = drawing(from);
  const source = [...cards, ...frames].find((c) => c.id === after.id);
  const frame = frames.find((f) => f.id === source?.frame);
  if (!frame) return added(from, item, after);
  const row = frame.kind === 'parallel' ? rowAt(frame, after.at.y) : undefined;
  const here = row && row.name !== source!.branch ? undefined : newAt({ cards, frames, connections: [] }, frame, row, after.at, entryFor(from, item));
  return added(from, item, { ...after, at: here });
}

export interface Let {
  position: Point;
  // The frame it was let go in: the position is counted in it.
  frame?: string;
  // The connection it was let go on, or the exit a connection was drawn from.
  connection?: string;
}

// What is let go on the drawing stands there. In a frame it goes into the loop,
// or into the branch of a side by side whose row it is let go in: the innermost
// frame under the pointer. Let go on a connection of the same level it goes
// between its two ends, else it is connected to nothing. A start goes into no
// frame.
export function dropped(d: Definition, item: Item, at: Let): { definition: Definition; id: string } | null {
  const from = pinned(d);
  const drawn = drawing(from);
  if (at.frame !== undefined && !drawn.frames.some((f) => f.id === at.frame)) return null;
  // The canvas counts a place on a connection in the connection's frame, not in
  // the one the pointer is in: that is looked for anew.
  const corner = cornerOf(drawn, at.frame);
  const point = { x: corner.x + at.position.x, y: corner.y + at.position.y };
  const frame = at.connection === undefined ? drawn.frames.find((f) => f.id === at.frame) : frameAt(drawn, point);
  if (frame && item.of === 'start') return null;
  const origin = cornerOf(drawn, frame?.id);
  const position = { x: point.x - origin.x, y: point.y - origin.y };
  const entry = entryFor(from, item);
  const id = str(entry.id);
  if (item.of === 'start') return { definition: addStart(from, entry, position), id };
  const row = frame?.branches ? rowAt(frame, position.y) : undefined;
  if (frame?.branches && !row) return null;
  const here = frame ? newAt(drawn, frame, row, position, entry) : position;
  const way = at.connection === undefined ? null : ofConnection(at.connection);
  const source = way && [...drawn.cards, ...drawn.frames].find((c) => c.id === way.from);
  const between = way && source && source.frame === frame?.id && source.branch === row?.name;
  const out = between ? addAfter(from, way.from, entry, { exit: way.exit, at: here }) : addStep(from, entry, { frame: frame?.id, branch: row?.name, at: here });
  return { definition: spaced(out, id), id };
}
