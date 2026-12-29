// Where the focus goes once what had it is gone, or a value was picked: to the
// first field of the line that stands there now, else to the button that adds
// one, else to the line before (R.C46).
import { createContext, useContext, useEffect, useId, useRef, type ReactNode } from 'react';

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
  const goal = useRef<{ list: string; at: number } | null>(null);
  // Once the page is drawn anew with the change in it.
  useEffect(() => {
    if (!goal.current || !box.current) return;
    const { list, at } = goal.current;
    goal.current = null;
    const form = box.current;
    const of = form.querySelector(`[data-lines="${CSS.escape(list)}"]`) ?? form;
    const lines = of.querySelectorAll<HTMLElement>(':scope > [data-line]');
    const first = (line: Element | undefined) => line?.querySelector<HTMLElement>(FIELD) ?? line?.querySelector<HTMLElement>(ANY);
    (first(lines[at]) ?? of.querySelector<HTMLElement>(':scope > [data-add]') ?? first(lines[at - 1]) ?? first(of) ?? first(form))?.focus();
  });
  return (
    <Landing.Provider
      value={(list, at) => {
        goal.current = { list, at };
      }}
    >
      <div className="flow-form" ref={box}>
        {children}
      </div>
    </Landing.Provider>
  );
}
