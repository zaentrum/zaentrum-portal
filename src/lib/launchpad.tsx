import { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import type { ReactNode } from 'react';
import { usePortalApi, type Launchpad } from './api';
import { holdsConsoles, withAutomations } from './automationsTile';
import { failureOf, type LoadFailure } from './couldntLoad';

// The launchpad's answer, held once at the shell's level: the person's spaces
// and tiles, as portal-api answers GET /api/portal/launchpad. The home page,
// the top bar's search and later the bar's name for a hosted app read the
// same answer, so they never disagree.

export interface LaunchpadAnswer {
  // answer: the last one portal-api gave; null until the first.
  answer: Launchpad | null;
  // error: why the last request failed, its status or that no answer came
  // (H.C15), or null.
  error: LoadFailure | null;
  // settled counts the requests that have ended, well or not: a page that
  // notes it when it asks knows when an answer is one asked after that.
  settled: number;
  // reload asks portal-api, and is how a page that shows the answer says it
  // wants a fresh one: the home page each time it opens, the search each
  // time it starts. The answer held stays until the new one arrives; after a
  // failure, error says why and answer is the one before.
  reload: () => void;
}

const Answer = createContext<LaunchpadAnswer | null>(null);

// LaunchpadProvider holds the answer. It asks portal-api only on reload, so a
// page that never shows the spaces costs no request.
export function LaunchpadProvider({ children }: { children: ReactNode }) {
  const api = usePortalApi();
  const [answer, setAnswer] = useState<Launchpad | null>(null);
  const [error, setError] = useState<LoadFailure | null>(null);
  const [round, setRound] = useState(0);
  const [settled, setSettled] = useState(0);

  useEffect(() => {
    if (!round) return;
    let live = true;
    api<Launchpad | null | undefined>('/launchpad')
      .then((d) => {
        // An answer with nothing in it, an empty body or null, is no answer
        // to show: the server ran into a problem (H.C15).
        if (!d) throw new Error('an answer with nothing in it');
        if (!live) return;
        setAnswer(d);
        setError(null);
        setSettled((n) => n + 1);
      })
      .catch((e) => {
        if (!live) return;
        setError(failureOf(e));
        setSettled((n) => n + 1);
      });
    return () => {
      live = false;
    };
  }, [api, round]);

  // Whether automations run, asked with the answer of someone who has the
  // consoles, for their tile (R.C38). An answer that doesn't come changes
  // nothing of what was said before.
  const [automations, setAutomations] = useState(false);
  const consoles = holdsConsoles(answer);
  useEffect(() => {
    if (!consoles) return;
    let live = true;
    api<{ enabled?: unknown } | undefined>('/automations').then(
      (d) => live && setAutomations(d?.enabled === true),
      (e) => live && failureOf(e).status === 404 && setAutomations(false),
    );
    return () => {
      live = false;
    };
  }, [api, settled, consoles]);
  const shown = useMemo(() => withAutomations(answer, automations), [answer, automations]);

  const reload = useCallback(() => setRound((n) => n + 1), []);
  return <Answer.Provider value={{ answer: shown, error, settled, reload }}>{children}</Answer.Provider>;
}

// useLaunchpad is the answer the shell holds. It is used under a
// LaunchpadProvider only: the shell is one, and the harness's views give one.
export function useLaunchpad(): LaunchpadAnswer {
  const held = useContext(Answer);
  if (!held) throw new Error('useLaunchpad needs a LaunchpadProvider around it');
  return held;
}
