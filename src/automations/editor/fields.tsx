// The fields of the editor's forms (R.C46). A form writes only what was set: a
// field not touched stays out of the flow, and an emptied one goes out. A value
// a field can't show is shown as it is written and kept until it is changed.
import { cloneElement, useId, useState } from 'react';
import type { ReactElement, ReactNode } from 'react';
import { Button, Checkbox, Field, IconButton, Input, Select, Switch } from '@nalet/design-system';
import { Braces, X } from 'lucide-react';
import { words } from '../../lib/automationsWords';
import { GROUPS, namedBy, type Given } from '../../lib/from';
import { durationOf, valueText } from '../../lib/automations';
import { Data } from '../parts';

// What a field of a form is given: what stands there, what a change writes
// (undefined takes it out), and what the problems say of it.
export interface FieldProps {
  label: string;
  value: unknown;
  onSet: (value: unknown) => void;
  onLeave?: () => void;
  error?: string;
  required?: boolean;
  // values: what may stand there from before; the button lists them.
  values?: () => Given[];
}

const isValue = (v: unknown): v is string => typeof v === 'string' && /^\{[^{}]+\}$/.test(v);

// A field's label and, where one may name a value from before, its button.
function Framed({ label, error, required, values, onSet, children }: FieldProps & { children: (id: string) => ReactNode }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const listed = open && values ? values() : [];
  return (
    <div className="flow-field">
      <div className="flow-field__line">
        <Field label={label} htmlFor={id} required={required} error={error} className="flow-field__body">
          {children(id) as React.ReactElement}
        </Field>
        {values && (
          <IconButton
            label={`${label}: ${words.edit.value}`}
            size="sm"
            aria-expanded={open}
            onClick={() => setOpen(!open)}
          >
            <Braces aria-hidden size={16} />
          </IconButton>
        )}
      </div>
      {open && (
        <div
          className="flow-field__values"
          onKeyDown={(e) => {
            if (e.key !== 'Escape') return;
            e.stopPropagation();
            setOpen(false);
          }}
        >
          {GROUPS.map((group) => {
            const its = listed.filter((v) => v.group === group.key);
            if (!its.length) return null;
            return (
              <div key={group.key} role="group" aria-label={group.title}>
                <span className="automations__label">{group.title}</span>
                {its.map((v) => (
                  <Button
                    key={v.value}
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      onSet(v.value);
                      setOpen(false);
                    }}
                  >
                    <Named value={v} />
                  </Button>
                ))}
              </div>
            );
          })}
          {!listed.length && <span className="automations__muted">{words.approve.none}</span>}
        </div>
      )}
    </div>
  );
}

// A value from before by its step's title or id and its path's label.
export function Named({ value }: { value: Given }) {
  return (
    <span className="flow-named">
      {value.of && <Data text={value.of} />}
      <Data text={value.label} />
    </span>
  );
}

// Field hands its child the label's id and what is wrong. Where the control
// stands with something beside it, those go to the control, not to the box.
function Beside({ className, control, children, ...field }: { className: string; control: ReactElement; children?: ReactNode }) {
  return (
    <span className={className}>
      {cloneElement(control, field)}
      {children}
    </span>
  );
}

// A value the field has no control for: as it is written, to be taken out.
function AsWritten({ id, value, onSet, label }: { id: string; value: unknown; onSet: (v: unknown) => void; label: string }) {
  return (
    <span className="flow-field__written" role="group" aria-label={label}>
      <code id={id} tabIndex={0} className="automations__data automations__exact">
        {valueText(value)}
      </code>
      <IconButton label={`${label}: ${words.action.remove}`} size="sm" onClick={() => onSet(undefined)}>
        <X aria-hidden size={14} />
      </IconButton>
    </span>
  );
}

// The name of the value a field holds, where it holds one from before.
function Holding({ value, values }: { value: unknown; values?: () => Given[] }) {
  if (!values || !isValue(value)) return null;
  const named = namedBy(values(), value);
  return named ? <Named value={named} /> : null;
}

// A text, which may hold values among its words.
export function TextValue(props: FieldProps) {
  const { value, onSet, onLeave, label } = props;
  return (
    <Framed {...props}>
      {(id) =>
        value === undefined || typeof value === 'string' ? (
          // What it names stands under it: the field keeps its width.
          <Beside
            className="flow-field__held"
            control={
              <Input
                value={typeof value === 'string' ? value : ''}
                onChange={(e) => onSet(e.target.value === '' ? undefined : e.target.value)}
                onBlur={onLeave}
              />
            }
          >
            <Holding value={value} values={props.values} />
          </Beside>
        ) : (
          <AsWritten id={id} value={value} onSet={onSet} label={label} />
        )
      }
    </Framed>
  );
}

// What is typed stays as typed until it is a number, and is written then.
function useTyped(value: unknown): [string, (typed: string) => void] {
  const shown = value === undefined ? '' : String(value);
  const [kept, setKept] = useState({ of: shown, typed: shown });
  if (kept.of !== shown) setKept({ of: shown, typed: shown });
  return [kept.of === shown ? kept.typed : shown, (typed) => setKept({ of: shown, typed })];
}

const NUMBER = /^-?\d+(\.\d+)?$/;

