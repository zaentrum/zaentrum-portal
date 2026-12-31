// A script step's form (R.C35): the commands it calls, its code with numbered
// lines and the problem at its line, and try.
import { Button, Field } from '@nalet/design-system';
import { Play } from 'lucide-react';
import { shown } from '../../lib/automations';
import { words } from '../../lib/automationsWords';
import { own } from '../../lib/flow/form';
import { pathOf } from '../../lib/forms';
import { codeProblem, codeText } from '../../lib/tryScript';
import { ScriptCode } from '../ScriptCode';
import { ListValue, useAlone, useTyped } from './fields';
import { refusal, type Form } from './form';

export function ScriptFields(form: Form) {
  const { id, entry, definition, palette } = form;
  const alone = useAlone();
  const code = codeText(own(entry, 'code'));
  // Those the installation hands over: the others aren't in its palette.
  const commands = palette?.services.flatMap((s) => s.commands.map((c) => c.name)) ?? [];
  // What the flow couldn't take stays as typed, with why.
  const { said, keep } = useTyped(code);
  const problem = codeProblem(form.problems, pathOf(definition, id));
  const word = said ?? problem?.word;
  const line = said === undefined ? problem?.line : undefined;
  const told = word === undefined ? '' : [line === undefined ? '' : words.reasonLine(line), word].filter(Boolean).join(' ');
  const field = (
    <ScriptCode
      value={code}
      readOnly={alone}
      at={line === undefined ? undefined : { line, word: word! }}
      onType={(text) => {
        const refused = form.set('code', text === '' ? undefined : text, 'code');
        keep(text, code, refused && refusal(refused, text));
      }}
      onLeave={form.leftField}
      onUndo={form.undo}
      onRedo={form.redo}
    />
  );
  return (
    <div className="flow-script">
      <ListValue {...form.field('calls')} label={words.fieldOf.calls} choices={commands} />
      <Field
        label={words.fieldOf.code}
        required={!alone}
        error={
          word === undefined ? undefined : (
            <>
              {/* The space is for the description a screen reader joins of both. */}
              {line !== undefined && <span className="flow-script__line">{words.reasonLine(line)}</span>}{' '}
              <span>{word}</span>
            </>
          )
        }
      >
        {field}
      </Field>
      <span role="status" className="automations__hidden">
        {told}
      </span>
      {said === undefined && problem?.details && (
        <details className="flow-script__details">
          <summary>{words.details}</summary>
          <pre tabIndex={0}>{shown(problem.details)}</pre>
        </details>
      )}
      <Button className="flow-script__try" variant="default" size="sm" leading={<Play aria-hidden size={14} />} onClick={() => form.onTry(id)}>
        {words.script.try}
      </Button>
    </div>
  );
}
