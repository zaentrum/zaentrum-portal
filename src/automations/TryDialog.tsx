// Trying a script (R.C35, figure 16): its text, the past run whose input it is
// tried with, what that run answered and what it answers now, and take, which
// writes the text into the draft and nothing else. Read alone there is the run's
// own code and no take. An answer is shown only for the run and the text it was
// asked with.
import { useEffect, useState } from 'react';
import { Banner, Button, Facts, Field, Modal, Select, Status } from '@nalet/design-system';
import { Play } from 'lucide-react';
import { refusalOf, shown, type Said } from '../lib/automations';
import { countText, reasonWord, type RunList, type RunPage } from '../lib/automationRuns';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import { back, editing, forth, left, typed } from '../lib/editing';
import { KeptTexts, openedText, sameAsk, scriptOf, triable, triedRefusal, tryBody, verdictOf, answerText, type Asked, type Came, type Tried } from '../lib/tryScript';
import { Refused, refused } from './Dialogs';
import { Data, Loading, useLoad, useSend } from './parts';
import { ScriptCode, type ScriptCodeProps } from './ScriptCode';
import './try.css';

// What was typed and not taken: kept past the dialog, and past the page.
const kept = new KeptTexts(() => window.sessionStorage);

export interface TryDialogProps {
  name: string;
  title: string;
  // The step as the try takes it: its id, or its path in the run it was opened from.
  step: string;
  id: string;
  who: string;
  // The step's code in the draft, null where the draft has no such script.
  draft: string | null;
  writable: boolean;
  // The run the dialog was opened from.
  run?: { id: string; began: string };
  // Why the draft takes nothing.
  why?: string;
  onTake: (text: string) => Said | null | Promise<Said | null>;
  onClose: () => void;
}

export function TryDialog({ name, title, step, id, who, draft, writable, run: from, why, onTake, onClose }: TryDialogProps) {
  const runs = useLoad<RunList>(`/automations/${encodeURIComponent(name)}/runs?limit=50`);
  const send = useSend();
  const [picked, setPicked] = useState(from?.id ?? '');
  const [edit, setEdit] = useState(() => openedText(draft ?? '', writable ? kept.get(who, name, id) : null));
  const [base, setBase] = useState(draft);
  const [busy, setBusy] = useState<'try' | 'take' | null>(null);
  const [answer, setAnswer] = useState<{ asked: Asked; tried?: Tried; said?: Said } | null>(null);
  const [untaken, setUntaken] = useState<Said | null>(null);
  // The draft changed under the dialog: a text that wasn't changed follows it.
  if (draft !== null && draft !== base) {
    setBase(draft);
    if (edit.history.now === (base ?? '')) setEdit(editing(draft));
  }
  const text = edit.history.now;
  useEffect(() => {
    if (writable && draft !== null) kept.set(who, name, id, text === draft ? null : text);
  }, [writable, who, name, id, text, draft]);

  const list = runs.data?.runs ?? [];
  const options = from && !list.some((r) => r.id === from.id) ? [from, ...list] : list;
  const run = picked || list[0]?.id || '';
  const asked: Asked = { run, text: writable ? text : null };
  const now = answer && sameAsk(answer.asked, asked) ? answer : null;
  const tried = now?.tried;
  const verdict = tried ? verdictOf(tried) : null;
  const at = tried?.now.reason && tried.now.line ? { line: tried.now.line, word: reasonWord(tried.now.reason) } : undefined;

  async function tryIt() {
    setBusy('try');
    setAnswer(null);
    try {
      const got = await send<Tried>(`/automations/${encodeURIComponent(name)}/try`, { method: 'POST', body: JSON.stringify(tryBody(asked.run, step, asked.text)) });
      setAnswer({ asked, tried: got });
    } catch (e) {
      const refusal = refusalOf(e);
      setAnswer({ asked, said: refusal ? triedRefusal(refusal) : refused(words.script.try, e) });
    } finally {
      setBusy(null);
    }
  }

  async function take() {
    setBusy('take');
    setUntaken(null);
    const said = await onTake(text);
    setBusy(null);
    if (said) return setUntaken(said);
    kept.set(who, name, id, null);
    onClose();
  }

  // Ctrl or ⌘ with Z outside the field, which reads its own.
  useEffect(() => {
    if (!writable) return;
    const keys = (event: KeyboardEvent) => {
      if (event.defaultPrevented || !(event.ctrlKey || event.metaKey) || event.altKey || event.key.toLowerCase() !== 'z') return;
      if ((event.target as HTMLElement).closest?.('input, textarea')) return;
      event.preventDefault();
      setEdit(event.shiftKey ? forth : back);
    };
    document.addEventListener('keydown', keys);
    return () => document.removeEventListener('keydown', keys);
  }, [writable]);

  return (
    <Modal
      open
      width={920}
      className="automations__dialog try-dialog"
      // What is being sent is waited for: nothing closes the dialog.
      onClose={busy ? () => {} : onClose}
      closeOnBackdrop={false}
      title={<Data text={title} />}
      footer={
        <>
          <Button variant="ghost" disabled={busy !== null} onClick={onClose}>
            {words.action.cancel}
          </Button>
          {writable && (
            <Button variant="primary" loading={busy === 'take'} disabled={busy !== null || draft === null || why !== undefined || text === ''} onClick={() => void take()}>
              {words.script.take}
            </Button>
          )}
        </>
      }
    >
      <div className="try-wrap">
        <div className="try">
          <div className="try__code">
            {writable ? (
              <ScriptCode
                wide
                value={text}
                at={at}
                onType={(next) => setEdit((e) => typed(e, next, Date.now()))}
                onLeave={() => setEdit(left)}
                onUndo={() => setEdit(back)}
                onRedo={() => setEdit(forth)}
              />
            ) : run ? (
              <RunCode key={run} run={run} id={id} at={at} />
            ) : null}
          </div>
          <div className="try__side">
            {why !== undefined && (
              <Status state="error" appearance="text">
                {why}
              </Status>
            )}
            {untaken && <Refused said={untaken} />}
            {runs.problem && !runs.data ? (
              <Banner
                state="error"
                actions={
                  <Button size="sm" loading={runs.reading} onClick={() => void runs.load()}>
                    {words.tryAgain}
                  </Button>
                }
              >
                {words.run.runsFailed}
              </Banner>
            ) : !runs.data && !from ? (
              <Loading blocks={[2]} />
            ) : options.length === 0 ? (
              <Facts items={[{ id: 'run', name: words.script.run, value: words.run.none }]} />
            ) : (
              <Field label={words.script.run}>
                <Select value={run} onChange={(e) => setPicked(e.target.value)}>
                  {options.map((r) => (
                    <option key={r.id} value={r.id}>
                      {dateText(r.began)}
                    </option>
                  ))}
                </Select>
              </Field>
            )}
            <Button
              variant="default"
              leading={<Play aria-hidden size={14} />}
              loading={busy === 'try'}
              disabled={busy !== null || !triable(run, asked.text)}
              onClick={() => void tryIt()}
            >
              {words.script.try}
            </Button>
            {now?.said && <Refused said={now.said} />}
            <span role="status" className="automations__hidden">
              {[verdict?.word, verdict?.command].filter(Boolean).join(' ')}
            </span>
            {tried && (
              <>
                <Facts
                  items={[
                    ...(verdict
                      ? [{ id: 'state', name: words.field.state, value: <Status state={verdict.state}>{verdict.word}</Status> }]
                      : []),
                    ...(tried.now.steps !== undefined ? [{ id: 'steps', name: words.script.steps, value: countText(tried.now.steps) }] : []),
                  ]}
                />
                <Answered label={words.script.then} came={tried.past} />
                <Answered label={words.script.now} came={tried.now} />
              </>
            )}
          </div>
        </div>
      </div>
    </Modal>
  );
}

