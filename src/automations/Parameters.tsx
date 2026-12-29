import { useState } from 'react';
import type { FormEvent } from 'react';
import { Button, Field, Input, Modal, Select, Switch, Text } from '@nalet/design-system';
import { durationOf, parameterText, typedValue, type Doc, type Parameter, type Said } from '../lib/automations';
import { words } from '../lib/automationsWords';
import { FullName, useSend } from './parts';
import { Refused, refused } from './Dialogs';

interface Props {
  doc: Doc;
  onClose: () => void;
  onSaved: (doc: Doc) => void;
}

// The dialog of an automation's parameters (R.C27): each value with its default
// and its range. Only what was changed is sent.
export function ParametersDialog({ doc, onClose, onSaved }: Props) {
  const send = useSend();
  const [typed, setTyped] = useState<Record<string, string>>(() => Object.fromEntries(doc.parameters.map((p) => [p.name, String(p.value)])));
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState<Said | null>(null);

  const read = (p: Parameter) => (p.type === 'bool' ? typed[p.name] === 'true' : typedValue(p, typed[p.name]));
  const changed = doc.parameters.filter((p) => typed[p.name] !== String(p.value));
  const off = changed.length === 0 || doc.parameters.some((p) => read(p) === null);
  const set = (name: string, value: string) => setTyped((now) => ({ ...now, [name]: value }));

  async function save(e: FormEvent) {
    e.preventDefault();
    if (busy || off) return;
    setBusy(true);
    setSaid(null);
    try {
      const parameters = Object.fromEntries(changed.map((p) => [p.name, read(p)]));
      onSaved(await send<Doc>(`/automations/${encodeURIComponent(doc.name)}/settings`, { method: 'PATCH', body: JSON.stringify({ parameters }) }));
      onClose();
    } catch (failure) {
      const why = refused(words.action.save, failure);
      // The banner says that nothing was saved; why stands under details.
      const detail = why.message.startsWith(`${words.action.save}:`) ? why.detail : `${why.message}\n${why.detail ?? ''}`.trim();
      setSaid({ message: words.settings.saveFailed, detail });
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open
      width={520}
      className="automations__dialog"
      onClose={busy ? () => {} : onClose}
      closeOnBackdrop={false}
      title={<span className="automations__data">{words.settings.title(doc.title)}</span>}
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {words.action.cancel}
          </Button>
          <Button type="submit" variant="primary" form="automations-values" loading={busy} disabled={off}>
            {words.action.save}
          </Button>
        </>
      }
    >
      <form id="automations-values" className="automations__body" noValidate onSubmit={(e) => void save(e)}>
        <FullName name={doc.name} />
        <Refused said={said} />
        {doc.parameters.map((p) => (
          <Control key={p.name} p={p} typed={typed[p.name]} wrong={read(p) === null} onTyped={(v) => set(p.name, v)} />
        ))}
      </form>
    </Modal>
  );
}

// The range a value is outside of, as far as the parameter has one.
function rangeText(p: Parameter): string {
  const least = p.least ?? (p.type === 'percent' ? 0 : undefined);
  const most = p.most ?? (p.type === 'percent' ? 100 : p.type === 'text' ? 200 : undefined);
  if (least === undefined || most === undefined) return words.problem.form;
  return words.range(parameterText(p, least), parameterText(p, most));
}

// One value's field; the parameters of an automation and what a start takes.
export function Control({ p, typed, wrong, onTyped }: { p: Parameter; typed: string; wrong: boolean; onTyped: (v: string) => void }) {
  // A start's take may have no default.
  const differs = p.default !== undefined && typed !== String(p.default);
  const hint = differs ? words.settings.default(parameterText(p, p.default)) : undefined;
  const error = wrong ? rangeText(p) : undefined;

  if (p.type === 'bool') {
    return (
      <div className="automations__control">
        <Switch label={p.label} checked={typed === 'true'} onChange={(e) => onTyped(String(e.target.checked))} />
        {hint && <Text variant="dim">{hint}</Text>}
      </div>
    );
  }
  if (p.type === 'duration') {
    const n = typed.replace(/[smhd]$/, '');
    const unit = /[smhd]$/.exec(typed)?.[0] ?? durationOf(p.value)?.unit ?? 's';
    return (
      <div className="automations__duration">
        <Field label={p.label} hint={hint} error={error}>
          <Input inputMode="numeric" value={n} onChange={(e) => onTyped(`${e.target.value}${unit}`)} />
        </Field>
        <Select
          aria-label={`${p.label}: ${words.unit[unit]}`}
          value={unit}
          options={Object.entries(words.unit).map(([value, label]) => ({ value, label }))}
          onChange={(e) => onTyped(`${n}${e.target.value}`)}
        />
      </div>
    );
  }
  return (
    <Field label={p.label} hint={hint} error={error}>
      {p.type === 'choice' ? (
        <Select value={typed} options={(p.values ?? []).map((v) => ({ value: v, label: v || '—' }))} onChange={(e) => onTyped(e.target.value)} />
      ) : (
        <Input
          type={p.type === 'time' ? 'time' : 'text'}
          inputMode={p.type === 'int' || p.type === 'percent' ? 'numeric' : undefined}
          trailing={p.type === 'percent' ? '%' : undefined}
          value={typed}
          onChange={(e) => onTyped(e.target.value)}
        />
      )}
    </Field>
  );
}
