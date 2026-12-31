// The field for an answer, in the card or the row of a test's step (R.C51): at a
// step that wasn't called, and at one whose answer was taken. What is typed is
// held by step while the page is open.
import { createContext, useContext } from 'react';
import { Field, Select, Textarea } from '@nalet/design-system';
import { reasonWord, type StepRow } from '../lib/automationRuns';
import {
  REASONS,
  answerable,
  callTyped,
  callsAnswer,
  exitsOf,
  factAnswer,
  fieldKey,
  jsonAnswer,
  sameStep,
  unmet,
  type Answerable,
  type HeldAnswer,
} from '../lib/automationTest';
import { words } from '../lib/automationsWords';
import { factOf, fieldsOfFact } from '../lib/factForm';
import type { Definition } from '../lib/flow/form';
import type { Palette } from '../lib/palette';
import { FactField } from './FactField';
import { keep, useHeld } from './testHeld';

// Of a test's page: where what is typed is held, and the flow that was tested.
export interface Tested {
  held: string;
  definition: Definition | null;
  palette: Palette | null;
  // The test whose page it is, '' in the form.
  run: string;
}

export const TestOf = createContext<Tested | null>(null);

// rows are those of the time the step began, the newest first.
export function TestAnswer({ rows, place }: { rows: StepRow[]; place: number }) {
  const test = useContext(TestOf);
  if (!test) return null;
  const what = answerable(rows, place, test.definition);
  return what && <Answer key={rows[place].step} test={test} step={rows[place].step} path={rows[place].path} what={what} />;
}

export function Answer({ test, step, path, what }: { test: Tested; step: string; path: string; what: Answerable }) {
  const held = useHeld(test.held).answers[step];
  // What was typed for another step of this id is none of this one's.
  const mine = held && sameStep(held.of, what.of) ? held : undefined;
  const typed = mine?.typed ?? {};
  const set = (answer: HeldAnswer) => keep(test.held, (now) => ({ answers: { ...now.answers, [step]: answer } }));

  if (what.form === 'exit') {
    return (
      <Field label={words.test.answer}>
        <Select
          value={typed.exit ?? ''}
          options={[{ value: '', label: '—' }, ...exitsOf('ask').map((exit) => ({ value: exit, label: words.exit[exit] }))]}
          onChange={(e) => set(jsonAnswer(what.of, { exit: e.target.value }))}
        />
      </Field>
    );
  }
  if (what.form === 'call') {
    const call = callTyped(typed, what.index);
    const type = (name: string, value: string) =>
      set(callsAnswer(what.of, { ...typed, [`${what.index}.${name}`]: value }, test.run ? { run: test.run, path } : (mine?.at ?? { run: '', path })));
    return (
      <>
        <Exit exits={exitsOf('call')} exit={call.exit} reason={call.reason} onExit={(exit) => type('exit', exit)} onReason={(reason) => type('reason', reason)} />
        {!call.exit && <JSONField value={call.text} error={mine?.unsent?.calls.includes(what.index) ? words.test.unsent : undefined} onTyped={(text) => type('text', text)} />}
      </>
    );
  }
  if (what.form === 'fact') {
    const fields = fieldsOfFact(factOf(test.palette, what.of.fact));
    const type = (next: Record<string, string>) => set(fields.length ? factAnswer(what.of, fields, next) : jsonAnswer(what.of, next));
    // Where what is typed isn't what the wait waits for: at its field, else at
    // the first there is.
    const not = unmet(what.given, mine?.wire ?? null);
    const nowhere = not.some((p) => !fields.some((f) => f.path === p));
    return (
      <>
        <Exit exits={exitsOf('wait')} exit={typed.exit ?? ''} reason="" onExit={(exit) => type({ ...typed, exit })} />
        {typed.exit ? null : fields.length === 0 ? (
          <JSONField value={typed.text ?? ''} error={not.length ? words.test.where : undefined} onTyped={(text) => type({ ...typed, text })} />
        ) : (
          <fieldset className="automations__factanswer">
            <legend className="automations__label">{words.test.answer}</legend>
            {fields.map((field, i) => (
              <FactField
                key={field.path}
                field={field}
                value={typed[fieldKey(field.path)] ?? ''}
                error={not.includes(field.path) || (i === 0 && nowhere) ? words.test.where : undefined}
                onTyped={(v) => type({ ...typed, [fieldKey(field.path)]: v })}
              />
            ))}
          </fieldset>
        )}
      </>
    );
  }
  const type = (next: Record<string, string>) => set(jsonAnswer(what.of, next));
  return (
    <>
      <Exit
        exits={exitsOf(what.of.kind)}
        exit={typed.exit ?? ''}
        reason={typed.reason ?? ''}
        onExit={(exit) => type({ ...typed, exit })}
        onReason={(reason) => type({ ...typed, reason })}
      />
      {!typed.exit && <JSONField value={typed.text ?? ''} onTyped={(text) => type({ ...typed, text })} />}
    </>
  );
}

interface ExitProps {
  exits: string[];
  exit: string;
  reason: string;
  onExit: (exit: string) => void;
  onReason?: (reason: string) => void;
}

// The exit a step ends by: the answered one first, and of a failure its reason.
function Exit({ exits, exit, reason, onExit, onReason }: ExitProps) {
  return (
    <>
      <Field label={words.test.exit}>
        <Select value={exit} options={[{ value: '', label: words.exit.next }, ...exits.map((e) => ({ value: e, label: words.exit[e] }))]} onChange={(e) => onExit(e.target.value)} />
      </Field>
      {exit === 'failed' && onReason && (
        <Field label={words.run.reason}>
          <Select value={reason || REASONS[0]} options={REASONS.map((r) => ({ value: r, label: reasonWord(r) }))} onChange={(e) => onReason(e.target.value)} />
        </Field>
      )}
    </>
  );
}

// An answer as JSON, its form checked as it is typed. error: what stands
// against one that has its form.
function JSONField({ value, error, onTyped }: { value: string; error?: string; onTyped: (text: string) => void }) {
  const wrong = value.trim() !== '' && jsonAnswer({ kind: '', command: '', flow: '', fact: '' }, { text: value }).wrong;
  return (
    <Field label={words.test.answer} error={wrong ? words.problem.form : error}>
      <Textarea rows={3} value={value} spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={(e) => onTyped(e.target.value)} />
    </Field>
  );
}
