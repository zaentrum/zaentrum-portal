import { useEffect, useRef } from 'react';
import { Banner, Button, DataTable, EmptyState } from '@nalet/design-system';
import type { DataTableColumn } from '@nalet/design-system';
import { Link, useNavigate } from 'react-router-dom';
import type { Doc } from '../lib/automations';
import { progressOf, reasonOf, tookText, type RunFacts } from '../lib/automationRuns';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import { own } from '../lib/flow/form';
import { Card, Loading } from './parts';
import { RunStatus, Shown, StartedBy } from './runParts';
import { KeptPlace } from './useKeptPlace';
import { useRuns } from './useRuns';

// The runs of an automation, the newest first (R.C38). acted counts what was
// done on the page, after which they are read again; onEnded is called where a
// run ended since the last read.
export function RunsCard({ doc, acted, onEnded }: { doc: Doc; acted: number; onEnded: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const { data, problem, busy, read, load, more } = useRuns(doc.name, onEnded);
  const navigate = useNavigate();
  const readFor = useRef(acted);
  useEffect(() => {
    if (readFor.current === acted) return;
    readFor.current = acted;
    void read();
  }, [acted, read]);
  const at = (run: RunFacts) => `runs/${encodeURIComponent(run.id)}`;

  const columns: DataTableColumn<RunFacts>[] = [
    { id: 'started', header: words.run.started, importance: 'high', cell: (r) => <Link to={at(r)}>{dateText(r.began)}</Link> },
    { id: 'by', header: words.run.startedBy, importance: 'high', cell: (r) => <StartedBy run={r} /> },
    {
      id: 'state',
      header: words.field.state,
      importance: 'low',
      cell: (r) => {
        const why = reasonOf(r);
        return (
          <span className="automations__titled">
            <RunStatus state={r.state} />
            {why && <span className="automations__label automations__word">{why.word}</span>}
          </span>
        );
      },
    },
    { id: 'took', header: words.run.took, importance: 'low', cell: (r) => tookText(r.began, r.ended) ?? '—' },
    // Of a campaign, and of any whose runs say how far they are.
    ...(own(doc.definition, 'campaign') === true || data?.runs.some((r) => r.progress)
      ? [{ id: 'progress', header: words.run.progress, importance: 'low' as const, cell: (r: RunFacts) => (r.progress ? progressOf(r.progress).text : '—') }]
      : []),
  ];

  return (
    <Card name="runs" heading={words.run.runs}>
      <KeptPlace box={box} />
      {!data ? (
        problem ? (
          <EmptyState
            size="sm"
            headingLevel={3}
            illustration="error"
            title={words.run.runsFailed}
            actions={
              <Button loading={busy} onClick={() => void load()}>
                {words.tryAgain}
              </Button>
            }
            details={`${problem.message}\n${problem.detail ?? ''}`.trim()}
          />
        ) : (
          <Loading blocks={[4]} />
        )
      ) : (
        <>
          {problem && (
            <Banner state="error" details={problem.detail}>
              {problem.message}
            </Banner>
          )}
          {data.runs.length === 0 ? (
            <EmptyState size="sm" headingLevel={3} illustration="empty" title={words.run.none} />
          ) : (
            <div ref={box} className="automations__runs">
              <DataTable
                className="automations__worklist"
                aria-label={words.run.runs}
                columns={columns}
                rows={data.runs}
                rowKey={(r) => r.id}
                stickyHeader={false}
                onRowPress={(r) => navigate(at(r))}
              />
              <Shown shown={data.runs.length} total={data.total} busy={busy} onMore={() => void more()} />
            </div>
          )}
        </>
      )}
    </Card>
  );
}
