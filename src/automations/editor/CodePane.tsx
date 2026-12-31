// The view code (R.C46): the field with its numbered lines, under it the list of
// the fault or of the problems, each with its line, where a press goes; and what
// a screen reader is told once, when a fault or a problem appears.
import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { Status } from '@nalet/design-system';
import { shown } from '../../lib/automations';
import { words } from '../../lib/automationsWords';
import { Data } from '../parts';
import type { CodeView, Note } from './code';
import '../code.css';

// A fault or a problem of the code, at its line.
export interface Found {
  // key: the same for as long as it is the same one, wherever its line goes.
  key: string;
  line: number;
  // of: the step's title or id, "" for the flow's own.
  of: string;
  // field: the field, where it is not written on the line.
  field: string;
  word: string;
  tone: Note['tone'];
}

export const noteOf = (f: Found): Note => ({ line: f.line, tone: f.tone, field: shown(f.field), word: shown(f.word) });

export interface CodePaneProps {
  code: CodeView;
  // What stands behind the lines; null while the text has moved on from what was
  // read, where each stays at its place in the text.
  notes: Note[] | null;
  found: Found[];
  // A fault is the only one, and named so.
  fault: boolean;
  onGo: (line: number) => void;
  // The person works here: the focus or a press came.
  onWork: () => void;
}

export function CodePane({ code, notes, found, fault, onGo, onWork }: CodePaneProps) {
  const host = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    code.attach(host.current!);
    return () => code.detach();
  }, [code]);
  useLayoutEffect(() => {
    if (notes) code.notes(notes);
  }, [code, notes]);
  return (
    <div className="flow__code" onFocus={onWork} onPointerDown={onWork}>
      <div className="flow__text" ref={host} />
      {found.length > 0 && <FoundList found={found} fault={fault} onGo={onGo} />}
    </div>
  );
}

// The fault or the problems, each with its line. Where the code can't be shown
// there is nothing to press.
export function FoundList({ found, fault, onGo }: { found: Found[]; fault: boolean; onGo?: (line: number) => void }) {
  const heading = useId();
  return (
    <section className="flow-found" aria-labelledby={heading}>
      <h2 id={heading}>{fault ? words.edit.fault : words.edit.problems}</h2>
      <ul>
        {found.map((f, i) => {
          const row = (
            <>
              <span>{words.reasonLine(f.line)}</span>
              {f.of && <Data text={f.of} />}
              {f.field && <span className="automations__label">{f.field}</span>}
              <Status state={f.tone === 'hint' ? 'warning' : 'error'} appearance="text">
                {f.word}
              </Status>
            </>
          );
          return (
            <li key={i}>
              {onGo ? (
                <button type="button" onClick={() => onGo(f.line)}>
                  {row}
                </button>
              ) : (
                <div>{row}</div>
              )}
            </li>
          );
        })}
      </ul>
    </section>
  );
}

// Each fault and problem once, when it appears: what stays is not said again,
// and one that goes and comes back is. quiet: the code isn't shown, and what
// appears meanwhile is not said when it is.
export function Told({ found, quiet }: { found: Found[]; quiet: boolean }) {
  const there = useRef(new Set<string>());
  const [news, setNews] = useState<Found[]>([]);
  useEffect(() => {
    const before = there.current;
    there.current = new Set(found.map((f) => f.key));
    const fresh = quiet ? [] : found.filter((f) => !before.has(f.key));
    setNews((was) => (fresh.length ? fresh : was.filter((f) => !quiet && there.current.has(f.key))));
  }, [found, quiet]);
  return (
    <div role="status" className="automations__hidden">
      {news.map((f) => (
        <span key={f.key}>{[words.reasonLine(f.line), f.of, f.field, f.word].filter(Boolean).map(shown).join(' ')} </span>
      ))}
    </div>
  );
}
