// The form of a selected start or step (R.C46), beside the flow: the fields of
// its kind (section Every field), each under its own word, what it holds that
// the form has no control for, its exits and its remark. A kind the platform
// doesn't run yet is read: its id, title, exits and remark are its own, what it
// uses besides is shown as the code has it.
import { useContext, useEffect, useState } from 'react';
import { Button, Facts, Field, Input, Select, Textarea, Tooltip } from '@nalet/design-system';
import { shown } from '../../lib/automations';
import { countText } from '../../lib/automationRuns';
import { words } from '../../lib/automationsWords';
import { exitsOf } from '../../lib/flow/drawing';
import { own, str, type M, type Note } from '../../lib/flow/form';
import { connect, disconnect, Refused as NotTaken, rename, scriptsNaming, setRemark } from '../../lib/flow/model';
import { fieldAt, LIST } from '../../lib/from';
import { codeOf, controlsOf, leftOver, levelOf, pathOf, runsNow } from '../../lib/forms';
import { answerKey, countedOf, type Paged } from '../../lib/runValues';
import { entryOfID } from '../../lib/steps';
import { kindWord, KindIcon } from '../FlowList';
import { Data } from '../parts';
import { refusal, within, type Editor, type Form } from './form';
import { ChoiceValue, DurationValue, Left, ListValue, NumberValue, Said, SwitchValue, TextValue, useAlone, useTyped, useUntaken, WantsRun } from './fields';
import { FactFields } from './factFields';
import { FailedFields, FlowFields } from './innerFields';
import { BranchFields, CaseFields, EndFields, FirstStep, Limit, ScheduleFields, TakesFields, TellFields, WaitFields } from './kinds';
import { ScriptFields } from './scriptFields';

export function StepForm(form: Form) {
  const { definition, id, entry, start, palette } = form;
  const kind = str(own(entry, 'kind'));
  const run = runsNow(entry, start, palette);
  const called = useCommand(form);
  const { controls, code } = controlsOf(entry, start, Boolean(called.command?.wait), palette);
  const over = leftOver(start ? 'start' : 'step', entry, [...controls, ...code]);
  const action = run && kind === 'action';
  // A step that calls: a command, or another automation.
  const calls = action || (run && !start && kind === 'flow');
  // What the entry holds that the form has no control for.
  const left = (
    <Left
      rows={over.map((name) => ({
        name,
        label: words.fieldOf[name] ?? name,
        value: entry[name],
        // Whether the command waits isn't known while its service is silent.
        ...(name === 'until-done' && called.unanswered ? null : { error: form.error(name), onRemove: () => void form.set(name, undefined) }),
      }))}
    />
  );
  // An action reads as figure 7 has it: id and title, the command, its inputs,
  // the exits, try again and limit, progress, the remark; a step of another
  // automation the same.
  return (
    <>
      <p className="flow-form__kind">
        <KindIcon kind={kind} start={start} /> {kindWord(kind, start)}
      </p>
      <div className="flow-form__row">
        <IdField {...form} />
        <TextValue {...form.field('title')} label={words.fieldOf.title} />
      </div>
      {!run && <CodeRest entry={entry} names={code} />}
      {action && <ActionFields {...form} {...called} />}
      {run && kind === 'choose' && <CaseFields {...form} />}
      {run && kind === 'each' && <EachFields {...form} />}
      {run && kind === 'parallel' && <BranchFields {...form} />}
      {run && kind === 'wait' && <WaitFields {...form} />}
      {run && (kind === 'tell' || kind === 'ask') && <TellFields {...form} />}
      {run && kind === 'ask' && <Limit {...form} />}
      {run && kind === 'end' && <EndFields {...form} />}
      {run && kind === 'schedule' && <ScheduleFields {...form} />}
      {run && (kind === 'hand' || (start && kind === 'flow')) && <TakesFields {...form} />}
      {run && kind === 'fact' && <FactFields form={form} before={false} />}
      {run && kind === 'failed' && <FailedFields {...form} />}
      {calls && !action && <FlowFields {...form} />}
      {run && kind === 'script' && <ScriptFields {...form} />}
      {!calls && left}
      {exitsOf(entry, start).length > 0 && <Exits {...form} />}
      {run && kind === 'each' && <Progress {...form} />}
      {calls && (
        <>
          <Retry {...form} />
          <DurationValue {...form.field('limit')} label={words.fieldOf.limit} />
          <Progress {...form} />
          {left}
        </>
      )}
      <Remark {...form} path={pathOf(definition, id)} />
    </>
  );
}

// The command an action names, as the palette has it. unanswered: its service
// didn't answer, or the palette hasn't been read, so nothing is known of it.
function useCommand({ entry, palette, silent }: Form) {
  const name = str(own(entry, 'command'));
  const service = palette?.services.find((s) => s.commands.some((c) => c.name === name));
  const command = service?.commands.find((c) => c.name === name);
  const unanswered = !command && (palette === null || silent.includes(name.split(' ', 1)[0]));
  return { name, service, command, unanswered };
}

