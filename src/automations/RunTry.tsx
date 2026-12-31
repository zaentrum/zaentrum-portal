// try from a run's page (figure 14): the script step is tried with that run's
// input. Of one of the installation's own it is the draft's code, read and held
// as the editor holds it, so that take is one step its undo takes back; of any
// other the run's own code, to read.
import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import { Banner, Button, Modal } from '@nalet/design-system';
import { words } from '../lib/automationsWords';
import type { Doc, Said } from '../lib/automations';
import { seenBy, type Session } from '../lib/editing';
import { Refused as NotTaken } from '../lib/flow/model';
import { parse } from '../lib/flow/read';
import { problemOf, type Problem } from '../lib/mail';
import { entryOfID } from '../lib/steps';
import { scriptOf, takeInto } from '../lib/tryScript';
import { drafts, pathOf, readSession, useSignedIn } from './editor/held';
import { keptTexts } from './keptTexts';
import { Data, Loading, useLoad } from './parts';
import { TryDialog } from './TryDialog';

export interface RunTryProps {
  name: string;
  run: { id: string; began: string };
  // The step's row in that run.
  step: { id: string; path: string; title: string };
  onClose: () => void;
}

export default function RunTry(props: RunTryProps) {
  const { name, onClose, step } = props;
  const who = useSignedIn();
  const { data: doc, problem, reading, load } = useLoad<Doc>(pathOf(name));
  const [session, setSession] = useState<Session | null>(null);
  const [failed, setFailed] = useState<Problem | null>(null);
  const [attempt, setAttempt] = useState(0);
  // Gone, or not the installation's own, it has no draft to take into.
  const own = !!doc && doc.from === 'own' && doc.state !== 'removed';

  useEffect(() => {
    if (!own) return;
    let gone = false;
    setFailed(null);
    (async () => {
      const held = drafts.get(who, name);
      // What another admin saved meanwhile is taken; without an answer the draft
      // stands as it is held, and saving says the rest.
      await held?.draft.poll().catch(() => {});
      const next = held ?? (await readSession(name, who));
      if (!gone) setSession(next);
    })().catch((e: unknown) => {
      if (!gone) setFailed(problemOf(e));
    });
    return () => {
      gone = true;
    };
  }, [own, who, name, attempt]);

  if (own && session) return <OfDraft {...props} who={who} session={session} />;
  if (doc && !own) return <TryDialog name={name} title={step.title} step={step.path} id={step.id} who={who} draft={null} writable={false} run={props.run} onTake={() => null} onClose={onClose} />;
  const trouble = problem ?? failed;
  return (
    <Modal open width={920} className="automations__dialog" onClose={onClose} closeOnBackdrop={false} title={<Data text={step.title} />}>
      {trouble ? (
        <Banner
          state="error"
          details={`${trouble.message}\n${trouble.detail ?? ''}`.trim()}
          actions={
            <Button size="sm" loading={reading} onClick={() => (problem ? void load() : setAttempt((n) => n + 1))}>
              {words.tryAgain}
            </Button>
          }
        >
          {words.failedOne}
        </Banner>
      ) : (
        <Loading blocks={[6]} />
      )}
    </Modal>
  );
}

function OfDraft({ name, run, step, onClose, who, session }: RunTryProps & { who: string; session: Session }) {
  const seen = useMemo(() => seenBy(session), [session]);
  const draft = useSyncExternalStore(session.subscribe, seen);
  const read = useMemo(() => parse(draft.read), [draft.read]);
  const code = read.fault ? null : scriptOf(read.definition, step.id);
  const why = read.fault ? `${words.field.draft}: ${words.edit.fault}` : code === null ? words.problem['no-step'] : undefined;

  useEffect(() => {
    if (!read.fault) keptTexts.prune(who, name, (id) => !!entryOfID(read.definition!, id));
  }, [who, name, read]);

  // take writes the text into the draft and saves it; what was not saved is
  // said, and nothing of it stays in the draft.
  async function take(text: string): Promise<Said | null | 'stays'> {
    drafts.keep(who, name, session);
    try {
      const took = await takeInto(session, step.id, text);
      if (took === 'taken') return null;
      return took === 'changed' ? 'stays' : { message: words.edit.saveFailed };
    } catch (e) {
      if (!(e instanceof NotTaken)) throw e;
      return { message: words.fault[e.code] ?? `${words.script.take}: ${words.runFailed}`, detail: e.code };
    }
  }

  return (
    <TryDialog
      name={name}
      title={step.title}
      step={step.path}
      id={step.id}
      who={who}
      draft={code}
      writable={why === undefined}
      why={why}
      theirs={draft.conflict ? { take: () => void session.draft.takeTheirs().catch(() => {}), keep: () => void session.draft.keepMine().catch(() => {}) } : undefined}
      run={run}
      onTake={take}
      onClose={onClose}
    />
  );
}
