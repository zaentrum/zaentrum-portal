// What was typed for the tests of an automation, held while the page is open:
// the start, the input, and the answers by step. It outlives the editor and a
// test's page, which lead to each other; a reload forgets it.
import { useCallback, useSyncExternalStore } from 'react';
import type { HeldAnswer } from '../lib/automationTest';

export interface HeldTest {
  // The chosen start, '' for the first there is.
  start: string;
  from: 'typed' | 'past';
  // The chosen past run, '' for the newest.
  past: string;
  // The fields of the typed input, by their slot.
  input: Record<string, string>;
  answers: Record<string, HeldAnswer>;
}

const NOTHING: HeldTest = { start: '', from: 'typed', past: '', input: {}, answers: {} };

const held = new Map<string, HeldTest>();
const listeners = new Set<() => void>();
// The typed input each test was begun with, whole, by the test's id.
export const sentInputs = new Map<string, string>();

// Of one person and one automation.
export const heldKey = (who: string, name: string): string => JSON.stringify([who, name]);

export const heldOf = (key: string): HeldTest => held.get(key) ?? NOTHING;

export function keep(key: string, change: (now: HeldTest) => Partial<HeldTest>): void {
  const now = heldOf(key);
  held.set(key, { ...now, ...change(now) });
  for (const listener of listeners) listener();
}

const subscribe = (listener: () => void) => {
  listeners.add(listener);
  return () => void listeners.delete(listener);
};

export const useHeld = (key: string): HeldTest =>
  useSyncExternalStore(
    subscribe,
    useCallback(() => heldOf(key), [key]),
  );
