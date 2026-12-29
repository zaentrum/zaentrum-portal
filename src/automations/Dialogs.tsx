import { useState } from 'react';
import type { FormEvent, ReactNode } from 'react';
import { Banner, Button, Checkbox, Facts, Field, Heading, Input, Modal } from '@nalet/design-system';
import { refusalOf, saidOf, type CopyAsks, type Doc, type Named, type Said } from '../lib/automations';
import { words } from '../lib/automationsWords';
import { problemOf } from '../lib/mail';
import { FullName, Seen, Titled, useSend } from './parts';

// refused is what an action that did not come through says.
export function refused(action: string, e: unknown): Said {
  const refusal = refusalOf(e);
  if (refusal) return saidOf(action, refusal);
  const problem = problemOf(e);
  return { message: `${action}: ${words.runFailed}`, detail: problem.detail ? `${problem.message}\n${problem.detail}` : problem.message };
}

export function Refused({ said }: { said: Said | null }) {
  if (!said) return null;
  return (
    <Seen of={said}>
      <Banner state="error" details={said.detail}>
        {said.message}
      </Banner>
    </Seen>
  );
}

// A question of one action: the title with the full name under it, and the
// action's button, off while it can't be done.
function Dialog({
  title,
  name,
  action,
  off,
  danger,
  onClose,
  onDo,
  onRefused,
  children,
}: {
  title: string;
  name: string;
  action: string;
  off?: boolean;
  danger?: boolean;
  onClose: () => void;
  onDo: () => Promise<void>;
  onRefused?: (e: unknown) => void;
  children?: ReactNode;
}) {
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState<Said | null>(null);
  async function submit(e: FormEvent) {
    e.preventDefault();
    if (busy || off) return;
    setBusy(true);
    setSaid(null);
    try {
      await onDo();
    } catch (failure) {
      setSaid(refused(action, failure));
      onRefused?.(failure);
    } finally {
      setBusy(false);
    }
  }
  const form = `automations-${action.replaceAll(' ', '-')}`;
  return (
    <Modal
      open
      width={520}
      className="automations__dialog"
      // What is being sent is waited for: nothing closes the question.
      onClose={busy ? () => {} : onClose}
      closeOnBackdrop={false}
      title={<span className="automations__data">{title}</span>}
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {words.action.cancel}
          </Button>
          <Button type="submit" form={form} variant={danger ? 'danger' : 'primary'} loading={busy} disabled={off}>
            {action}
          </Button>
        </>
      }
    >
      <form id={form} className="automations__body" onSubmit={(e) => void submit(e)}>
        <FullName name={name} />
        <Refused said={said} />
        {children}
      </form>
    </Modal>
  );
}

interface Props {
  doc: Doc;
  onClose: () => void;
  onDoc: (doc: Doc) => void;
  // A refusal can mean the automation is not as the page shows it.
  onRefused: () => void;
}

export function Withdraw({ doc, onClose, onDoc, onRefused }: Props) {
  const send = useSend();
  return (
    <Dialog
      title={words.withdraw.title(doc.title)}
      name={doc.name}
      action={words.action.withdraw}
      danger
      onClose={onClose}
      onRefused={onRefused}
      onDo={async () => {
        onDoc(await send<Doc>(`/automations/${encodeURIComponent(doc.name)}/withdraw`, { method: 'POST' }));
        onClose();
      }}
    >
      <Facts
        items={words.withdraw.lines.map((line) => {
          const [name, value] = line.split(': ');
          return { id: name, name, value };
        })}
      />
    </Dialog>
  );
}

export function Copy({ doc, onClose, onCopied }: { doc: Doc; onClose: () => void; onCopied: (copy: Doc) => void }) {
  const send = useSend();
  const [title, setTitle] = useState('');
  const [key, setKey] = useState('');
  return (
    <Dialog
      title={words.copy.title(doc.title)}
      name={doc.name}
      action={words.action.copy}
      off={!title.trim() || !key.trim()}
      onClose={onClose}
      onDo={async () => {
        const body = JSON.stringify({ title: title.trim(), key: key.trim() });
        onCopied(await send<Doc>(`/automations/${encodeURIComponent(doc.name)}/copy`, { method: 'POST', body }));
      }}
    >
      <Field label={words.copy.name}>
        <Input value={title} maxLength={40} autoComplete="off" onChange={(e) => setTitle(e.target.value)} />
      </Field>
      <Field label={words.copy.key}>
        <Input value={key} maxLength={32} autoComplete="off" spellCheck={false} onChange={(e) => setKey(e.target.value)} />
      </Field>
    </Dialog>
  );
}

// The question of a copy's first resume: the copy, the original it would run
// beside, and what stays off where the original is paused with it.
export function CopyResume({ doc, asks, onClose, onDoc, onRefused }: Props & { asks: CopyAsks }) {
  const send = useSend();
  const [pause, setPause] = useState(true);
  return (
    <Dialog
      title={words.resume.title(doc.title)}
      name={doc.name}
      action={words.resume.resume}
      onClose={onClose}
      onRefused={onRefused}
      onDo={async () => {
        const body = JSON.stringify({ pauseOriginal: pause });
        onDoc(await send<Doc>(`/automations/${encodeURIComponent(doc.name)}/resume`, { method: 'POST', body }));
        onClose();
      }}
    >
      <Facts
        items={[
          { name: words.resume.copy, value: <Titled {...asks.copy} /> },
          { name: words.resume.original, value: <Titled {...asks.original} /> },
        ]}
      />
      <Checkbox label={words.resume.pause} checked={pause} onChange={(e) => setPause(e.target.checked)} />
      {pause && <NamedList heading={words.resume.paused} of={asks.paused} />}
      {asks.points.length > 0 && (
        <section className="automations__part">
          <Heading level={2}>{words.resume.points}</Heading>
          <ul className="automations__list">
            {asks.points.map((p) => (
              <li key={p} className="automations__data">
                {p}
              </li>
            ))}
          </ul>
        </section>
      )}
    </Dialog>
  );
}

export function NamedList({ heading, of }: { heading: string; of: Named[] }) {
  if (of.length === 0) return null;
  return (
    <section className="automations__part">
      <Heading level={2}>{heading}</Heading>
      <ul className="automations__list">
        {of.map((n) => (
          <li key={n.name}>
            <Titled {...n} />
          </li>
        ))}
      </ul>
    </section>
  );
}

export function Remove({ doc, onClose, onRemoved }: { doc: Doc; onClose: () => void; onRemoved: () => void }) {
  const send = useSend();
  const [typed, setTyped] = useState('');
  return (
    <Dialog
      title={words.remove.title(doc.title)}
      name={doc.name}
      action={words.action.remove}
      danger
      off={typed.trim() !== doc.name}
      onClose={onClose}
      onDo={async () => {
        await send(`/automations/${encodeURIComponent(doc.name)}`, { method: 'DELETE' });
        onRemoved();
      }}
    >
      <Facts items={[{ name: words.remove.text.split(': ')[0], value: words.remove.text.split(': ')[1] }]} />
      <Field label={words.field.name}>
        <Input value={typed} autoComplete="off" spellCheck={false} onChange={(e) => setTyped(e.target.value)} />
      </Field>
    </Dialog>
  );
}
