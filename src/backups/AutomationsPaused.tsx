// What a restore paused (R.C38), under the last restore on the backups page:
// how many, and “resume automations”, whose question lists each with its
// approval. Loaded on its own, so the first page holds nothing of it.
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import { Banner, Button, Facts, Modal } from '@nalet/design-system';
import { ApiError } from '../lib/api';
import { refusalOf, saidOf, type List, type Named, type PausedBy, type Resumed, type Row, type Said } from '../lib/automations';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import { problemOf } from '../lib/mail';
import { Data, FullName, Paused, Seen, StateStatus, useSend } from '../automations/parts';
import '../automations/automations.css';

// A portal-api from before automations: asked once in a page's life.
let missing = false;

// Removed automations are in neither list.
const restored = (list: List) => list.automations.filter((a) => a.state !== 'removed' && a.pausedBy.some((p) => p.by === 'restore'));
const others = (row: Row) => row.pausedBy.filter((p) => p.by !== 'restore');

function useList() {
  const send = useSend();
  const latest = useRef(send);
  latest.current = send;
  const [list, setList] = useState<List | null>(null);
  const [problem, setProblem] = useState<Said | null>(null);
  const reads = useRef(0);
  // Answers whether this read brought the list; null where a later read was
  // asked for meanwhile, which answers for it.
  const load = useCallback(async () => {
    if (missing) return false;
    const nth = ++reads.current;
    try {
      const next = await latest.current<List>('/automations');
      if (nth !== reads.current) return null;
      setList(next);
      setProblem(null);
      return true;
    } catch (e) {
      if (nth !== reads.current) return null;
      if (e instanceof ApiError && e.status === 404) missing = true;
      else setProblem({ message: words.failed, detail: problemOf(e).detail ?? problemOf(e).message });
      return false;
    }
  }, []);
  useEffect(() => {
    void load();
  }, [load]);
  return { list, problem, load };
}

function Titled({ of, children }: { of: Named; children?: ReactNode }) {
  return (
    <li className="automations__restored">
      <span className="automations__titled">
        <Data text={of.title} />
        <FullName name={of.name} />
      </span>
      {children}
    </li>
  );
}

const pausedBy = (by: PausedBy[], rows: Row[]) => ({ id: 'by', name: words.field.pausedBy, value: <Paused by={by} rows={rows} /> });

export default function AutomationsPaused() {
  const { list, problem, load } = useList();
  const [asking, setAsking] = useState(false);
  const [done, setDone] = useState<{ answer: Resumed; of: Row[] } | null>(null);
  // Once it said how many, it stays until the page is left: it goes neither
  // from under an open question nor from under the focus.
  const had = useRef(false);

  const banner = problem && (
    <Banner
      state="error"
      details={problem.detail}
      actions={
        <Button size="sm" variant="ghost" onClick={() => void load()}>
          {words.tryAgain}
        </Button>
      }
    >
      {problem.message}
    </Banner>
  );

  if (!list) return banner || null;
  const paused = list.pausedByRestore ?? 0;
  if (paused > 0) had.current = true;
  if (!done && !had.current) return null;
  const state = (name: string, fallback: Row['state']) => list.automations.find((a) => a.name === name)?.state ?? fallback;
  // Those the question listed and the answer names in neither list: a draft, or
  // one that waits for approval.
  const rest = done ? done.of.filter((a) => ![...done.answer.resumed, ...done.answer.paused].some((n) => n.name === a.name)) : [];
  const count = <Facts items={[{ id: 'paused', name: words.restored.paused, value: paused }]} />;

  return (
    <div className="automations__after">
      {banner}
      {done ? (
        // What had the focus is gone with the question: it is here now.
        <Seen of={done}>
          <ul className="automations__list automations__restoredlist" aria-label={words.title}>
            {done.answer.resumed.map((a) => (
              <Titled key={a.name} of={a}>
                <StateStatus state={state(a.name, 'on')} />
              </Titled>
            ))}
            {done.answer.paused.map((a) => (
              <Titled key={a.name} of={a}>
                <StateStatus state="paused" />
                <Facts items={[pausedBy(a.pausedBy, list.automations)]} />
              </Titled>
            ))}
            {rest.map((a) => (
              <Titled key={a.name} of={a}>
                <StateStatus state={state(a.name, a.state)} />
              </Titled>
            ))}
          </ul>
        </Seen>
      ) : paused === 0 && !asking ? (
        // Nothing is left to resume, and the button is gone with it.
        <Seen of="none">{count}</Seen>
      ) : (
        <>
          {count}
          {paused > 0 && (
            <div>
              <Button onClick={() => setAsking(true)}>{words.restored.resume}</Button>
            </div>
          )}
        </>
      )}
      {asking && (
        <Question
          list={list}
          load={load}
          onClose={() => setAsking(false)}
          onDone={(answer) => {
            setAsking(false);
            setDone({ answer, of: restored(list) });
            void load();
          }}
        />
      )}
    </div>
  );
}

