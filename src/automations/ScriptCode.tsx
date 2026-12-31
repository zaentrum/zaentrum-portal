// A script step's code, in the field of the view code (R.C46) with its numbered
// lines: the problem stands at its line. It is told what stands in it and says
// what was typed; undo and redo are its page's.
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { shown } from '../lib/automations';
import { words } from '../lib/automationsWords';
import { CodeView, type CodeHandlers } from './editor/code';
import './code.css';

export interface ScriptCodeProps {
  value: string;
  readOnly?: boolean;
  wide?: boolean;
  // What is wrong at a line of it, from 1.
  at?: { line: number; word: string };
  onType?: (text: string) => void;
  onLeave?: () => void;
  onUndo?: () => void;
  onRedo?: () => void;
  // As a field of the design system hands them to what it frames.
  id?: string;
  'aria-describedby'?: string;
  'aria-invalid'?: boolean;
}

export function ScriptCode(props: ScriptCodeProps) {
  // Whether it can be written is set when the field is made.
  return <CodeHost key={String(props.readOnly ?? false)} {...props} />;
}

function CodeHost({ value, readOnly = false, wide, at, onType, onLeave, onUndo, onRedo, id, 'aria-describedby': describedBy, 'aria-invalid': invalid }: ScriptCodeProps) {
  const host = useRef<HTMLDivElement>(null);
  const handlers = useRef<CodeHandlers>(null!);
  // A step back or forward was asked for: the cursor goes to what it changed.
  const travelled = useRef(false);
  const [view] = useState(() => new CodeView(value, words.fieldOf.code, () => handlers.current, readOnly, true));
  handlers.current = {
    typed: (text) => {
      travelled.current = false;
      onType?.(text);
    },
    moved: () => {},
    left: () => onLeave?.(),
    undo: () => {
      travelled.current = true;
      onUndo?.();
    },
    redo: () => {
      travelled.current = true;
      onRedo?.();
    },
  };
  useLayoutEffect(() => {
    view.attach(host.current!);
    return () => view.detach();
  }, [view]);
  useLayoutEffect(() => {
    if (view.text() === value) return;
    view.sync(value);
    if (travelled.current) view.toChange();
    travelled.current = false;
  }, [view, value]);
  const line = at?.line;
  const word = at?.word;
  useLayoutEffect(() => {
    view.notes(line !== undefined && word !== undefined ? [{ line, tone: 'fault', field: '', word: shown(word) }] : []);
  }, [view, line, word, value]);
  useEffect(() => {
    view.describe({
      ...(id ? { id } : null),
      ...(describedBy ? { 'aria-describedby': describedBy } : null),
      ...(invalid ? { 'aria-invalid': 'true' } : null),
      ...(readOnly ? { 'aria-readonly': 'true' } : null),
    });
  }, [view, id, describedBy, invalid, readOnly]);
  return <div className={wide ? 'flow-script__code flow-script__code--wide' : 'flow-script__code'} ref={host} />;
}
