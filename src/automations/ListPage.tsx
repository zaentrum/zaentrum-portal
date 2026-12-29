import { useState } from 'react';
import { Banner, Button, DataTable, EmptyState, Heading, Status } from '@nalet/design-system';
import type { DataTableColumn } from '@nalet/design-system';
import { Link, useNavigate } from 'react-router-dom';
import { faultText, fromText, leftOutWhy, type LeftOut, type List, type Row } from '../lib/automations';
import { words } from '../lib/automationsWords';
import { relativeText } from '../lib/automationRuns';
import { New } from './Dialogs';
import { FullName, Loading, Paused, StateStatus, useHeadingFocus, useLoad } from './parts';
import { RunStatus } from './runParts';
import { useNarrow } from './useNarrow';

type Line = { key: string; row: Row } | { key: string; left: LeftOut };

// Its state, and how long ago it began.
function LastRunOf({ run }: { run: Row['lastRun'] }) {
  if (!run) return '—';
  return (
    <span className="automations__last">
      <RunStatus state={run.state} appearance="text" />
      <span className="automations__label">{relativeText(run.began, Date.now())}</span>
    </span>
  );
}

// ListPage is /portal/automations (R.C38): every automation in the order the
// server answers them, those that wait first, and behind them those left out.
export function ListPage() {
  const { data, problem, reading, load } = useLoad<List>('/automations');
  const navigate = useNavigate();
  const page = useHeadingFocus(true);
  const narrow = useNarrow();
  const [making, setMaking] = useState(false);

  const rows: Line[] = [
    ...(data?.automations ?? []).map((row) => ({ key: row.name, row })),
    ...(data?.leftOut ?? []).map((left) => ({ key: `left ${left.name}`, left })),
  ];
  const columns: DataTableColumn<Line>[] = [
    {
      id: 'automation',
      header: words.field.automation,
      importance: 'high',
      cell: (l) =>
        'row' in l ? (
          <span className="automations__titled">
            <Link className="automations__data" to={encodeURIComponent(l.row.name)}>
              {l.row.title}
            </Link>
            <FullName name={l.row.name} />
          </span>
        ) : (
          <FullName name={l.left.name} />
        ),
    },
    {
      id: 'from',
      header: words.field.from,
      importance: 'high',
      cell: (l) => <span className="automations__data">{fromText('row' in l ? l.row : l.left)}</span>,
    },
    {
      id: 'version',
      header: words.field.version,
      importance: 'low',
      cell: (l) =>
        'row' in l ? (
          <span className="automations__titled">
            <span>{l.row.version ?? '—'}</span>
            {l.row.newer !== null && <span>{`${words.approve.new} ${l.row.newer}`}</span>}
            {l.row.draft && l.row.version !== null && <span>{words.field.draft}</span>}
          </span>
        ) : null,
    },
    {
      id: 'state',
      header: words.field.state,
      importance: 'low',
      cell: (l) =>
        'row' in l ? (
          <span className="automations__titled">
            <StateStatus state={l.row.state} />
            {l.row.fault && <Status state="error">{faultText(l.row.fault)}</Status>}
            {l.row.pausedBy.length > 0 && (
              <span className="automations__by">
                <Paused by={l.row.pausedBy} rows={data!.automations} />
              </span>
            )}
          </span>
        ) : (
          <span className="automations__titled">
            <StateStatus state="left-out" />
            <details className="automations__long">
              <summary>{words.details}</summary>
              <ul className="automations__list">
                {leftOutWhy(l.left.why).map((why, i) => (
                  <li key={i}>{why.detail ? `${why.detail}: ${why.message}` : why.message}</li>
                ))}
              </ul>
            </details>
          </span>
        ),
    },
    // Not there from a portal-api before runs: then there is no column.
    ...(data?.automations.some((a) => a.lastRun !== undefined)
      ? [{ id: 'lastRun', header: words.run.lastRun, importance: 'low' as const, cell: (l: Line) => ('row' in l ? <LastRunOf run={l.row.lastRun} /> : null) }]
      : []),
  ];

  return (
    <div className="automations" ref={page}>
      <header className="automations__head">
        <Heading level={1} chevron>
          {words.title}
        </Heading>
        {/* The editor doesn't open on a phone, so nothing new is made there. */}
        {data && !narrow && (
          <Button variant="primary" onClick={() => setMaking(true)}>
            {words.action.new}
          </Button>
        )}
      </header>
      {making && <New onClose={() => setMaking(false)} onMade={(name) => navigate(`${encodeURIComponent(name)}/edit`, { state: { heading: true } })} />}
      {!data ? (
        problem ? (
          <EmptyState
            illustration="error"
            title={words.failed}
            actions={
              <Button loading={reading} onClick={() => void load()}>
                {words.tryAgain}
              </Button>
            }
            details={`${problem.message}\n${problem.detail ?? ''}`.trim()}
          />
        ) : (
          <Loading blocks={[7]} />
        )
      ) : (
        <>
          {problem && <Banner state="error" details={problem.detail}>{problem.message}</Banner>}
          {!data.enabled && <Banner state="information">{words.off}</Banner>}
          {rows.length === 0 ? (
            <EmptyState illustration="empty" title={words.none} />
          ) : (
            <DataTable
              className="automations__worklist"
              aria-label={words.title}
              columns={columns}
              rows={rows}
              rowKey={(l) => l.key}
              growing={50}
              onRowPress={(l) => 'row' in l && navigate(encodeURIComponent(l.row.name))}
            />
          )}
        </>
      )}
    </div>
  );
}
