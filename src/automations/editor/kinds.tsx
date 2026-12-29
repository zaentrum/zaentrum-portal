// The fields of each kind that has a form of its own beside the action
// (section Every field): a choice's cases, a wait, what is shown, how a run
// ends, a schedule, and the parameters a flow or a start takes.
import { useState } from 'react';
import { Button, Field, IconButton, Input, Select } from '@nalet/design-system';
import { X } from 'lucide-react';
import { words } from '../../lib/automationsWords';
import { entries, items, own, str, type M } from '../../lib/flow/form';
import { setFlowField } from '../../lib/flow/model';
import { fieldAt, valuesFor } from '../../lib/from';
import { cronOf, everyOf, pathOf, renamed, scalarOf, type Every } from '../../lib/forms';
import type { Editor, Form } from './form';
import { wordAt } from './form';
import { ChoiceValue, DurationValue, ListValue, NumberValue, SwitchValue, TextValue } from './fields';

// A name of an entry of a list, or of a line: taken once the field is left, and
// refused at the field where it can't be had.
function NameField({ label, value, taken, onName, error }: { label: string; value: string; taken: string[]; onName: (name: string) => void; error?: string }) {
  const [typed, setTyped] = useState({ of: value, typed: value });
  const [said, setSaid] = useState<string | undefined>();
  if (typed.of !== value) setTyped({ of: value, typed: value });
  const take = () => {
    const name = typed.typed;
    if (name === value) return setSaid(undefined);
    if (name === '') return setSaid(words.problem.name);
    if (taken.includes(name)) return setSaid(words.nameTaken);
    setSaid(undefined);
    onName(name);
  };
  return (
    <Field label={label} error={said ?? error}>
      <Input
        value={typed.typed}
        onChange={(e) => {
          setSaid(undefined);
          setTyped({ of: value, typed: e.target.value });
        }}
        onBlur={take}
        onKeyDown={(e) => e.key === 'Enter' && take()}
      />
    </Field>
  );
}

const Remove = ({ of, onClick }: { of: string; onClick: () => void }) => (
  <IconButton label={`${of}: ${words.action.remove}`} size="sm" onClick={onClick}>
    <X aria-hidden size={14} />
  </IconButton>
);

const Add = ({ to, onClick }: { to: string; onClick: () => void }) => (
  <Button variant="ghost" size="sm" aria-label={`${to}: ${words.action.new}`} onClick={onClick}>
    {words.action.new}
  </Button>
);

// The first of name, name-2, name-3 … that is not taken.
function free(base: string, taken: string[]): string {
  let name = base;
  for (let n = 2; taken.includes(name); n++) name = `${base}-${n}`;
  return name;
}

const HOW = ['is', 'not', 'least', 'most', 'set', 'unset'] as const;
type How = (typeof HOW)[number];
const howOf = (c: M): How =>
  Object.hasOwn(c, 'is') ? 'is' : Object.hasOwn(c, 'not') ? 'not' : Object.hasOwn(c, 'least') ? 'least' : Object.hasOwn(c, 'most') ? 'most' : own(c, 'set') === false ? 'unset' : 'set';

