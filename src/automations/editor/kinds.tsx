// The fields of each kind that has a form of its own beside the action
// (section Every field): a choice's cases, a wait, what is shown, how a run
// ends, a schedule, and the parameters a flow or a start takes. What a change of
// the way takes off the page is kept while the form is open.
import { useRef, useState } from 'react';
import { Button, Field, IconButton, Input, Select } from '@nalet/design-system';
import { X } from 'lucide-react';
import { words } from '../../lib/automationsWords';
import { entries, own, seg, str, type M } from '../../lib/flow/form';
import { addBranch, connect, disconnect, removeBranch, renameBranch, setField, setFirst, setFlowField, type RefusedCode } from '../../lib/flow/model';
import { factGroups } from '../../lib/factForm';
import { FactFields } from './factFields';
import { fieldAt } from '../../lib/from';
import { cronOf, everyOf, leftOver, levelOf, lineControls, pathOf, renamed, zonedText, type Every } from '../../lib/forms';
import { newBranch } from '../../lib/steps';
import type { Editor, Form, Write } from './form';
import { refusal, wordAt } from './form';
import { ChoiceValue, DurationValue, Left, ListValue, NumberValue, Said, SwitchValue, TextValue, useAlone, useUntaken, written } from './fields';
import { useLines } from './landing';
import { Data } from '../parts';

