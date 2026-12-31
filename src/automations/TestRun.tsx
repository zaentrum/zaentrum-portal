// What a test's page has beside a run's (R.C51): the way back, stop, test once
// more with what was typed since, and the facts a test adds.
import { useRef, useState } from 'react';
import { Button } from '@nalet/design-system';
import { useAuth } from 'react-oidc-context';
import { Link, useNavigate } from 'react-router-dom';
import type { Doc } from '../lib/automations';
import { isOver, mayStop, type RunPage } from '../lib/automationRuns';
import { testBody, testSaid, testStarts, wrongAnswers, type TestSaid } from '../lib/automationTest';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import type { Definition } from '../lib/flow/form';
import { useLoad } from './parts';
import { TestRefused, useAskTest, useSendAnswers, useStopTest } from './Test';
import { answersKey, scopeOf, sentInputs, useHeld } from './testHeld';
import { useNarrow } from './useNarrow';

// Where the answers of a test's page are held: with those of what it was asked
// for, the draft or a version.
export const useTestKey = (name: string, id: string, version?: number): string => answersKey(useAuth().user?.profile.sub ?? '', name, scopeOf({ id, version }));

interface Props {
  run: RunPage;
  definition: Definition | null;
  // The test is read anew.
  onRead: () => Promise<void>;
  // Stop went with what had the focus.
  onStopped: () => void;
}

// The buttons of a test's page, and below the heading's line what a press on
// them was refused with.
export function TestActions({ run, definition, onRead, onStopped }: Props) {
  const name = run.automation;
  const key = useTestKey(name, run.id, run.version);
  const ask = useAskTest();
  const sendAnswers = useSendAnswers();
  const stop = useStopTest();
  const navigate = useNavigate();
  const narrow = useNarrow();
  const doc = useLoad<Doc>(`/automations/${encodeURIComponent(name)}`);
  const [said, setSaid] = useState<TestSaid | null>(null);
  const [busy, setBusy] = useState<'test' | 'stop' | null>(null);
  const sending = useRef(false);
  // An answer with a fault is never sent, and never left out: no test meanwhile.
  const wrong = wrongAnswers(useHeld(key).answers, definition).length > 0;

  // The input of this test: a past run's, or the typed one, whole.
  const input = run.fromRun ? undefined : (sentInputs.get(run.id) ?? (run.input && !run.input.cut ? run.input.text : undefined));
  // What was typed can't be read where it is held only as a beginning.
  const lost = !run.fromRun && input === undefined && !!run.input;
  const editable = !narrow && doc.data?.from === 'own' && doc.data.state !== 'removed';

  async function once(what: 'test' | 'stop', job: () => Promise<void>) {
    if (sending.current) return;
    sending.current = true;
    setBusy(what);
    setSaid(null);
    try {
      await job();
    } catch (failure) {
      setSaid(testSaid(failure, definition));
    } finally {
      sending.current = false;
      setBusy(null);
    }
  }

  const again = () =>
    once('test', async () => {
      const answers = await sendAnswers(key, definition, run.fromRun);
      if (answers.said) {
        setSaid(answers.said);
        return;
      }
      await ask(
        name,
        testBody({
          target: run.version ? { version: run.version } : { revision: run.revision ?? 0 },
          start: testStarts(definition).length > 1 ? run.start : undefined,
          run: run.fromRun,
          input,
          answers: answers.sent,
        }),
        scopeOf(run),
        input,
      );
    });

  const stopIt = () =>
    once('stop', async () => {
      await stop(run.id);
      onStopped();
      await onRead();
    });

  return (
    <>
      <div className="automations__actions">
        {editable ? (
          <Button variant="default" onClick={() => navigate(`/automations/${encodeURIComponent(name)}/edit`)}>
            {words.action.edit}
          </Button>
        ) : (
          <Button variant="default" onClick={() => navigate(`/automations/${encodeURIComponent(name)}`)}>
            {words.action.open}
          </Button>
        )}
        {mayStop(run) && (
          <Button variant="default" loading={busy === 'stop'} onClick={() => void stopIt()}>
            {words.run.stop}
          </Button>
        )}
        {isOver(run.state) && (
          <Button variant="default" loading={busy === 'test'} disabled={lost || wrong} onClick={() => void again()}>
            {words.test.test}
          </Button>
        )}
      </div>
      {said && (
        <div className="automations__headrefused">
          <TestRefused name={name} said={said} definition={definition} onSaid={setSaid} />
        </div>
      )}
    </>
  );
}

// The past run whose input a test had, by when it began.
export function PastRun({ name, id }: { name: string; id: string }) {
  const { data, problem } = useLoad<RunPage>(`/automation-runs/${encodeURIComponent(id)}?limit=1&offset=0`);
  if (problem) return <>{words.run.gone}</>;
  if (!data) return <>—</>;
  return (
    <Link to={`/automations/${encodeURIComponent(name)}/runs/${encodeURIComponent(id)}`} state={{ heading: true }} aria-label={`${words.test.past}: ${dateText(data.began)}`}>
      {dateText(data.began)}
    </Link>
  );
}