// What came of one side: its answer, or why there is none.
function Answered({ label, came }: { label: string; came: Came }) {
  return (
    <section className="try__answer" aria-label={label}>
      <span className="automations__label">{label}</span>
      {came.answer !== undefined ? (
        <pre tabIndex={0}>
          <bdi>{answerText(came.answer)}</bdi>
        </pre>
      ) : came.reason ? (
        <div className="try__failed">
          <Status state="error" appearance="text">
            {reasonWord(came.reason)}
          </Status>
          {came.line ? <span>{words.reasonLine(came.line)}</span> : null}
          {came.details && (
            <details>
              <summary>{words.details}</summary>
              <pre tabIndex={0}>{shown(came.details)}</pre>
            </details>
          )}
        </div>
      ) : came.ask ? (
        <div>
          <Data text={came.ask.command} />
        </div>
      ) : (
        <div>—</div>
      )}
    </section>
  );
}

// The code a run ran, to read.
function RunCode({ run, id, at }: { run: string; id: string; at?: ScriptCodeProps['at'] }) {
  const { data, problem, reading, load } = useLoad<RunPage>(`/automation-runs/${encodeURIComponent(run)}?drawing=1&limit=1`);
  if (!data) {
    return problem ? (
      <Banner
        state="error"
        actions={
          <Button size="sm" loading={reading} onClick={() => void load()}>
            {words.tryAgain}
          </Button>
        }
      >
        {words.failedOne}
      </Banner>
    ) : (
      <Loading blocks={[6]} />
    );
  }
  const code = scriptOf(data.definition, id);
  return code === null ? (
    <Status state="error" appearance="text">
      {words.problem['no-step']}
    </Status>
  ) : (
    <ScriptCode wide readOnly value={code} at={at} />
  );
}