// A name of an entry of a list, or of a line: taken once the field is left, and
// refused at the field where it can't be had.
export function NameField({ label, value, taken, onName, error }: { label: string; value: string; taken: string[]; onName: (name: string) => RefusedCode | undefined; error?: string }) {
  const [typed, setTyped] = useState({ of: value, typed: value });
  const [said, setSaid] = useState<string | undefined>();
  const alone = useAlone();
  if (typed.of !== value) setTyped({ of: value, typed: value });
  useUntaken(said !== undefined && typed.typed !== value);
  if (alone) {
    return (
      <Said label={label} error={error}>
        <Data text={value} />
      </Said>
    );
  }
  const take = () => {
    const name = typed.typed;
    if (name === value) return setSaid(undefined);
    if (name === '') return setSaid(words.problem.name);
    if (taken.includes(name)) return setSaid(words.nameTaken);
    const code = onName(name);
    setSaid(code && refusal(code, name));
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

// Neither is there in a form that is read alone.
export const Remove = ({ of, onClick }: { of: string; onClick: () => void }) =>
  useAlone() ? null : (
    <IconButton label={`${of}: ${words.action.remove}`} size="sm" onClick={onClick}>
      <X aria-hidden size={14} />
    </IconButton>
  );

export const Add = ({ to, onClick }: { to: string; onClick: () => void }) =>
  useAlone() ? null : (
    <Button variant="ghost" size="sm" data-add aria-label={`${to}: ${words.action.new}`} onClick={onClick}>
      {words.action.new}
    </Button>
  );

// What a form keeps of what its change of way took off the page is of the flow
// as it stood: another's draft taken in its place forgets it.
function useForgets(taken: number, forget: () => void) {
  const [of, setOf] = useState(taken);
  if (of !== taken) {
    setOf(taken);
    forget();
  }
}

// The first of name, name-2, name-3 … that is not taken.
function free(base: string, taken: string[]): string {
  let name = base;
  for (let n = 2; taken.includes(name); n++) name = `${base}-${n}`;
  return name;
}

// An entry with one of its fields set, or without it.
function withField(entry: M, name: string, value: unknown): M {
  const next: M = { ...entry };
  if (value === undefined) delete next[name];
  else next[name] = value;
  return next;
}

const HOW = ['is', 'not', 'least', 'most', 'set', 'unset'] as const;
type How = (typeof HOW)[number];
// The ways that are held against the same: the values, the two bounds, or
// whether it is there.
const family = (how: How | '') => (how === 'is' || how === 'not' ? 'list' : how === 'least' || how === 'most' ? 'bounds' : 'there');

// The way a case is held, always one that stands there: the one chosen while it
// is among those, or while nothing stands there yet, else the first that does;
// "" where nothing does and none is chosen.
function wayOf(c: M, chosen?: How): How | '' {
  const there: How[] = (['is', 'not', 'least', 'most'] as const).filter((k) => Object.hasOwn(c, k));
  if (typeof own(c, 'set') === 'boolean') there.push(c.set ? 'set' : 'unset');
  if (chosen && (!there.length || there.includes(chosen))) return chosen;
  return there[0] ?? '';
}

// The problems of a case that are about what it is held against, not its name.
const aboutValue = (code: string) => code === 'missing' || code === 'several';

// The fields of a case the way shown has a control for.
const heldBy = (way: How | ''): string[] => (way === '' ? [] : family(way) === 'list' ? [way] : family(way) === 'bounds' ? ['least', 'most'] : ['set']);

export function CaseFields(form: Form) {
  const { entry } = form;
  const cases = entries(own(entry, 'cases'));
  const names = cases.map((c) => str(c.name));
  const lines = useLines();
  const write = (next: M[], typed?: string) => form.set('cases', next.length ? next : undefined, typed);
  // By the case's name: the way chosen, and what stood there in another.
  const [chosen, setChosen] = useState<Record<string, How>>({});
  const kept = useRef<Record<string, { list?: unknown; bounds?: M }>>({});
  useForgets(form.taken, () => {
    setChosen({});
    kept.current = {};
  });
  const alone = useAlone();
  return (
    <>
      <TextValue {...form.field('value', true)} label={words.fieldOf.value} required />
      <fieldset className="flow-form__group" data-lines={lines.key}>
        <legend>{words.fieldOf.cases}</legend>
        {cases.map((c, i) => {
          const name = str(c.name);
          const way = wayOf(c, chosen[name]);
          const at = `cases/${name}`;
          const put = (next: M, typed?: string) => write(cases.map((x, n) => (n === i ? next : x)), typed === undefined ? undefined : `cases/${i}/${typed}`);
          // at least and at most take the values along, and so do is and is
          // not; any other way puts back what stood there before.
          const choose = (to: How) => {
            if (to === way) return;
            setChosen((now) => ({ ...now, [name]: to }));
            const stash = (kept.current[name] ??= {});
            let next: M = { ...c };
            const list = way !== '' && family(way) === 'list' ? own(c, way) : undefined;
            const bounds: M = way !== '' && family(way) === 'bounds' ? Object.fromEntries(['least', 'most'].filter((k) => Object.hasOwn(c, k)).map((k) => [k, c[k]])) : {};
            for (const k of heldBy(way)) delete next[k];
            if (family(way) === 'list' && way !== '') stash.list = list;
            if (family(way) === 'bounds') stash.bounds = bounds;
            if (family(to) === 'list') next = withField(next, to, stash.list);
            else if (family(to) === 'bounds') {
              const back = family(way) === 'bounds' ? bounds : (stash.bounds ?? {});
              const one = Object.keys(back).length === 1 ? { [to]: Object.values(back)[0] } : back;
              next = { ...next, ...one };
            } else next = { ...next, set: to === 'set' };
            put(next);
          };
          const over = leftOver('case', c, ['name', 'next', ...heldBy(way)]);
          // What it is held against is said at the value's field where one is
          // on the screen, else at the selector.
          const held = form.error(at, aboutValue);
          const inField = way !== '' && family(way) !== 'there' && (!alone || Object.hasOwn(c, way));
          const atField = (bound: How) => form.error(`${at}/${bound}`) ?? (inField && bound === way ? held : undefined);
          return (
            <div key={i} data-line className="flow-form__entry">
              <NameField
                label={words.fieldOf.name}
                value={name}
                taken={names}
                error={form.error(at, (code) => !aboutValue(code))}
                onName={(to) => {
                  const refused = put(withField(c, 'name', to));
                  if (refused) return refused;
                  // What was kept goes with the case to its new name.
                  setChosen(({ [name]: mine, ...rest }) => (mine ? { ...rest, [to]: mine } : rest));
                  if (kept.current[name]) kept.current[to] = kept.current[name];
                  delete kept.current[name];
                  return refused;
                }}
              />
              {!alone ? (
                <Select
                  aria-label={`${name}: ${words.fieldOf.value}`}
                  value={way}
                  options={[...(way === '' ? [{ value: '', label: '—' }] : []), ...HOW.map((h) => ({ value: h, label: words.edit.case[h] }))]}
                  onChange={(e) => e.target.value !== '' && choose(e.target.value as How)}
                />
              ) : (
                // What it is held against is named by the way; these two hold
                // it against nothing.
                (way === 'set' || way === 'unset') && <Said label={words.fieldOf.value}>{words.edit.case[way]}</Said>
              )}
              {held && !inField && <span className="flow-form__problem">{held}</span>}
              {(way === 'is' || way === 'not') && (
                <ListValue
                  scalar
                  label={words.edit.case[way]}
                  value={own(c, way)}
                  error={atField(way)}
                  onLeave={form.leftField}
                  onSet={(value, typed) => {
                    setChosen((now) => ({ ...now, [name]: way }));
                    // A value picked stands beside those that are there.
                    const held = own(c, way);
                    const next = typeof value === 'string' ? [...(Array.isArray(held) ? held.filter((x) => x !== '') : []), value] : value;
                    return put(withField(c, way, next), typed ? way : undefined);
                  }}
                  values={() => form.values(fieldAt.held(i, name, way))}
                />
              )}
              {(way === 'least' || way === 'most') &&
                (['least', 'most'] as const).map((bound) => (
                  <NumberValue
                    key={bound}
                    label={words.edit.case[bound]}
                    value={own(c, bound)}
                    error={atField(bound)}
                    onLeave={form.leftField}
                    onSet={(value, typed) => {
                      // The way moves along with what stands there.
                      const next = withField(c, bound, value);
                      setChosen((now) => ({ ...now, [name]: wayOf(next, way) || way }));
                      return put(next, typed ? bound : undefined);
                    }}
                  />
                ))}
              <Remove
                of={name}
                onClick={() => {
                  setChosen(({ [name]: _, ...rest }) => rest);
                  delete kept.current[name];
                  write(cases.filter((_, n) => n !== i));
                  lines.land(i);
                }}
              />
              <Left
                of={name}
                rows={over.map((field) => ({
                  name: field,
                  label: words.fieldOf[field] ?? words.edit.case[field] ?? field,
                  value: c[field],
                  error: form.error(`${at}/${field}`),
                  onRemove: () => put(withField(c, field, undefined)),
                }))}
              />
            </div>
          );
        })}
        <Add to={words.fieldOf.cases} onClick={() => write([...cases, { name: free('case', names), set: true }])} />
        {form.error('cases') && <span className="flow-form__problem">{form.error('cases')}</span>}
      </fieldset>
    </>
  );
}

// The step a frame, or a branch of it, begins with: one of its own, or a new
// one. “—” where it has none.
export function FirstStep({ form, holder, branch }: { form: Form; holder: M; branch?: string }) {
  const { id, change, onNewInside, error } = form;
  const steps = entries(own(holder, 'steps')).map((s) => ({ id: str(own(s, 'id')), title: str(own(s, 'title')) || str(own(s, 'id')) }));
  const first = own(holder, 'first') as string | undefined;
  const known = steps.find((s) => s.id === first);
  const at = branch === undefined ? '' : `branches/${seg(branch)}/`;
  const said = error(`${at}first`) ?? error(`${at}steps`);
  if (useAlone()) {
    return (
      <Said label={words.fieldOf.first} error={said}>
        {first === undefined ? '—' : <Data text={known?.title ?? first} />}
      </Said>
    );
  }
  return (
    <Field label={words.fieldOf.first} error={said}>
      <Select
        value={first ?? ''}
        onChange={(e) => {
          const to = e.target.value;
          if (to === '+') onNewInside(branch);
          else if (to !== '') change((d) => setFirst(d, id, to, branch));
        }}
      >
        {first === undefined && <option value="">—</option>}
        {steps.map((s) => (
          <option key={s.id} value={s.id}>
            {s.title}
          </option>
        ))}
        {/* What the code says and is none of its steps. */}
        {first !== undefined && !known && <option value={first}>{first}</option>}
        <option value="+">{words.edit.newStep}</option>
      </Select>
    </Field>
  );
}

// A side by side: a line for each branch, with its name and the step it begins
// with, to be added to and taken from as a choice's cases are.
export function BranchFields(form: Form) {
  const { id, entry, change, error } = form;
  const branches = entries(own(entry, 'branches'));
  const names = branches.map((b) => str(b.name));
  const lines = useLines();
  return (
    <fieldset className="flow-form__group" data-lines={lines.key}>
      <legend>{words.fieldOf.branches}</legend>
      {branches.map((branch, i) => {
        const name = str(branch.name);
        return (
          <div key={i} data-line className="flow-form__entry">
            <NameField
              label={words.fieldOf.name}
              value={name}
              taken={names}
              error={error(`branches/${seg(name)}`) ?? error(`branches/${seg(name)}/name`)}
              onName={(to) => change((d) => renameBranch(d, id, name, to))}
            />
            <FirstStep form={form} holder={branch} branch={name} />
            <Remove
              of={name}
              onClick={() => {
                change((d) => removeBranch(d, id, name));
                lines.land(i);
              }}
            />
          </div>
        );
      })}
      <Add to={words.fieldOf.branches} onClick={() => change((d) => addBranch(d, id, newBranch(names)))} />
      {error('branches') && <span className="flow-form__problem">{error('branches')}</span>}
    </fieldset>
  );
}

// Until when a wait for a fact, or a question, is taken where nothing says it.
export function Limit(form: Form) {
  return <DurationValue {...form.field('limit', true)} label={words.fieldOf.limit} unset={{ n: 30, unit: 'd' }} />;
}

type Way = 'for' | 'until' | 'fact';
// What a wait for a fact holds beside its exits.
const OF_A_FACT = ['fact', 'where', 'limit'] as const;

// A wait: for a time, until a time of day, or for a fact.
export function WaitFields(form: Form) {
  const { id, entry, definition } = form;
  const [chosen, setChosen] = useState<Way>('for');
  const way: Way = Object.hasOwn(entry, 'fact') ? 'fact' : Object.hasOwn(entry, 'until') ? 'until' : Object.hasOwn(entry, 'for') ? 'for' : chosen;
  // What each way held while the form is open; only the chosen one is in code.
  const kept = useRef<{ for?: unknown; until?: unknown; fact?: M }>({});
  useForgets(form.taken, () => {
    setChosen('for');
    kept.current = {};
  });
  const alone = useAlone();
  const choose = (to: Way) => {
    setChosen(to);
    if (to === way) return;
    if (way === 'fact') kept.current.fact = Object.fromEntries([...OF_A_FACT, 'late'].filter((k) => Object.hasOwn(entry, k)).map((k) => [k, entry[k]]));
    else if (Object.hasOwn(entry, way)) kept.current[way] = entry[way];
    form.change((d) => {
      let next = d;
      if (way === 'fact') {
        for (const k of OF_A_FACT) if (Object.hasOwn(entry, k)) next = setField(next, id, k, undefined);
        if (Object.hasOwn(entry, 'late')) next = disconnect(next, id, 'late');
      } else if (Object.hasOwn(entry, way)) next = setField(next, id, way, undefined);
      if (to !== 'fact') return Object.hasOwn(entry, to) || kept.current[to] === undefined ? next : setField(next, id, to, kept.current[to]);
      const had = kept.current.fact ?? {};
      for (const k of OF_A_FACT) if (had[k] !== undefined) next = setField(next, id, k, had[k]);
      // The way out comes back where the step it led to still stands there.
      if (levelOf(definition, id).some((s) => s.id === had.late)) next = connect(next, id, 'late', str(had.late));
      return next;
    });
  };
  return (
    <>
      {!alone ? (
        <Field label={words.fieldOf.waits} error={form.error('')}>
          <Select
            value={way}
            options={[
              { value: 'for', label: words.fieldOf.for },
              { value: 'until', label: words.fieldOf.until },
              // Where a fact is on offer, or stands there.
              ...(way === 'fact' || factGroups(form.palette).length ? [{ value: 'fact', label: words.start.fact }] : []),
            ]}
            onChange={(e) => choose(e.target.value as Way)}
          />
        </Field>
      ) : (
        // The field under it is named by the way.
        form.error('') && <span className="flow-form__problem">{form.error('')}</span>
      )}
      {way === 'for' && <DurationValue {...form.field('for', true)} label={words.fieldOf.for} />}
      {way === 'until' && <TextValue {...form.field('until', true)} label={words.fieldOf.until} />}
      {way === 'fact' && (
        <>
          <FactFields form={form} before />
          <Limit {...form} />
        </>
      )}
    </>
  );
}

// A notice's lines: a name and its value each.
export function TellFields(form: Form) {
  const { entry } = form;
  const shown = (own(entry, 'show') ?? {}) as M;
  const names = Object.keys(shown);
  const lines = useLines();
  const alone = useAlone();
  const write = (next: M, typed?: string) => form.set('show', Object.keys(next).length ? next : undefined, typed);
  if (alone && !names.length) return null;
  return (
    <fieldset className="flow-form__group" data-lines={lines.key}>
      <legend>{words.fieldOf.show}</legend>
      {names.map((name, i) => (
        <div key={i} data-line className="flow-form__entry">
          {/* Read alone, the value's own label is its name. */}
          {!alone && <NameField label={words.fieldOf.name} value={name} taken={names} onName={(to) => write(renamed(shown, name, to))} />}
          <TextValue
            label={name}
            value={shown[name]}
            error={form.error(`show/${name}`)}
            onLeave={form.leftField}
            onSet={(value, typed) => write({ ...shown, [name]: value ?? '' }, typed ? `show/${i}` : undefined)}
            values={() => form.values(fieldAt.shown(name))}
          />
          <Remove
            of={name}
            onClick={() => {
              write(Object.fromEntries(Object.entries(shown).filter(([k]) => k !== name)));
              lines.land(i);
            }}
          />
        </div>
      ))}
      <Add to={words.fieldOf.show} onClick={() => write({ ...shown, [free('what', names)]: '' })} />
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
  // other: chosen, or the written form is being typed; it stays, whatever the
  // text reads as meanwhile.
  const [other, setOther] = useState(false);
  const every: Every['every'] = other ? 'other' : read.every;
  // The day of each week and month, and the written form as it was left.
  const days = useRef<{ week?: number; month?: number }>({});
  const left = useRef<{ text: string; wrote: string } | null>(null);
  const time = 'time' in read ? read.time : '00:00';
  const on = 'on' in read ? read.on : undefined;
  const set = (value: string, typed?: boolean) => form.set('cron', value, typed ? 'cron' : undefined);
  const choose = (to: Every['every']) => {
    if (to === 'other') {
      setOther(true);
      if (left.current && cron === left.current.wrote) set(left.current.text);
      return;
    }
    setOther(false);
    if (read.every === to) return;
    if (read.every === 'week' || read.every === 'month') days.current[read.every] = read.on;
    const next = cronOf({ every: to, time: time || '00:00', on: (to === 'day' ? undefined : days.current[to]) ?? 1 });
    if (every === 'other') left.current = { text: cron, wrote: next };
    else if (left.current) left.current.wrote = next;
    set(next);
  };
  const alone = useAlone();
  if (alone) {
    return (
      <>
        {cron !== '' && <Said label={words.schedule.every}>{words.schedule[every]}</Said>}
        {(every === 'week' || every === 'month') && <Said label={words.schedule.on}>{every === 'week' ? words.schedule.weekdays[on ?? 1] : on}</Said>}
        {every !== 'other' && time !== '' && <Said label={words.schedule.at}>{time}</Said>}
        {cron !== '' && (
          <Said label={words.schedule.written} error={form.error('cron')}>
            <Data text={cron} />
          </Said>
        )}
      </>
    );
  }
  return (
    <>
      <Field label={words.schedule.every}>
        <Select
          value={every}
          options={(['day', 'week', 'month', 'other'] as const).map((v) => ({ value: v, label: words.schedule[v] }))}
          onChange={(e) => choose(e.target.value as Every['every'])}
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
          <Input type="time" value={time} onChange={(e) => e.target.value && set(cronOf({ every, time: e.target.value, on: on ?? 1 }), true)} onBlur={form.leftField} />
        </Field>
      )}
      {every === 'other' ? (
        <TextValue
          {...form.field('cron')}
          label={words.schedule.written}
          onSet={(value, typed) => {
            setOther(true);
            return form.set('cron', value, typed ? 'cron' : undefined);
          }}
        />
      ) : (
        cron !== '' && (
          <dl className="flow-form__facts">
            <dt className="automations__label">{words.schedule.written}</dt>
            <dd className="automations__data">{cron}</dd>
          </dl>
        )
      )}
      {every !== 'other' && form.error('cron') && <span className="flow-form__problem">{form.error('cron')}</span>}
      <NextRuns times={form.next?.[form.id]} />
    </>
  );
}

// The next three of a schedule, as the server counted them; “—” where it has
// none for what stands here. A flow that is read alone has no draft to count,
// and no row: its own page says its next run.
function NextRuns({ times }: { times?: string[] }) {
  return (
    <Said label={words.schedule.next}>
      {times?.length
        ? times.map((at) => (
            <time key={at} className="flow-form__line" dateTime={at}>
              <bdi dir="ltr">{zonedText(at)}</bdi>
            </time>
          ))
        : '—'}
    </Said>
  );
}

const TYPES = ['int', 'percent', 'duration', 'time', 'bool', 'choice', 'text'];

// A parameter's default, least or most, as its type is written.
function Typed({ type, label, ...rest }: { type: string; label: string; value: unknown; onSet: Write; onLeave: () => void; error?: string; values?: string[] }) {
  const { values, ...props } = rest;
  if (type === 'int' || type === 'percent') return <NumberValue {...props} label={label} />;
  if (type === 'duration') return <DurationValue {...props} label={label} />;
  if (type === 'bool') return <SwitchValue {...props} label={label} keepOff />;
  if (type === 'choice') return <ChoiceValue {...props} label={label} choices={(values ?? []).map((v) => ({ value: v, label: v }))} />;
  return <TextValue {...props} label={label} />;
}

// The type of a line: those there are, and what else stands there.
function TypeField({ value, error, onSet }: { value: unknown; error?: string; onSet: (type: string) => void }) {
  const known = typeof value === 'string' && TYPES.includes(value);
  if (useAlone()) {
    return value === undefined ? null : (
      <Said label={words.fieldOf.type} error={error}>
        {known ? words.edit.type[value] : written(value)}
      </Said>
    );
  }
  return (
    <Field label={words.fieldOf.type} error={error}>
      <Select
        value={known ? value : value === undefined ? '' : '?'}
        options={[
          ...(value === undefined ? [{ value: '', label: '—' }] : known ? [] : [{ value: '?', label: written(value) }]),
          ...TYPES.map((t) => ({ value: t, label: words.edit.type[t] })),
        ]}
        onChange={(e) => TYPES.includes(e.target.value) && onSet(e.target.value)}
      />
    </Field>
  );
}

// The parameters of the flow, or what a start takes: a line for each, with its
// label, type, default, least, most and values.
export function ParameterLines({ editor, list, of, path, onList }: { editor: Editor; list: 'parameters' | 'takes'; of: M[]; path: string; onList: (next: M[] | undefined, typed?: string) => RefusedCode | undefined }) {
  const names = of.map((p) => str(p.name));
  const lines = useLines();
  if (useAlone() && !of.length) return null;
  return (
    <fieldset className="flow-form__group" data-lines={lines.key}>
      <legend>{words.fieldOf[list]}</legend>
      {of.map((p, i) => {
        const name = str(p.name);
        const type = str(own(p, 'type'));
        const at = `${path}/${name}`;
        const controls = lineControls(p);
        const put = (field: string, value: unknown, typed?: boolean) =>
          onList(of.map((x, n) => (n === i ? withField(p, field, value) : x)), typed ? `${list}/${i}/${field}` : undefined);
        const bound = (field: string) => ({
          value: own(p, field),
          onSet: (value: unknown, typed?: boolean) => put(field, value, typed),
          onLeave: editor.leftField,
          error: wordAt(editor.problems, `${at}/${field}`),
        });
        const values = own(p, 'values');
        return (
          <div key={i} data-line className="flow-form__entry">
            <NameField label={words.fieldOf.name} value={name} taken={names} error={wordAt(editor.problems, at)} onName={(to) => put('name', to)} />
            <TextValue {...bound('label')} label={words.fieldOf.label} />
            <TypeField value={own(p, 'type')} error={wordAt(editor.problems, `${at}/type`)} onSet={(to) => put('type', to)} />
            <Typed {...bound('default')} type={type} label={words.fieldOf.default} values={Array.isArray(values) ? values.map(String) : []} />
            {controls.includes('least') && <Typed {...bound('least')} type={type} label={words.fieldOf.least} />}
            {controls.includes('most') && <Typed {...bound('most')} type={type === 'text' ? 'int' : type} label={words.fieldOf.most} />}
            {controls.includes('values') && <ListValue {...bound('values')} label={words.fieldOf.values} />}
            <Remove
              of={name}
              onClick={() => {
                onList(of.length > 1 ? of.filter((_, n) => n !== i) : undefined);
                lines.land(i);
              }}
            />
            <Left
              of={name}
              rows={leftOver(list === 'takes' ? 'take' : 'parameter', p, controls).map((field) => ({
                name: field,
                label: words.fieldOf[field] ?? field,
                value: p[field],
                error: wordAt(editor.problems, `${at}/${field}`),
                onRemove: () => put(field, undefined),
              }))}
            />
          </div>
        );
      })}
      <Add to={words.fieldOf[list]} onClick={() => onList([...of, { name: free('value', names), label: free('value', names), type: 'text', ...(list === 'parameters' ? { default: '' } : null) }])} />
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
      onList={(next, typed) => form.set('takes', next, typed)}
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
      onList={(next, typed) => editor.change((d) => setFlowField(d, 'parameters', next), typed && `flow:${typed}`)}
    />
  );
}
