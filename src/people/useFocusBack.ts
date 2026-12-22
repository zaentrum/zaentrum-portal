import { useEffect, useRef, type RefObject } from 'react';

// A button that was busy could not hold the focus: it gets it back, unless the
// focus has gone somewhere else meanwhile.
export function useFocusBack(busy: boolean, to: RefObject<HTMLButtonElement | null>) {
  const was = useRef(busy);
  useEffect(() => {
    if (was.current && !busy && (document.activeElement === document.body || document.activeElement === to.current)) to.current?.focus();
    was.current = busy;
  }, [busy, to]);
}