// The question reads the list as it opens, and is not answered before it has.
function Question({ list, load, onClose, onDone }: { list: List; load: () => Promise<boolean | null>; onClose: () => void; onDone: (answer: Resumed) => void }) {
  const send = useSend();
  const [fresh, setFresh] = useState(false);
  const [busy, setBusy] = useState(false);
  const [refused, setRefused] = useState<Said | null>(null);
  const [failed, setFailed] = useState(false);
  const sent = useRef(false);
  const read = useCallback(() => {
    setFailed(false);
    void load().then((came) => {
      if (came !== null) (came ? setFresh : setFailed)(true);
    });
  }, [load]);
  useEffect(read, [read]);
  // Another admin was faster, or an answer was lost and its work done: nothing
  // is left to ask about.
  const none = fresh && !busy && restored(list).length === 0;
  useEffect(() => {
    if (none) onClose();
  }, [none]);

  async function resume() {
    if (sent.current || !fresh) return;
    sent.current = true;
    setBusy(true);
    setRefused(null);
    try {
      onDone(await send<Resumed>('/automations/resume-restored', { method: 'POST' }));
    } catch (e) {
      const r = refusalOf(e);
      setRefused(r ? saidOf(words.restored.resume, r) : { message: `${words.restored.resume}: ${words.runFailed}`, detail: problemOf(e).detail ?? problemOf(e).message });
      setBusy(false);
      sent.current = false;
      // Another admin may have been faster, or the work done and its answer
      // lost: the list says.
      void load();
    }
  }

  return (
    <Modal
      open
      width={560}
      onClose={() => !busy && onClose()}
      title={words.restored.resume}
      footer={
        <>
          <Button variant="ghost" size="sm" disabled={busy} onClick={onClose}>
            {words.action.cancel}
          </Button>
          <Button variant="primary" size="sm" loading={busy} disabled={!fresh || busy} onClick={() => void resume()}>
            {words.resume.resume}
          </Button>
        </>
      }
    >
      {refused && (
        <Seen of={refused}>
          <Banner state="error" details={refused.detail}>
            {refused.message}
          </Banner>
        </Seen>
      )}
      {failed && (
        <Banner
          state="error"
          actions={
            <Button size="sm" variant="ghost" onClick={read}>
              {words.tryAgain}
            </Button>
          }
        >
          {words.failed}
        </Banner>
      )}
      <ul className="automations__list automations__restoredlist" aria-label={words.title} aria-busy={!fresh}>
        {restored(list).map((a) => (
          <Titled key={a.name} of={a}>
            {/* One that isn't just paused doesn't go on by this. */}
            {a.state !== 'paused' && <StateStatus state={a.state} />}
            <Facts
              items={[
                ...(a.approvedBy ? [{ id: 'who', name: words.field.approvedBy, value: <Data text={a.approvedBy} /> }] : []),
                ...(a.approvedOn ? [{ id: 'when', name: words.field.approvedOn, value: dateText(a.approvedOn) }] : []),
                ...(others(a).length > 0 ? [pausedBy(others(a), list.automations)] : []),
              ]}
            />
          </Titled>
        ))}
      </ul>
    </Modal>
  );
}