export function CaseFields(form: Form) {
  const { definition, id, entry, palette } = form;
  const cases = entries(own(entry, 'cases'));
  const names = cases.map((c) => str(c.name));
  const write = (next: M[], group: string) => form.set('cases', next.length ? next : undefined, group);
  // The way chosen for a case that holds nothing to compare with yet: the flow
  // has no word for it until there is a value.
  const [chosen, setChosen] = useState<Record<number, How>>({});
  return (
    <>
      <TextValue {...form.field('value', true)} label={words.fieldOf.value} required />
      <fieldset className="flow-form__group">
        <legend>{words.fieldOf.cases}</legend>
        {cases.map((c, i) => {
          const name = str(c.name);
          const how = ['is', 'not', 'least', 'most', 'set'].some((k) => Object.hasOwn(c, k)) ? howOf(c) : (chosen[i] ?? 'set');
          const at = `cases/${name}`;
          const put = (next: M, group: string) => write(cases.map((x, n) => (n === i ? next : x)), `cases/${i}/${group}`);
          const way = (to: How) => setChosen((now) => ({ ...now, [i]: to }));
          // One way of holding it at a time: another takes the place of the one before.
          const held = (to: How, value: unknown): M => {
            const { is, not, least, most, set, next, ...rest } = c;
            return {
              ...rest,
              ...(to === 'set' || to === 'unset' ? { set: to === 'set' } : value === undefined ? {} : { [to]: value }),
              ...(next === undefined ? null : { next }),
            };
          };
          return (
            <div key={i} className="flow-form__entry">
              <NameField label={words.fieldOf.name} value={name} taken={names} error={form.error(at)} onName={(to) => put({ ...c, name: to }, 'name')} />
              <Select
                aria-label={`${name}: ${words.fieldOf.value}`}
                value={how}
                options={HOW.map((h) => ({ value: h, label: words.edit.case[h] }))}
                onChange={(e) => {
                  way(e.target.value as How);
                  put(held(e.target.value as How, undefined), 'how');
                }}
              />
              {(how === 'is' || how === 'not') && (
                <ListValue
                  label={words.edit.case[how]}
                  value={own(c, how) === undefined ? undefined : items(own(c, how)).map(String)}
                  error={form.error(`${at}/${how}`)}
                  onLeave={form.leftField}
                  onSet={(value) => {
                    way(how);
                    put(held(how, value === undefined ? undefined : typeof value === 'string' ? [value] : (value as string[]).map((x, n) => scalarOf(x, items(own(c, how))[n]))), how);
                  }}
                  values={() => valuesFor(definition, id, fieldAt.held(i, name, how), palette)}
                />
              )}
              {(how === 'least' || how === 'most') && (
                <NumberValue
                  label={words.edit.case[how]}
                  value={own(c, how)}
                  error={form.error(`${at}/${how}`)}
                  onLeave={form.leftField}
                  onSet={(value) => {
                    way(how);
                    put(held(how, value), how);
                  }}
                />
              )}
              <Remove
                of={name}
                onClick={() => {
                  setChosen({});
                  write(cases.filter((_, n) => n !== i), 'cases');
                }}
              />
            </div>
          );
        })}
        <Add to={words.fieldOf.cases} onClick={() => write([...cases, { name: free('case', names), set: true }], 'cases')} />
        {form.error('cases') && <span className="flow-form__problem">{form.error('cases')}</span>}
      </fieldset>
    </>
  );
}

// A wait: for a time, or until a time of day.
export function WaitFields(form: Form) {
  const { entry } = form;
  const [chosen, setChosen] = useState<'for' | 'until'>('for');
  const until = Object.hasOwn(entry, 'until') ? 'until' : Object.hasOwn(entry, 'for') ? 'for' : chosen;
  return (
    <>
      <Field label={words.fieldOf.waits} error={form.error('')}>
        <Select
          value={until}
          options={[
            { value: 'for', label: words.fieldOf.for },
            { value: 'until', label: words.fieldOf.until },
          ]}
          onChange={(e) => {
            const to = e.target.value as 'for' | 'until';
            setChosen(to);
            form.set(to === 'for' ? 'until' : 'for', undefined);
          }}
        />
      </Field>
      {until === 'for' ? (
        <DurationValue {...form.field('for', true)} label={words.fieldOf.for} />
      ) : (
        <TextValue {...form.field('until', true)} label={words.fieldOf.until} />
      )}
    </>
  );
}

