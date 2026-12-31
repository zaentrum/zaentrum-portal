// The fields of the editor's forms (R.C46). A form writes only what was set: a
// field not touched stays out of the flow, and an emptied one goes out. A value
// a field can't show is shown as it is written and kept until it is changed.
import { cloneElement, createContext, useContext, useId, useLayoutEffect, useState } from 'react';
import type { ReactElement, ReactNode } from 'react';
import { Button, Checkbox, Field, IconButton, Input, Select, Switch, Textarea } from '@nalet/design-system';
import { Braces, X } from 'lucide-react';
import { words } from '../../lib/automationsWords';
import { GROUPS, namedBy, type Given } from '../../lib/from';
import { durationOf, shown, valueText } from '../../lib/automations';
import { readScalar, showScalar } from '../../lib/forms';
import { Data } from '../parts';
import { refusal, type Write } from './form';
import { useLines } from './landing';

// What a field of a form is given: what stands there, what a change writes
// (undefined takes it out), and what the problems say of it.
export interface FieldProps {
  label: string;
  value: unknown;
  onSet: Write;
  onLeave?: () => void;
  error?: string;
  required?: boolean;
  // values: what may stand there from before; the button lists them.
  values?: () => Given[];
  // Where the focus goes once a list of the form is gone, or empty with no
  // button that adds to it.
  home?: boolean;
}

const isValue = (v: unknown): v is string => typeof v === 'string' && /^\{[^{}]+\}$/.test(v);

// A value as the code writes it, for where a field has no control for it.
export const written = (v: unknown): string =>
  typeof v === 'string' && v !== '' ? shown(showScalar(v)) : typeof v === 'number' || typeof v === 'boolean' ? String(v) : valueText(v);

const multiline = (v: unknown) => typeof v === 'string' && v.includes('\n');

// A field that had a text of several lines keeps being one of several lines.
function useLatched(now: boolean): boolean {
  const [latched, setLatched] = useState(now);
  if (now && !latched) setLatched(true);
  return latched || now;
}

// Counts the fields of the open form that hold what the flow didn't take, by
// one more and one less: nothing is published while there is one.
export const Untaken = createContext<(by: number) => void>(() => {});

export function useUntaken(untaken: boolean) {
  const count = useContext(Untaken);
  useLayoutEffect(() => {
    if (!untaken) return;
    count(1);
    return () => count(-1);
  }, [untaken, count]);
}

// What is typed stays as typed while the flow says the same of it, and where
// the flow can't take it, with what it says of it. bad: what the field itself
// can't take.
export function useTyped(is: string, bad?: (typed: string) => boolean) {
  const [kept, setKept] = useState<{ of: string; typed: string; said?: string }>({ of: is, typed: is });
  if (kept.of !== is) setKept({ of: is, typed: is });
  const held = kept.of === is ? kept : { of: is, typed: is, said: undefined };
  const wrong = bad?.(held.typed) ?? false;
  useUntaken(wrong || held.said !== undefined);
  return {
    bad: wrong,
    typed: held.typed,
    said: held.said,
    // keep: what was typed, and what the field's value reads as with it.
    keep: (typed: string, of: string, said?: string) => setKept({ of, typed, said }),
    // Left: the value as it is read is shown, but what the flow couldn't take.
    left: () => (held.said === undefined && held.typed !== held.of ? setKept({ of: is, typed: is }) : undefined),
  };
}

// The control of a field with its button beside it, and what it names under it.
// What Field hands its child, the label's id and what is wrong, goes to the
// control.
function Row({ control, button, under, ...field }: { control: ReactElement; button?: ReactNode; under?: ReactNode }) {
  return (
    <span className="flow-field__control">
      <span className="flow-field__line">
        {cloneElement(control, field)}
        {button}
      </span>
      {under}
    </span>
  );
}

// The form asks for the last run: at the opening of a list of values, whose
// paths it adds to, and for the counts of a command's pages.
export const WantsRun = createContext<() => void>(() => {});

// The forms of a flow that is read alone (R.C46): every value stands as text,
// and nothing can be changed. A field with nothing in it is left out.
export const ReadAlone = createContext(false);
export const useAlone = () => useContext(ReadAlone);

