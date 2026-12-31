// A step that runs another automation (R.C48) and a start by a failure (R.C50):
// the automation, chosen by its title and full name, with its inputs, and the
// automations whose failure starts a run.
import { durationOf, shown, type List } from '../../lib/automations';
import { words } from '../../lib/automationsWords';
import { own, str, type M } from '../../lib/flow/form';
import { setField } from '../../lib/flow/model';
import { fieldAt } from '../../lib/from';
import { givenProblem } from '../../lib/forms';
import { offered, type PaletteAutomation, type PaletteTake } from '../../lib/palette';
import { Data, FullName, useLoad } from '../parts';
import { within, type Form, type Write } from './form';
import { ChoiceValue, DurationValue, Left, ListValue, NumberValue, SwitchValue, TextValue, useAlone } from './fields';

const labelOf = (a: PaletteAutomation) => (a.title ? `${shown(a.title)} (${a.name})` : a.name);

export function FlowFields(form: Form) {
  const { id, entry, palette, self } = form;
  const name = str(own(entry, 'flow'));
  const all = palette?.automations ?? [];
  // What the version of it that is approved now takes; unknown where it isn't
  // approved, or while the palette isn't read.
  const known = all.find((a) => a.name === name);
  const choices = (palette ? offered(palette, self) : []).map((a) => ({ value: a.name, label: labelOf(a) }));
  // What stands there and isn't offered stays, to be seen and changed.
  if (name && !choices.some((c) => c.value === name)) choices.push({ value: name, label: known ? labelOf(known) : name });
  const given = (own(entry, 'with') ?? {}) as M;
  const takes = known?.takes ?? [];
  const other = Object.keys(given).filter((k) => !takes.some((t) => t.name === k));
  const setInput = (input: string) => (value: unknown, typed?: boolean) => form.set('with', within(given, input, value), typed ? `with/${input}` : undefined);
  const alone = useAlone();
  return (
    <>
      <ChoiceValue
        label={words.fieldOf.flow}
        required
        value={own(entry, 'flow')}
        error={form.error('flow')}
        onLeave={form.leftField}
        choices={choices}
        onSet={(to) => {
          const next = all.find((a) => a.name === to);
          // One step: the inputs the other one doesn't take go with the choice,
          // and one undo brings both back.
          return form.change((d) => {
            const chosen = setField(d, id, 'flow', to);
            if (!next || !Object.keys(given).length) return chosen;
            const kept = Object.fromEntries(Object.entries(given).filter(([k]) => next.takes.some((t) => t.name === k)));
            return setField(chosen, id, 'with', Object.keys(kept).length ? kept : undefined);
          });
        }}
      />
      {((takes.length > 0 && !alone) || Object.keys(given).length > 0) && (
        <fieldset className="flow-form__group">
          <legend>{words.fieldOf.with}</legend>
          {takes.map((take) => (
            <TakeField key={take.name} form={form} take={take} value={own(given, take.name)} onSet={setInput(take.name)} />
          ))}
          {/* What it no longer takes can only be taken out; where what it takes
              isn't known, the inputs stay. */}
          <Left
            of={words.fieldOf.with}
            rows={
              known
                ? other.map((k) => ({ name: k, label: k, value: given[k], error: form.error(`with/${k}`), onRemove: () => void setInput(k)(undefined) }))
                : Object.keys(given).map((k) => ({ name: k, label: k, value: given[k], error: form.error(`with/${k}`) }))
            }
          />
        </fieldset>
      )}
    </>
  );
}

// One input, by the type its declaration has. A needed one is one without a
// default; a default stands in the field, and nothing is written for it.
function TakeField({ form, take, value, onSet }: { form: Form; take: PaletteTake; value: unknown; onSet: Write }) {
  const problem = givenProblem(take, value);
  const fallback = take.default;
  const common = {
    label: take.label || take.name,
    value,
    onSet,
    onLeave: form.leftField,
    error: form.error(`with/${take.name}`) ?? (problem && words.problem[problem]),
    required: !Object.hasOwn(take, 'default'),
    values: () => form.values(fieldAt.input(take.name)),
  };
  const written = fallback === undefined || fallback === null ? undefined : String(fallback);
  switch (take.type) {
    case 'int':
    case 'percent':
      return <NumberValue {...common} unset={written} />;
    case 'bool':
      return <SwitchValue {...common} keepOff unset={fallback === true} />;
    case 'choice':
      return <ChoiceValue {...common} unset={written} choices={(take.values ?? []).map((v) => ({ value: v, label: v }))} />;
    case 'duration':
      return <DurationValue {...common} unset={durationOf(fallback) ?? undefined} />;
    default:
      return <TextValue {...common} unset={written} />;
  }
}

// The automations whose failure starts a run: one, several, or any where none is
// chosen.
export function FailedFields(form: Form) {
  const { self, entry } = form;
  const { data, problem } = useLoad<List>('/automations');
  const rows = (data?.automations ?? []).filter((a) => a.name !== self && a.state !== 'removed');
  // Until the list is read, those chosen are all there is to choose.
  const of = own(entry, 'of');
  const chosen = Array.isArray(of) ? of.filter((x): x is string => typeof x === 'string') : [];
  return (
    <ListValue
      {...form.field('of')}
      label={words.fieldOf.automations}
      // Where the list can't be read, a name each, to be typed.
      choices={data ? rows.map((a) => a.name) : problem ? undefined : chosen}
      named={(name) => {
        const title = rows.find((a) => a.name === name)?.title;
        return (
          <span className="automations__titled">
            {title && <Data text={title} />}
            <FullName name={name} />
          </span>
        );
      }}
    />
  );
}