// A notice's lines: a name and its value each.
export function TellFields(form: Form) {
  const { definition, id, entry, palette } = form;
  const shown = (own(entry, 'show') ?? {}) as M;
  const names = Object.keys(shown);
  const write = (next: M, group: string) => form.set('show', Object.keys(next).length ? next : undefined, group);
  return (
    <fieldset className="flow-form__group">
      <legend>{words.fieldOf.show}</legend>
      {names.map((name, i) => (
        <div key={i} className="flow-form__entry">
          <NameField label={words.fieldOf.name} value={name} taken={names} onName={(to) => write(renamed(shown, name, to), 'show')} />
          <TextValue
            label={name}
            value={shown[name]}
            error={form.error(`show/${name}`)}
            onLeave={form.leftField}
            onSet={(value) => write({ ...shown, [name]: value ?? '' }, `show/${i}`)}
            values={() => valuesFor(definition, id, fieldAt.shown(name), palette)}
          />
          <Remove of={name} onClick={() => write(Object.fromEntries(Object.entries(shown).filter(([k]) => k !== name)), 'show')} />
        </div>
      ))}
      <Add to={words.fieldOf.show} onClick={() => write({ ...shown, [free('what', names)]: '' }, 'show')} />
      {form.error('show') && <span className="flow-form__problem">{form.error('show')}</span>}
    </fieldset>
  );
}

// How a run ends: done, or failed with its reason.
export function EndFields(form: Form) {
  const outcome = own(form.entry, 'outcome');
  return (
    <>
      <ChoiceValue
        {...form.field('outcome')}
        label={words.fieldOf.outcome}
        required
        choices={[
          { value: 'done', label: words.fieldOf.done },
          { value: 'failed', label: words.exit.failed },
        ]}
      />
      {(outcome === 'failed' || own(form.entry, 'reason') !== undefined) && (
        <ChoiceValue {...form.field('reason')} label={words.fieldOf.reason} choices={Object.entries(words.reason).map(([value, label]) => ({ value, label }))} />
      )}
    </>
  );
}

const DAYS = [1, 2, 3, 4, 5, 6, 0];

// A schedule: every day, week or month at a time, or its written form.
export function ScheduleFields(form: Form) {
  const cron = str(own(form.entry, 'cron'));
  // One with nothing written yet starts at every day, its time still to be given.
  const read: Every = cron === '' ? { every: 'day', time: '' } : everyOf(cron);
  const [other, setOther] = useState(false);
  const every: Every['every'] = other ? 'other' : read.every;
  const set = (value: unknown) => form.set('cron', value);
  const time = 'time' in read ? read.time : '00:00';
  const on = 'on' in read ? read.on : undefined;
  return (
    <>
      <Field label={words.schedule.every}>
        <Select
          value={every}
          options={(['day', 'week', 'month', 'other'] as const).map((v) => ({ value: v, label: words.schedule[v] }))}
          onChange={(e) => {
            const to = e.target.value as Every['every'];
            setOther(to === 'other');
            if (to !== 'other') set(cronOf({ every: to, time: time || '00:00', on: 1 }));
          }}
        />
      </Field>
      {(every === 'week' || every === 'month') && (
        <Field label={words.schedule.on}>
          <Select
            value={String(on ?? 1)}
            options={
              every === 'week'
                ? DAYS.map((d) => ({ value: String(d), label: words.schedule.weekdays[d] }))
                : Array.from({ length: 28 }, (_, i) => ({ value: String(i + 1), label: String(i + 1) }))
            }
            onChange={(e) => set(cronOf({ every, time: time || '00:00', on: Number(e.target.value) }))}
          />
        </Field>
      )}
      {every !== 'other' && (
        <Field label={words.schedule.at}>
          <Input type="time" value={time} onChange={(e) => e.target.value && set(cronOf({ every, time: e.target.value, on: on ?? 1 }))} />
        </Field>
      )}
      {every === 'other' ? (
        <TextValue {...form.field('cron')} label={words.schedule.written} />
      ) : (
        cron !== '' && (
          <dl className="flow-form__facts">
            <dt className="automations__label">{words.schedule.written}</dt>
            <dd className="automations__data">{cron}</dd>
          </dl>
        )
      )}
      {every !== 'other' && form.error('cron') && <span className="flow-form__problem">{form.error('cron')}</span>}
    </>
  );
}