// Another id is written into every connection, value and remark that names the
// step: once the field is left, and only where the name can be had.
function IdField({ definition, id, change, onRenamed }: Form) {
  const [kept, setKept] = useState({ of: id, typed: id });
  if (kept.of !== id) setKept({ of: id, typed: id });
  const typed = kept.of === id ? kept.typed : id;
  const setTyped = (value: string) => setKept({ of: id, typed: value });
  const [error, setError] = useState<string | undefined>();
  useUntaken(error !== undefined);
  if (useAlone()) {
    return (
      <Said label={words.fieldOf.id}>
        <Data text={id} />
      </Said>
    );
  }
  const take = () => {
    if (typed === id) return setError(undefined);
    try {
      rename(definition, id, typed);
    } catch (e) {
      if (!(e instanceof NotTaken)) throw e;
      return setError(refusal(e.code, typed));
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

// How many came of how many there are, or how many came where the command says
// no total; “—” where the last run doesn't say.
const pageText = (counted: Paged | null): string => {
  if (!counted) return '—';
  return counted.total === undefined ? countText(counted.entries) : words.edit.paged(countText(counted.entries), countText(counted.total));
};

// The command an action calls, its service and whether it changes anything, by
// the call; then its inputs, each by its declared type, and of a command with
// pages what the step's last run of it came to.
function ActionFields(form: Form & ReturnType<typeof useCommand>) {
  const { id, entry, name, service, command, unanswered } = form;
  const paged = command?.page;
  const wantsRun = useContext(WantsRun);
  useEffect(() => {
    if (paged) wantsRun();
  }, [paged, wantsRun]);
  const last = paged ? form.answers?.get(answerKey(id, name)) : undefined;
  const given = (own(entry, 'with') ?? {}) as M;
  const declared = command?.inputs ?? [];
  const other = Object.keys(given).filter((k) => !declared.some((i) => i.name === k));
  const setInput = (input: string) => (value: unknown, typed?: boolean) => form.set('with', within(given, input, value), typed ? `with/${input}` : undefined);
  const props = (input: string) => ({
    label: input,
    value: own(given, input),
    onSet: setInput(input),
    onLeave: form.leftField,
    error: form.error(`with/${input}`),
    values: () => form.values(fieldAt.input(input)),
  });
  // Said of the service: it didn't answer. While the palette is being read
  // first, nothing is said yet.
  const noAnswer = unanswered && (form.silent.includes(name.split(' ', 1)[0]) || form.unread);
  // Read alone, the inputs that stand there and no others.
  const inputs = (useAlone() ? 0 : declared.length) > 0 || Object.keys(given).length > 0 || !!paged;
  return (
    <>
      <Facts
        items={[
          {
            id: 'command',
            name: words.fieldOf.command,
            value: (
              // The command, what is said of it and what may be done: apart.
              <span className="flow-form__said">
                {command?.summary ? (
                  <Tooltip content={shown(command.summary)}>
                    <Data text={name} />
                  </Tooltip>
                ) : (
                  <Data text={name} />
                )}
                {noAnswer ? (
                  <>
                    <span className="flow-form__problem">{words.problem['no-answer']}</span>
                    <Button variant="ghost" size="sm" loading={form.asking} onClick={form.askAgain}>
                      {words.tryAgain}
                    </Button>
                  </>
                ) : (
                  !unanswered && form.error('command') && <span className="flow-form__problem">{form.error('command')}</span>
                )}
              </span>
            ),
          },
          ...(service ? [{ id: 'service', name: words.approve.service, value: <Data text={service.title || service.service} /> }] : []),
          ...(command ? [{ id: 'changes', name: words.approve.changes, value: command.changes ? words.approve.yes : words.approve.no }] : []),
        ]}
      />
      {inputs && (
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
          {/* What the command no longer declares can only be taken out; what a
              service that didn't answer declares isn't known, and stays. */}
          <Left
            of={words.fieldOf.with}
            rows={
              unanswered
                ? Object.keys(given).map((k) => ({ name: k, label: k, value: given[k] }))
                : other.map((k) => ({ name: k, label: k, value: given[k], error: form.error(`with/${k}`), onRemove: () => void setInput(k)(undefined) }))
            }
          />
          {paged && <Said label={words.fieldOf.page}>{pageText(last ? countedOf(last, paged) : null)}</Said>}
        </fieldset>
      )}
      {command?.wait && <SwitchValue {...form.field('until-done')} label={words.fieldOf['until-done']} />}
    </>
  );
}

// A for each: its list, with what the last run got of it where the list is the
// answer of a command with pages, how many at once and at most, what a failure
// does, what each item keeps and the step it begins with.
function EachFields(form: Form) {
  const { definition, entry, palette, answers } = form;
  const head = LIST.exec(str(own(entry, 'in')))?.[1];
  const source = head === undefined ? undefined : entryOfID(definition, head)?.entry;
  const name = str(own(source, 'command'));
  const paged = own(source, 'kind') === 'action' ? palette?.services.flatMap((s) => s.commands).find((c) => c.name === name)?.page : undefined;
  const wantsRun = useContext(WantsRun);
  useEffect(() => {
    if (paged) wantsRun();
  }, [paged, wantsRun]);
  const last = paged && head !== undefined ? answers?.get(answerKey(head, name)) : undefined;
  return (
    <>
      <div className="flow-form__row">
        <TextValue {...form.field('in', true)} label={words.fieldOf.in} required />
        {paged && <Said label={words.fieldOf.page}>{pageText(last ? countedOf(last, paged) : null)}</Said>}
      </div>
      <div className="flow-form__row">
        <NumberValue {...form.field('at-once', true)} label={words.fieldOf['at-once']} />
        <NumberValue {...form.field('most', true)} label={words.fieldOf.most} />
      </div>
      <ChoiceValue
        {...form.field('on-failure')}
        label={words.fieldOf['on-failure']}
        unset="stop"
        choices={[
          { value: 'stop', label: words.fieldOf.stop },
          { value: 'go-on', label: words.fieldOf['go-on'] },
        ]}
      />
      <TextValue {...form.field('gives', true)} label={words.fieldOf.gives} />
      <FirstStep form={form} holder={entry} />
    </>
  );
}

// How far the step is: how many are done, of how many.
function Progress(form: Form) {
  const { entry } = form;
  const progress = (own(entry, 'progress') ?? {}) as M;
  const field = (name: 'done' | 'of') => ({
    value: own(progress, name),
    onLeave: form.leftField,
    error: form.error(`progress/${name}`),
    onSet: (value: unknown, typed?: boolean) => form.set('progress', within(progress, name, value), typed ? `progress/${name}` : undefined),
    values: () => form.values(fieldAt.progress(name)),
  });
  if (useAlone() && !own(entry, 'progress')) return null;
  return (
    <fieldset className="flow-form__group">
      <legend>{words.fieldOf.progress}</legend>
      <div className="flow-form__row">
        <TextValue scalar {...field('done')} label={words.fieldOf.done} />
        <TextValue scalar {...field('of')} label={words.fieldOf.of} />
      </div>
      {form.error('progress') && <span className="flow-form__problem">{form.error('progress')}</span>}
    </fieldset>
  );
}

function Retry(form: Form) {
  const retry = (own(form.entry, 'retry') ?? {}) as M;
  const field = (name: string) => ({
    value: own(retry, name),
    onLeave: form.leftField,
    error: form.error(`retry/${name}`),
    onSet: (value: unknown, typed?: boolean) => form.set('retry', within(retry, name, value), typed ? `retry/${name}` : undefined),
  });
  if (useAlone() && !own(form.entry, 'retry')) return null;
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
  const alone = useAlone();
  return (
    <fieldset className="flow-form__group">
      <legend>{words.edit.exits}</legend>
      <div className="flow-form__row flow-form__row--exits">
      {exitsOf(entry, start).map((exit) => {
        const label = words.exit[exit.name] ?? exit.name;
        const at = exit.id.startsWith('case:') ? `cases/${exit.name}/next` : exit.id;
        const known = level.some((s) => s.id === exit.to);
        if (alone) {
          return (
            <Said key={exit.id} label={label} error={error(at)}>
              {exit.to === undefined ? '—' : <Data text={level.find((s) => s.id === exit.to)?.title ?? exit.to} />}
            </Said>
          );
        }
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
  const { typed, said, keep } = useTyped(text);
  if (useAlone()) {
    return text === '' ? null : (
      <Said className="flow-form__remark" label={words.fieldOf.remark}>
        <Data text={text} />
      </Said>
    );
  }
  return (
    <Field className="flow-form__remark" label={words.fieldOf.remark} error={said}>
      <Textarea
        rows={3}
        value={typed}
        onChange={(e) => {
          const now = e.target.value;
          const lines = now.split('\n');
          const beside = note?.above === undefined && note?.beside !== undefined && lines.length === 1;
          const code = change(
            (d) => setRemark(d, path, now === '' ? undefined : beside ? { beside: now } : { above: lines }),
            `remark:${path}`,
          );
          keep(now, text, code && refusal(code, now));
        }}
        onBlur={leftField}
      />
    </Field>
  );
}

function CodeRest({ entry, names }: { entry: M; names: string[] }) {
  const code = codeOf(entry, names);
  return code ? (
    <pre className="flow-form__code" tabIndex={0} aria-label={words.fieldOf.code}>
      {code}
    </pre>
  ) : null;
}
