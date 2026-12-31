// Where the focus goes once what had it is gone, or a value was picked: to the
// first field of the line that stands there now, else to the button that adds
// one, else to the line before (R.C46).
import { createContext, useContext, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react';

const FIELD = 'input, textarea, select';
const ANY = `${FIELD}, button:not([data-add]), [tabindex="0"]`;

type Land = (list: string, at: number) => void;
const Landing = createContext<Land>(() => {});

// A list of lines of a form: what its container and its lines are marked with,
// and where the focus goes once one is taken out or a value was picked.
export function useLines(): { key: string; land: (at?: number) => void } {
  const key = useId();
  const land = useContext(Landing);
  return { key, land: (at = 0) => land(key, at) };
}

export function FormBody({ children }: { children: ReactNode }) {
  const box = useRef<HTMLDivElement>(null);
  // State, set with the change it follows: it is applied once, when the page is
  // drawn anew with both, also where the change says what stood there already.
  // Nothing the person does comes between, and nothing of it waits for later.
  const [goal, setGoal] = useState<{ list: string; at: number } | null>(null);
  useLayoutEffect(() => {
    if (!goal || !box.current) return;
    const { list, at } = goal;
    setGoal(null);
    const form = box.current;
    const found = form.querySelector(`[data-lines="${CSS.escape(list)}"]`);
    const of = found ?? form;
    const lines = of.querySelectorAll<HTMLElement>(':scope > [data-line]');
    const first = (line: Element | null | undefined) => line?.querySelector<HTMLElement>(FIELD) ?? line?.querySelector<HTMLElement>(ANY);
    const home = form.querySelector('[data-home]');
    (first(lines[at]) ?? of.querySelector<HTMLElement>(':scope > [data-add]') ?? first(lines[at - 1]) ?? first(found) ?? first(home) ?? first(form))?.focus();
  }, [goal]);
  return (
    <Landing.Provider value={(list, at) => setGoal({ list, at })}>
      <div className="flow-form" ref={box}>
        {children}
      </div>
    </Landing.Provider>
  );
}