const TYPES = ['int', 'percent', 'duration', 'time', 'bool', 'choice', 'text'];

// A parameter's default, least or most, as its type is written.
function Typed({ type, label, ...rest }: { type: string; label: string; value: unknown; onSet: (v: unknown) => void; onLeave: () => void; error?: string; values?: string[] }) {
  const { values, ...props } = rest;
  if (type === 'int' || type === 'percent') return <NumberValue {...props} label={label} />;
  if (type === 'duration') return <DurationValue {...props} label={label} />;
  if (type === 'bool') return <SwitchValue {...props} label={label} keepOff />;
  if (type === 'choice') return <ChoiceValue {...props} label={label} choices={(values ?? []).map((v) => ({ value: v, label: v }))} />;
  return <TextValue {...props} label={label} />;
}

// The parameters of the flow, or what a start takes: a line for each, with its
// label, type, default, least, most and values.
export function ParameterLines({ editor, list, of, path, onList }: { editor: Editor; list: 'parameters' | 'takes'; of: M[]; path: string; onList: (next: M[] | undefined, group: string) => void }) {
  const names = of.map((p) => str(p.name));
  return (
    <fieldset className="flow-form__group">
      <legend>{words.fieldOf[list]}</legend>
      {of.map((p, i) => {
        const name = str(p.name);
        const type = str(own(p, 'type'));
        const at = `${path}/${name}`;
        const put = (field: string, value: unknown) => {
          const next: M = { ...p };
          if (value === undefined) delete next[field];
          else next[field] = value;
          onList(of.map((x, n) => (n === i ? next : x)), `${list}/${i}/${field}`);
        };
        const bound = (field: string) => ({
          value: own(p, field),
          onSet: (value: unknown) => put(field, value),
          onLeave: editor.leftField,
          error: wordAt(editor.problems, `${at}/${field}`),
        });
        return (
          <div key={i} className="flow-form__entry">
            <NameField label={words.fieldOf.name} value={name} taken={names} error={wordAt(editor.problems, at)} onName={(to) => put('name', to)} />
            <TextValue {...bound('label')} label={words.fieldOf.label} />
            <Field label={words.fieldOf.type} error={wordAt(editor.problems, `${at}/type`)}>
              <Select value={type} options={TYPES.map((t) => ({ value: t, label: words.edit.type[t] }))} onChange={(e) => put('type', e.target.value)} />
            </Field>
            <Typed {...bound('default')} type={type} label={words.fieldOf.default} values={items(own(p, 'values')).map(String)} />
            {type !== 'bool' && type !== 'choice' && type !== 'time' && (
              <>
                {type !== 'text' && <Typed {...bound('least')} type={type} label={words.fieldOf.least} />}
                <Typed {...bound('most')} type={type === 'text' ? 'int' : type} label={words.fieldOf.most} />
              </>
            )}
            {type === 'choice' && <ListValue {...bound('values')} label={words.fieldOf.values} />}
            <Remove of={name} onClick={() => onList(of.length > 1 ? of.filter((_, n) => n !== i) : undefined, list)} />
          </div>
        );
      })}
      <Add to={words.fieldOf[list]} onClick={() => onList([...of, { name: free('value', names), label: free('value', names), type: 'text', ...(list === 'parameters' ? { default: '' } : null) }], list)} />
    </fieldset>
  );
}

export function TakesFields(form: Form) {
  return (
    <ParameterLines
      editor={form}
      list="takes"
      of={entries(own(form.entry, 'takes'))}
      path={`${pathOf(form.definition, form.id)}/takes`}
      onList={(next, group) => form.set('takes', next, group)}
    />
  );
}

export function FlowParameters(editor: Editor) {
  return (
    <ParameterLines
      editor={editor}
      list="parameters"
      of={entries(own(editor.definition, 'parameters'))}
      path="parameters"
      onList={(next, group) => editor.change((d) => setFlowField(d, 'parameters', next), `flow:${group}`)}
    />
  );
}
