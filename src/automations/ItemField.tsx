// The number field of a loop a run came to (R.C52): back, “item 15 of 20”, on.
// A screen reader hears one field with a value, its least and most; the buttons
// are for a pointer, the keys are the field's own. The number shown changes with
// the marks, when the answer comes.
import { useLayoutEffect, useRef, useState, type KeyboardEvent, type SyntheticEvent } from 'react';
import { ChevronLeft, ChevronRight } from 'lucide-react';
import { countText } from '../lib/automationRuns';
import { words } from '../lib/automationsWords';
import { typedItem, type Choice } from '../lib/runItems';

export interface ItemFieldProps {
  n: number;
  total: number;
  // The loop's title or id.
  name: string;
  onChoose: (how: Choice) => void;
  // A field of the drawing is brought into sight by the drawing.
  onReach?: (field: HTMLElement) => void;
  // The field was taken away while it had the focus: a read brought marks
  // without this loop's item. within is the drawing or the list that held it.
  onGone: (within: HTMLElement) => void;
}

// A press in the field is not one on the frame or the row around it.
const kept = (event: SyntheticEvent) => event.stopPropagation();
// A press on a button leaves the focus where it is.
const stays = (event: SyntheticEvent) => event.preventDefault();

export function ItemField({ n, total, name, onChoose, onReach, onGone }: ItemFieldProps) {
  const text = words.run.item(countText(n), countText(total));
  const [typed, setTyped] = useState<string | null>(null);
  const field = useRef<HTMLInputElement>(null);
  // As wide as its longest text, whatever stands in it: back and on don't move
  // under the pointer, and a frame's head keeps its rows.
  const wide = words.run.item(countText(total), countText(total)).length + 1;

  // With the focus and nothing typed, the whole is selected: what is typed next
  // takes its place.
  useLayoutEffect(() => {
    if (typed === null && document.activeElement === field.current) field.current?.select();
  }, [text, typed]);

  // Taken away with the focus, the field hands it on: it never falls to the page.
  const gone = useRef(onGone);
  gone.current = onGone;
  useLayoutEffect(() => {
    const input = field.current!;
    const within = input.closest<HTMLElement>('.nc-canvas, .flow-list');
    return () => {
      if (document.activeElement !== input) return;
      // Once the page is as it will be.
      queueMicrotask(() => {
        if (!input.isConnected && within?.isConnected) gone.current(within);
      });
    };
  }, []);

  function take() {
    if (typed === null) return;
    const to = typedItem(typed, total);
    setTyped(null);
    if (to !== null) onChoose({ to });
  }

  // Back or on: what was typed and not taken is let go.
  function step(by: 1 | -1) {
    setTyped(null);
    onChoose({ by });
  }

  function keys(event: KeyboardEvent) {
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    const does: Record<string, () => void> = {
      Enter: take,
      Escape: () => setTyped(null),
      ArrowUp: () => step(1),
      ArrowDown: () => step(-1),
      ...(typed === null ? { Home: () => onChoose({ to: 1 }), End: () => onChoose({ to: total }) } : null),
    };
    if (!Object.hasOwn(does, event.key)) return;
    event.preventDefault();
    event.stopPropagation();
    does[event.key]();
  }

  const button = (by: 1 | -1, off: boolean) => (
    <button type="button" className="item-field__step" aria-hidden tabIndex={-1} disabled={off} onClick={() => step(by)}>
      {by < 0 ? <ChevronLeft aria-hidden size={14} /> : <ChevronRight aria-hidden size={14} />}
    </button>
  );

  // Beside the number are back and on. A press on one, also one that is off at
  // an end, leaves the focus where it is and lets go what was typed.
  const beside = (event: SyntheticEvent) => event.target !== field.current;

  return (
    // nopan: a drag in the field selects, and doesn't move the drawing.
    <span
      className="item-field nopan"
      onMouseDown={(event) => {
        if (beside(event)) stays(event);
      }}
      onClick={(event) => {
        event.stopPropagation();
        // A press on a button that is off reaches no button.
        if (beside(event)) setTyped(null);
      }}
      onDoubleClick={kept}
    >
      {button(-1, n <= 1)}
      <input
        ref={field}
        className="item-field__number"
        type="text"
        role="spinbutton"
        inputMode="numeric"
        autoComplete="off"
        aria-label={name}
        aria-valuenow={n}
        aria-valuemin={1}
        aria-valuemax={total}
        aria-valuetext={text}
        value={typed ?? text}
        style={{ width: `${wide}ch` }}
        onChange={(event) => setTyped(event.target.value)}
        onKeyDown={keys}
        onFocus={(event) => {
          event.target.select();
          onReach?.(event.target);
        }}
        // The press that gave the focus keeps the whole selected.
        onMouseUp={stays}
        onBlur={take}
      />
      {button(1, n >= total)}
    </span>
  );
}
