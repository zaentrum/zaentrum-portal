// Undo and redo over every change, whichever view made it. What is kept is the
// code: a change of the drawing or the list as the writer writes it, what is
// typed as it was typed, with a fault or without.

/** The changes that can be taken back; the oldest goes first. */
export const HISTORY_LIMIT = 200;

export interface History {
  readonly past: readonly string[];
  readonly now: string;
  readonly future: readonly string[];
}

export const begin = (code: string): History => ({ past: [], now: code, future: [] });

/** A change to code. The same code again is none. */
export function record(h: History, code: string): History {
  if (code === h.now) return h;
  return { past: [...h.past, h.now].slice(-HISTORY_LIMIT), now: code, future: [] };
}

export function undo(h: History): History {
  if (!h.past.length) return h;
  return { past: h.past.slice(0, -1), now: h.past[h.past.length - 1], future: [h.now, ...h.future] };
}

export function redo(h: History): History {
  if (!h.future.length) return h;
  return { past: [...h.past, h.now], now: h.future[0], future: h.future.slice(1) };
}
