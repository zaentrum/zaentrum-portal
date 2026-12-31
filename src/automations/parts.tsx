import { useCallback, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Heading, Status, Table } from '@nalet/design-system';
import type { TableColumn } from '@nalet/design-system';
import { useLocation } from 'react-router-dom';
import { QUIET_MS } from '../home/Loading';
import { usePortalApi } from '../lib/api';
import { cut, isLong, shown, type PausedBy, type Row, type State } from '../lib/automations';
import { nextOrder } from '../lib/automationSwitch';
import { words } from '../lib/automationsWords';
import { problemOf, type Problem } from '../lib/mail';

// useLoad reads one of portal-api's answers, with the newest of the sign-in's
// tokens, and reads again when it is asked to. An earlier read's answer that
// comes late is not taken.
export function useLoad<T>(path: string) {
  const api = usePortalApi();
  const latest = useRef(api);
  useEffect(() => {
    latest.current = api;
  }, [api]);
  const [data, setData] = useState<T | null>(null);
  // When data was asked for, against presses.
  const [order, setOrder] = useState(0);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [reading, setReading] = useState(false);
  const reads = useRef(0);

  const load = useCallback(async () => {
    const nth = ++reads.current;
    const began = nextOrder();
    setReading(true);
    try {
      const next = await latest.current<T>(path);
      if (nth !== reads.current) return;
      setOrder(began);
      setData(next);
      setProblem(null);
    } catch (e) {
      if (nth === reads.current) setProblem(problemOf(e));
    } finally {
      if (nth === reads.current) setReading(false);
    }
  }, [path]);

  useEffect(() => {
    void load();
  }, [load]);

  // What an action answered is newer than a read that is on its way.
  const set = useCallback((next: T) => {
    reads.current++;
    setReading(false);
    setProblem(null);
    setOrder(nextOrder());
    setData(next);
  }, []);

  return { data, order, problem, reading, load, set };
}

// How long what is being sent has to be answered.
export const SEND_MS = 30_000;

// useSend is portal-api for what is sent and waited for: it has an end, after
// which the call has failed.
export function useSend() {
  const api = usePortalApi();
  return useCallback(
    async function send<T>(path: string, init?: RequestInit): Promise<T> {
      const stop = new AbortController();
      const timer = window.setTimeout(() => stop.abort(), SEND_MS);
      try {
        return await api<T>(path, { ...init, signal: stop.signal });
      } finally {
        window.clearTimeout(timer);
      }
    },
    [api],
  );
}

// Seen is what has to be noticed, as a refusal: whenever it says something
// new, it is scrolled into view and takes the focus.
export function Seen({ of, children }: { of: unknown; children: ReactNode }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    ref.current?.focus({ preventScroll: true });
    ref.current?.scrollIntoView({ block: 'nearest' });
  }, [of]);
  return (
    <div className="automations__seen" ref={ref} tabIndex={-1}>
      {children}
    </div>
  );
}

// useHeadingFocus gives the focus to the page's heading, once it is there, to a
// page that was opened by an action which took away what had it. Not where the
// person has put it elsewhere while the page was read.
export function useHeadingFocus(ready: boolean) {
  const state = useLocation().state as { heading?: boolean } | null;
  const wanted = useRef(!!state?.heading);
  const page = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const heading = page.current?.querySelector('h1');
    if (!wanted.current || !ready || !heading) return;
    wanted.current = false;
    if (document.activeElement && document.activeElement !== document.body) return;
    heading.setAttribute('tabindex', '-1');
    heading.focus();
  });
  return page;
}

// Data is a text of a person's or an app's, held apart from what stands around
// it, with what can't be seen written out.
export function Data({ text }: { text: string }) {
  return <bdi className="automations__data automations__exact">{shown(text)}</bdi>;
}

// Loading is nothing for 0.4 seconds, then grey blocks in the shape of what
// comes: each number is a table with that many rows.
export function Loading({ blocks }: { blocks: number[] }) {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setShown(true), QUIET_MS);
    return () => window.clearTimeout(timer);
  }, []);
  return (
    <div className="automations__loading" aria-busy="true">
      {shown &&
        blocks.map((rows, block) => (
          <div key={block} className="automations__block" aria-hidden="true">
            {Array.from({ length: rows }, (_, row) => (
              <div key={row} />
            ))}
          </div>
        ))}
    </div>
  );
}

export function FullName({ name }: { name: string }) {
  return <code className="automations__name">{name}</code>;
}

// A title with the full name under it.
export function Titled({ title, name }: { title: string; name: string }) {
  return (
    <span className="automations__titled">
      <span className="automations__data">{title}</span>
      <FullName name={name} />
    </span>
  );
}

const STATUS = { draft: 'neutral', on: 'success', paused: 'neutral',waiting: 'warning', 'left-out': 'error', removed: 'neutral' } as const;

export function StateStatus({ state }: { state: State }) {
  return <Status state={STATUS[state]}>{words.state[state]}</Status>;
}

// Each who paused it: an admin, a restore, or an automation by its title and
// full name.
export function Paused({ by, rows }: { by: PausedBy[]; rows: Row[] }) {
  return (
    <ul className="automations__list">
      {by.map((p) => (
        <li key={`${p.by} ${p.name}`}>
          {p.by === 'admin' ? (
            words.field.byAdmin
          ) : p.by === 'restore' ? (
            words.field.byRestore
          ) : (
            <Titled title={rows.find((r) => r.name === p.name)?.title ?? p.name} name={p.name} />
          )}
        </li>
      ))}
    </ul>
  );
}

// A value of a definition, as valueText wrote it, whole: its spaces as they
// are, held apart from what stands around it. A long one is cut, and opens.
export function Value({ text }: { text: string }) {
  if (!isLong(text)) return <bdi className="automations__data automations__exact">{text}</bdi>;
  return (
    <details className="automations__long">
      <summary>
        <bdi className="automations__data automations__exact">{cut(text)}</bdi> <span className="automations__more">{words.action.more}</span>
      </summary>
      <pre tabIndex={0}>
        <bdi>{text}</bdi>
      </pre>
    </details>
  );
}

// A part of a page: its heading, an action beside it, and what it holds.
export function Card({ name, heading, action, children }: { name: string; heading: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="automations__card" aria-labelledby={`automations-${name}`}>
      <div className="automations__cardhead">
        <Heading level={2} id={`automations-${name}`}>
          {heading}
        </Heading>
        {action}
      </div>
      {children}
    </section>
  );
}

export interface Column<R> {
  header: string;
  cell: (row: R) => ReactNode;
}

// Rows is a table that stands as cards where there is no room for its columns:
// each value then carries its column's label.
export function Rows<R>({ label, columns, rows, rowKey }: { label: string; columns: Column<R>[]; rows: R[]; rowKey: (row: R) => string }) {
  const all: TableColumn<R>[] = columns.map((c, i) => ({
    key: String(i) as keyof R & string,
    header: c.header,
    render: (row: R) => (
      <>
        <span className="automations__k">{c.header}</span>
        <span className="automations__v">{c.cell(row)}</span>
      </>
    ),
  }));
  return <Table className="automations__table" aria-label={label} columns={all} rows={rows} rowKey={rowKey} />;
}
