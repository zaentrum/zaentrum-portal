import { useCallback, useEffect, useRef, useState } from 'react';
import { refusalOf } from '../lib/automations';
import {
  AGAIN_MS,
  MOST_STEPS,
  PAGE,
  appendOlder,
  hasCut,
  isOver,
  keyed,
  mergeNewest,
  runKey,
  visitKey,
  visitsOf,
  type Keyed,
  type RunFacts,
  type RunList,
  type RunPage,
  type StepRow,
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
  // The offset of the first time a step began that isn't read; null once the
  // log's last page is.
  next: number | null;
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
    (run: Run) => {
      held.current = run;
      remember();
      setData(run);
      setProblem(null);
    },
    [remember],
  );

  const newest = useCallback(async () => {
    const before = held.current;
    // As far as was read before, as one read can.
    const size = Math.min(MOST_STEPS, Math.max(PAGE, before ? (before.next ?? before.total) : 0));
    const first = await page(size, 0);
    let read = visitsOf(first.steps);
    let next = first.next;
    // More steps began than a page holds: read on until what is held is met.
    const top = before?.visits[0]?.path;
    while (top && next !== undefined && !read.some((v) => v.path === top)) {
      const older = await page(MOST_STEPS, next);
      read = appendOlder(read, visitsOf(older.steps), visitKey);
      next = older.next;
    }
    if (!alive.current) return;
    if (!isOver(first.state)) phase.current = 'going';
    else phase.current = before && phase.current === 'going' ? 'last' : 'over';
    // Where what is older goes on: as far down as was read, now or before, which
    // the steps begun since have moved.
    let cursor: number | null = next ?? null;
    if (before && top) cursor = before.next === null || next === undefined ? null : Math.max(before.next + first.total - before.total, next);
    commit({ facts: first, visits: mergeNewest(read, before?.visits ?? [], visitKey), total: first.total, next: cursor });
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
        if (!now || now.next === null) return;
        const older = await page(PAGE, now.next);
        if (alive.current) commit({ facts: now.facts, visits: appendOlder(now.visits, visitsOf(older.steps), visitKey), total: older.total, next: older.next ?? null });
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

interface Asked {
  // The rows as they stood when more of their texts was asked for.
  of: string;
  rows?: Map<string, StepRow>;
  problem?: Problem;
}

// useWhole asks, once for each opened row that has a text only begun, for the
// rows of that time with more of their texts, and keeps them while the page is
// open and the rows don't change.
export function useWhole(id: string, rows: Keyed[], open: Set<string>) {
  const send = useSend();
  const [held, setHeld] = useState<Record<string, Asked>>({});
  const asked = useRef(new Map<string, string>());
  const [again, setAgain] = useState(0);
  const of = useCallback((path: string) => JSON.stringify(rows.filter((r) => r.row.path === path).map((r) => r.row)), [rows]);

  useEffect(() => {
    for (const r of rows) {
      const { path } = r.row;
      if (!open.has(r.key) || !hasCut(r.row)) continue;
      const as = of(path);
      if (asked.current.get(path) === as) continue;
      asked.current.set(path, as);
      const put = (answer: Omit<Asked, 'of'>) => {
        if (asked.current.get(path) === as) setHeld((now) => ({ ...now, [path]: { of: as, ...answer } }));
      };
      setHeld((now) => ({ ...now, [path]: { of: as } }));
      send<RunPage>(`/automation-runs/${encodeURIComponent(id)}?step=${encodeURIComponent(path)}`).then(
        (page) => put({ rows: new Map(keyed(visitsOf(page.steps)).map((k) => [k.key, k.row])) }),
        (e) => put({ problem: problemOf(e) }),
      );
    }
  }, [id, rows, open, of, send, again]);

  return {
    // The row with more of its texts, or that it couldn't be read; neither while
    // it is on its way.
    wholeOf: (r: Keyed): { row?: StepRow; problem?: Problem } => {
      const at = held[r.row.path];
      if (!at || at.of !== of(r.row.path)) return {};
      return { row: at.rows?.get(r.key), problem: at.problem };
    },
    retry: (path: string) => {
      asked.current.delete(path);
      setAgain((n) => n + 1);
    },
  };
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
