import { useCallback, useLayoutEffect, useRef } from 'react';
import type { RefObject } from 'react';

// What scrolls around an element: the nearest that does, else the page.
function scrollerOf(el: Element): Element {
  for (let at = el.parentElement; at; at = at.parentElement) {
    if (at.scrollHeight > at.clientHeight && /auto|scroll/.test(getComputedStyle(at).overflowY)) return at;
  }
  return document.scrollingElement ?? document.documentElement;
}

// The row the reader is at: the one under the pointer or with the focus; at
// "show more" the last; else, once the table's head is out of view, the first
// one in view.
function rowAtHand(box: Element): Element | undefined {
  const rows = Array.from(box.querySelectorAll('tbody tr[data-key]'));
  const held = rows.find((r) => r.matches(':hover')) ?? rows.find((r) => r.contains(document.activeElement));
  if (held) return held;
  const more = box.querySelector('.automations__shown');
  if (more && (more.matches(':hover') || more.contains(document.activeElement))) return rows.at(-1);
  const scroller = scrollerOf(box);
  const top = scroller === document.scrollingElement ? 0 : scroller.getBoundingClientRect().top;
  if (box.getBoundingClientRect().top >= top) return undefined;
  return rows.find((r) => r.getBoundingClientRect().bottom > top);
}

// useKeptPlace keeps the place while rows come to stand above: it is asked
// before new rows are set, and after they are drawn scrolls by what the row at
// hand has moved.
export function useKeptPlace(box: RefObject<HTMLElement | null>) {
  const kept = useRef<{ row: Element; top: number } | null>(null);
  useLayoutEffect(() => {
    const was = kept.current;
    kept.current = null;
    if (!was?.row.isConnected) return;
    const moved = was.row.getBoundingClientRect().top - was.top;
    if (moved) scrollerOf(was.row).scrollTop += moved;
  });
  return useCallback(() => {
    const row = box.current ? rowAtHand(box.current) : undefined;
    kept.current = row ? { row, top: row.getBoundingClientRect().top } : null;
  }, [box]);
}