export function NumberValue(props: FieldProps) {
  const { value, onSet, onLeave, label } = props;
  const [typed, setTyped] = useTyped(value);
  const bad = typed !== '' && !NUMBER.test(typed);
  return (
    <Framed {...props} error={bad ? words.problem.form : props.error}>
      {(id) =>
        value === undefined || typeof value === 'number' ? (
          <Input
            id={id}
            inputMode="decimal"
            value={typed}
            onChange={(e) => {
              const now = e.target.value.trim();
              setTyped(e.target.value);
              if (now === '') onSet(undefined);
              else if (NUMBER.test(now)) onSet(Number(now));
            }}
            onBlur={onLeave}
          />
        ) : isValue(value) && props.values ? (
          <span className="flow-field__written" role="group" aria-label={label}>
            <Holding value={value} values={props.values} />
            <IconButton label={`${label}: ${words.action.remove}`} size="sm" onClick={() => onSet(undefined)}>
              <X aria-hidden size={14} />
            </IconButton>
          </span>
        ) : (
          <AsWritten id={id} value={value} onSet={onSet} label={label} />
        )
      }
    </Framed>
  );
}

export function ChoiceValue({ choices, ...props }: FieldProps & { choices: { value: string; label: string }[] }) {
  const { value, onSet, onLeave, label } = props;
  const known = value === undefined || (typeof value === 'string' && choices.some((c) => c.value === value));
  return (
    <Framed {...props}>
      {(id) =>
        known ? (
          <Select
            id={id}
            value={(value as string | undefined) ?? ''}
            options={[{ value: '', label: '—' }, ...choices]}
            onChange={(e) => onSet(e.target.value === '' ? undefined : e.target.value)}
            onBlur={onLeave}
          />
        ) : (
          <AsWritten id={id} value={value} onSet={onSet} label={label} />
        )
      }
    </Framed>
  );
}

// A switch: off where nothing says otherwise. keepOff: an input of a command,
// where off says something else than nothing.
export function SwitchValue({ keepOff = false, ...props }: FieldProps & { keepOff?: boolean }) {
  const { value, onSet, label } = props;
  return (
    <Framed {...props}>
      {(id) =>
        value === undefined || typeof value === 'boolean' ? (
          <Beside
            className="flow-field__written"
            control={<Switch checked={value === true} onChange={(e) => onSet(e.target.checked || keepOff ? e.target.checked : undefined)} />}
          >
            {keepOff && value !== undefined && (
              <IconButton label={`${label}: ${words.action.remove}`} size="sm" onClick={() => onSet(undefined)}>
                <X aria-hidden size={14} />
              </IconButton>
            )}
          </Beside>
        ) : (
          <AsWritten id={id} value={value} onSet={onSet} label={label} />
        )
      }
    </Framed>
  );
}

const UNITS = ['s', 'm', 'h', 'd'];

// A duration as a definition writes it: its number and its unit.
export function DurationValue(props: FieldProps) {
  const { value, onSet, onLeave, label } = props;
  const held = durationOf(value);
  const [unit, setUnit] = useState(held?.unit ?? 'm');
  const n = held ? String(held.n) : '';
  const shown = held?.unit ?? unit;
  return (
    <Framed {...props}>
      {(id) =>
        value === undefined || held ? (
          <Beside
            className="flow-field__duration"
            control={
              <Input
                inputMode="numeric"
                value={n}
                onChange={(e) => {
                  const typed = e.target.value.replace(/\D/g, '').slice(0, 6);
                  onSet(typed === '' ? undefined : `${Number(typed)}${shown}`);
                }}
                onBlur={onLeave}
              />
            }
          >
            <Select
              aria-label={`${label}: ${words.unit[shown]}`}
              value={shown}
              options={UNITS.map((u) => ({ value: u, label: words.unit[u] }))}
              onChange={(e) => {
                setUnit(e.target.value);
                if (held) onSet(`${held.n}${e.target.value}`);
              }}
            />
          </Beside>
        ) : (
          <AsWritten id={id} value={value} onSet={onSet} label={label} />
        )
      }
    </Framed>
  );
}

// A list: a line each, to be added to and taken from. An emptied list goes out.
export function ListValue({ choices, ...props }: FieldProps & { choices?: string[] }) {
  const { value, onSet, onLeave, label } = props;
  const lines = value === undefined ? [] : Array.isArray(value) && value.every((x) => typeof x === 'string') ? (value as string[]) : null;
  const set = (next: string[]) => onSet(next.length ? next : undefined);
  return (
    <Framed {...props}>
      {(id) =>
        lines === null && isValue(value) && props.values ? (
          // The whole list as a value from before.
          <span className="flow-field__written" role="group" aria-label={label}>
            <Holding value={value} values={props.values} />
            <IconButton label={`${label}: ${words.action.remove}`} size="sm" onClick={() => onSet(undefined)}>
              <X aria-hidden size={14} />
            </IconButton>
          </span>
        ) : lines === null ? (
          <AsWritten id={id} value={value} onSet={onSet} label={label} />
        ) : choices ? (
          <span id={id} className="flow-field__checks" role="group" aria-label={label}>
            {choices.map((c) => (
              <Checkbox
                key={c}
                label={<Data text={c} />}
                checked={lines.includes(c)}
                onChange={(e) => set(e.target.checked ? [...lines, c] : lines.filter((x) => x !== c))}
              />
            ))}
          </span>
        ) : (
          <span id={id} className="flow-field__lines" role="group" aria-label={label}>
            {lines.map((line, i) => (
              <span key={i} className="flow-field__written">
                <Input
                  aria-label={`${label} ${i + 1}`}
                  value={line}
                  onChange={(e) => set(lines.map((x, at) => (at === i ? e.target.value : x)))}
                  onBlur={onLeave}
                />
                <IconButton label={`${label} ${i + 1}: ${words.action.remove}`} size="sm" onClick={() => set(lines.filter((_, at) => at !== i))}>
                  <X aria-hidden size={14} />
                </IconButton>
              </span>
            ))}
            <Button variant="ghost" size="sm" aria-label={`${label}: ${words.action.new}`} onClick={() => set([...lines, ''])}>
              {words.action.new}
            </Button>
          </span>
        )
      }
    </Framed>
  );
}
