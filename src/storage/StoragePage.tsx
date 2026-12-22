import { useCallback, useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { useAuth } from 'react-oidc-context';
import { Banner, Button, EmptyState, Heading, Status, Table, Text } from '@nalet/design-system';
import type { TableColumn } from '@nalet/design-system';
import { QUIET_MS } from '../home/Loading';
import { usePortalApi } from '../lib/api';
import { problemOf, type Problem } from '../lib/mail';
import {
  MEASURE_MS,
  MEASURE_POLL_MS,
  PAGE,
  hasMore,
  keptLibrary,
  kindWord,
  libraryRows,
  moreTitles,
  partialOf,
  sizeText,
  storageWords as words,
  titleHref,
  volumeRows,
  type Database,
  type LibraryRow,
  type StorageDoc,
  type Title,
  type VolumeRow,
} from '../lib/storage';
import './storage.css';

// A poll that hangs is given up, so that the wait ends when it should.
const POLL_TIMEOUT_MS = 8_000;

// StoragePage is the storage page (R.C21): the volumes, what the library takes,
// the databases and the largest titles, for admins.
export function StoragePage() {
  // Another user starts from an empty page: no answer of the one before is shown.
  const who = useAuth().user?.profile.sub ?? '';
  return <Storage key={who} />;
}

// The titles shown, and how many the last page read had.
interface Shown {
  titles: Title[];
  lastPage: number;
}

// The measuring the page waits for, and until when.
interface Waiting {
  request: string;
  until: number;
}

function Storage() {
  const api = usePortalApi();
  // The sign-in's token is renewed while the page is open, and the fetch with
  // it: the page reads with the newest, and doesn't read again for that alone.
  const latest = useRef(api);
  useEffect(() => {
    latest.current = api;
  }, [api]);
  const [doc,setDoc] = useState<StorageDoc | null>(null);
  const [shown, setShown] = useState<Shown>({ titles: [], lastPage: 0 });
  const [loadProblem, setLoadProblem] = useState<Problem | null>(null);
  const [measureProblem, setMeasureProblem] = useState<Problem | null>(null);
  const [moreProblem, setMoreProblem] = useState<Problem | null>(null);
  const [retrying, setRetrying] = useState(false);
  const [asking, setAsking] = useState(false);
  const [waiting, setWaiting] = useState<Waiting | null>(null);
  const [reading, setReading] = useState(false);
  // The read asked last: an answer to an earlier one is older than the page.
  const reads = useRef(0);
  const pageRef = useRef<HTMLDivElement>(null);
  // Where the focus goes once a button that had it is over.
  const landing = useRef<'measure' | 'more' | 'library' | null>(null);
  const firstNew = useRef(0);

  const load = useCallback(async () => {
    const nth = ++reads.current;
    try {
      const next = await latest.current<StorageDoc>('/storage');
      if (nth !== reads.current) return;
      setLoadProblem(null);
      setMoreProblem(null);
      // A catalog that did not answer this time leaves what it said before.
      setDoc((cur) => keptLibrary(cur, next));
      // Further pages that were shown stay: these titles are the first alone.
      setShown((cur) =>
        next.libraryError || (cur.titles.length > PAGE && next.largest.length === PAGE)
          ? cur
          : { titles: next.largest, lastPage: next.largest.length },
      );
    } catch (e) {
      if (nth === reads.current) setLoadProblem(problemOf(e));
    }
  }, []);

  useEffect(() => {
    void load();
  }, [load]);

  // try again keeps what the page shows while it asks.
  async function retry() {
    setRetrying(true);
    landing.current = 'library';
    await load();
    setRetrying(false);
  }

  async function showMore() {
    if (reading) return;
    setReading(true);
    setMoreProblem(null);
    const read = reads.current;
    const offset = shown.titles.length;
    // The focus comes back to the button, whether the page is answered or
    // refused.
    firstNew.current = offset;
    landing.current = 'more';
    try {
      const next = await api<StorageDoc>(`/storage?offset=${offset}&limit=${PAGE}`);
      if (read !== reads.current) return;
      setShown((cur) => ({ titles: moreTitles(cur.titles, next.largest), lastPage: next.largest.length }));
    } catch (e) {
      if (read === reads.current) setMoreProblem(problemOf(e));
    } finally {
      setReading(false);
    }
  }

  async function measure() {
    if (asking || waiting) return;
    setAsking(true);
    setMeasureProblem(null);
    landing.current = 'measure';
    try {
      const { request } = await api<{ request: string }>('/storage/measure', { method: 'POST' });
      setWaiting({ request, until: Date.now() + MEASURE_MS });
    } catch (e) {
      setMeasureProblem(problemOf(e));
    } finally {
      setAsking(false);
    }
  }

  // Ask for the volumes alone until the operator has answered the measuring, 2
  // minutes at most, then read everything again. An answer that doesn't come
  // while the platform is busy changes nothing: it is asked again.
  useEffect(() => {
    if (!waiting) return;
    let live = true;
    let timer = 0;
    const done = async () => {
      await load();
      if (live) setWaiting(null);
    };
    const ask = async () => {
      try {
        const next = await latest.current<StorageDoc>('/storage?library=no', { signal: AbortSignal.timeout(POLL_TIMEOUT_MS) });
        if (!live) return;
        if (next.request === waiting.request) return void done();
      } catch {
        if (!live) return;
      }
      if (Date.now() >= waiting.until) return void done();
      timer = window.setTimeout(ask, MEASURE_POLL_MS);
    };
    timer = window.setTimeout(ask, MEASURE_POLL_MS);
    return () => {
      live = false;
      window.clearTimeout(timer);
    };
  }, [load, waiting]);

  // The focus is not left on the page's body once a button is over: it goes
  // back to measure now; after show more to the button, or where the last page
  // came to the first title of it; after try again to the library's heading.
  useEffect(() => {
    const to = landing.current;
    if (!to || asking || waiting || reading || retrying) return;
    landing.current = null;
    const at = document.activeElement;
    if (at && at !== document.body && !(at as HTMLButtonElement).disabled) return;
    const find = (selector: string) => pageRef.current?.querySelector<HTMLElement>(selector);
    const next =
      to === 'measure'
        ? find('.storage__measure')
        : to === 'more'
          ? (find('.storage__more') ?? pageRef.current?.querySelectorAll<HTMLElement>('.storage__title')[firstNew.current])
          : (find('.storage__retry') ?? find('.storage__again') ?? find('.storage__library h2'));
    next?.focus();
  });

  return (
    <div className="storage" ref={pageRef}>
      <Heading level={1} chevron>
        {words.title}
      </Heading>
      {!doc ? (
        loadProblem ? (
          <EmptyState
            illustration="error"
            title={words.couldntLoad}
            description={loadProblem.message}
            actions={
              <Button className="storage__again" loading={retrying} onClick={() => void retry()}>
                {words.tryAgain}
              </Button>
            }
            details={loadProblem.detail}
          />
        ) : (
          <StorageLoading />
        )
      ) : (
        <>
          {loadProblem && <Banner state="error" details={loadProblem.detail}>{loadProblem.message}</Banner>}
          {doc.available ? (
            <Volumes
              doc={doc}
              busy={asking || waiting !== null}
              problem={measureProblem}
              onMeasure={() => void measure()}
            />
          ) : (
            <Banner state="warning">{words.notRun}</Banner>
          )}
          {doc.libraryError && (
            <Banner
              state="error"
              actions={
                <Button className="storage__retry" size="sm" loading={retrying} onClick={() => void retry()}>
                  {words.tryAgain}
                </Button>
              }
            >
              {doc.libraryError}
            </Banner>
          )}
          {doc.library && <Library doc={doc} />}
          {doc.databases.length > 0 && <Databases rows={doc.databases} />}
          {doc.library && (
            <Largest
              shown={shown}
              titles={doc.library.titles}
              reading={reading}
              // A refusal the catalog's banner already says isn't said twice.
              problem={moreProblem?.message === doc.libraryError ? null : moreProblem}
              onMore={() => void showMore()}
            />
          )}
        </>
      )}
    </div>
  );
}

// A cell says what it is too: on a narrow page a row is a card, and each of its
// facts is a label and a value.
function cell(label: string, value: ReactNode) {
  return (
    <>
      <span className="storage__k">{label}</span>
      <span className="storage__v">{value}</span>
    </>
  );
}

function Part({ name, className, heading, action, children }: { name: string; className?: string; heading: string; action?: ReactNode; children: ReactNode }) {
  return (
    <section className={`storage__part ${className ?? ''}`} aria-labelledby={`storage-${name}`}>
      <div className="storage__head">
        <Heading level={2} id={`storage-${name}`} tabIndex={-1}>
          {heading}
        </Heading>
        {action}
      </div>
      {children}
    </section>
  );
}

function Volumes({ doc, busy, problem, onMeasure }: { doc: StorageDoc; busy: boolean; problem: Problem | null; onMeasure: () => void }) {
  const column = words.column;
  const columns: TableColumn<VolumeRow>[] = [
    { key: 'volume', header: column.volume, render: (r) => cell(column.volume, r.volume) },
    { key: 'size', header: column.size, align: 'right', render: (r) => cell(column.size, r.size) },
    {
      key: 'used',
      header: column.used,
      align: 'right',
      render: (r) =>
        r.used &&
        cell(
          column.used,
          <span className="storage__used">
            <span>{r.used.size}</span>
            <Status
              appearance="text"
              state={r.used.state}
              stateLabel={r.used.state === 'error' ? words.critical : undefined}
              icon={r.used.state !== 'neutral'}
            >
              {r.used.share}
            </Status>
          </span>,
        ),
    },
    { key: 'free', header: column.free, align: 'right', render: (r) => r.free && cell(column.free, r.free) },
    { key: 'measured', header: column.measured, render: (r) => cell(column.measured, r.measured) },
  ];
  return (
    <Part
      name="volumes"
      heading={words.volumes}
      action={
        <Button className="storage__measure" variant="ghost" size="sm" loading={busy} onClick={onMeasure}>
          {words.measure}
        </Button>
      }
    >
      {problem && (
        <Banner state="error" details={problem.detail}>
          {problem.message}
        </Banner>
      )}
      {doc.measuringError && (
        <Banner state="error" details={doc.measuringError}>
          {words.measuringFailed}
        </Banner>
      )}
      <Table className="storage__table" columns={columns} rows={volumeRows(doc)} rowKey={(r) => r.key} empty={words.notMeasured} />
    </Part>
  );
}

function Library({ doc }: { doc: StorageDoc }) {
  const column = words.column;
  const columns: TableColumn<LibraryRow>[] = [
    {
      key: 'name',
      header: words.library,
      render: (r) => (
        <>
          {r.name}
          {r.about && (
            <Text variant="dim" className="storage__about">
              {r.about}
            </Text>
          )}
        </>
      ),
    },
    { key: 'size', header: column.size, align: 'right', render: (r) => cell(column.size, r.size) },
    { key: 'share', header: column.share, align: 'right', render: (r) => r.share && cell(column.share, r.share) },
  ];
  const partial = partialOf(doc);
  return (
    <Part name="library" className="storage__library" heading={words.library}>
      <Table className="storage__table" columns={columns} rows={libraryRows(doc)} rowKey={(r) => r.key} />
      {partial.length > 0 && (
        <dl className="storage__partial">
          {partial.map(([name, value]) => (
            <div key={name}>
              <dt>{name}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
      )}
    </Part>
  );
}

function Databases({ rows }: { rows: Database[] }) {
  const column = words.column;
  const columns: TableColumn<Database>[] = [
    { key: 'label', header: column.database, render: (r) => cell(column.database, r.label) },
    { key: 'bytes', header: column.size, align: 'right', render: (r) => cell(column.size, sizeText(r.bytes)) },
  ];
  return (
    <Part name="databases" heading={words.databases}>
      <Table className="storage__table" columns={columns} rows={rows} rowKey={(r) => r.name} />
    </Part>
  );
}

function Largest({ shown, titles, reading, problem, onMore }: { shown: Shown; titles: number; reading: boolean; problem: Problem | null; onMore: () => void }) {
  const column = words.column;
  const columns: TableColumn<Title>[] = [
    {
      key: 'title',
      header: column.title,
      // The console is an app of its own, so this is a full page load.
      render: (r) => (
        <a className="storage__title" href={titleHref(r.id)}>
          {r.title}
        </a>
      ),
    },
    { key: 'type', header: column.kind, render: (r) => cell(column.kind, kindWord(r.type)) },
    { key: 'packageBytes', header: column.package, align: 'right', render: (r) => cell(column.package, sizeText(r.packageBytes)) },
    { key: 'originalBytes', header: column.original, align: 'right', render: (r) => cell(column.original, sizeText(r.originalBytes)) },
    { key: 'totalBytes', header: column.total, align: 'right', render: (r) => cell(column.total, sizeText(r.totalBytes)) },
  ];
  return (
    <Part name="largest" heading={words.largest}>
      {titles === 0 ? (
        <EmptyState illustration="empty" title={words.noTitles} description={words.scan} />
      ) : (
        <Table className="storage__table" columns={columns} rows={shown.titles} rowKey={(r) => r.id} />
      )}
      {problem && (
        <Banner state="error" details={problem.detail}>
          {problem.message}
        </Banner>
      )}
      {hasMore(shown.titles.length, shown.lastPage, titles) && (
        <Button className="storage__more" variant="ghost" loading={reading} onClick={onMore}>
          {words.more}
        </Button>
      )}
    </Part>
  );
}

// Loading is grey blocks in the shape of the four tables, after 0.4 seconds.
function StorageLoading() {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setShown(true), QUIET_MS);
    return () => window.clearTimeout(timer);
  }, []);
  return (
    <div className="storage__loading" aria-busy="true">
      {shown &&
        [2, 4, 4, 6].map((rows, table) => (
          <div key={table} className="storage__block" aria-hidden="true">
            <div />
            {Array.from({ length: rows }, (_, row) => (
              <div key={row} />
            ))}
          </div>
        ))}
    </div>
  );
}
