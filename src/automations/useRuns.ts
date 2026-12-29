import { useCallback, useEffect, useRef, useState } from 'react';
import { refusalOf } from '../lib/automations';
import {
  AGAIN_MS,
  MOST_STEPS,
  PAGE,
  appendOlder,
  isOver,
  mergeNewest,
  runKey,
  visitKey,
  visitsOf,
  type RunFacts,
  type RunList,
  type RunPage,
  type Visit,
} from '../lib/automationRuns';
import { problemOf, type Problem } from '../lib/mail';
import { useSend } from './parts';

// Reads are made one after another, with the newest of the sign-in's tokens;
// an answer that comes after the page was left is not taken.
function useReads(onFailure: (e: unknown) => void, after: () => void) {
  const send = useSend();
  const latest = useRef(send);
  const failed = useRef(onFailure);
  const then = useRef(after);
  useEffect(() => {
    latest.current = send;
    failed.current = onFailure;
    then.current = after;
  });
  const alive = useRef(true);
  const queue = useRef(Promise.resolve());
  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const get = useCallback(<T,>(path: string) => latest.current<T>(path), []);
  const inTurn = useCallback((job: () => Promise<void>) => {
    queue.current = queue.current
      .then(job)
      .catch((e) => {
        if (alive.current) failed.current(e);
      })
      .then(() => {
        if (alive.current) then.current();
      });
    return queue.current;
  }, []);
  return { get, inTurn, alive };
}

export interface Run {
  facts: RunPage;
  visits: Visit[];
  total: number;
}

// useRun is one run with its steps. While the page is seen and the run goes on
// it is read again five seconds after each answer, and at its end once more.
// remember is asked before what was read is set.
export function useRun(id: string, remember: () => void) {
  const [data, setData] = useState<Run | null>(null);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [gone, setGone] = useState(false);
  const [reading, setReading] = useState(false);
  const held = useRef<Run | null>(null);
  // over: nothing is read by itself; last: one read more.
  const phase = useRef<'going' | 'last' | 'over'>('going');
  const timer = useRef<number | undefined>(undefined);
  const again = useRef(() => {});

  const schedule = useCallback(() => {
    window.clearTimeout(timer.current);
    setReading(false);
    if (!held.current || phase.current === 'over' || document.visibilityState !== 'visible') return;
    timer.current = window.setTimeout(() => again.current(), AGAIN_MS);
  }, []);

  const { get, inTurn, alive } = useReads((e) => {
    if (refusalOf(e)?.code === 'no-run') {
      phase.current = 'over';
      held.current = null;
      setData(null);
      setGone(true);
    } else setProblem(problemOf(e));
  }, schedule);

  const page = useCallback((limit: number, offset: number) => get<RunPage>(`/automation-runs/${encodeURIComponent(id)}?limit=${limit}&offset=${offset}`), [get, id]);

  const commit = useCallback(
    (facts: RunPage, visits: Visit[]) => {
      held.current = { facts, visits, total: facts.total };
      remember();
      setData(held.current);
      setProblem(null);
    },
    [remember],
  );

  const newest = useCallback(async () => {
    const before = held.current;
    const size = Math.min(MOST_STEPS, Math.max(PAGE, before?.visits.length ?? 0));
    const first = await page(size, 0);
    let read = visitsOf(first.steps);
    // More steps began than a page holds: read on until what is held is met.
    const top = before?.visits[0]?.path;
    for (let offset = size; top && offset < first.total && !read.some((v) => v.path === top); offset += MOST_STEPS) {
      read = appendOlder(read, visitsOf((await page(MOST_STEPS, offset)).steps), visitKey);
    }
    if (!alive.current) return;
    if (!isOver(first.state)) phase.current = 'going';
    else phase.current = before && phase.current === 'going' ? 'last' : 'over';
    commit(first, mergeNewest(read, before?.visits ?? [], visitKey));
  }, [page, commit, alive]);

  const read = useCallback(() => {
    setReading(true);
    return inTurn(newest);
  }, [inTurn, newest]);

  const more = useCallback(
    () =>
      inTurn(async () => {
        await newest();
        const now = held.current;
        if (!now) return;
        const older = await page(PAGE, now.visits.length);
        if (alive.current) commit(now.facts, appendOlder(now.visits, visitsOf(older.steps), visitKey));
      }),
    [inTurn, newest, page, commit, alive],
  );

  useEffect(() => {
    again.current = () => void read();
  }, [read]);

  useEffect(() => {
    void read();
    const seen = () => {
      if (document.visibilityState !== 'visible') window.clearTimeout(timer.current);
      else if (held.current && phase.current !== 'over') void read();
    };
    document.addEventListener('visibilitychange', seen);
    return () => {
      document.removeEventListener('visibilitychange', seen);
      window.clearTimeout(timer.current);
    };
  }, [read]);

  return { data, problem, gone, reading, read, more };
}

export interface Runs {
  runs: RunFacts[];
  total: number;
}

// useRuns are the runs of an automation, the newest first: 50, and "show more"
// 50 more, with those that came meanwhile above.
export function useRuns(name: string, remember: () => void) {
  const [data, setData] = useState<Runs | null>(null);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [busy, setBusy] = useState(false);
  const held = useRef<Runs | null>(null);
  const { get, inTurn, alive } = useReads(
    (e) => setProblem(problemOf(e)),
    () => setBusy(false),
  );
  const page = useCallback((offset: number) => get<RunList>(`/automations/${encodeURIComponent(name)}/runs?limit=${PAGE}&offset=${offset}`), [get, name]);

  const commit = useCallback(
    (runs: RunFacts[], total: number) => {
      held.current = { runs, total };
      remember();
      setData(held.current);
      setProblem(null);
    },
    [remember],
  );

  const newest = useCallback(async () => {
    const before = held.current;
    const first = await page(0);
    let read = first.runs;
    const top = before?.runs[0]?.id;
    for (let offset = PAGE; top && offset < first.total && !read.some((r) => r.id === top); offset += PAGE) {
      read = appendOlder(read, (await page(offset)).runs, runKey);
    }
    if (alive.current) commit(mergeNewest(read, before?.runs ?? [], runKey), first.total);
  }, [page, commit, alive]);

  const load = useCallback(() => {
    setBusy(true);
    return inTurn(newest);
  }, [inTurn, newest]);

  const more = useCallback(() => {
    setBusy(true);
    return inTurn(async () => {
      await newest();
      const now = held.current;
      if (!now) return;
      const older = await page(now.runs.length);
      if (alive.current) commit(appendOlder(now.runs, older.runs, runKey), older.total);
    });
  }, [inTurn, newest, page, commit, alive]);

  useEffect(() => {
    void load();
  }, [load]);

  return { data, problem, busy, load, more };
}
