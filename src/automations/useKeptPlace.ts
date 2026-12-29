import { Component } from 'react';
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
// one in view. What an opened row holds counts as that row.
function rowAtHand(box: Element): Element | undefined {
  // The table's own rows and their details, not the rows of a table in them.
  const parts = Array.from(box.querySelectorAll('tbody tr[data-key], tbody tr[data-nc-details]')).filter((r) => !r.parentElement?.closest('tr[data-nc-details]'));
  const rowOf = (part: Element | undefined) => (part?.hasAttribute('data-nc-details') ? (part.previousElementSibling ?? part) : part);
  const held = parts.find((r) => r.matches(':hover')) ?? parts.find((r) => r.contains(document.activeElement));
  if (held) return rowOf(held);
  const more = box.querySelector('.automations__shown');
  if (more && (more.matches(':hover') || more.contains(document.activeElement))) return rowOf(parts.at(-1));
  const scroller = scrollerOf(box);
  const top = scroller === document.scrollingElement ? 0 : scroller.getBoundingClientRect().top;
  if (box.getBoundingClientRect().top >= top) return undefined;
  return rowOf(parts.find((r) => r.getBoundingClientRect().bottom > top));
}

interface Place {
  row: Element;
  top: number;
}

// KeptPlace keeps the reader's place in a table while what stands above the row
// at hand grows or goes: rows, a problem, a text that was read. It is drawn
// where each such change draws anew, looks before the change is made, and
// afterwards scrolls by what the row at hand has moved.
export class KeptPlace extends Component<{ box: RefObject<HTMLElement | null> }> {
  getSnapshotBeforeUpdate(): Place | null {
    const row = this.props.box.current ? rowAtHand(this.props.box.current) : undefined;
    return row ? { row, top: row.getBoundingClientRect().top } : null;
  }

  componentDidUpdate(_props: unknown, _state: unknown, was: Place | null) {
    if (!was?.row.isConnected) return;
    const moved = was.row.getBoundingClientRect().top - was.top;
    if (moved) scrollerOf(was.row).scrollTop += moved;
  }

  render() {
    return null;
  }
}
