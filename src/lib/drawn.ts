// What a person does on the drawing (R.C46), as changes to the definition: a
// card moved, taken out or connected, and what is let go on the drawing; and the
// drawing as the editor shows it. Pure, so npm test runs it under node.
import { CARD_HEIGHT, CARD_WIDTH, EXIT_LINE, drawing, type Card, type Drawing, type Frame, type Point } from './flow/drawing.ts';
import { own, str, type Definition, type M } from './flow/form.ts';
import { addAfter, addStart, addStep, connect, disconnect, moveAll, removeStep } from './flow/model.ts';
import { entryFor, entryOfID, type Item } from './steps.ts';

// The room between a card and one put beside it, as tidy leaves it.
const GAP_X = 72;
const GAP_Y = 24;

const widthOf = (c: Card | Frame) => ('size' in c ? c.size.width : CARD_WIDTH);
const heightOf = (c: Card | Frame) => ('size' in c ? c.size.height : CARD_HEIGHT + c.exits.filter((e) => !e.head).length * EXIT_LINE);

// Down from a point until nothing that has its place stands in the way.
function room(placed: (Card | Frame)[], of: Card | Frame, from: Point): Point {
  let { y } = from;
  const inTheWay = () =>
    placed.find(
      (p) =>
        from.x < p.position.x + widthOf(p) && p.position.x < from.x + widthOf(of) &&
        y < p.position.y + heightOf(p) + GAP_Y && p.position.y < y + heightOf(of) + GAP_Y,
    );
  for (let p = inTheWay(); p; p = inTheWay()) y = p.position.y + heightOf(p) + GAP_Y;
  return { x: from.x, y };
}

// The drawing as the editor shows it. In one laid by hand, a start or step the
// layout doesn't place stands right of the one that leads to it.
export function drawn(d: Definition): Drawing {
  const out = drawing(d);
  const layout = own(d, 'layout') as M | undefined;
  if (!layout) return out;
  const top = [...out.cards, ...out.frames].filter((c) => c.frame === undefined);
  const placed = top.filter((c) => own(layout, c.id) !== undefined);
  const waiting = new Map(top.filter((c) => own(layout, c.id) === undefined).map((c) => [c.id, c]));
  const queue = [...placed];
  const put = (c: Card | Frame, from: Point) => {
    c.position = room(placed, c, from);
    placed.push(c);
    queue.push(c);
    waiting.delete(c.id);
  };
  for (let i = 0; i < queue.length || waiting.size; i++) {
    // What nothing placed leads to stands where tidy would put it.
    if (i === queue.length) {
      const [first] = waiting.values();
      put(first, first.position);
    }
    const from = queue[i];
    for (const e of from.exits) {
      const next = e.to === undefined ? undefined : waiting.get(e.to);
      if (next) put(next, { x: from.position.x + widthOf(from) + GAP_X, y: from.position.y });
    }
  }
  return out;
}

// A connection's id is its start and exit; an id of the flow has no colon.
export function ofConnection(id: string): { from: string; exit: string } {
  const at = id.indexOf(':');
  return { from: id.slice(0, at), exit: id.slice(at + 1) };
}

// Where connect would take it, and nowhere else.
export function mayConnect(d: Definition, from: string, exit: string, to: string): boolean {
  if (from === to) return false;
  try {
    connect(d, from, exit, to);
    return true;
  } catch {
    return false;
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

// The first move by hand leaves the others where they stand: what has no place
// yet is given the one it is shown at.
export function moved(d: Definition, moves: { id: string; position: Point }[]): Definition {
  const layout = own(d, 'layout') as M | undefined;
  const { cards, frames } = drawn(d);
  const rest = [...cards, ...frames].filter((c) => own(layout, c.id) === undefined && !moves.some((m) => m.id === c.id));
  return moveAll(d, [...rest.map((c) => ({ id: c.id, position: c.position })), ...moves]);
}

export interface Let {
  position: Point;
  frame?: string;
  // The connection it was let go on, or the exit a connection was drawn from.
  connection?: string;
}

// What is let go on the drawing stands there; on a connection, between its two
// ends. In a frame nothing is put yet: null.
export function dropped(d: Definition, item: Item, at: Let): { definition: Definition; id: string } | null {
  const entry = entryFor(d, item);
  const id = str(entry.id);
  const way = at.connection === undefined ? null : ofConnection(at.connection);
  if (item.of === 'start') return at.frame === undefined ? { definition: addStart(d, entry, at.position), id } : null;
  if (way) return { definition: addAfter(d, way.from, entry, { exit: way.exit, at: at.position }), id };
  if (at.frame !== undefined) return null;
  return { definition: addStep(d, entry, { at: at.position }), id };
}
