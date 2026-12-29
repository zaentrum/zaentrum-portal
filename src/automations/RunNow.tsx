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

type Body = { start?: string; input?: Record<string, unknown> };

// A start of the automation, which then opens the run's page.
function useStart(name: string) {
  const send = useSend();
  const navigate = useNavigate();
  // An answer that comes after the page was left leads nowhere.
  const here = useRef(true);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);

  const start = useCallback(
    async (body?: Body) => {
      const run = await press(
        (key) =>
          send<RunPage>(`/automations/${encodeURIComponent(name)}/start`, {
            method: 'POST',
            headers: { 'Idempotency-Key': key },
            ...(body ? { body: JSON.stringify(body) } : {}),
          }),
        wait,
      );
      if (here.current) navigate(`/automations/${encodeURIComponent(name)}/runs/${encodeURIComponent(run.id)}`, { state: { heading: true } });
    },
    [send, navigate, name],
  );
  return { start, here };
}

interface Props {
  doc: Doc;
  onSaid: (said: Said | null) => void;
  // A refusal can mean the automation is not as the page shows it.
  onRefused: () => void;
  // Something is to be asked: the question is the page's.
  onAsk: (starts: HandStart[]) => void;
}

// run now (R.C33): asks only where something is to be asked, which start and
// what it takes.
export function RunNow({ doc, onSaid, onRefused, onAsk }: Props) {
  const { start, here } = useStart(doc.name);
  const [busy, setBusy] = useState(false);
  const starts = handStarts(doc.definition);

  async function pressed() {
    onSaid(null);
    if (starts.length > 1 || starts[0].takes.length > 0) return onAsk(starts);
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
    <Button variant="default" loading={busy} onClick={() => void pressed()}>
      {words.run.now}
    </Button>
  );
}

// What a take's value starts as: its default; off for a yes or no without one;
// else nothing, which has to be given.
const first = (t: Take) => (t.default !== undefined ? String(t.default) : t.type === 'bool' ? 'false' : '');
const read = (t: Take, typed: string): unknown => (t.type === 'bool' ? typed === 'true' : typedValue(t as Parameter, typed));

// The question of run now. It stands as long as the page leaves it open, also
// where what was read anew has no start by hand any more.
export function RunQuestion({ doc, starts: asked, onClose, onRefused }: { doc: Doc; starts: HandStart[]; onClose: () => void; onRefused: () => void }) {
  const { start: send } = useStart(doc.name);
  const now = handStarts(doc.definition);
  const starts = now.length > 0 ? now : asked;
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
        await send({ ...(starts.length > 1 ? { start: start.id } : {}), input });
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