// A field's label and what stands in it, as text.
export function Said({ label, error, className, children }: { label: ReactNode; error?: string; className?: string; children: ReactNode }) {
  return (
    <dl className={className ? `flow-form__facts ${className}` : 'flow-form__facts'}>
      <dt className="automations__label">{label}</dt>
      <dd>
        {children}
        {error && <span className="flow-form__problem">{error}</span>}
      </dd>
    </dl>
  );
}

// A value as text: one from before by its name, yes or no, a list a line each.
function AsText({ value, values }: { value: unknown; values?: () => Given[] }): ReactNode {
  if (isValue(value) && values) {
    const named = namedBy(values(), value);
    if (named) return <Named value={named} />;
  }
  if (typeof value === 'boolean') return value ? words.approve.yes : words.approve.no;
  if (Array.isArray(value)) {
    return value.map((x, i) => (
      <span key={i} className="flow-form__line">
        <AsText value={x} values={values} />
      </span>
    ));
  }
  return typeof value === 'string' && value !== '' ? <Data text={value} /> : written(value);
}

// A field's label and, where one may name a value from before, its button.
// asRead: the value's text, where it isn't the value as it is written.
function Framed({ label, value, error, required, values, home, onSet, under, asRead, children }: FieldProps &{ under?: ReactNode; asRead?: ReactNode; children: (id: string, remove: () => void) => ReactNode }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  const { key, land } = useLines();
  const alone = useAlone();
  const wantsRun = useContext(WantsRun);
  if (alone) {
    return value === undefined ? null : (
      <Said label={label} error={error}>
        {asRead ?? <AsText value={value} values={values} />}
      </Said>
    );
  }
  const listed = open && values ? values() : [];
  // Taken out, or a value picked: the focus goes to the field.
  const write = (value: unknown) => {
    onSet(value);
    land();
  };
  return (
    <div
      className="flow-field"
      data-lines={key}
      data-home={home || undefined}
      onKeyDown={(e) => {
        if (e.key !== 'Escape' || !open) return;
        e.preventDefault();
        e.stopPropagation();
        setOpen(false);
        e.currentTarget.querySelector<HTMLElement>('[aria-expanded]')?.focus();
      }}
    >
      <Field label={label} htmlFor={id} required={required} error={error} className="flow-field__body">
        <Row
          control={children(id, () => write(undefined)) as ReactElement}
          button={
            values && (
              <IconButton
                label={`${label}: ${words.edit.value}`}
                size="sm"
                aria-expanded={open}
                onClick={() => {
                  setOpen(!open);
                  wantsRun();
                }}
              >
                <Braces aria-hidden size={16} />
              </IconButton>
            )
          }
          under={under}
        />
      </Field>
      {open && (
        <div className="flow-field__values">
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
                      setOpen(false);
                      write(v.value);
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

// A value from before by its step's title or id and its path's label, a dot
// between them.
export function Named({ value }: { value: Given }) {
  return (
    <span className="flow-named">
      {value.of && (
        <>
          <Data text={value.of} />
          <span aria-hidden="true">·</span>
        </>
      )}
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

const Out = ({ of, onClick }: { of: string; onClick: () => void }) => (
  <IconButton label={`${of}: ${words.action.remove}`} size="sm" onClick={onClick}>
    <X aria-hidden size={14} />
  </IconButton>
);

// A value the field has no control for: as it is written, to be taken out.
function AsWritten({ id, value, onRemove, label }: { id: string; value: unknown; onRemove: () => void; label: string }) {
  return (
    <span className="flow-field__written" role="group" aria-label={label}>
      <code id={id} tabIndex={0} className="automations__data automations__exact">
        {written(value)}
      </code>
      <Out of={label} onClick={onRemove} />
    </span>
  );
}

// The name of the value a field holds, where it holds one from before. Where
// the field doesn't show the value itself and it has no name, it stands as
// written. under: the field shows the value, and its name stands below it.
function Holding({ value, values, always = false, under = false }: { value: unknown; values?: () => Given[]; always?: boolean; under?: boolean }) {
  if (!values || !isValue(value)) return null;
  const named = namedBy(values(), value);
  if (named) return under ? <span className="flow-field__under"><Named value={named} /></span> : <Named value={named} />;
  return always ? <code className="automations__data automations__exact">{written(value)}</code> : null;
}

// A whole field that holds a value from before: its name, to be taken out.
function Held({ label, value, values, onRemove }: { label: string; value: unknown; values: () => Given[]; onRemove: () => void }) {
  return (
    <span className="flow-field__written" role="group" aria-label={label}>
      <Holding value={value} values={values} always />
      <Out of={label} onClick={onRemove} />
    </span>
  );
}

const isScalar = (v: unknown) => ['string', 'number', 'boolean'].includes(typeof v);

// A text, which may hold values among its words; with several lines, in a field
// of several lines. scalar: a number, true and false are read as written.
export function TextValue({ scalar = false, unset, ...props }: FieldProps & { scalar?: boolean; unset?: string }) {
  const { value, onSet, onLeave, label } = props;
  const many = useLatched(multiline(value));
  const fits = value === undefined || (scalar ? isScalar(value) : typeof value === 'string');
  const is = !fits || value === undefined ? '' : scalar ? showScalar(value) : (value as string);
  const { typed, said, keep, left } = useTyped(is);
  const change = (now: string) => {
    const next = scalar ? readScalar(now) : now;
    const code = onSet(now === '' ? undefined : next, true);
    keep(now, code ? is : now === '' || !scalar ? now : showScalar(next), code && refusal(code, now));
  };
  const leave = () => {
    left();
    onLeave?.();
  };
  return (
    // What it names stands under it: the field keeps its width.
    <Framed {...props} error={said ?? props.error} under={fits && <Holding under value={value} values={props.values} />}>
      {(id, remove) =>
        !fits ? (
          <AsWritten id={id} value={value} onRemove={remove} label={label} />
        ) : many ? (
          <Textarea rows={3} placeholder={unset} value={typed} onChange={(e) => change(e.target.value)} onBlur={leave} />
        ) : (
          <Input placeholder={unset} value={typed} onChange={(e) => change(e.target.value)} onBlur={leave} />
        )
      }
    </Framed>
  );
}

const NUMBER = /^-?\d+(\.\d+)?$/;
const numberOf = (typed: string) => (NUMBER.test(typed) && Math.abs(Number(typed)) <= Number.MAX_SAFE_INTEGER ? Number(typed) : undefined);

export function NumberValue({ unset, ...props }: FieldProps & { unset?: string }) {
  const { value, onSet, onLeave, label } = props;
  const is = value === undefined ? '' : String(value);
  const { typed, said, bad, keep } = useTyped(is, (t) => t.trim() !== '' && numberOf(t.trim()) === undefined);
  const change = (text: string) => {
    const trimmed = text.trim();
    const number = numberOf(trimmed);
    if (trimmed !== '' && number === undefined) return keep(text, is);
    const code = onSet(number, true);
    keep(text, code ? is : number === undefined ? '' : String(number), code && refusal(code, text));
  };
  return (
    <Framed {...props} error={bad ? words.problem.form : (said ?? props.error)}>
      {(id, remove) =>
        value === undefined || typeof value === 'number' ? (
          <Input id={id} inputMode="decimal" placeholder={unset} value={typed} onChange={(e) => change(e.target.value)} onBlur={onLeave} />
        ) : isValue(value) && props.values ? (
          <Held label={label} value={value} values={props.values} onRemove={remove} />
        ) : (
          <AsWritten id={id} value={value} onRemove={remove} label={label} />
        )
      }
    </Framed>
  );
}

// unset: what holds where nothing is written. It stands there, and nothing is
// written until another, or it, is chosen.
export function ChoiceValue({ choices, unset, ...props }: FieldProps & { choices: { value: string; label: string }[]; unset?: string }) {
  const { value, onSet, onLeave, label } = props;
  const known = value === undefined || (typeof value === 'string' && choices.some((c) => c.value === value));
  const stands = value ?? unset;
  return (
    <Framed {...props} value={stands} asRead={choices.find((c) => c.value === stands)?.label}>
      {(id, remove) =>
        known ? (
          <Select
            id={id}
            value={(stands as string | undefined) ?? ''}
            options={unset === undefined ? [{ value: '', label: '—' }, ...choices] : choices}
            onChange={(e) => onSet(e.target.value === '' ? undefined : e.target.value)}
            onBlur={onLeave}
          />
        ) : (
          <AsWritten id={id} value={value} onRemove={remove} label={label} />
        )
      }
    </Framed>
  );
}

// A switch: off where nothing says otherwise. keepOff: an input of a command,
// where off says something else than nothing. unset: what holds where nothing
// is written, shown as it is.
export function SwitchValue({ keepOff = false, unset = false, ...props }: FieldProps & { keepOff?: boolean; unset?: boolean }) {
  const { value, onSet, label } = props;
  return (
    <Framed {...props}>
      {(id, remove) =>
        value === undefined || typeof value === 'boolean' ? (
          <Beside
            className="flow-field__written"
            control={<Switch checked={value === undefined ? unset : value === true} onChange={(e) => onSet(e.target.checked || keepOff ? e.target.checked : undefined)} />}
          >
            {keepOff && value !== undefined && <Out of={label} onClick={remove} />}
          </Beside>
        ) : (
          <AsWritten id={id} value={value} onRemove={remove} label={label} />
        )
      }
    </Framed>
  );
}

const UNITS = ['s', 'm', 'h', 'd'];
const WHOLE = /^\d{1,6}$/;

// A duration as a definition writes it: its whole number and its unit. unset:
// what holds where nothing is written; it stands there, and nothing is written.
export function DurationValue({ unset, ...props }: FieldProps & { unset?: { n: number; unit: string } }) {
  const { value, onSet, onLeave, label } = props;
  const held = durationOf(value);
  const [unit, setUnit] = useState(held?.unit ?? unset?.unit ?? 'm');
  const is = held ? String(held.n) : '';
  const shownUnit = held?.unit ?? unit;
  const { typed, said, bad, keep } = useTyped(is, (t) => t.trim() !== '' && !WHOLE.test(t.trim()));
  const change = (text: string) => {
    const trimmed = text.trim();
    if (trimmed !== '' && !WHOLE.test(trimmed)) return keep(text, is);
    const next = trimmed === '' ? undefined : `${Number(trimmed)}${shownUnit}`;
    const code = onSet(next, true);
    keep(text, code ? is : next === undefined ? '' : String(Number(trimmed)), code && refusal(code, text));
  };
  return (
    <Framed {...props} error={bad ? words.problem.form : (said ?? props.error)} asRead={held ? `${held.n} ${words.unit[held.unit]}` : undefined}>
      {(id, remove) =>
        value === undefined || held ? (
          <Beside
            className="flow-field__duration"
            control={<Input inputMode="numeric" placeholder={unset && String(unset.n)} value={typed} onChange={(e) => change(e.target.value)} onBlur={onLeave} />}
          >
            <Select
              aria-label={`${label}: ${words.unit[shownUnit]}`}
              value={shownUnit}
              options={UNITS.map((u) => ({ value: u, label: words.unit[u] }))}
              onChange={(e) => {
                setUnit(e.target.value);
                if (held) onSet(`${held.n}${e.target.value}`);
              }}
            />
          </Beside>
        ) : (
          <AsWritten id={id} value={value} onRemove={remove} label={label} />
        )
      }
    </Framed>
  );
}

// One line of a list; scalar: a number, true and false are read as written.
function Line({ label, value, scalar, onType, onLeave, onRemove }: { label: string; value: unknown; scalar: boolean; onType: (v: unknown) => ReturnType<Write>; onLeave?: () => void; onRemove: () => void }) {
  const is = scalar ? showScalar(value) : String(value);
  const many = useLatched(multiline(value));
  const { typed, said, keep, left } = useTyped(is);
  const change = (now: string) => {
    const next = scalar ? readScalar(now) : now;
    const code = onType(next);
    keep(now, code ? is : scalar ? showScalar(next) : now, code && refusal(code, now));
  };
  const leave = () => {
    left();
    onLeave?.();
  };
  return (
    <span data-line className="flow-field__written">
      {many ? (
        <Textarea rows={3} aria-label={label} value={typed} onChange={(e) => change(e.target.value)} onBlur={leave} />
      ) : (
        <Input aria-label={label} value={typed} onChange={(e) => change(e.target.value)} onBlur={leave} />
      )}
      {said && <span className="flow-form__problem">{said}</span>}
      <Out of={label} onClick={onRemove} />
    </span>
  );
}

// A list: a line each, to be added to and taken from. An emptied list goes out.
// scalar: the lines are texts, numbers and yes or no. named: how a choice is
// shown, where not as it is written.
export function ListValue({ choices, named, scalar = false, ...props }: FieldProps & { choices?: string[]; named?: (choice: string) => ReactNode; scalar?: boolean }) {
  const { value, onSet, onLeave, label } = props;
  const { key, land } = useLines();
  const taken = (x: unknown) => (scalar ? isScalar(x) : typeof x === 'string');
  const lines: unknown[] | null = value === undefined ? [] : Array.isArray(value) && value.every(taken) ? value : null;
  const set = (next: unknown[], typed?: boolean) => onSet(next.length ? next : undefined, typed);
  const take = (i: number) => {
    set((lines ?? []).filter((_, at) => at !== i));
    land(i);
  };
  return (
    <Framed {...props}>
      {(id, remove) =>
        lines === null && isValue(value) && props.values ? (
          // The whole list as a value from before.
          <Held label={label} value={value} values={props.values} onRemove={remove} />
        ) : lines === null ? (
          <AsWritten id={id} value={value} onRemove={remove} label={label} />
        ) : choices ? (
          <span id={id} className="flow-field__checks" role="group" aria-label={label} data-lines={key}>
            {choices.map((c) => (
              <Checkbox
                key={c}
                label={named ? named(c) : <Data text={c} />}
                checked={lines.includes(c)}
                onChange={(e) => set(e.target.checked ? [...lines, c] : lines.filter((x) => x !== c))}
              />
            ))}
            {/* What stands there and is none of the choices. */}
            {lines.map((x, i) =>
              choices.includes(x as string) ? null : (
                <span key={i} data-line className="flow-field__written">
                  <code className="automations__data automations__exact">{written(x)}</code>
                  <Out of={`${label} ${i + 1}`} onClick={() => take(i)} />
                </span>
              ),
            )}
          </span>
        ) : (
          <span id={id} className="flow-field__lines" role="group" aria-label={label} data-lines={key}>
            {lines.map((line, i) => (
              <Line
                key={i}
                label={`${label} ${i + 1}`}
                value={line}
                scalar={scalar}
                onType={(v) => set(lines.map((x, at) => (at === i ? v : x)), true)}
                onLeave={onLeave}
                onRemove={() => take(i)}
              />
            ))}
            <Button variant="ghost" size="sm" data-add aria-label={`${label}: ${words.action.new}`} onClick={() => set([...lines, ''])}>
              {words.action.new}
            </Button>
          </span>
        )
      }
    </Framed>
  );
}

// What an entry holds that its form has no control for: as written, with its
// problem, to be taken out. One whose remove isn't offered stays as it is. of:
// the line it stands in, which a remove is named by first, so that no two
// removes of a form are named alike.
export function Left({ of, rows }: { of?: string; rows: { name: string; label: string; value: unknown; error?: string; onRemove?: () => void }[] }) {
  const { key, land } = useLines();
  const alone = useAlone();
  return (
    <div className="flow-form__left" data-lines={key}>
      {rows.map((row, i) => (
        <div key={row.name} data-line className="flow-form__gone">
          <span className="automations__label">
            <Data text={row.label} />
          </span>
          <code className="automations__data automations__exact">{written(row.value)}</code>
          {row.error && <span className="flow-form__problem">{row.error}</span>}
          {row.onRemove && !alone && (
            <Out
              of={of === undefined ? row.label : `${of}: ${row.label}`}
              onClick={() => {
                row.onRemove!();
                land(i);
              }}
            />
          )}
        </div>
      ))}
    </div>
  );
}
