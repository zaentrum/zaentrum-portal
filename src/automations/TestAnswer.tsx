// The field for an answer, in the card or the row of a test's step (R.C51): at a
// step that wasn't called, and at one whose answer was taken. What is typed is
// held by step while the page is open.
import { createContext, useContext } from 'react';
import { Field, Select, Textarea } from '@nalet/design-system';
import type { StepRow } from '../lib/automationRuns';
import { answerable, callsAnswer, exitAnswer, factAnswer, jsonAnswer, type Answerable, type HeldAnswer } from '../lib/automationTest';
import { words } from '../lib/automationsWords';
import { factOf, fieldsOfFact } from '../lib/factForm';
import type { Definition } from '../lib/flow/form';
import type { Palette } from '../lib/palette';
import { FactField } from './Test';
import { keep, useHeld } from './testHeld';

// Of a test's page: where what is typed is held, and the flow that was tested.
export interface Tested {
  held: string;
  definition: Definition | null;
  palette: Palette | null;
}

export const TestOf = createContext<Tested | null>(null);

// rows are those of the time the step began, the newest first.
export function TestAnswer({ rows, place }: { rows: StepRow[]; place: number }) {
  const test = useContext(TestOf);
  if (!test) return null;
  const what = answerable(rows, place, test.definition);
  return what && <Answer key={rows[place].step} test={test} step={rows[place].step} what={what} />;
}

function Answer({ test, step, what }: { test: Tested; step: string; what: Answerable }) {
  const typed = useHeld(test.held).answers[step]?.typed ?? {};
  const set = (answer: HeldAnswer) => keep(test.held, (now) => ({ answers: { ...now.answers, [step]: answer } }));

  if (what.form === 'exit') {
    return (
      <Field label={words.test.answer}>
        <Select
          value={typed.exit ?? ''}
          options={[{ value: '', label: '—' }, ...['yes', 'no', 'late'].map((exit) => ({ value: exit, label: words.exit[exit] }))]}
          onChange={(e) => set(exitAnswer(e.target.value))}
        />
      </Field>
    );
  }
  if (what.form === 'call') {
    return <JSONField value={typed[what.index] ?? ''} onTyped={(text) => set(callsAnswer(what.asks, { ...typed, [what.index]: text }))} />;
  }
  if (what.form === 'fact') {
    const fields = fieldsOfFact(factOf(test.palette, what.fact));
    if (fields.length === 0) return <JSONField value={typed.text ?? ''} onTyped={(text) => set(jsonAnswer('wait', text))} />;
    return (
      <fieldset className="automations__factanswer">
        <legend className="automations__label">{words.test.answer}</legend>
        {fields.map((field) => (
          <FactField key={field.path} field={field} value={typed[field.path] ?? ''} onTyped={(v) => set(factAnswer(fields, { ...typed, [field.path]: v }))} />
        ))}
      </fieldset>
    );
  }
  return <JSONField value={typed.text ?? ''} onTyped={(text) => set(jsonAnswer(what.kind, text))} />;
}

// An answer as JSON, its form checked as it is typed.
function JSONField({ value, onTyped }: { value: string; onTyped: (text: string) => void }) {
  const wrong = value.trim() !== '' && jsonAnswer('', value).wrong;
  return (
    <Field label={words.test.answer} error={wrong ? words.problem.form : undefined}>
      <Textarea rows={3} value={value} spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={(e) => onTyped(e.target.value)} />
    </Field>
  );
}
