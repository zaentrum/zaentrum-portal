import { useCallback, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Status, Table } from '@nalet/design-system';
import type { TableColumn } from '@nalet/design-system';
import { QUIET_MS } from '../home/Loading';
import { usePortalApi } from '../lib/api';
import { cut, isLong, type PausedBy, type Row, type State } from '../lib/automations';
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
  const [problem, setProblem] = useState<Problem | null>(null);
  const [reading, setReading] = useState(false);
  const reads = useRef(0);

  const load = useCallback(async () => {
    const nth = ++reads.current;
    setReading(true);
    try {
      const next = await latest.current<T>(path);
      if (nth !== reads.current) return;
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
    setData(next);
  }, []);

  return { data, problem, reading, load, set };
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

// A value of a definition, whole: a long one is cut, and opens.
export function Value({ text }: { text: string }) {
  if (!isLong(text)) return <span className="automations__data">{text}</span>;
  return (
    <details className="automations__long">
      <summary>
        <span className="automations__data">{cut(text)}</span> <span className="automations__more">{words.action.more}</span>
      </summary>
      <pre tabIndex={0}>{text}</pre>
    </details>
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
