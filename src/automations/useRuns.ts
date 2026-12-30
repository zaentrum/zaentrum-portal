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
  type RunMark,
  type RunPage,
  type StepRow,
  type Visit,
} from '../lib/automationRuns';
import type { Definition } from '../lib/flow/form';
import { problemOf, type Problem } from '../lib/mail';
import { toldListOf } from '../lib/automationNotices';
import { askedOf, asks, type AskedOf } from '../lib/questions';
import { readAs } from '../lib/runDrawing';
import { Items, framesOf, itemQuery, type Choice, type FrameInfo } from '../lib/runItems';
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

// useAgain reads by itself while the page is seen and there is something that
// goes on: five seconds after each read, and at once when the page is seen
// again. schedule is called when a read has ended.
function useAgain(goesOn: () => boolean) {
  const timer = useRef<number | undefined>(undefined);
  const again = useRef<() => unknown>(() => {});
  const asks = useRef(goesOn);
  useEffect(() => {
    asks.current = goesOn;
  });
  const schedule = useCallback(() => {
    window.clearTimeout(timer.current);
    if (!asks.current() || document.visibilityState !== 'visible') return;
    timer.current = window.setTimeout(() => void again.current(), AGAIN_MS);
  }, []);
  const watch = useCallback((read: () => unknown) => {
    again.current = read;
    const seen = () => {
      if (document.visibilityState !== 'visible') window.clearTimeout(timer.current);
      else if (asks.current()) void read();
    };
    document.addEventListener('visibilitychange', seen);
    return () => {
      document.removeEventListener('visibilitychange', seen);
      window.clearTimeout(timer.current);
    };
  }, []);
  return { schedule, watch };
}

export interface Run {
  facts: RunPage;
  visits: Visit[];
  total: number;
  // The offset of the first time a step began that isn't read; null once the
  // log's last page is.
  next: number | null;
  // What its drawing and its flow's list are made from: the flow, null where it
  // can't be read, and the newest marks.
  definition?: Definition | null;
  marks?: RunMark[];
  // Its open questions, read with the run while it goes on and may ask.
  asked?: AskedOf;
}

