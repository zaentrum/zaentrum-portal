// What a person does on the drawing (R.C46), as changes to the definition: a
// card moved, taken out or connected, and what is let go on the drawing. Pure,
// so npm test runs it under node.
import { CARD_HEIGHT, CARD_WIDTH, drawing, type Point } from './flow/drawing.ts';
import { own, str, type Definition } from './flow/form.ts';
import { addAfter, addStart, addStep, connect, disconnect, move, removeStep } from './flow/model.ts';
import { entryFor, entryOfID, type Item } from './steps.ts';

// The room between a card and one put beside it, as tidy leaves it.
const GAP_X = 72;
const GAP_Y = 24;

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

export const moved = (d: Definition, moves: { id: string; position: Point }[]): Definition =>
  moves.reduce((out, m) => move(out, m.id, m.position), d);

// Beside a card of a drawing that was laid by hand, under what stands there
// already; where nothing was laid, tidy's own places serve.
export function beside(d: Definition, id: string): Point | undefined {
  if (!own(d, 'layout')) return undefined;
  const { cards, frames } = drawing(d);
  const all = [...cards, ...frames];
  const from = all.find((c) => c.id === id);
  if (!from) return undefined;
  const x = from.position.x + CARD_WIDTH + GAP_X;
  let y = from.position.y;
  const taken = () => all.some((c) => c.frame === from.frame && Math.abs(c.position.x - x) < CARD_WIDTH && Math.abs(c.position.y - y) < CARD_HEIGHT + GAP_Y);
  while (taken()) y += CARD_HEIGHT + GAP_Y;
  return { x, y };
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
