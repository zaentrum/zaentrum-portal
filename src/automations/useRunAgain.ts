// What a failed run's page knows before the form of run again is opened
// (R.C50), and the names of its steps.
import { useEffect, useRef, useState } from 'react';
import { refusalOf, shown, type Doc } from '../lib/automations';
import type { RunPage } from '../lib/automationRuns';
import { own, str, type Definition } from '../lib/flow/form';
import { againPath, offOf, offerOf, type Look, type Off, type Offer } from '../lib/runAgain';
import { entryOfID } from '../lib/steps';
import { useSend } from './parts';

// A step by its title, else its id: of the flow this run runs.
export function stepTitle(definition: Definition | null | undefined, id: string): string {
  const entry = definition ? entryOfID(definition, id) : null;
  return shown((entry && str(own(entry.entry, 'title'))) || id);
}

// Whether run again is offered, and why it is off. null where there is nothing
// to show: the run didn't fail, the answer isn't there yet, or there is none to
// offer. again asks once more.
export function useRunAgain(id: string, run: RunPage | undefined, again: number): { off: Off | null } | null {
  const send = useSend();
  const latest = useRef(send);
  latest.current = send;
  const failed = run?.state === 'failed';
  const name = run?.automation;
  const [held, setHeld] = useState<{ offer: Offer; state?: string } | null>(null);

  useEffect(() => {
    if (!failed || name === undefined) return;
    let left = false;
    const offer = latest.current<Look>(againPath(id)).then((): Offer => ({ refusal: null }), offerOf);
    // An automation that is gone is as one that was removed.
    const state = latest.current<Doc>(`/automations/${encodeURIComponent(name)}`).then(
      (doc) => doc.state,
      (e) => (refusalOf(e)?.code === 'no-automation' ? 'removed' : undefined),
    );
    void Promise.all([offer, state]).then(([offer, state]) => !left && setHeld({ offer, state }));
    return () => {
      left = true;
    };
  }, [id, failed, name, again]);

  if (!failed || !held || held.offer === 'absent') return null;
  return { off: offOf(run?.wentOn, held.offer.refusal, held.state) };
}
