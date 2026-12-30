// The form of a start by a fact and of a wait for one (R.C49): the fact, among
// those on offer by their service, and a line of where for each field with its
// values. A start takes fixed values alone, a wait those from before too.
import { Field, Select } from '@nalet/design-system';
import { words } from '../../lib/automationsWords';
import { asList, controlOf, factGroups, factOf, fieldOfFact, keptWhere, lineFields, newLine, oneOrList, whereOf } from '../../lib/factForm';
import { own, str } from '../../lib/flow/form';
import { setField } from '../../lib/flow/model';
import { renamed } from '../../lib/forms';
import { fieldAt } from '../../lib/from';
import { Data } from '../parts';
import { Left, ListValue, Said, SwitchValue, TextValue, useAlone } from './fields';
import type { Form } from './form';
import { Add, NameField, Remove } from './kinds';
import { useLines } from './landing';

const isBraced = (v: unknown): v is string => typeof v === 'string' && /^\{[^{}]+\}$/.test(v);

export function FactFields({ form, before }: { form: Form; before: boolean }) {
  const { id, entry, palette } = form;
  const name = str(own(entry, 'fact'));
  const fact = factOf(palette, name);
  const alone = useAlone();
  const choose = (to: string) => {
    if (to === '') return;
    // One step: the lines the new fact has no field for go with the choice, and
    // one undo brings both back.
    form.change((d) => {
      const next = setField(d, id, 'fact', to);
      const where = whereOf(entry);
      return Object.keys(where).length ? setField(next, id, 'where', keptWhere(where, factOf(palette, to))) : next;
    });
  };
  return (
    <>
      {alone ? (
        <Said label={words.fieldOf.fact} error={form.error('fact')}>
          <Data text={fact?.label || name} />
        </Said>
      ) : (
        <Field label={words.fieldOf.fact} error={form.error('fact')} required>
          <Select value={name} onChange={(e) => choose(e.target.value)}>
            {name === '' && <option value="">—</option>}
            {factGroups(palette).map((group) => (
              <optgroup key={group.service} label={group.title}>
                {group.facts.map((f) => (
                  <option key={f.name} value={f.name}>
                    {f.label || f.name}
                  </option>
                ))}
              </optgroup>
            ))}
            {/* One no service offers stands by its name. */}
            {name !== '' && !fact && <option value={name}>{name}</option>}
          </Select>
        </Field>
      )}
      <WhereFields form={form} before={before} />
    </>
  );
}

function WhereFields({ form, before }: { form: Form; before: boolean }) {
  const { entry, palette } = form;
  const fact = factOf(palette, own(entry, 'fact'));
  const where = whereOf(entry);
  const names = Object.keys(where);
  const lines = useLines();
  const alone = useAlone();
  const write = (next: Record<string, unknown>, typed?: string) => form.set('where', Object.keys(next).length ? next : undefined, typed);
  // What stands there and is no map of fields.
  const other = own(entry, 'where') !== undefined && whereOf(entry) !== own(entry, 'where');
  if (alone && !names.length) return null;
  const next = newLine(fact, where);
  const known = (fact?.fields ?? []).length > 0;
  return (
    <fieldset className="flow-form__group" data-lines={lines.key}>
      <legend>{words.fieldOf.where}</legend>
      {names.map((name, i) => {
        const value = where[name];
        const field = fieldOfFact(fact, name);
        const all = field?.values ?? [];
        const control = controlOf(field);
        const braced = isBraced(value);
        const put = (to: unknown, typed?: boolean) => write({ ...where, [name]: to }, typed ? `where/${i}` : undefined);
        const bound = {
          label: name,
          error: form.error(`where/${name}`),
          onLeave: form.leftField,
          values: before ? () => form.values(fieldAt.where(name)) : undefined,
        };
        const list = {
          ...bound,
          value: braced ? value : asList(value),
          // A value picked stands beside those that are there.
          onSet: (to: unknown, typed?: boolean) => {
            if (typeof to !== 'string') return put(oneOrList((to as unknown[] | undefined) ?? []), typed);
            const held = braced ? [] : (asList(value) ?? []).filter((x) => x !== '');
            return put(oneOrList([...held, to]), typed);
          },
        };
        return (
          <div key={i} data-line className="flow-form__entry">
            {/* Read alone, the value's own label is its name. */}
            {!alone &&
              (known ? (
                <Field label={words.fieldOf.name}>
                  <Select
                    value={name}
                    options={[...new Set([name, ...lineFields(fact, where, name)])].map((path) => ({ value: path, label: path }))}
                    onChange={(e) => write(renamed(where, name, e.target.value))}
                  />
                </Field>
              ) : (
                <NameField label={words.fieldOf.name} value={name} taken={names} onName={(to) => write(renamed(where, name, to))} />
              ))}
            {control === 'switch' && (typeof value === 'boolean' || value === '') ? (
              <SwitchValue {...bound} keepOff value={value === '' ? undefined : value} onSet={(to) => put(to ?? '')} />
            ) : control === 'switch' ? (
              <TextValue {...bound} scalar value={value} onSet={(to, typed) => put(to ?? '', typed)} />
            ) : control === 'choices' && all.every((v) => typeof v === 'string') ? (
              <ListValue {...list} choices={all as string[]} value={braced ? value : (asList(value) ?? []).filter((x) => x !== '')} />
            ) : (
              <ListValue {...list} scalar={control !== 'text'} />
            )}
            <Remove
              of={name}
              onClick={() => {
                write(Object.fromEntries(Object.entries(where).filter(([k]) => k !== name)));
                lines.land(i);
              }}
            />
          </div>
        );
      })}
      {next !== null && <Add to={words.fieldOf.where} onClick={() => write({ ...where, [next]: controlOf(fieldOfFact(fact, next)) === 'switch' ? false : '' })} />}
      {form.error('where') && <span className="flow-form__problem">{form.error('where')}</span>}
      {other && <Left rows={[{ name: 'where', label: words.fieldOf.where, value: own(entry, 'where'), onRemove: () => void form.set('where', undefined) }]} />}
    </fieldset>
  );
}
