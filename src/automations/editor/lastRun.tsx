// What the last run of the automation answered (R.C46), for one open form:
// nothing is read before the form asks, at the opening of a list of values or
// for a command with pages; then the newest run once, and once more for each
// step whose answer the run's page cut and the form needs. What can't be read
// is left out, and nothing is said of it.
import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import type { RunList, RunPage, StepRow } from '../../lib/automationRuns';
import { own, str, type Definition } from '../../lib/flow/form';
import { pathOf } from '../../lib/forms';
import { stepsBefore } from '../../lib/from';
import type { Palette } from '../../lib/palette';
import { factOfRow, lastAnswers, type Answers } from '../../lib/runValues';
import { entryOfID } from '../../lib/steps';
import { useSend } from '../parts';
import { WantsRun } from './fields';

// The answers a form of the step reads whole where the run's page cut them:
// those of the steps before, under the command each has here, and the step's own
// where its page is counted from the text.
export function neededBy(d: Definition, id: string, palette: Palette | null): (row: StepRow) => boolean {
  const before = stepsBefore(d, id);
  // What a loop keeps is read of the steps in it.
  const frame = `${pathOf(d, id)}/steps/`;
  return (row) => {
    const step = entryOfID(d, row.step);
    if (!step || str(own(step.entry, row.kind === 'wait' ? 'fact' : 'command')) !== (row.kind === 'wait' ? factOfRow(row) : row.command)) return false;
    if (before.has(row.step) || pathOf(d, row.step).startsWith(frame)) return true;
    const paged = palette?.services.some((s) => s.commands.some((c) => c.name === row.command && c.page));
    return row.step === id && !!paged && !row.page;
  };
}

// needs says of a step's newest answer whether the form reads it whole where
// the run's page cut it: that of a step before, or one a page is counted from.
function useLastRun(name: string, needs: (row: StepRow) => boolean) {
  const send = useSend();
  const latest = useRef({ send, needs });
  latest.current = { send, needs };
  const [wanted, setWanted] = useState(false);
  const [answers, setAnswers] = useState<Answers>();
  const want = useCallback(() => setWanted(true), []);

  useEffect(() => {
    if (!wanted) return;
    let left = false;
    const get = <T,>(path: string) => latest.current.send<T>(path);
    void (async () => {
      const [run] = (await get<RunList>(`/automations/${encodeURIComponent(name)}/runs?limit=1`)).runs;
      if (!run) return;
      const of = `/automation-runs/${encodeURIComponent(run.id)}`;
      const last = lastAnswers((await get<RunPage>(`${of}?limit=100`)).steps);
      // What the run's page says stands at once; a whole answer joins it as it
      // comes.
      const tell = () => {
        if (!left) setAnswers(new Map(last));
      };
      tell();
      const cut = [...last].filter(([, row]) => row.answer!.cut && latest.current.needs(row));
      for (const [key, row] of cut) {
        void get<RunPage>(`${of}?step=${encodeURIComponent(row.path)}`).then((page) => {
          const whole = lastAnswers(page.steps).get(key);
          if (!whole) return;
          last.set(key, whole);
          tell();
          // The beginning stays where it can't be read.
        }, () => {});
      }
    })().catch(() => {});
    return () => {
      left = true;
    };
  }, [wanted, name]);

  return { answers, want };
}

// One open form with the last run: a form opened anew reads it anew.
export function WithLastRun({ name, needs, children }: { name: string; needs: (row: StepRow) => boolean; children: (answers: Answers | undefined) => ReactNode }) {
  const { answers, want } = useLastRun(name, needs);
  return <WantsRun.Provider value={want}>{children(answers)}</WantsRun.Provider>;
}
