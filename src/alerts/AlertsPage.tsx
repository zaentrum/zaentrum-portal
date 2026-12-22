import { useCallback, useEffect, useRef, useState } from 'react';
import type { FormEvent, ReactNode } from 'react';
import { useAuth } from 'react-oidc-context';
import { Banner, Button, EmptyState, Field, FilterBar, Heading, Input, Status, Table, Text, Toaster, toast } from '@nalet/design-system';
import type { InputProps, TableColumn } from '@nalet/design-system';
import { QUIET_MS } from '../home/Loading';
import {
  alertsShown,
  alertsWords as words,
  allRead,
  changedOf,
  opensOn,
  patchOf,
  refusedOf,
  savedDoc,
  settingsOf,
  typedOver,
  watchedRows,
  type Alert,
  type AlertsDoc,
  type Shown,
  type Typed,
  type WatchedRow,
} from '../lib/alerts';
import { usePortalApi } from '../lib/api';
import { dateText } from '../lib/backups';
import { problemOf, type Problem } from '../lib/mail';
import { READ_LIMIT_MS } from '../lib/notices';
import { keepThresholds, keptThresholds, thresholdsSaved } from './kept';
import './alerts.css';

// How often the page reads again while it is shown: as often as portal-api
// checks the alerts, and the bell above asks.
const POLL_MS = 60_000;

// AlertsPage is the alerts page (R.C9): what is watched, with its thresholds,
// and the alerts of the last 90 days, for admins.
export function AlertsPage() {
  // Another user starts from an empty page: nothing typed carries over.
  const who = useAuth().user?.profile.sub ?? '';
  return <Alerts key={who} who={who} />;
}

