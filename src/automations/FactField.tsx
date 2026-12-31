// One field of a fact, in the form its value has (R.C51).
import { Field, Input, Select, Textarea } from '@nalet/design-system';
import { shown } from '../lib/automations';
import { fieldRaw } from '../lib/automationTest';
import { words } from '../lib/automationsWords';
import type { PaletteField } from '../lib/palette';

export function FactField({ field, value, error, onTyped }: { field: PaletteField; value: string; error?: string; onTyped: (v: string) => void }) {
  const choices = field.values?.length
    ? field.values.map((v) => ({ value: JSON.stringify(v), label: shown(String(v)) }))
    : field.type === 'bool'
      ? [
          { value: 'true', label: words.approve.yes },
          { value: 'false', label: words.approve.no },
        ]
      : null;
  return (
    <Field label={shown(field.path)} error={fieldRaw(field, value) === null ? words.problem.form : error}>
      {choices ? (
        <Select value={value} options={[{ value: '', label: '—' }, ...choices]} onChange={(e) => onTyped(e.target.value)} />
      ) : field.type === 'list' || field.type === 'map' || field.type === 'any' ? (
        <Textarea rows={3} value={value} spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={(e) => onTyped(e.target.value)} />
      ) : (
        <Input value={value} inputMode={field.type === 'int' ? 'numeric' : field.type === 'number' ? 'decimal' : undefined} onChange={(e) => onTyped(e.target.value)} />
      )}
    </Field>
  );
}