// useRun is one run with its steps. While the page is seen and the run goes on
// it is read again five seconds after each answer, and at its end once more.
// The reads ask for the flow with the run's marks: the first for both, every
// later one for the marks.
export function useRun(id: string) {
  const [data, setData] = useState<Run | null>(null);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [gone, setGone] = useState(false);
  const [reading, setReading] = useState(false);
  const held = useRef<Run | null>(null);
  // over: nothing is read by itself; last: one read more.
  const phase = useRef<'going' | 'last' | 'over'>('going');
  const { schedule, watch } = useAgain(() => !!held.current && phase.current !== 'over');
  // The items chosen in the loops, and the frames of the flow they are of.
  const items = useRef(new Items());
  const frames = useRef(new Map<string, FrameInfo>());

  const failed = useCallback((e: unknown) => {
    if (refusalOf(e)?.code === 'no-run') {
      phase.current = 'over';
      held.current = null;
      setData(null);
      setGone(true);
    } else setProblem(problemOf(e));
  }, []);

  const { get, inTurn, alive } = useReads(failed, () => {
    setReading(false);
    schedule();
  });

  const page = useCallback(
    (limit: number, offset: number, drawn?: '1' | 'marks', chosen = '') =>
      get<RunPage>(`/automation-runs/${encodeURIComponent(id)}?limit=${limit}&offset=${offset}${drawn ? `&drawing=${drawn}${chosen}` : ''}`),
    [get, id],
  );

  const commit = useCallback((run: Run) => {
    held.current = run;
    setData(run);
    setProblem(null);
  }, []);

  // The marks of what is chosen now, sent at once: a press doesn't wait for a
  // read under way, and only the last press's answer is taken. The number and
  // the marks change together, with that answer.
  const readItems = useCallback(async () => {
    const ticket = items.current.ask();
    try {
      const answer = await page(1, 0, 'marks', itemQuery(ticket.items));
      const now = held.current;
      if (!alive.current || !now || !answer.marks) return;
      const what = items.current.answered(ticket, frames.current, now.marks ?? [], answer.marks);
      if (what === 'take') commit({ ...now, marks: answer.marks });
      else if (what === 'again') void readItems();
    } catch (e) {
      if (alive.current && held.current && items.current.failed(ticket)) failed(e);
    }
  }, [page, commit, alive, failed]);

  const choose = useCallback(
    (frame: string, how: Choice) => {
      const mark = held.current?.marks?.find((m) => m.step === frame);
      if (!mark?.shown || !mark.total) return;
      if (items.current.choose(frames.current, frame, mark.shown, mark.total, how)) void readItems();
    },
    [readItems],
  );

  const newest = useCallback(async () => {
    const before = held.current;
    // As far as was read before, as one read can.
    const size = Math.min(MOST_STEPS, Math.max(PAGE, before ? (before.next ?? before.total) : 0));
    // A flow that can't be read has no marks to ask for.
    const drawn = before?.definition === null ? undefined : before?.definition ? 'marks' : '1';
    const ticket = items.current.ask();
    const first = await page(size, 0, drawn, itemQuery(ticket.items));
    const flow = drawn === '1' ? (first.definition ?? null) : before?.definition;
    if (drawn === '1') frames.current = framesOf(flow);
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
    // What a press brought meanwhile stays: these marks may be of another item.
    const now = held.current?.marks;
    const what = first.marks ? items.current.answered(ticket, frames.current, now ?? [], first.marks) : 'drop';
    const marks = what === 'take' || !now ? first.marks : now;
    const visits = mergeNewest(read, before?.visits ?? [], visitKey);
    // The questions that are open, read with the run so that both say the
    // same. Where they can't be read, what was read stays.
    let asked = held.current?.asked;
    if (!isOver(first.state) && (asks(flow) || (!flow && visits.some((v) => v.rows.some((r) => r.kind === 'ask'))))) {
      try {
        asked = askedOf(first.id, toldListOf(await get<unknown>('/automation-notices')));
      } catch {
        // asked stays
      }
      if (!alive.current) return;
    }
    commit({ facts: first, visits, total: first.total, next: cursor, definition: flow, marks, asked });
    if (what === 'again') void readItems();
  }, [page, commit, alive, readItems, get]);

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
        if (alive.current) commit({ ...now, visits: appendOlder(now.visits, visitsOf(older.steps), visitKey), total: older.total, next: older.next ?? null });
      }),
    [inTurn, newest, page, commit, alive],
  );

  useEffect(() => {
    void read();
    return watch(read);
  }, [read, watch]);

  return { data, problem, gone, reading, read, more, choose };
}

// useStep is the one step selected below the drawing, with its texts as far as
// they are answered. It is read when another is selected, and again only where
// its mark says it changed; what was read stays until the new is there.
export function useStep(id: string, mark: RunMark | undefined) {
  const send = useSend();
  const latest = useRef(send);
  latest.current = send;
  const [held, setHeld] = useState<{ path: string; rows?: StepRow[]; problem?: Problem }>({ path: '' });
  const [again, setAgain] = useState(0);
  const path = mark?.path;
  const as = mark && readAs(mark);

  useEffect(() => {
    if (path === undefined) return;
    let left = false;
    // The problem goes with the read that asks anew.
    setHeld((now) => ({ path, rows: now.path === path ? now.rows : undefined }));
    latest.current<RunPage>(`/automation-runs/${encodeURIComponent(id)}?step=${encodeURIComponent(path)}`).then(
      (page) => !left && setHeld({ path, rows: page.steps }),
      (e) => !left && setHeld((now) => ({ ...now, problem: problemOf(e) })),
    );
    return () => {
      left = true;
    };
  }, [id, path, as, again]);

  return {
    rows: path !== undefined && held.path === path ? held.rows : undefined,
    problem: path !== undefined && held.path === path ? held.problem : undefined,
    retry: () => setAgain((n) => n + 1),
  };
}

interface Asked {
  // The rows as they were last read with more of their texts.
  rows?: Map<string, StepRow>;
  // Why they couldn't be read anew.
  problem?: Problem;
}