function Alerts({ who }: { who: string }) {
  const api = usePortalApi();
  // The sign-in's token is renewed while the page is open, and the fetch with
  // it: the page reads with the newest, and doesn't read again for that alone.
  const latest = useRef(api);
  const [doc, setDoc] = useState<AlertsDoc | null>(null);
  const [typed, setTyped] = useState<Typed>({});
  const [refused, setRefused] = useState<Record<string, string>>({});
  const [shown, setShown] = useState<Shown | null>(null);
  const [loadProblem, setLoadProblem] = useState<Problem | null>(null);
  const [saveProblem, setSaveProblem] = useState<Problem | null>(null);
  const [retrying, setRetrying] = useState(false);
  const [saving, setSaving] = useState(false);
  // The read asked last: an answer to an earlier one, or to one asked before a
  // save, is older than the page.
  const reads = useRef(0);
  const pageRef = useRef<HTMLDivElement>(null);
  // Where the focus goes once a button that had it is over.
  const landing = useRef<'save' | 'watched' | 'invalid' | 'retry' | null>(null);

  // How many reads wait for their answer: the page asks no more by itself
  // meanwhile.
  const waiting = useRef(0);
  // Whether what was typed before another page was opened is back.
  const restored = useRef(false);

  const load = useCallback(async () => {
    const nth = ++reads.current;
    waiting.current++;
    try {
      const next = await latest.current<AlertsDoc>('/alerts', { signal: AbortSignal.timeout(READ_LIMIT_MS) });
      if (nth !== reads.current) return;
      setLoadProblem(null);
      setDoc(next);
      const back = restored.current ? {} : keptThresholds(who, settingsOf(next));
      restored.current = true;
      setTyped((cur) => typedOver(next, { ...back, ...cur }));
      setShown((cur) => cur ?? opensOn(next));
    } catch (e) {
      if (nth === reads.current) setLoadProblem(problemOf(e));
    } finally {
      waiting.current--;
    }
  }, [who]);

  useEffect(() => {
    if (doc) keepThresholds(who, typed, settingsOf(doc));
  }, [who, doc, typed]);

  useEffect(() => {
    void load();
    const timer = window.setInterval(() => {
      if (document.visibilityState === 'visible' && waiting.current === 0) void load();
    }, POLL_MS);
    return () => window.clearInterval(timer);
  }, [load]);

  // A page that couldn't load reads again once the sign-in was renewed: what
  // it was refused for may have been the token.
  const failed = useRef(false);
  failed.current = loadProblem !== null;
  useEffect(() => {
    latest.current = api;
    if (failed.current) void load();
  }, [api, load]);

  // try again keeps what the page shows while it asks.
  async function retry() {
    setRetrying(true);
    landing.current = 'retry';
    await load();
    setRetrying(false);
  }

  const changed = doc ? changedOf(doc, typed) : {};
  const dirty = Object.keys(changed).length > 0;

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!doc || !dirty || saving) return;
    const found = refusedOf(doc, changed);
    setRefused(found);
    setSaveProblem(null);
    if (Object.keys(found).length > 0) {
      landing.current = 'invalid';
      return;
    }
    setSaving(true);
    try {
      await api('/alerts/settings', { method: 'PATCH', body: JSON.stringify(patchOf(changed)) });
    } catch (err) {
      setSaveProblem(problemOf(err));
      landing.current = 'save';
      setSaving(false);
      return;
    }
    // The page may have been left meanwhile, so what is kept is told apart.
    thresholdsSaved(who, changed);
    toast(words.saved, { state: 'success' });
    // What was sent is what is set, whatever a read asked for before says.
    setDoc((cur) => cur && savedDoc(cur, changed));
    setTyped({});
    landing.current = 'watched';
    setSaving(false);
    await load();
  }

  // The focus is not left on the page's body once a button is over: after a
  // save it goes to the part's heading, after one that was refused back to
  // save, and to the first field that is.
  useEffect(() => {
    const to = landing.current;
    if (!to || saving || retrying) return;
    landing.current = null;
    const find = (selector: string) => pageRef.current?.querySelector<HTMLElement>(selector);
    if (to === 'invalid') return find('[aria-invalid="true"]')?.focus();
    const at = document.activeElement;
    if (at && at !== document.body && !(at as HTMLButtonElement).disabled) return;
    const next = to === 'save' ? find('button[type="submit"]') : to === 'retry' ? (find('.alerts__again') ?? find('h2')) : find('h2');
    next?.focus();
  });

  const type = (kind: string, value: string) => {
    if (doc) setTyped((cur) => typedOver(doc, { ...cur, [kind]: value }));
    setRefused(({ [kind]: _, ...rest }) => rest);
  };

  return (
    <div className="alerts" ref={pageRef}>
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
              <Button className="alerts__again" loading={retrying} onClick={() => void retry()}>
                {words.tryAgain}
              </Button>
            }
            details={loadProblem.detail}
          />
        ) : (
          <AlertsLoading />
        )
      ) : (
        <>
          {/* What is shown is from before, until a read is answered again. */}
          {loadProblem && (
            <Banner state="warning" details={[loadProblem.message, loadProblem.detail].filter(Boolean).join('\n')}>
              {words.couldntLoad}
            </Banner>
          )}
          {!doc.available && <Banner state="warning">{words.notRun}</Banner>}
          <WatchedPart
            rows={watchedRows(doc, typed)}
            refused={refused}
            problem={saveProblem}
            saving={saving}
            dirty={dirty}
            onType={type}
            onSave={(e) => void save(e)}
          />
          <AlertsPart doc={doc} known={!loadProblem && allRead(doc)} shown={shown ?? 'last90'} onShow={setShown} />
        </>
      )}
      <Toaster />
    </div>
  );
}

// A cell says what it is too: on a narrow page a row is a card, and each of its
// facts is a label and a value.
function cell(label: string, value: ReactNode) {
  return (
    <>
      <span className="alerts__k">{label}</span>
      <span className="alerts__v">{value}</span>
    </>
  );
}

function Part({ name, heading, children }: { name: string; heading: string; children: ReactNode }) {
  return (
    <section className="alerts__part" aria-labelledby={`alerts-${name}`}>
      <Heading level={2} id={`alerts-${name}`} tabIndex={-1}>
        {heading}
      </Heading>
      {children}
    </section>
  );
}

