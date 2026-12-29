// The flow's own form (R.C46), opened at a press on the title: its title,
// whether it fills the library, how many runs stand side by side, its
// parameters and its remark, and what else it holds, to be taken out.
import { words } from '../../lib/automationsWords';
import { own, type M } from '../../lib/flow/form';
import { setFlowField } from '../../lib/flow/model';
import { FLOW_CONTROLS, leftOver } from '../../lib/forms';
import { flowField, wordAt, type Editor } from './form';
import { Left, NumberValue, SwitchValue, TextValue } from './fields';
import { FlowParameters } from './kinds';
import { Remark } from './StepForm';

export function FlowForm(editor: Editor) {
  const runs = (own(editor.definition, 'runs') ?? {}) as M;
  return (
    <>
      <TextValue {...flowField(editor, 'title')} label={words.fieldOf.title} required />
      <SwitchValue {...flowField(editor, 'fills')} label={words.fieldOf.fills} />
      <NumberValue
        label={words.fieldOf.runs}
        value={own(runs, 'at-once')}
        onLeave={editor.leftField}
        onSet={(value, typed) => editor.change((d) => setFlowField(d, 'runs', value === undefined ? undefined : { 'at-once': value }), typed ? 'flow:runs' : undefined)}
      />
      <FlowParameters {...editor} />
      <Left
        rows={leftOver('flow', editor.definition, FLOW_CONTROLS).map((name) => ({
          name,
          label: words.fieldOf[name] ?? name,
          value: editor.definition[name],
          error: wordAt(editor.problems, name),
          onRemove: () => void editor.change((d) => setFlowField(d, name, undefined)),
        }))}
      />
      <Remark {...editor} path="flow" />
    </>
  );
}
