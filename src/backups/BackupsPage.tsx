import { Suspense, lazy, useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react';
import type { FormEvent } from 'react';
import { automationsCode } from '../lib/automationsLoad';
import { AUTOMATIONS_FAILED } from '../lib/automationsFailed';
import { LoadBoundary } from '../shell/LoadBoundary';
import { useAuth } from 'react-oidc-context';
import { Banner, Button, Checkbox, EmptyState, Field, Heading, Input, Modal, Select, Spinner, Switch, Table, Text, Toaster, Worklist, toast } from '@nalet/design-system';
import type { TableColumn } from '@nalet/design-system';
import { authority } from '../auth/oidc';
import { QUIET_MS } from '../home/Loading';
import { usePortalApi } from '../lib/api';
import {
  BACKUPS_DOCS,
  backupOutcome,
  backupsWords as words,
  firstRunText,
  followed,
  lastRestoreOf,
  madeText,
  mayHaveRestored,
  mayRestore,
  problemOf,
  restoreDialogOf,
  restoreRuns,
  restoreToFollow,
  scheduleHintOf,
  setsOf,
  settingsFormOf,
  settingsPatch,
  sizeText,
  summaryOf,
  unanswered,
  underDate,
  warningsOf,
  type Answer,
  type BackupSet,
  type BackupsAnswer,
  type BackupsDoc,
  type Every,
  type LastRestore,
  type Problem,
  type SettingsForm,
  type Warning,
} from '../lib/backups';
import { follow, following, noteFollowed, onFollowing, restoreEnded, stopFollowing, type Following } from '../lib/restoring';
import './backups.css';

// What a restore paused (R.C38), loaded with what it shows.
const AutomationsPaused = lazy(() => automationsCode().then((m) => ({ default: m.AutomationsPaused })));

// How often the page asks while a restore is followed, while a backup runs or
// is asked for, and while the claim is read, which it waits 2 minutes for.
export const RESTORE_POLL_MS = 10_000;
export const RUNNING_POLL_MS = 10_000;
export const ASKED_POLL_MS = 5_000;
export const LOOK_POLL_MS = 3_000;
export const LOOK_MS = 120_000;
// A request that hangs, as one may while the platform goes down, is given up.
const ASK_TIMEOUT_MS = 8_000;

// Where signing in after a restore comes back to.
const RETURN_TO = '/portal/backups';

// signInAnswers: the sign-in service answers. portal-api is back before it
// where the platform has just started, and signing in would then lead nowhere.
async function signInAnswers(): Promise<boolean> {
  try {
    const res = await fetch(`${authority.replace(/\/+$/, '')}/.well-known/openid-configuration`, {
      cache: 'no-store',
      signal: AbortSignal.timeout(ASK_TIMEOUT_MS),
    });
    return res.ok;
  } catch {
    return false;
  }
}

// How long after the region is there it gets its words.
const SAY_AFTER_MS = 100;

// BackupsPage is the backups page (R.C15), for admins: what there is, the
// warnings, a backup now, the settings, a reading of the claim, the sets with
// restore, and the last restore. While a restore runs the page is the
// restoring page.
export function BackupsPage() {
  const restoring = useSyncExternalStore(onFollowing, following);
  return (
    <>
      <Said text={restoring ? restoringText(restoring).join(' ') : ''} />
      <Backups />
    </>
  );
}

// What the restoring page says of the restore it follows. The platform is
// called down only once it was away or the status says the restore runs: while
// the restore waits, it is not.
function restoringText({ ended, unsure, away, runs }: Following): string[] {
  const w = words.restoring;
  if (ended) return unsure ? [] : [w.ended];
  return away || runs ? [w.down, w.keep] : [w.keep];
}

// What a screen reader is told of the restoring page: a region that is there
// before it has anything to say, as what changes in one is read, and not what
// arrives with its words.
function Said({ text }: { text: string }) {
  const [said, setSaid] = useState('');
  useEffect(() => {
    const timer = window.setTimeout(() => setSaid(text), SAY_AFTER_MS);
    return () => window.clearTimeout(timer);
  }, [text]);
  return (
    <p className="nc-sr-only bkp__said" role="status">
      {said}
    </p>
  );
}

function Backups() {
  const api = usePortalApi();
  const [answer, setAnswer] = useState<BackupsAnswer | null>(null);
  const [loadProblem, setLoadProblem] = useState<Problem | null>(null);
  const restoring = useSyncExternalStore(onFollowing, following);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [asked, setAsked] = useState<{ request: string; before: string } | null>(null);
  const [looking, setLooking] = useState<{ request: string | null } | null>(null);
  const [restore, setRestore] = useState<BackupSet | null>(null);
  const [settings, setSettings] = useState(false);
  const [turningOn, setTurningOn] = useState(false);
  // One press, one request: the state that turns a button off comes a render
  // later than a second press can.
  const sending = useRef(false);
  const apiRef = useRef(api);
  apiRef.current = api;

  // A restore whose answer did not come: the status's last restore at the
  // press, by which a later one is known. unsure: nothing has been read since.
  const doubt = useRef<{ before: string } | null>(null);
  const [unsure, setUnsure] = useState(false);

  // take turns the page into the restoring page, and closes what was open.
  // runs: the status says the restore is being made.
  const take = useCallback((request: string, runs = false) => {
    doubt.current = null;
    setUnsure(false);
    setRestore(null);
    setSettings(false);
    setAsked(null);
    setLooking(null);
    setProblem(null);
    follow(request, runs);
  }, []);

  // show takes an answer. A restore that runs or waits, asked for here or
  // elsewhere, turns the page into the restoring page; so does one that came
  // after a press whose answer did not, ended or not.
  const show = useCallback(
    (next: BackupsAnswer) => {
      setAnswer(next);
      setLoadProblem(null);
      if (!next.available) return;
      const last = next.restore?.request;
      const later = doubt.current && last && last !== doubt.current.before ? last : '';
      const request = restoreToFollow(next) || later;
      setUnsure(false);
      if (request) take(request, restoreRuns(next.restore) && next.restore!.request === request);
    },
    [take],
  );

  const read = useCallback(async () => {
    const next = await apiRef.current<BackupsAnswer | null>('/backups', { signal: AbortSignal.timeout(ASK_TIMEOUT_MS) });
    // An empty answer says nothing: the page stays as it is.
    if (!next) throw new TypeError('an empty answer');
    show(next);
    return next;
  }, [show]);

  const load = useCallback(async () => {
    try {
      await read();
    } catch (e) {
      setLoadProblem(problemOf(e));
    }
  }, [read]);

  // Every press reads what there is before it sends, as another admin may have
  // restored meanwhile: null where the page has a restore to follow, or no
  // backups to show.
  const readToSend = async () => {
    const next = await read();
    return following() || !next.available ? null : next;
  };
  // A press that failed: the page reads again, as a restore may run or have
  // been asked for, and where the answer did not come, until it can.
  const failed = (before: string, mayHave: boolean) => {
    if (mayHave) {
      doubt.current ??= { before };
      setUnsure(true);
    }
    void read().catch(() => {});
  };

  // Read on opening, unless the page is following a restore.
  const followsOne = restoring !== null;
  useEffect(() => {
    if (!followsOne) void load();
  }, [followsOne, load]);

  const doc = answer?.available ? answer : null;

  // Ask again while something is under way. A request that fails meanwhile
  // changes nothing on the page.
  const every =
    !doc || followsOne ? 0 : looking ? LOOK_POLL_MS : asked ? ASKED_POLL_MS : unsure ? RESTORE_POLL_MS : doc.state === 'running' ? RUNNING_POLL_MS : 0;
  useEffect(() => {
    if (!every) return;
    let live = true;
    const timer = window.setInterval(() => {
      void apiRef
        .current<BackupsAnswer | null>('/backups')
        .then((next) => live && next && show(next))
        .catch(() => {});
    }, every);
    return () => {
      live = false;
      window.clearInterval(timer);
    };
  }, [every, show]);

  // What became of the backup asked for.
  useEffect(() => {
    if (!asked || !doc) return;
    const outcome = backupOutcome(doc, asked.request, asked.before);
    if (!outcome.done) return;
    setAsked(null);
    if (outcome.made) toast(outcome.made, { state: 'success' });
    if (outcome.failed) toast(outcome.failed, { state: 'error' });
  }, [asked, doc]);

  // A backup whose size never comes is not waited for past the 2 minutes a
  // reading of the claim takes at most.
  const answered = !!asked && !!doc && doc.request === asked.request;
  useEffect(() => {
    if (!answered) return;
    const timer = window.setTimeout(() => setAsked(null), LOOK_MS);
    return () => window.clearTimeout(timer);
  }, [answered]);

  // The claim has been read.
  useEffect(() => {
    if (looking?.request && doc?.claim.request === looking.request) setLooking(null);
  }, [looking, doc]);
  const isLooking = looking !== null;
  useEffect(() => {
    if (!isLooking) return;
    const timer = window.setTimeout(() => setLooking(null), LOOK_MS);
    return () => window.clearTimeout(timer);
  }, [isLooking]);

  async function send(what: () => Promise<void>) {
    if (sending.current) return;
    sending.current = true;
    setProblem(null);
    try {
      await what();
    } catch (e) {
      setProblem(problemOf(e));
    }
    sending.current = false;
  }

  const backUpNow = () =>
    send(async () => {
      const before = doc?.last?.name ?? '';
      const { request } = await api<{ request: string }>('/backups', { method: 'POST' });
      setAsked({ request, before });
    });

  const lookAgain = () =>
    send(async () => {
      setLooking({ request: null });
      try {
        const { request } = await api<{ request: string }>('/backups/look', { method: 'POST' });
        setLooking({ request });
      } catch (e) {
        setLooking(null);
        throw e;
      }
    });

  const turnOn = () =>
    send(async () => {
      setTurningOn(true);
      try {
        await api('/backups', { method: 'PATCH', body: JSON.stringify({ enabled: true }) });
        await load();
      } finally {
        setTurningOn(false);
      }
    });

  if (restoring) {
    return (
      <Restoring
        following={restoring}
        onEnded={restoreEnded}
        onBack={(next) => {
          stopFollowing();
          // Another restore that waits is followed from here.
          show(next);
        }}
      />
    );
  }

  if (!answer) {
    return (
      <div className="bkp">
        <Heading level={1}>{words.title}</Heading>
        {loadProblem ? (
          <EmptyState
            illustration="error"
            title={words.couldntLoad}
            description={loadProblem.message}
            actions={<Button onClick={() => void load()}>{words.buttons.tryAgain}</Button>}
            details={loadProblem.detail}
          />
        ) : (
          <BackupsLoading />
        )}
      </div>
    );
  }

  if ('reason' in answer) {
    return (
      <div className="bkp">
        <Heading level={1}>{words.title}</Heading>
        {answer.reason === 'external-databases' ? (
          <EmptyState title={words.external.title} description={words.external.text} />
        ) : (
          <Banner state="warning">{words.notByOperator}</Banner>
        )}
      </div>
    );
  }

  const d = answer;
  const warnings = warningsOf(d, Date.now());
  const sets = setsOf(d);
  const action = (warning: Warning) =>
    warning.action === 'how' ? (
      <a className="bkp__link" href={BACKUPS_DOCS} target="_blank" rel="noreferrer">
        {words.buttons.how}
      </a>
    ) : warning.action === 'turnOn' ? (
      <Button size="sm" variant="ghost" loading={turningOn} onClick={() => void turnOn()}>
        {words.buttons.turnOn}
      </Button>
    ) : undefined;

  return (
    <div className="bkp">
      <Worklist
        title={words.title}
        stickyToolbar={false}
        headerInfo={
          <dl className="bkp__summary">
            {summaryOf(d).map((field) => (
              <div key={field.label} className={field.detail ? 'bkp__field--detail' : undefined}>
                <dt>{field.label}</dt>
                <dd>
                  {field.value}
                  {field.detail && (
                    <details>
                      <summary>{words.details}</summary>
                      <p className="bkp__detail">{field.detail}</p>
                    </details>
                  )}
                </dd>
              </div>
            ))}
          </dl>
        }
        messages={
          warnings.length > 0 || problem ? (
            <>
              {warnings.map((warning) => (
                <Banner key={warning.text} state={warning.state} actions={action(warning)}>
                  {warning.text}
                </Banner>
              ))}
              {problem && (
                <Banner state="error" details={problem.detail}>
                  {problem.message}
                </Banner>
              )}
            </>
          ) : undefined
        }
        toolbar={
          <div className="bkp__buttons">
            <Button loading={asked !== null} disabled={asked !== null || d.state === 'running' || !d.enabled} onClick={() => void backUpNow()}>
              {words.buttons.backUpNow}
            </Button>
            <Button variant="ghost" onClick={() => setSettings(true)}>
              {words.buttons.settings}
            </Button>
            <Button variant="ghost" loading={isLooking} disabled={isLooking} onClick={() => void lookAgain()}>
              {words.buttons.lookAgain}
            </Button>
          </div>
        }
      >
        {sets.length === 0 && !d.last ? (
          <EmptyState title={words.empty.title} description={[firstRunText(d), words.empty.moving].filter(Boolean).join(' ')} />
        ) : (
          <Sets sets={sets} onRestore={setRestore} />
        )}
        <LastRestoreSection doc={d} />
        <LoadBoundary
          instead={
            <Banner
              state="error"
              actions={
                <Button size="sm" variant="ghost" onClick={() => window.location.reload()}>
                  {words.buttons.tryAgain}
                </Button>
              }
            >
              {AUTOMATIONS_FAILED}
            </Banner>
          }
        >
          <Suspense fallback={null}>
            <AutomationsPaused />
          </Suspense>
        </LoadBoundary>
      </Worklist>

      {restore && (
        // Each backup's dialog is its own: nothing typed, ticked or refused
        // carries over to another.
        <RestoreDialog
          key={restore.name}
          doc={d}
          set={restore}
          onClose={() => setRestore(null)}
          readToSend={readToSend}
          inDoubt={unsure}
          onFailed={failed}
          onAccepted={take}
        />
      )}
      {settings && (
        <SettingsDialog
          doc={d}
          onClose={() => setSettings(false)}
          onSaved={() => {
            setSettings(false);
            void load();
          }}
        />
      )}
      <Toaster />
    </div>
  );
}

// The sets: the table, and on a phone, where its columns don't fit, a card for
// each, as on the People page.
function Sets({ sets, onRestore }: { sets: BackupSet[]; onRestore: (set: BackupSet) => void }) {
  const made = (set: BackupSet) => (
    <span className="bkp__made">
      <span>{madeText(set)}</span>
      {underDate(set).map((line) => (
        <Text key={line} variant="dim" className="bkp__under">
          {line}
        </Text>
      ))}
    </span>
  );
  const state = (set: BackupSet) => (set.whole ? words.state.whole : words.state.incomplete);
  const restore = (set: BackupSet) => (
    <Button size="sm" disabled={set.restorable === 'incomplete'} aria-label={`${words.buttons.restore} ${madeText(set)}`} onClick={() => onRestore(set)}>
      {words.buttons.restore}
    </Button>
  );
  const columns: TableColumn<BackupSet>[] = [
    { key: 'name', header: words.columns.made, render: made },
    { key: 'bytes', header: words.columns.size, render: (set) => sizeText(set.bytes) },
    { key: 'version', header: words.columns.version },
    { key: 'whole', header: words.columns.state, render: state },
    { key: 'restorable', header: <span className="nc-sr-only">{words.buttons.restore}</span>, align: 'right', render: restore },
  ];
  return (
    <>
      <div className="bkp__table">
        <Table columns={columns} rows={sets} rowKey={(set) => set.name} />
      </div>
      <ul className="bkp__cards">
        {sets.map((set) => (
          <li key={set.name} className="bkp__card">
            {made(set)}
            <dl className="bkp__facts">
              <dt>{words.columns.size}</dt>
              <dd>{sizeText(set.bytes)}</dd>
              {set.version && (
                <>
                  <dt>{words.columns.version}</dt>
                  <dd>{set.version}</dd>
                </>
              )}
              <dt>{words.columns.state}</dt>
              <dd>{state(set)}</dd>
            </dl>
            {restore(set)}
          </li>
        ))}
      </ul>
    </>
  );
}

function LastRestoreSection({ doc }: { doc: BackupsDoc }) {
  const last = lastRestoreOf(doc);
  return (
    <section className="bkp__last" aria-labelledby="backups-last-restore">
      <Heading level={2} id="backups-last-restore">
        {words.lastRestore}
      </Heading>
      {last.failed ? (
        <Banner state="error" details={last.detail} live="polite">
          {last.text}
        </Banner>
      ) : (
        <>
          <p>{last.text}</p>
          {last.detail && (
            <details>
              <summary>{words.details}</summary>
              <p className="bkp__detail">{last.detail}</p>
            </details>
          )}
        </>
      )}
    </section>
  );
}

// The restore's dialog: what happens, and the platform's name typed. A failure
// stays in the dialog, in the server's words. Where it may have restored all
// the same, the name is to be typed again. So it is where another restore has
// ended since the dialog was opened: it is shown, and nothing is sent.
function RestoreDialog({
  doc,
  set,
  onClose,
  readToSend,
  inDoubt,
  onFailed,
  onAccepted,
}: {
  doc: BackupsDoc;
  set: BackupSet;
  onClose: () => void;
  readToSend: () => Promise<BackupsDoc | null>;
  inDoubt: boolean;
  onFailed: (before: string, mayHaveRestored: boolean) => void;
  onAccepted: (request: string) => void;
}) {
  const api = usePortalApi();
  const text = restoreDialogOf(set, doc.version);
  const [typed, setTyped] = useState('');
  const [anyVersion, setAnyVersion] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem | null>(null);
  // The last restore the person has seen: what the dialog opened with, and
  // what it has shown since.
  const seen = useRef(doc.restore?.request ?? '');
  const [since, setSince] = useState<LastRestore | null>(null);
  const sent = useRef(false);
  const input = useRef<HTMLInputElement>(null);
  // The dialog's own effect puts the focus on its first button; this one runs
  // after it and takes it to the field.
  useEffect(() => {
    input.current?.focus();
  }, []);
  const may = mayRestore(text, doc.platform, typed, anyVersion);

  const nameAgain = () => {
    setTyped('');
    setAnyVersion(false);
  };
  const again = () => {
    setBusy(false);
    sent.current = false;
  };

  async function restore(e?: FormEvent) {
    e?.preventDefault();
    if (sent.current || !may) return;
    sent.current = true;
    // The button pressed goes off and would drop the focus, and Tab would then
    // leave the dialog: it is in the field before that.
    input.current?.focus();
    setBusy(true);
    setProblem(null);
    setSince(null);
    let now: BackupsDoc | null;
    try {
      now = await readToSend();
    } catch (err) {
      // Nothing was sent.
      setProblem(problemOf(err));
      if (inDoubt) nameAgain();
      again();
      return;
    }
    if (!now) return;
    const last = now.restore?.request ?? '';
    if (last !== seen.current) {
      seen.current = last;
      setSince(lastRestoreOf(now));
      nameAgain();
      again();
      return;
    }
    try {
      const res = await api<{ request: string } | null>(`/backups/${encodeURIComponent(set.name)}/restore`, {
        method: 'POST',
        body: JSON.stringify({ confirm: typed, anyVersion: text.anyVersion !== null && anyVersion, lastRestore: last }),
      });
      if (!res?.request) throw new TypeError('an empty answer');
      onAccepted(res.request);
    } catch (err) {
      setProblem(problemOf(err));
      again();
      const mayHave = mayHaveRestored(err);
      if (mayHave) nameAgain();
      onFailed(last, mayHave);
    }
  }

  return (
    <Modal
      open
      width={560}
      className="bkp__modal"
      onClose={() => !busy && onClose()}
      title={text.title}
      footer={
        <>
          <Button variant="ghost" size="sm" disabled={busy} onClick={onClose}>
            {words.buttons.cancel}
          </Button>
          {!text.blocked && (
            <Button size="sm" variant="danger" loading={busy} disabled={!may || busy} onClick={() => void restore()}>
              {words.buttons.restore}
            </Button>
          )}
        </>
      }
    >
      {text.blocked ? (
        <p className="bkp__lines">{text.blocked}</p>
      ) : (
        <form className="bkp__dialog" noValidate onSubmit={(e) => void restore(e)}>
          <div className="bkp__lines">
            {text.lines.map((line) => (
              <p key={line}>{line}</p>
            ))}
          </div>
          {text.anyVersion && <Checkbox label={text.anyVersion} checked={anyVersion} disabled={busy} onChange={(e) => setAnyVersion(e.target.checked)} />}
          <Field label={words.dialog.typeName(doc.platform)}>
            <Input ref={input} value={typed} readOnly={busy} spellCheck={false} autoCapitalize="none" autoComplete="off" autoCorrect="off" onChange={(e) => setTyped(e.target.value)} />
          </Field>
          {/* Enter sends, as the button does. */}
          <button type="submit" hidden />
        </form>
      )}
      {since && (
        <Banner state="warning" details={since.detail} className="bkp__refused">
          {`${words.lastRestore}: ${since.text}`}
        </Banner>
      )}
      {problem && (
        <Banner state="error" details={problem.detail} className="bkp__refused">
          {problem.message}
        </Banner>
      )}
    </Modal>
  );
}

const EVERY: readonly Every[] = ['daily', 'twelve', 'six', 'weekly', 'other'];

function SettingsDialog({ doc, onClose, onSaved }: { doc: BackupsDoc; onClose: () => void; onSaved: () => void }) {
  const api = usePortalApi();
  const w = words.settingsDialog;
  // What the dialog opened with: an answer that comes meanwhile changes nothing.
  const [base] = useState<SettingsForm>(() => settingsFormOf(doc));
  const [form, setForm] = useState<SettingsForm>(base);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem | null>(null);
  const sent = useRef(false);
  const fields = useRef<HTMLFormElement>(null);
  const patch = settingsPatch(base, form);
  const dirty = Object.keys(patch).length > 0;
  const set = (next: Partial<SettingsForm>) => {
    setForm((cur) => ({ ...cur, ...next }));
    setProblem(null);
  };
  const under = (field: Problem['field']) => (problem?.field === field ? problem!.message : undefined);

  async function save(e?: FormEvent) {
    e?.preventDefault();
    if (sent.current || !dirty) return;
    // An empty schedule would take the daily one away without saying so.
    if (form.every === 'other' && !form.schedule.trim()) {
      setProblem({ message: w.notASchedule, field: 'schedule' });
      return;
    }
    sent.current = true;
    // save goes off with the focus on it: the dialog takes it.
    fields.current?.closest<HTMLElement>('[role=dialog]')?.focus();
    setBusy(true);
    setProblem(null);
    try {
      await api('/backups', { method: 'PATCH', body: JSON.stringify(patch) });
      onSaved();
    } catch (err) {
      setProblem(problemOf(err));
      setBusy(false);
      sent.current = false;
    }
  }

  return (
    <Modal
      open
      width={480}
      onClose={() => !busy && onClose()}
      // A click beside it must not throw changes away.
      closeOnBackdrop={!dirty}
      title={w.title}
      footer={
        <>
          <Button variant="ghost" size="sm" disabled={busy} onClick={onClose}>
            {words.buttons.cancel}
          </Button>
          <Button size="sm" variant="primary" loading={busy} disabled={!dirty || busy} onClick={() => void save()}>
            {words.buttons.save}
          </Button>
        </>
      }
    >
      <form ref={fields} className="bkp__dialog" noValidate onSubmit={(e) => void save(e)}>
        <Switch label={w.enabled} checked={form.enabled} onChange={(e) => set({ enabled: e.target.checked })} />
        <Field label={w.howOften}>
          <Select value={form.every} onChange={(e) => set({ every: e.target.value as Every })} options={EVERY.map((value) => ({ value, label: w.every[value] }))} />
        </Field>
        {form.every === 'other' && (
          <Field label={w.schedule} hint={scheduleHintOf(doc)} error={under('schedule')}>
            <Input value={form.schedule} spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={(e) => set({ schedule: e.target.value })} />
          </Field>
        )}
        <Field label={w.keep} hint={w.keepHint} error={under('keep')}>
          <Input type="number" min={1} max={365} value={form.keep} onChange={(e) => set({ keep: e.target.value })} />
        </Field>
        <Field label={w.claim} hint={w.claimHint} error={under('claim')}>
          <Input value={form.claim} spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={(e) => set({ claim: e.target.value })} />
        </Field>
        {problem && !problem.field && (
          <Banner state="error" details={problem.detail}>
            {problem.message}
          </Banner>
        )}
        <button type="submit" hidden />
      </form>
    </Modal>
  );
}

// The page while the platform restores. portal-api is stopped with the other
// parts, so the page asks every 10 seconds: nothing answering, it stays.
function Restoring({ following: restore, onEnded, onBack }: { following: Following; onEnded: (unsure?: boolean) => void; onBack: (doc: BackupsAnswer) => void }) {
  const api = usePortalApi();
  const auth = useAuth();
  const apiRef = useRef(api);
  apiRef.current = api;
  const [signInFailed, setSignInFailed] = useState(false);
  const w = words.restoring;
  // The sign-in has been renewed since portal-api last took it.
  const renewed = useRef(false);
  // A renewal that fails resolves null, its error set.
  const renew = () =>
    auth.signinSilent().then(
      (user: unknown) => !!user,
      () => false,
    );

  // Where signing in fails, the page stays and says so.
  const signIn = () => {
    setSignInFailed(false);
    void auth.signinRedirect({ state: { returnTo: RETURN_TO } }).then((failed: unknown) => {
      if (failed === null) setSignInFailed(true);
    });
  };
  const done = useRef({ onEnded, onBack, signIn, renew, signInError: auth.error });
  done.current = { onEnded, onBack, signIn, renew, signInError: auth.error };

  // The page that was there, with what had the focus, is gone: the heading
  // takes it, and sign in once the restore has ended.
  const heading = useRef<HTMLHeadingElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    (restore.ended ? button.current : heading.current)?.focus();
  }, [restore.ended]);

  // Left once it is over: nothing of it is followed any more.
  useEffect(() => {
    if (restore.ended) return () => stopFollowing();
  }, [restore.ended]);

  useEffect(() => {
    if (restore.ended) return;
    let live = true;
    let timer = 0;
    const ask = async () => {
      let answer: Answer;
      try {
        answer = { doc: await apiRef.current<BackupsAnswer>('/backups', { signal: AbortSignal.timeout(ASK_TIMEOUT_MS) }) };
      } catch (error) {
        answer = { error };
      }
      if (!live) return;
      // Kept with the restore, not here: a renewal can draw the page anew.
      const away = following()?.away ?? false;
      const where = followed(restore.request, answer, away);
      if (unanswered(answer)) noteFollowed({ away: true });
      else if ('doc' in answer && answer.doc.available) {
        renewed.current = false;
        if (answer.doc.restore?.request === restore.request && restoreRuns(answer.doc.restore)) noteFollowed({ runs: true });
      }
      // Refused, or gone without the platform having been away: the page comes back.
      if ((where === 'refused' || where === 'left') && 'doc' in answer) {
        // A renewal that failed meanwhile is still the sign-in's error, which
        // the app would show in the page's place: sign in again instead.
        if (!done.current.signInError) return done.current.onBack(answer.doc);
        // A request that was withdrawn restored nothing: no restore is said to
        // have ended.
        done.current.onEnded(where === 'left');
        return done.current.signIn();
      }
      // A token that has run out is not taken either, while the restore only
      // waits: the sign-in is renewed first, once. Where it can't be, only
      // signing in is left, and only after the platform was away has the
      // restore ended for certain.
      if (where === 'unsigned' && !renewed.current && (await done.current.renew())) renewed.current = true;
      else if ((where === 'ended' || where === 'unsigned') && (await signInAnswers())) {
        if (live) done.current.onEnded(where === 'unsigned' && !away);
        return;
      }
      if (live) timer = window.setTimeout(() => void ask(), RESTORE_POLL_MS);
    };
    timer = window.setTimeout(() => void ask(), RESTORE_POLL_MS);
    return () => {
      live = false;
      window.clearTimeout(timer);
    };
  }, [restore.request, restore.ended]);

  if (restore.ended) {
    return (
      <div className="bkp bkp--restoring">
        <Heading level={1}>{words.title}</Heading>
        {restoringText(restore).map((line) => (
          <p key={line}>{line}</p>
        ))}
        {signInFailed && <Banner state="error">{problemOf(new TypeError()).message}</Banner>}
        <Button ref={button} variant="primary" loading={auth.activeNavigator === 'signinRedirect'} onClick={signIn}>
          {words.buttons.signIn}
        </Button>
      </div>
    );
  }
  return (
    <div className="bkp bkp--restoring">
      <Heading ref={heading} level={1} tabIndex={-1}>
        {w.title}
      </Heading>
      {restoringText(restore).map((line) => (
        <p key={line}>{line}</p>
      ))}
      <Spinner />
    </div>
  );
}

// Nothing for 0.4 seconds, then grey blocks in the shape of the summary and
// the table.
function BackupsLoading() {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setShown(true), QUIET_MS);
    return () => window.clearTimeout(timer);
  }, []);
  return (
    <div className="bkp__loading">
      <span className="nc-sr-only" role="status">
        {shown ? words.loading : ''}
      </span>
      {shown && (
        <div aria-hidden="true">
          <div className="bkp__summary">
            {[0, 1, 2, 3].map((i) => (
              <div key={i} className="bkp__block" />
            ))}
          </div>
          {[0, 1, 2].map((i) => (
            <div key={i} className="bkp__block bkp__block--row" />
          ))}
        </div>
      )}
    </div>
  );
}