// useWhole asks, once for each opened row that has a text only begun, for the
// rows of that time with more of their texts, and keeps them while the page is
// open. Where the rows change it asks again, and what was read stays until the
// new is there.
export function useWhole(id: string, rows: Keyed[], open: Set<string>) {
  const send = useSend();
  const [held, setHeld] = useState<Record<string, Asked>>({});
  // For each time asked for, the rows as they stood.
  const asked = useRef(new Map<string, string>());
  const [again, setAgain] = useState(0);

  useEffect(() => {
    for (const r of rows) {
      const { path } = r.row;
      if (!open.has(r.key) || !hasCut(r.row)) continue;
      const as = JSON.stringify(rows.filter((o) => o.row.path === path).map((o) => o.row));
      if (asked.current.get(path) === as) continue;
      asked.current.set(path, as);
      const put = (answer: Asked) => {
        if (asked.current.get(path) === as) setHeld((now) => ({ ...now, [path]: { rows: now[path]?.rows, ...answer } }));
      };
      setHeld((now) => ({ ...now, [path]: { rows: now[path]?.rows } }));
      send<RunPage>(`/automation-runs/${encodeURIComponent(id)}?step=${encodeURIComponent(path)}`).then(
        (page) => put({ rows: new Map(keyed(visitsOf(page.steps)).map((k) => [k.key, k.row])) }),
        (e) => put({ problem: problemOf(e) }),
      );
    }
  }, [id, rows, open, send, again]);

  return {
    // The row with more of its texts, as far as it was read, and why it couldn't
    // be read where a text of it is still only begun.
    wholeOf: (r: Keyed): { row?: StepRow; problem?: Problem } => {
      const at = held[r.row.path];
      return { row: at?.rows?.get(r.key), problem: hasCut(r.row) ? at?.problem : undefined };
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

const goingOf = (runs: Runs | null) => (runs?.runs ?? []).filter((r) => !isOver(r.state));

// useRuns are the runs of an automation, the newest first: 50, and "show more"
// 50 more, with those that came meanwhile above. While one of them goes on they
// are read again like a run's page, and ended is called where one ended since.
export function useRuns(name: string, ended: () => void) {
  const [data, setData] = useState<Runs | null>(null);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [busy, setBusy] = useState(false);
  const held = useRef<Runs | null>(null);
  const tell = useRef(ended);
  useEffect(() => {
    tell.current = ended;
  });
  const { schedule, watch } = useAgain(() => goingOf(held.current).length > 0);
  const { get, inTurn, alive } = useReads((e) => setProblem(problemOf(e)), schedule);
  const page = useCallback((offset: number) => get<RunList>(`/automations/${encodeURIComponent(name)}/runs?limit=${PAGE}&offset=${offset}`), [get, name]);

  const commit = useCallback((runs: RunFacts[], total: number) => {
    held.current = { runs, total };
    setData(held.current);
    setProblem(null);
  }, []);

  const newest = useCallback(async () => {
    const before = held.current;
    const first = await page(0);
    let read = first.runs;
    // Read on until the newest held is met, and each held one that goes on.
    const top = before?.runs[0]?.id;
    const sought = [...(top ? [top] : []), ...goingOf(before).map((r) => r.id)];
    const has = (id: string) => read.some((r) => r.id === id);
    for (let offset = PAGE; offset < first.total && !sought.every(has); offset += PAGE) {
      read = appendOlder(read, (await page(offset)).runs, runKey);
    }
    if (!alive.current) return;
    commit(mergeNewest(read, before?.runs ?? [], runKey), first.total);
    if (!before) return;
    // Ended since: one that went on, or a new one that is over already.
    const over = new Map(before.runs.map((r) => [r.id, isOver(r.state)]));
    const fresh = top ? read.findIndex((r) => r.id === top) : read.length;
    if (read.some((r, i) => isOver(r.state) && (over.has(r.id) ? !over.get(r.id) : i < fresh))) tell.current();
  }, [page, commit, alive]);

  const read = useCallback(() => inTurn(newest), [inTurn, newest]);

  const load = useCallback(() => {
    setBusy(true);
    return read().then(() => setBusy(false));
  }, [read]);

  const more = useCallback(() => {
    setBusy(true);
    return inTurn(async () => {
      await newest();
      const now = held.current;
      if (!now) return;
      const older = await page(now.runs.length);
      if (alive.current) commit(appendOlder(now.runs, older.runs, runKey), older.total);
    }).then(() => setBusy(false));
  }, [inTurn, newest, page, commit, alive]);

  useEffect(() => {
    void load();
    return watch(read);
  }, [load, read, watch]);

  return { data, problem, busy, read, load, more };
}
