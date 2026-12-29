// The form of a selected start or step (R.C46), beside the flow: the fields of
// its kind (section Every field), each under its own word, its exits and its
// remark. A kind the platform doesn't run yet is read: its id, title, exits and
// remark are its own, the rest is shown as the code has it.
import { useState } from 'react';
import { Facts, Field, IconButton, Input, Select, Textarea, Tooltip } from '@nalet/design-system';
import { X } from 'lucide-react';
import { shown, valueText } from '../../lib/automations';
import { words } from '../../lib/automationsWords';
import { exitsOf } from '../../lib/flow/drawing';
import { own, str, type M, type Note } from '../../lib/flow/form';
import { connect, disconnect, rename, scriptsNaming, setRemark } from '../../lib/flow/model';
import { fieldAt, valuesFor } from '../../lib/from';
import { codeOf, levelOf, pathOf } from '../../lib/forms';
import { kindWord, KindIcon } from '../FlowList';
import { Data } from '../parts';
import type { Editor, Form } from './form';
import { ChoiceValue, DurationValue, ListValue, NumberValue, SwitchValue, TextValue } from './fields';
import { CaseFields, EndFields, ScheduleFields, TakesFields, TellFields, WaitFields } from './kinds';

export function StepForm(form: Form) {
  const { definition, id, entry, start } = form;
  const kind = str(own(entry, 'kind'));
  const run = runs(kind, start, entry);
  return (
    <div className="flow-form">
      <p className="flow-form__kind">
        <KindIcon kind={kind} start={start} /> {kindWord(kind, start)}
      </p>
      <div className="flow-form__row">
        <IdField {...form} />
        <TextValue {...form.field('title')} label={words.fieldOf.title} />
      </div>
      {!run && <CodeRest entry={entry} />}
      {run && kind === 'action' && <ActionFields {...form} />}
      {run && kind === 'choose' && <CaseFields {...form} />}
      {run && kind === 'wait' && <WaitFields {...form} />}
      {run && kind === 'tell' && <TellFields {...form} />}
      {run && kind === 'end' && <EndFields {...form} />}
      {run && kind === 'schedule' && <ScheduleFields {...form} />}
      {run && kind === 'hand' && <TakesFields {...form} />}
      {exitsOf(entry, start).length > 0 && <Exits {...form} />}
      <Remark {...form} path={pathOf(definition, id)} />
    </div>
  );
}

// The kinds with a form of their own: those this platform runs.
const runs = (kind: string, start: boolean, entry: M): boolean =>
  start ? kind === 'hand' || kind === 'schedule' : ['action', 'choose', 'tell', 'end'].includes(kind) || (kind === 'wait' && !Object.hasOwn(entry, 'fact'));

// Another id is written into every connection, value and remark that names the
// step: once the field is left, and only where the name can be had.
function IdField({ definition, id, change, onRenamed }: Form) {
  const [kept, setKept] = useState({ of: id, typed: id });
  if (kept.of !== id) setKept({ of: id, typed: id });
  const typed = kept.of === id ? kept.typed : id;
  const setTyped = (value: string) => setKept({ of: id, typed: value });
  const [error, setError] = useState<string | undefined>();
  const take = () => {
    if (typed === id) return setError(undefined);
    try {
      rename(definition, id, typed);
    } catch (e) {
      const code = (e as { code?: string }).code;
      return setError(code === 'twice' ? words.nameTaken : words.problem.name);
    }
    setError(undefined);
    change((d) => rename(d, id, typed));
    onRenamed(typed);
  };
  const scripts = scriptsNaming(definition, id);
  return (
    <Field label={words.fieldOf.id} error={error} hint={scripts.length ? `${words.kindOf.script}: ${scripts.join(', ')}` : undefined}>
      <Input
        value={typed}
        onChange={(e) => {
          setTyped(e.target.value);
          setError(undefined);
        }}
        onBlur={take}
        onKeyDown={(e) => e.key === 'Enter' && take()}
      />
    </Field>
  );
}

