import { useLayoutEffect, type RefObject } from 'react';

// H.C15: in a window too short for both, the state keeps its large size and
// leaves out its picture. Too short is measured, not a fixed height: the state
// as it appears, with its picture and details closed, against the space from
// where it starts to the shell's bottom padding. CSS has no such query, as a
// container query compares with a number. box is the element around the empty
// state; it gets data-short while the picture is left out.
export function useLeaveOutPicture(box: RefObject<HTMLElement>): void {
  useLayoutEffect(() => {
    const around = box.current;
    const state = around?.firstElementChild;
    if (!around || !state) return;
    const main = around.closest('.sh__main');
    const measure = () => {
      around.removeAttribute('data-short');
      const top = around.getBoundingClientRect().top + window.scrollY;
      const under = main ? parseFloat(getComputedStyle(main).paddingBottom) : 0;
      // What someone opened under details doesn't count: the picture stays
      // as it was.
      const opened = state.querySelector<HTMLElement>('.nc-illu__details:not([hidden])');
      const added = opened ? opened.getBoundingClientRect().height + parseFloat(getComputedStyle(opened).marginTop) : 0;
      const height = state.getBoundingClientRect().height - added;
      // Half a pixel of rounding is not too short.
      around.toggleAttribute('data-short', height > document.documentElement.clientHeight - top - under + 0.5);
    };
    measure();
    // What changes the answer: the window, the bar above, and the state's own
    // words and buttons, as with a larger text size. The picture's own going
    // changes none of those, so this never answers itself.
    const sizes = new ResizeObserver(measure);
    state.querySelectorAll('.nc-illu__title, .nc-illu__description, .nc-illu__actions').forEach((part) => sizes.observe(part));
    const bar = around.closest('.sh')?.querySelector('.sh__top');
    if (bar) sizes.observe(bar);
    window.addEventListener('resize', measure);
    return () => {
      sizes.disconnect();
      window.removeEventListener('resize', measure);
    };
  }, [box]);
}
