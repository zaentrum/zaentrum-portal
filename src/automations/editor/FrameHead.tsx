// The head of a frame a run is drawn on (R.C52, figure 12). A frame doesn't get
// wider, as its places are those of the version: where the head has no room, its
// list goes first, then its kind's word, then the title is cut and stands whole
// under the pointer, and the number field takes a row of its own below.
import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { CanvasText } from '@nalet/design-system/canvas';

// The head's own gap, between what stands in it and between its title's parts.
const GAP = 8;
// Between the icon and the kind's word.
const ICON_GAP = 6;

export interface FrameHeadProps {
  icon: ReactNode;
  kind: string;
  title: ReactNode;
  detail?: ReactNode;
}

interface Fit {
  // 0 all, 1 without the list, 2 without the kind's word too.
  level: 0 | 1 | 2;
  // The number field in a row of its own.
  below: boolean;
}

// How wide the head's title and, at most, its field are, against what it has.
function measure(own: HTMLElement, head: HTMLElement): Fit {
  const width = (selector: string, within: Element = own) => {
    const el = within.querySelector<HTMLElement>(selector);
    return el ? Math.max(el.scrollWidth, el.offsetWidth) : 0;
  };
  const sides = getComputedStyle(head);
  let room = head.clientWidth - parseFloat(sides.paddingLeft) - parseFloat(sides.paddingRight);
  head.querySelectorAll<HTMLElement>(':scope > .nc-canvas__mark, :scope > .nc-canvas__notes').forEach((mark) => {
    room -= mark.offsetWidth + GAP;
  });
  const field = width('.item-field', head);
  const icon = width('.nc-canvas-text__icon');
  const kind = ICON_GAP + width('.nc-canvas-text__name');
  const title = GAP + width('.nc-canvas-text__title');
  const detail = width('.nc-canvas-text__detail');
  const levels = [icon + kind + title + (detail ? GAP + detail : 0), icon + kind + title, icon + title];
  const fits = (space: number) => levels.findIndex((w) => w <= space) as -1 | 0 | 1 | 2;
  const beside = fits(room - (field ? field + GAP : 0));
  if (beside !== -1) return { level: beside, below: false };
  const alone = fits(room);
  return { level: alone === -1 ? 2 : alone, below: field > 0 };
}

export function FrameHead({ icon, kind, title, detail }: FrameHeadProps) {
  const ref = useRef<HTMLSpanElement>(null);
  const [fit, setFit] = useState<Fit>({ level: 0, below: false });

  useLayoutEffect(() => {
    const own = ref.current;
    const head = own?.closest<HTMLElement>('.nc-canvas__framehead');
    if (!own || !head) return;
    const again = () => {
      const next = measure(own, head);
      setFit((now) => (now.level === next.level && now.below === next.below ? now : next));
    };
    again();
    // The marks and the field come and go, and the typefaces arrive.
    const seen = new ResizeObserver(again);
    [head, ...Array.from(head.children), ...Array.from(head.querySelectorAll('.item-field, .nc-canvas-text > *'))].forEach((el) => seen.observe(el));
    return () => seen.disconnect();
  });

  return (
    <span ref={ref} className="frame-head" data-level={fit.level} data-field={fit.below ? 'below' : undefined}>
      <CanvasText inline icon={icon} kind={kind} title={title} detail={detail} />
    </span>
  );
}