// The command an action calls, its service and whether it changes anything, by
// the call; then its inputs, each by its declared type.
function ActionFields(form: Form) {
  const { definition, id, entry, palette } = form;
  const name = str(own(entry, 'command'));
  const service = palette?.services.find((s) => s.commands.some((c) => c.name === name));
  const command = service?.commands.find((c) => c.name === name);
  const given = (own(entry, 'with') ?? {}) as M;
  const declared = command?.inputs ?? [];
  const other = Object.keys(given).filter((k) => !declared.some((i) => i.name === k));
  const setInput = (input: string) => (value: unknown) => {
    const next = { ...given };
    if (value === undefined) delete next[input];
    else next[input] = value;
    form.set('with', Object.keys(next).length ? next : undefined, `with/${input}`);
  };
  const props = (input: string) => ({
    label: input,
    value: own(given, input),
    onSet: setInput(input),
    onLeave: form.leftField,
    error: form.error(`with/${input}`),
    values: () => valuesFor(definition, id, fieldAt.input(input), palette),
  });
  return (
    <>
      <Facts
        items={[
          {
            id: 'command',
            name: words.fieldOf.command,
            value: (
              <>
                {command?.summary ? (
                  <Tooltip content={shown(command.summary)}>
                    <Data text={name} />
                  </Tooltip>
                ) : (
                  <Data text={name} />
                )}
                {form.error('command') && <span className="flow-form__problem">{form.error('command')}</span>}
              </>
            ),
          },
          ...(service ? [{ id: 'service', name: words.approve.service, value: <Data text={service.title || service.service} /> }] : []),
          ...(command ? [{ id: 'changes', name: words.approve.changes, value: command.changes ? words.approve.yes : words.approve.no }] : []),
        ]}
      />
      {(declared.length > 0 || other.length > 0) && (
        <fieldset className="flow-form__group">
          <legend>{words.fieldOf.with}</legend>
          {declared.map((i) => {
            const common = { ...props(i.name), required: i.required };
            if (i.values?.length && i.type !== 'list') return <ChoiceValue key={i.name} {...common} choices={i.values.map((v) => ({ value: v, label: v }))} />;
            if (i.type === 'int') return <NumberValue key={i.name} {...common} />;
            if (i.type === 'bool') return <SwitchValue key={i.name} {...common} keepOff />;
            if (i.type === 'list') return <ListValue key={i.name} {...common} choices={i.values?.length ? i.values : undefined} />;
            return <TextValue key={i.name} {...common} />;
          })}
          {/* What the command no longer declares can only be taken out. */}
          {other.map((k) => (
            <div key={k} className="flow-form__gone">
              <span className="automations__label">{k}</span>
              <code className="automations__data automations__exact">{valueText(given[k])}</code>
              {form.error(`with/${k}`) && <span className="flow-form__problem">{form.error(`with/${k}`)}</span>}
              <IconButton label={`${k}: ${words.action.remove}`} size="sm" onClick={() => setInput(k)(undefined)}>
                <X aria-hidden size={14} />
              </IconButton>
            </div>
          ))}
        </fieldset>
      )}
      {command?.wait && <SwitchValue {...form.field('until-done')} label={words.fieldOf['until-done']} />}
      <Retry {...form} />
      <DurationValue {...form.field('limit')} label={words.fieldOf.limit} />
    </>
  );
}

function Retry(form: Form) {
  const retry = (own(form.entry, 'retry') ?? {}) as M;
  const field = (name: string) => ({
    value: own(retry, name),
    onLeave: form.leftField,
    error: form.error(`retry/${name}`),
    onSet: (value: unknown) => {
      const next = { ...retry };
      if (value === undefined) delete next[name];
      else next[name] = value;
      form.set('retry', Object.keys(next).length ? next : undefined, `retry/${name}`);
    },
  });
  return (
    <fieldset className="flow-form__group">
      <legend>{words.fieldOf.retry}</legend>
      <div className="flow-form__row">
        <NumberValue {...field('times')} label={words.fieldOf.times} />
        <DurationValue {...field('wait')} label={words.fieldOf.wait} />
        <DurationValue {...field('longest')} label={words.fieldOf.longest} />
      </div>
    </fieldset>
  );
}

// A select for each exit, with the steps of the same level, “—” and new step.
function Exits({ definition, id, entry, start, change, onNewStep, error }: Form) {
  const level = levelOf(definition, id);
  return (
    <fieldset className="flow-form__group">
      <legend>{words.edit.exits}</legend>
      <div className="flow-form__row">
      {exitsOf(entry, start).map((exit) => {
        const label = words.exit[exit.name] ?? exit.name;
        const at = exit.id.startsWith('case:') ? `cases/${exit.name}/next` : exit.id;
        const known = level.some((s) => s.id === exit.to);
        return (
          <Field key={exit.id} label={label} error={error(at)}>
            <Select
              value={exit.to ?? ''}
              onChange={(e) => {
                const to = e.target.value;
                if (to === '+') onNewStep(exit.id);
                else if (to === '') change((d) => disconnect(d, id, exit.id));
                else change((d) => connect(d, id, exit.id, to));
              }}
            >
              <option value="">—</option>
              {level.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.title}
                </option>
              ))}
              {/* An exit that leads where the code says, gone or of another level. */}
              {exit.to !== undefined && !known && <option value={exit.to}>{exit.to}</option>}
              <option value="+">{words.edit.newStep}</option>
            </Select>
          </Field>
        );
      })}
      </div>
    </fieldset>
  );
}

// The lines above the entry, as its remark.
export function Remark({ definition, path, change, leftField }: Editor & { path: string }) {
  const note = own(own(definition, 'notes'), path) as Note | undefined;
  const text = [...(note?.above ?? []), ...(note?.beside === undefined ? [] : [note.beside])].join('\n');
  const [typed, setTyped] = useState({ of: text, typed: text });
  if (typed.of !== text) setTyped({ of: text, typed: text });
  return (
    <Field label={words.fieldOf.remark}>
      <Textarea
        rows={3}
        value={typed.typed}
        onChange={(e) => {
          const now = e.target.value;
          const lines = now.split('\n');
          const beside = note?.above === undefined && note?.beside !== undefined && lines.length === 1;
          change(
            (d) => setRemark(d, path, now === '' ? undefined : beside ? { beside: now } : { above: lines }),
            `remark:${path}`,
          );
          setTyped({ of: text, typed: now });
        }}
        onBlur={leftField}
      />
    </Field>
  );
}

function CodeRest({ entry }: { entry: M }) {
  const code = codeOf(entry);
  return code ? (
    <pre className="flow-form__code" tabIndex={0} aria-label={words.fieldOf.code}>
      {code}
    </pre>
  ) : null;
}
