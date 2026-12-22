import { useState } from 'react';
import { Button, KeepCase, Modal, Switch, Text } from '@nalet/design-system';
import type { Confirmation } from '../lib/confirm';
import './confirm.css';

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

// ConfirmDialog asks before a change, and says what it will do: the lines of
// a Confirmation (src/lib/confirm.ts). Confirming runs onConfirm and closes on
// success; a refusal stays on screen, in the server's words. A blocked
// confirmation says why the platform will not do it, and offers nothing to
// confirm. With option, the question has a switch of that name, on at first,
// and onConfirm is told how it stands; without one it is told false.
export function ConfirmDialog({
  confirmation,
  option,
  onConfirm,
  onClose,
}: {
  confirmation: Confirmation;
  option?: string;
  onConfirm: (option: boolean) => Promise<unknown>;
  onClose: () => void;
}) {
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [on, setOn] = useState(true);
  const c = confirmation;

  // The title is lowercased; a name in it keeps its case.
  const at = c.name ? c.title.indexOf(c.name) : -1;
  const title = c.name && at >= 0 ? (
    <>
      {c.title.slice(0, at)}
      <KeepCase>{c.name}</KeepCase>
      {c.title.slice(at + c.name.length)}
    </>
  ) : (
    c.title
  );

  async function confirm() {
    setBusy(true);
    setErr(null);
    try {
      await onConfirm(!!option && on);
      onClose();
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(false);
    }
  }

  return (
    <Modal
      open
      width={560}
      onClose={() => !busy && onClose()}
      title={title}
      footer={
        c.blocked ? (
          <Button size="sm" onClick={onClose}>
            close
          </Button>
        ) : (
          <>
            <Button variant="ghost" size="sm" disabled={busy} onClick={onClose}>
              cancel
            </Button>
            <Button size="sm" variant={c.danger ? 'danger' : undefined} loading={busy} onClick={confirm}>
              {c.confirm}
            </Button>
          </>
        )
      }
    >
      <div className="confirm">
        {c.blocked ? (
          <Text as="p">{c.blocked}</Text>
        ) : (
          <ul className="confirm__lines">
            {c.lines.map((line) => (
              <li key={line}>{line}</li>
            ))}
          </ul>
        )}
        {option && !c.blocked && <Switch label={option} checked={on} disabled={busy} onChange={(e) => setOn(e.target.checked)} />}
        {err && (
          <span className="confirm__err" role="alert">
            {err}
          </span>
        )}
      </div>
    </Modal>
  );
}
