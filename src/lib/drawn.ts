// What a person does on the drawing (R.C46), as changes to the definition: a
// card moved, taken out or connected, what is let go on the drawing, and where
// each card stays once a place is written by hand. Pure, so npm test runs it
// under node.
import { CAPTION, INSIDE, drawing, type Frame, type Point } from './flow/drawing.ts';
import { own, str, type Definition, type M } from './flow/form.ts';
import { Refused, addAfter, addStart, addStep, connect, disconnect, moveAll, removeStep } from './flow/model.ts';
import { added, entryFor, entryOfID, type After, type Item } from './steps.ts';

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

// Cards moved by hand, as one change; the others stay where they are shown.
export function moved(d: Definition, moves: { id: string; position: Point }[]): Definition {
  return moveAll(d, [...unplaced(d, moves.map((m) => m.id)), ...moves]);
}

// The branch whose row a height of a side by side is in: a row reaches from its
// name to the next one's; above the first it is the first's.
function rowAt(frame: Frame, y: number): { name: string; top: number } | undefined {
  const rows = [...(frame.rows ?? [])].sort((a, b) => a.top - b.top);
  return rows.filter((r) => r.top <= y).at(-1) ?? rows[0];
}

// A place inside a frame as it can stand there: clear of the head, and in a
// branch below its name.
const inside = (at: Point, row?: { top: number }): Point => ({ x: Math.max(INSIDE.x, at.x), y: Math.max(row ? row.top + CAPTION : INSIDE.y, at.y) });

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
  return added(from, item, { ...after, at: row && row.name !== source!.branch ? undefined : inside(after.at, row) });
}

export interface Let {
  position: Point;
  // The frame it was let go in: the position is counted in it.
  frame?: string;
  // The connection it was let go on, or the exit a connection was drawn from.
  connection?: string;
}

// What is let go on the drawing stands there; on a connection, between its two
// ends. In a frame it goes into the loop, or into the branch of a side by side
// whose row it is let go in, connected to nothing; a start goes into no frame.
export function dropped(d: Definition, item: Item, at: Let): { definition: Definition; id: string } | null {
  if (at.frame !== undefined && item.of === 'start') return null;
  const from = pinned(d);
  const entry = entryFor(from, item);
  const id = str(entry.id);
  if (item.of === 'start') return { definition: addStart(from, entry, at.position), id };
  const way = at.connection === undefined ? null : ofConnection(at.connection);
  if (at.frame === undefined) {
    if (way) return { definition: addAfter(from, way.from, entry, { exit: way.exit, at: at.position }), id };
    return { definition: addStep(from, entry, { at: at.position }), id };
  }
  const frame = drawing(from).frames.find((f) => f.id === at.frame);
  if (!frame) return null;
  const row = frame.branches ? rowAt(frame, at.position.y) : undefined;
  if (way) return { definition: addAfter(from, way.from, entry, { exit: way.exit, at: inside(at.position) }), id };
  if (frame.branches && !row) return null;
  return { definition: addStep(from, entry, { frame: at.frame, branch: row?.name, at: inside(at.position, row) }), id };
}