function WatchedPart({
  rows,
  refused,
  problem,
  saving,
  dirty,
  onType,
  onSave,
}: {
  rows: WatchedRow[];
  refused: Record<string, string>;
  problem: Problem | null;
  saving: boolean;
  dirty: boolean;
  onType: (kind: string, value: string) => void;
  onSave: (e: FormEvent) => void;
}) {
  const column = words.column;
  const columns: TableColumn<WatchedRow>[] = [
    { key: 'name', header: column.alert },
    {
      key: 'when',
      header: column.when,
      render: (r) =>
        r.threshold ? (
          cell(
            column.when,
            <Field error={refused[r.kind]}>
              <Threshold
                before={r.threshold.before}
                after={r.threshold.after}
                aria-label={r.name}
                value={r.threshold.value}
                readOnly={saving}
                onChange={(e) => onType(r.kind, e.target.value)}
              />
            </Field>,
          )
        ) : (
          r.when && cell(column.when, r.when)
        ),
    },
    { key: 'now', header: column.now, render: (r) => cell(column.now, r.now) },
  ];
  return (
    <Part name="watched" heading={words.watched}>
      <form className="alerts__form" noValidate onSubmit={onSave}>
        <Table className="alerts__table" columns={columns} rows={rows} rowKey={(r) => r.kind} />
        {problem && (
          <Banner state="error" details={problem.detail}>
            {problem.message}
          </Banner>
        )}
        {rows.some((r) => r.threshold) && (
          <Button type="submit" variant="primary" loading={saving} disabled={!dirty || saving}>
            {words.save}
          </Button>
        )}
      </form>
    </Part>
  );
}

// Threshold is a number field inside its sentence: “for 10 minutes”. What Field
// gives its control goes to the input.
function Threshold({ before, after, ...input }: { before: string; after: string } & InputProps) {
  return (
    <span className="alerts__threshold">
      <span>{before}</span>
      <Input {...input} inputSize="sm" inputMode="numeric" autoComplete="off" />
      <span>{after}</span>
    </span>
  );
}

// known: the last read was answered, and all of what is watched could be read.
function AlertsPart({ doc, known, shown, onShow }: { doc: AlertsDoc; known: boolean; shown: Shown; onShow: (shown: Shown) => void }) {
  const column = words.column;
  const columns: TableColumn<Alert>[] = [
    {
      key: 'endedAt',
      header: column.state,
      render: (a) =>
        cell(
          column.state,
          <Status appearance="text" state={a.endedAt === null ? 'warning' : 'neutral'} stateLabel={false} icon={a.endedAt === null}>
            {a.endedAt === null ? words.state.active : words.state.ended}
          </Status>,
        ),
    },
    {
      key: 'title',
      header: column.alert,
      render: (a) => (
        <span className="alerts__said">
          <span className="alerts__title">{a.title}</span>
          <Text variant="dim" className="alerts__text">
            {a.text}
          </Text>
        </span>
      ),
    },
    { key: 'startedAt', header: column.started, render: (a) => cell(column.started, dateText(a.startedAt)) },
    { key: 'id', header: column.ended, render: (a) => a.endedAt !== null && cell(column.ended, dateText(a.endedAt)) },
    { key: 'mail', header: column.mail, render: (a) => cell(column.mail, a.mail.message) },
  ];
  const rows = alertsShown(doc, shown);
  return (
    <Part name="alerts" heading={words.title}>
      {doc.available && (
        <FilterBar
          collapseBelow={0}
          filters={[
            {
              type: 'select',
              id: 'state',
              label: column.state,
              value: shown,
              emptyValue: 'last90',
              onChange: (value) => onShow(value as Shown),
              options: [
                { value: 'last90', label: words.last90 },
                { value: 'active', label: words.state.active },
              ],
            },
          ]}
        />
      )}
      {doc.available && rows.length === 0 ? (
        <EmptyState
          illustration="empty"
          title={known ? words.nothing : words.noneActive}
          description={known ? words.noneActive : undefined}
          headingLevel={3}
        />
      ) : (
        <Table className="alerts__table" columns={columns} rows={rows} rowKey={(a) => a.id} />
      )}
    </Part>
  );
}

// Loading is grey blocks in the shape of the two tables, after 0.4 seconds.
function AlertsLoading() {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setShown(true), QUIET_MS);
    return () => window.clearTimeout(timer);
  }, []);
  return (
    <div className="alerts__loading" aria-busy="true">
      {shown &&
        [5, 3].map((rows, table) => (
          <div key={table} className="alerts__block" aria-hidden="true">
            <div />
            {Array.from({ length: rows }, (_, row) => (
              <div key={row} />
            ))}
          </div>
        ))}
    </div>
  );
}
