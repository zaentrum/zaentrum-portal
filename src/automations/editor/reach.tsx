// What the drawing shows (R.C46): the whole flow as it opens, and after that
// the card a form opens for, brought into sight by as little as it takes. The
// canvas's own handle fits to the text's size and centres what is out of view,
// so the viewport is moved here, by the flow library the canvas is drawn with.
import { useEffect, useImperativeHandle, useRef, type Ref, type RefObject } from 'react';
import { useReactFlow } from '@xyflow/react';
import type { CanvasHandle } from '@nalet/design-system/canvas';

export interface Sight {
  // Brings the card into sight, as far as needed and no farther.
  show(id: string): void;
  // Gives the card the focus: brought into sight first, or with move off
  // without anything moving.
  focus(id: string, move?: boolean): void;
  // Brings something on a card into sight, such as a field that has the focus.
  bring(element: HTMLElement): void;
}

// Of the canvas's own room at its edges for "all in view".
const PADDING = { top: '24px', right: '24px', bottom: '64px', left: '24px' } as const;
// What a card brought into sight keeps to the edge.
const MARGIN = 8;
// Below this zoom the cards' words are too small to read.
const READABLE = 0.6;
// How many frames a card is waited for.
const PATIENCE = 120;
// What lies over the drawing: its zoom and tidy, the overview, the palette's
// button.
const OVER = ['.nc-canvas__bar', '.react-flow__minimap', '.flow__fold'];

const overlaps = (a: DOMRect, left: number, right: number) => a.width > 0 && a.left < right && a.right > left;

// What takes what is typed.
const TYPED_IN = 'input, textarea, select, [contenteditable]';

// Calls off once the person is somewhere else: the focus is put anywhere, or a
// key is pressed where it types. Listens from the next event on; returns how
// to stop.
function unlessElsewhere(off: () => void): () => void {
  const moved = () => off();
  const typed = (event: KeyboardEvent) => {
    if ((event.target as Element).closest?.(TYPED_IN)) off();
  };
  window.addEventListener('focusin', moved, true);
  window.addEventListener('keydown', typed, true);
  return () => {
    window.removeEventListener('focusin', moved, true);
    window.removeEventListener('keydown', typed, true);
  };
}

