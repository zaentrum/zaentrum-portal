// What was asked of the runner's switch and what came of it (R.C38), as one
// state and one function from what happened to the next. Pure, so npm test
// holds its rules under node; the clock, the reading and the visibility are
// the hook's (useSwitch).
import { refusalOf, saidOf, type List, type Said } from './automations.ts';
import { unanswered } from './automationRuns.ts';
import { words } from './automationsWords.ts';
import { problemOf } from './mail.ts';

export const SWITCH_LIMIT_MS = 120_000;

// The order of presses and reads: a list asked for before a press says
// nothing about it.
let order = 0;
export const nextOrder = () => ++order;

export interface Asked {
  to: boolean;
  since: number;
  order: number;
}
export interface Switching {
  // What was pressed, until a list read since agrees or the limit let it go.
  asked: Asked | null;
  // What stood before the press, for a refusal.
  was: Asked | null;
  // The press has no answer yet.
  sending: boolean;
  // The limit passed: its banner stands until a list agrees after all, the next
  // press, or the page is left. What was pressed is let go with the next list.
  late: boolean;
  refused: Said | null;
  // The list as it was last read.
  list: List | null;
}

export const NOT_SWITCHED: Switching = { asked: null, was: null, sending: false, late: false, refused: null, list: null };

export type Happened =
  | { type: 'pressed'; to: boolean; at: number; order: number }
  | { type: 'answered' }
  | { type: 'unanswered' }
  | { type: 'refused'; said: Said }
  | { type: 'read'; list: List; order: number }
  | { type: 'limit' }
  | { type: 'left' };

export function switched(state: Switching, happened: Happened): Switching {
  switch (happened.type) {
    case 'pressed': {
      // While the one before is still being sent, a press does nothing.
      if (state.sending) return state;
      const { to, at, order } = happened;
      return { ...state, asked: { to, since: at, order }, was: state.late ? null : state.asked, sending: true, late: false, refused: null };
    }
    case 'answered':
    // Without an answer it may have been written: the reads will say.
    case 'unanswered':
      return { ...state, sending: false, was: null };
    case 'refused':
      return { ...state, asked: state.was, was: null, sending: false, late: false, refused: happened.said };
    case 'read': {
      const { list } = happened;
      const { asked } = state;
      const agrees = !!asked && list.enabled === asked.to;
      const done = !!asked && !state.sending && happened.order > asked.order && (state.late || agrees);
      if (!done && list === state.list) return state;
      // One that agrees after the limit only came late: its banner goes.
      return { ...state, list, asked: done ? null : asked, late: state.late && !(done && agrees) };
    }
    case 'limit':
      return state.asked && !state.late ? { ...state, late: true } : state;
    case 'left':
      if (!state.late && !state.refused) return state;
      return { ...state, asked: state.late ? null : state.asked, late: false, refused: null };
  }
}

// What a press that failed came to.
export function failed(e: unknown): Happened {
  if (unanswered(e)) return { type: 'unanswered' };
  const refusal = refusalOf(e);
  const said = refusal ? saidOf(words.switch, refusal) : { message: `${words.switch}: ${words.runFailed}`, detail: problemOf(e).detail ?? problemOf(e).message };
  return { type: 'refused', said };
}
