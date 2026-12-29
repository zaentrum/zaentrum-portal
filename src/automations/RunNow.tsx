import { useCallback, useEffect, useRef, useState } from 'react';
import { Button, Field, Select } from '@nalet/design-system';
import { useNavigate } from 'react-router-dom';
import { typedValue, type Doc, type Parameter, type Said } from '../lib/automations';
import { handStarts, press, type HandStart, type RunPage, type Take } from '../lib/automationRuns';
import { words } from '../lib/automationsWords';
import { Dialog, refused } from './Dialogs';
import { Control } from './Parameters';
import { useSend } from './parts';
import { wait } from './runParts';

interface Props {
  doc: Doc;
  onSaid: (said: Said | null) => void;
  // A refusal can mean the automation is not as the page shows it.
  onRefused: () => void;
}

// run now (R.C33): asks only where something is to be asked, which start and
// what it takes, and then opens the run's page.
export function RunNow({ doc, onSaid, onRefused }: Props) {
  const send = useSend();
  const navigate = useNavigate();
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const starts = handStarts(doc.definition);
  // An answer that comes after the page was left leads nowhere.
  const here = useRef(true);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);

  const start = useCallback(
    async (body?: { start?: string; input?: Record<string, unknown> }) => {
      const run = await press(
        (key) =>
          send<RunPage>(`/automations/${encodeURIComponent(doc.name)}/start`, {
            method: 'POST',
            headers: { 'Idempotency-Key': key },
            ...(body ? { body: JSON.stringify(body) } : {}),
          }),
        wait,
      );
      if (here.current) navigate(`/automations/${encodeURIComponent(doc.name)}/runs/${encodeURIComponent(run.id)}`, { state: { heading: true } });
    },
    [send, navigate, doc.name],
  );

  async function pressed() {
    onSaid(null);
    if (starts.length > 1 || starts[0].takes.length > 0) return setAsking(true);
    if (busy) return;
    setBusy(true);
    try {
      await start();
    } catch (e) {
      if (!here.current) return;
      onSaid(refused(words.run.now, e));
      onRefused();
    } finally {
      if (here.current) setBusy(false);
    }
  }

  return (
    <>
      <Button variant="default" loading={busy} onClick={() => void pressed()}>
        {words.run.now}
      </Button>
      {asking && <Ask doc={doc} starts={starts} onStart={start} onClose={() => setAsking(false)} onRefused={onRefused} />}
    </>
  );
}

// What a take's value starts as: its default; off for a yes or no without one;
// else nothing, which has to be given.
const first = (t: Take) => (t.default !== undefined ? String(t.default) : t.type === 'bool' ? 'false' : '');
const read = (t: Take, typed: string): unknown => (t.type === 'bool' ? typed === 'true' : typedValue(t as Parameter, typed));

function Ask({
  doc,
  starts,
  onStart,
  onClose,
  onRefused,
}: {
  doc: Doc;
  starts: HandStart[];
  onStart: (body: { start?: string; input?: Record<string, unknown> }) => Promise<void>;
  onClose: () => void;
  onRefused: () => void;
}) {
  const [chosen, setChosen] = useState(starts[0].id);
  const [typed, setTyped] = useState<Record<string, string>>({});
  const start = starts.find((s) => s.id === chosen) ?? starts[0];
  // Two starts may take the same name, each its own.
  const slot = (t: Take) => `${start.id}/${t.name}`;
  const value = (t: Take) => typed[slot(t)] ?? first(t);
  const needed = (t: Take) => t.default === undefined && value(t) === '';
  const off = start.takes.some((t) => needed(t) || read(t, value(t)) === null);

  return (
    <Dialog
      title={words.run.now}
      name={doc.name}
      action={words.run.now}
      off={off}
      onClose={onClose}
      onRefused={onRefused}
      onDo={async () => {
        // A default that was left alone is the server's to fill in.
        const input = Object.fromEntries(start.takes.filter((t) => t.default === undefined || value(t) !== String(t.default)).map((t) => [t.name, read(t, value(t))]));
        await onStart({ ...(starts.length > 1 ? { start: start.id } : {}), input });
      }}
    >
      {starts.length > 1 && (
        <Field label={words.run.start}>
          <Select value={chosen} options={starts.map((s) => ({ value: s.id, label: s.title }))} onChange={(e) => setChosen(e.target.value)} />
        </Field>
      )}
      {start.takes.map((t) => (
        <Control
          key={slot(t)}
          p={{ ...t, value: t.default, values: t.type === 'choice' && t.default === undefined ? ['', ...(t.values ?? [])] : t.values } as Parameter}
          typed={value(t)}
          wrong={value(t) !== '' && read(t, value(t)) === null}
          onTyped={(v) => setTyped((now) => ({ ...now, [slot(t)]: v }))}
        />
      ))}
    </Dialog>
  );
}