// Stands among the canvas's tools, where the flow library's own hooks reach.
export default function Reach({ sight, handle, ids, middle }: { sight: Ref<Sight>; handle: RefObject<CanvasHandle | null>; ids: string[]; middle?: string | null }) {
  const flow = useReactFlow();
  const here = useRef<HTMLSpanElement>(null);
  const canvas = () => here.current?.closest<HTMLElement>('.nc-canvas') ?? null;
  // A flow with nothing in it has nothing to bring into view.
  const fitted = useRef(ids.length === 0);
  const down = useRef(false);
  const frame = useRef({ fit: 0, show: 0, focus: 0 });
  // Stops listening for the person, while a focus waits.
  const heard = useRef(() => {});
  const all = useRef(ids);
  all.current = ids;

  const card = (id: string) => canvas()?.querySelector<HTMLElement>(`[data-nc-card="${CSS.escape(id)}"]`) ?? null;

  // The whole flow in view, once every card has its size and the drawing its
  // own; never above 100 %, and not once the person has moved or zoomed.
  useEffect(() => {
    const element = canvas();
    if (!element) return;
    const touched = () => {
      fitted.current = true;
    };
    // The person takes hold of the drawing: a move still waiting is dropped.
    const taken = () => {
      cancelAnimationFrame(frame.current.show);
      touched();
    };
    const press = () => {
      down.current = true;
      taken();
    };
    const release = () => {
      down.current = false;
    };
    element.addEventListener('pointerdown', press, true);
    element.addEventListener('wheel', taken, { capture: true, passive: true });
    element.addEventListener('keydown', touched, true);
    window.addEventListener('pointerup', release, true);
    window.addEventListener('pointercancel', release, true);
    let measured = 0;
    const fit = () => {
      if (fitted.current) return;
      const ready = element.clientHeight > 0 && all.current.every((id) => handle.current?.sizeOf(id));
      // One frame more: the canvas's own first look at the flow is taken then.
      measured = ready ? measured + 1 : 0;
      if (measured > 2) {
        fitted.current = true;
        void flow.fitView({ padding: PADDING, maxZoom: 1, duration: 0 }).then(() => {
          // Too small to read: the one card in the middle instead.
          const one = flow.getZoom() < READABLE && flow.getNodes().find((n) => (n.domAttributes as Record<string, unknown> | undefined)?.['data-nc-card'] === middle);
          if (one) void flow.fitView({ nodes: [{ id: one.id }], minZoom: 1, maxZoom: 1, duration: 0 });
        });
      } else frame.current.fit = requestAnimationFrame(fit);
    };
    fit();
    return () => {
      cancelAnimationFrame(frame.current.fit);
      cancelAnimationFrame(frame.current.show);
      dropFocus();
      element.removeEventListener('pointerdown', press, true);
      element.removeEventListener('wheel', taken, true);
      element.removeEventListener('keydown', touched, true);
      window.removeEventListener('pointerup', release, true);
      window.removeEventListener('pointercancel', release, true);
    };
  }, []);

  // Moves the drawing by what the card lacks of the room that is free: not
  // under the form, not under the palette, not under what lies over the
  // drawing.
  function move(element: HTMLElement, node: HTMLElement) {
    const page = element.closest<HTMLElement>('.flow') ?? element;
    const around = element.getBoundingClientRect();
    const box = node.getBoundingClientRect();
    let { left, right, top, bottom } = around;
    const form = page.querySelector('.flow__form')?.getBoundingClientRect();
    if (form && overlaps(form, left, right)) right = Math.min(right, form.left);
    const steps = page.querySelector('.flow__steps--open')?.getBoundingClientRect();
    if (steps && overlaps(steps, left, right)) left = Math.max(left, steps.right);
    const along = (from: number, to: number, low: number, high: number) =>
      // As little as puts it inside; one that is larger stands at the start.
      from < low + MARGIN ? low + MARGIN - from : to > high - MARGIN ? Math.max(high - MARGIN - to, low + MARGIN - from) : 0;
    const x = along(box.left, box.right, left, right);
    for (const over of OVER.flatMap((s) => Array.from(page.querySelectorAll(s))).map((o) => o.getBoundingClientRect())) {
      if (!overlaps(over, box.left + x, box.right + x)) continue;
      if (over.top > (around.top + around.bottom) / 2) bottom = Math.min(bottom, over.top);
      else top = Math.max(top, over.bottom);
    }
    const y = along(box.top, box.bottom, top, bottom);
    if (!x && !y) return;
    const at = flow.getViewport();
    void flow.setViewport({ x: at.x + x, y: at.y + y, zoom: at.zoom }, { duration: 0 });
  }

  // Once the card is drawn and measured, the flow has been brought into view and
  // no drag is under way. A move and a focus wait each on their own: neither
  // takes the other's place.
  function when(of: 'show' | 'focus', id: string, then: (element: HTMLElement, node: HTMLElement) => void) {
    cancelAnimationFrame(frame.current[of]);
    let left = PATIENCE;
    let settled = 0;
    const look = () => {
      const element = canvas();
      const node = card(id);
      // Two frames with the card there: the form and the palette stand by then.
      settled = element && node && handle.current?.sizeOf(id) && fitted.current && !down.current ? settled + 1 : 0;
      if (settled > 2) return then(element!, node!);
      if (down.current || left-- > 0) frame.current[of] = requestAnimationFrame(look);
    };
    frame.current[of] = requestAnimationFrame(look);
  }

  // The focus that still waits for its card is not given.
  function dropFocus() {
    cancelAnimationFrame(frame.current.focus);
    heard.current();
  }

  useImperativeHandle(sight, () => ({
    show: (id) => when('show', id, move),
    // Once the canvas has put back what the browser scrolled for the focus.
    bring: (node) => {
      cancelAnimationFrame(frame.current.show);
      frame.current.show = requestAnimationFrame(() => {
        const element = canvas();
        if (element && node.isConnected && !down.current) move(element, node);
      });
    },
    focus: (id, moving = true) => {
      dropFocus();
      if (moving) {
        // Frames pass until the card can have it, and the person doesn't wait
        // for them: what they took or type in by then stays theirs.
        heard.current = unlessElsewhere(dropFocus);
        return when('focus', id, (element, node) => {
          heard.current();
          move(element, node);
          node.focus({ preventScroll: true });
        });
      }
      // Nothing still waiting moves it either.
      cancelAnimationFrame(frame.current.show);
      const node = card(id);
      if (!node) return;
      const at = flow.getViewport();
      node.focus({ preventScroll: true });
      // The canvas brings a card with the focus into view: not here.
      void flow.setViewport(at, { duration: 0 });
    },
  }));

  return <span ref={here} hidden />;
}
