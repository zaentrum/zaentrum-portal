// The flow's own form (R.C46), opened at a press on the title: its title,
// whether it fills the library, how many runs stand side by side, its
// parameters and its remark.
import { words } from '../../lib/automationsWords';
import { own, type M } from '../../lib/flow/form';
import { setFlowField } from '../../lib/flow/model';
import { flowField, type Editor } from './form';
import { NumberValue, SwitchValue, TextValue } from './fields';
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
        onSet={(value) => editor.change((d) => setFlowField(d, 'runs', value === undefined ? undefined : { 'at-once': value }), 'flow:runs')}
      />
      <FlowParameters {...editor} />
      <Remark {...editor} path="flow" />
    </>
  );
}
