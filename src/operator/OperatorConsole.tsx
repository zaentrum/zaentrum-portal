import { useCallback, useEffect, useRef, useState, type ReactNode } from 'react';
import {
  Card,
  DataTable,
  Facts,
  Badge,
  Button,
  IconButton,
  Select,
  Spinner,
  Text,
  Heading,
} from '@nalet/design-system';
import type { DataTableColumn, Fact } from '@nalet/design-system';
import { Minus, Plus, RotateCw, RefreshCw, Lock, ArrowUpCircle, ShieldCheck } from 'lucide-react';
import {
  usePortalApi,
  type OperatorInfo,
  type OperatorState,
  type Instance,
  type InstalledAddon,
  type OperatorController,
  type OperatorVerification,
  type VerifyRequest,
} from '../lib/api';
import { containersCount, containersState, hasComponentGroups, phaseTone } from '../lib/addons';
import { operatorWords as words } from '../lib/operatorWords';
import {
  applyUpdateBody,
  canScaleTo,
  channelConfirmation,
  restartConfirmation,
  scaleConfirmation,
  updateConfirmation,
  updateModeConfirmation,
  type Confirmation,
} from '../lib/confirm';
import { ConfirmDialog } from '../components/ConfirmDialog';
import {
  controllerInstalled,
  controllerPlaces,
  controllerUpdateLabel,
  controllerVersion,
  controllerWords,
  hasController,
} from '../lib/controller';
import {
  RESULT_RUNNING,
  WAITING_NOT_STARTED,
  isAnswered,
  since,
  verificationAttention,
  verificationBusy,
  verificationCounts,
  verificationDetails,
  verificationFinished,
  verificationLabel,
  verificationOrigin,
  verificationTone,
  verificationWaiting,
} from '../lib/verification';
import './operator.css';

const REFRESH_MS = 5000;
// Installed addons change on an admin's action, not per second.
const ADDONS_REFRESH_MS = 30000;

// Row is a live instance, or a placeholder for a component an installed addon
// declares that is not running here.
type Row = Instance & { placeholder?: string; componentName?: string; role?: string };

interface Grouped {
  platform: Row[];
  addons: { addon: InstalledAddon; rows: Row[] }[] | null; // null: installed addons unknown
  undeclared: Row[];
  unclaimed: Row[];
}

// groupInstances places every workload exactly once. Platform ownership wins;
// then each installed addon claims the workloads it declares (live rows, or a
// "not deployed" placeholder); addon-labelled workloads no installed addon
// declares, and everything else, follow.
function groupInstances(instances: Instance[], addons: InstalledAddon[] | null): Grouped {
  const byName = new Map(instances.map((i) => [i.name, i]));
  const claimed = new Set<string>();
  // A chart addon that is only planned has no workloads to place yet.
  const sections =
    addons?.filter((addon) => addon.registered !== false || addon.components.length > 0).map((addon) => ({
      addon,
      rows: addon.components.map((c): Row => {
        const live = byName.get(c.workload);
        if (live && live.group !== 'platform') {
          claimed.add(live.name);
          return { ...live, componentName: c.name, role: c.role };
        }
        return {
          name: c.workload,
          image: '',
          desiredReplicas: 0,
          readyReplicas: 0,
          updatedReplicas: 0,
          availableReplicas: 0,
          restarts: 0,
          phase: '',
          protected: true,
          operatorManaged: false,
          group: 'addon',
          reason: '',
          alwaysPull: false,
          placeholder: live ? 'a platform workload' : 'not deployed',
          componentName: c.name,
          role: c.role,
        };
      }),
    })) ?? null;
  const unclaimedBy = (g: string) => instances.filter((i) => i.group === g && !claimed.has(i.name));
  return {
    platform: instances.filter((i) => i.group === 'platform'),
    addons: sections,
    undeclared: unclaimedBy('addon'),
    unclaimed: unclaimedBy('other'),
  };
}

// addonGroupFacts is what an addon's section says of it above its workloads.
function addonGroupFacts(addon: InstalledAddon): Fact[] {
  const fact = (name: string, value: string) => ({ id: name, name, value });
  const state = containersState(addon.components);
  const runs = addon.chart?.lastApplied?.version;
  const requested = addon.chart?.version;
  return [
    fact(words.addon, addon.key),
    ...(addon.version ? [fact(words.version, addon.version)] : []),
    ...(state.status ? [fact(words.status, state.status)] : []),
    ...(state.declared ? [fact(words.runningContainers, containersCount(addon.components))] : []),
    ...(addon.chart
      ? [
          fact(words.chart, addon.chart.ref),
          ...(requested ? [fact(words.requestedChartVersion, requested)] : []),
          ...(runs ? [fact(words.runningChartVersion, runs)] : []),
        ]
      : [fact(words.runsFrom, words.ownChannel)]),
  ];
}

// Details holds what the server said, in its own words, until it is opened.
function Details({ text }: { text: string }) {
  return (
    <details className="op__details">
      <summary>{words.details}</summary>
      <Text variant="muted" className="op__wrap">
        {text}
      </Text>
    </details>
  );
}

// shorten ghcr.io/zaentrum/chino-api:latest -> chino-api:latest
// ghcr.io/zaentrum/chino-api:latest              -> chino-api:latest
// ghcr.io/zaentrum/analyzer@sha256:56268318f11a…  -> analyzer@5626831…
//
// The operator pins images by digest, so a live row carries a 71-character
// hash. Rendered whole it tells you nothing you can act on and it blew the
// column width apart — the three tables were meant to line up as one grid and
// did not, because the widths are minimums that long content overrides. Twelve
// hex characters is enough to tell two builds apart by eye.
const shortImage = (img: string) => {
  const tail = img.replace(/^.*\//, '') || img;
  return tail.replace(/@sha256:([0-9a-f]{12})[0-9a-f]+$/, '@$1…');
};

// The operator / instances console: monitor the running services, scale them,
// and update the platform — from inside the portal. Works against a plain-manifest
// deployment (the demo, and any all-in-one appliance) by acting on Deployments,
// and surfaces the zaentrum-operator (Zaentrum CR) when one is present. Admin-only.
export function OperatorConsole() {
  const api = usePortalApi();
  const [state, setState] = useState<OperatorState | null>(null);
  const [err, setErr] = useState<string | null>(null);
  const [busy, setBusy] = useState<string | null>(null);
  const [msg, setMsg] = useState<string | null>(null);
  const [addons, setAddons] = useState<InstalledAddon[] | null>(null);
  // following: the request token of a verification this console asked for,
  // until the run that answers it has ended.
  const [following, setFollowing] = useState<string | null>(null);
  // pending: a change waiting for the admin to confirm it — every write that
  // changes what runs asks first, and says what it will do.
  const [pending, setPending] = useState<{ confirmation: Confirmation; run: () => Promise<unknown> } | null>(null);
  const inflight = useRef(false);
  const seq = useRef(0);

  const load = useCallback(
    (quiet = false) => {
      // Don't pile up auto-ticks while a request is outstanding (a namespace-wide
      // read can exceed the poll interval); and drop out-of-order responses so a
      // slow reply never clobbers fresher state.
      if (quiet && inflight.current) return;
      if (!quiet) setErr(null);
      inflight.current = true;
      const mySeq = ++seq.current;
      api<OperatorState>('/operator')
        .then((s) => {
          if (mySeq === seq.current) setState(s);
        })
        .catch((e) => {
          if (mySeq === seq.current && !quiet) setErr(e instanceof Error ? e.message : String(e));
        })
        .finally(() => {
          inflight.current = false;
        });
    },
    [api],
  );

  useEffect(() => {
    load();
    const t = setInterval(() => load(true), REFRESH_MS);
    return () => clearInterval(t);
  }, [load]);

  // Installed addons decide the sections below. Without them the console
  // falls back to one "addons" section by label — when the call fails, and
  // when an older portal-api answers it with rows that carry no components.
  const loadAddons = useCallback(() => {
    api<unknown>('/addons')
      .then((rows) => setAddons(hasComponentGroups(rows) ? rows : null))
      .catch(() => setAddons(null));
  }, [api]);

  useEffect(() => {
    loadAddons();
    const t = setInterval(loadAddons, ADDONS_REFRESH_MS);
    return () => clearInterval(t);
  }, [loadAddons]);

  async function act(key: string, fn: () => Promise<unknown>, label: string) {
    try {
      await run(key, fn, label);
    } catch (e) {
      setMsg(e instanceof Error ? e.message : String(e));
    }
  }
  // run makes a write: busy while it runs, the toolbar says what it did, and
  // a refusal is thrown back — to the dialog that asked, which shows it.
  async function run(key: string, fn: () => Promise<unknown>, label: string) {
    setBusy(key);
    setMsg(null);
    try {
      await fn();
      setMsg(`${label} ${key}`);
      load(true);
    } finally {
      setBusy(null);
    }
  }
  const ask = (confirmation: Confirmation, key: string, fn: () => Promise<unknown>, label: string) =>
    setPending({ confirmation, run: () => run(key, fn, label) });

  const scale = (i: Instance, n: number) =>
    ask(scaleConfirmation(i, n), i.name, async () => {
      await api(`/operator/instances/${i.name}/scale`, { method: 'POST', body: JSON.stringify({ replicas: n }) });
      // Reflect the new desired count at once (the poll then confirms), so the
      // next step is computed from the intended value.
      setState((prev) =>
        prev ? { ...prev, instances: prev.instances.map((x) => (x.name === i.name ? { ...x, desiredReplicas: n } : x)) } : prev,
      );
    }, 'scaled');
  const restart = (i: Instance) =>
    ask(restartConfirmation(i), i.name, () => api(`/operator/instances/${i.name}/restart`, { method: 'POST' }), 'restarted');
  const patchOperator = (confirmation: Confirmation, patch: Record<string, string>) =>
    ask(confirmation, 'operator', () => api('/operator', { method: 'PATCH', body: JSON.stringify(patch) }), 'updated');
  // The update applied is the one shown when the dialog opened: the server
  // refuses it (409) if the operator has found another since.
  const applyUpdate = (info: OperatorInfo, managed: number) => {
    const shown = info.availableUpdate ?? '';
    ask(
      updateConfirmation(info, managed),
      'operator',
      () => api('/operator/apply-update', { method: 'POST', body: JSON.stringify(applyUpdateBody(shown)) }),
      'update triggered',
    );
  };
  // The operator runs the checks; the answer is the token its run will carry.
  const verifyNow = () =>
    act(
      'verification',
      async () => {
        const out = await api<VerifyRequest>('/operator/verify', { method: 'POST' });
        if (out?.request) setFollowing(out.request);
      },
      'requested',
    );

  const op = state?.operator;
  const verification = op?.verification;
  const managed = (state?.instances ?? []).filter((i) => i.operatorManaged).length;

  // A run this console asked for is followed through the page's own polling:
  // once the document carries its token with a result that is no longer
  // Running, the toolbar says how it went.
  useEffect(() => {
    if (following && verification && isAnswered(verification, following)) {
      setMsg(verificationFinished(verification));
      setFollowing(null);
    }
  }, [verification, following]);

  // The server classifies each workload (owner refs for platform, the addon
  // labels for addons); installed addons claim the workloads they declare.
  const grouped = groupInstances(state?.instances ?? [], addons);

  // Every group's table has the same columns at the same widths, so that they
  // line up one under the other.
  const service: DataTableColumn<Row> = {
    id: 'name',
    width: '18%',
    header: words.service,
    cell: (i) => (
      <span className="op__svc">
        <b>{i.name}</b>
        {i.protected && !i.placeholder && (
          <span className="op__lock" role="img" aria-label="protected" title="protected">
            <Lock size={12} />
          </span>
        )}
      </span>
    ),
  };
  // What an addon calls a workload, in the addons' tables alone: the
  // platform's workloads have no component.
  const component: DataTableColumn<Row>[] = [
    { id: 'component', width: '12%', header: words.component, cell: (i) => i.componentName, importance: 'medium' },
    { id: 'role', width: '9%', header: words.role, cell: (i) => i.role, importance: 'medium' },
  ];
  const columns: DataTableColumn<Row>[] = [
    service,
    {
      id: 'image',
      width: '21%',
      header: words.image,
      importance: 'low',
      cell: (i) => (i.placeholder ? null : <span className="op__mono op__wrap">{shortImage(i.image)}</span>),
    },
    {
      id: 'replicas',
      width: '11%',
      header: words.replicas,
      importance: 'medium',
      cell: (i) =>
        i.placeholder ? null : (
          <span className="op__scale">
            {!i.protected && (
              <IconButton
                label={`scale ${i.name} down`}
                size="sm"
                variant="ghost"
                disabled={busy === i.name || !canScaleTo(i, i.desiredReplicas - 1)}
                title={
                  i.adminStack && i.desiredReplicas <= 1
                    ? 'the console runs on it: at least one replica'
                    : undefined
                }
                onClick={() => scale(i, i.desiredReplicas - 1)}
              >
                <Minus size={13} />
              </IconButton>
            )}
            <span className="op__count">
              {i.readyReplicas}/{i.desiredReplicas}
            </span>
            {!i.protected && (
              <IconButton
                label={`scale ${i.name} up`}
                size="sm"
                variant="ghost"
                disabled={busy === i.name || !canScaleTo(i, i.desiredReplicas + 1)}
                onClick={() => scale(i, i.desiredReplicas + 1)}
              >
                <Plus size={13} />
              </IconButton>
            )}
          </span>
        ),
    },
    {
      id: 'status',
      width: '13%',
      header: words.status,
      importance: 'medium',
      // The reason sits next to the phase, not in its own column: "degraded"
      // on its own is not actionable, and the two are one fact.
      cell: (i) =>
        i.placeholder ? (
          <Badge tone="neutral">{i.placeholder}</Badge>
        ) : (
          <span className="op__status">
            <Badge tone={phaseTone(i.phase)} dot>
              {i.phase}
            </Badge>
            {i.reason && <Text variant="dim">{i.reason}</Text>}
          </span>
        ),
    },
    {
      id: 'restarts',
      width: '7%',
      header: words.restarts,
      align: 'right',
      importance: 'low',
      cell: (i) => (i.placeholder ? null : (i.restarts ?? '—')),
    },
    {
      id: 'action',
      width: '9%',
      header: '',
      align: 'right',
      importance: 'medium',
      popinLabel: '',
      cell: (i) =>
        i.placeholder ? null : i.protected ? (
          <Badge tone="neutral">protected</Badge>
        ) : (
          <Button
            variant="ghost"
            size="sm"
            leading={<RotateCw size={13} />}
            loading={busy === i.name}
            onClick={() => restart(i)}
            title={i.alwaysPull ? 'pulls the image again' : undefined}
          >
            restart
          </Button>
        ),
    },
  ];

  // With addons on the page, every table has their two columns.
  const all = grouped.addons?.length ? [service, ...component, ...columns.slice(1)] : columns;

  return (
    <div className="op">
      <div className="op__head">
        <Heading level={1} chevron>
          operator
        </Heading>
      </div>

      <div className="op__toolbar">
        <Button
          variant="ghost"
          size="sm"
          leading={<RefreshCw size={14} />}
          onClick={() => {
            load();
            loadAddons();
          }}
        >
          refresh
        </Button>
        {msg && <span className="op__msg">{msg}</span>}
      </div>

      {err && <div className="op__err">error: {err}</div>}

      {pending && (
        <ConfirmDialog confirmation={pending.confirmation} onConfirm={pending.run} onClose={() => setPending(null)} />
      )}

      {/* operator (desired state) panel — only when in-cluster (else the
          instances section below shows the single "unavailable" note) */}
      {op && state?.available && (
        <Card
          header={<span className="op__card-title">{words.platform}</span>}
          headerAside={
            op.present && op.availableUpdate ? (
              <Button size="sm" leading={<ArrowUpCircle size={14} />} loading={busy === 'operator'} onClick={() => applyUpdate(op, managed)}>
                update to {op.availableUpdate}
              </Button>
            ) : undefined
          }
        >
          <div className="op__grid">
            <Field label={words.mode}>
              <span className="op__mono">{op.present ? words.modeOperator : words.modeDirect}</span>
            </Field>
            {!op.present && (
              <Field label={words.changes}>
                <span className="op__mono">{words.changesDirect}</span>
              </Field>
            )}
            {op.present && (
              <>
              <Field label={words.version}>
                <span className="op__mono">{op.currentVersion || op.version || 'latest'}</span>
              </Field>
              <Field label={words.phase}>
                <Badge tone={phaseTone((op.phase || '').toLowerCase())} dot>{op.phase || '—'}</Badge>
              </Field>
              <Field label={words.channel}>
                {/* Controlled by what the operator reports: it changes only
                    once the dialog is confirmed and the next read says so. */}
                <Select
                  value={op.channel || 'stable'}
                  disabled={busy === 'operator'}
                  onChange={(e) => {
                    const next = e.target.value;
                    if (next !== (op.channel || 'stable')) patchOperator(channelConfirmation(op, next), { channel: next });
                  }}
                  options={[{ label: 'stable', value: 'stable' }, { label: 'edge', value: 'edge' }]}
                />
              </Field>
              <Field label={words.updates}>
                <Select
                  value={op.updateMode || 'manual'}
                  disabled={busy === 'operator'}
                  onChange={(e) => {
                    const next = e.target.value;
                    if (next !== (op.updateMode || 'manual')) patchOperator(updateModeConfirmation(op, next), { updateMode: next });
                  }}
                  options={[{ label: 'manual', value: 'manual' }, { label: 'auto', value: 'auto' }]}
                />
              </Field>
              </>
            )}
          </div>
          {!op.present && op.note && <Details text={op.note} />}
        </Card>
      )}

      {/* the platform checking itself — absent against an older portal-api */}
      {op?.present && state?.available && verification && (
        <VerificationCard
          v={verification}
          operatorVersion={hasController(op.controller) ? controllerVersion(op.controller) : controllerWords.notReported}
          requesting={busy === 'verification' || !!following}
          onVerify={verifyNow}
        />
      )}

      {/* the operator's own controller — read-only on purpose */}
      {op?.present && state?.available && <ControllerCard controller={op.controller} />}

      {/* instances (observed state) */}
      {!state && !err && (
        <div className="op__state">
          <Spinner /> <Text variant="muted">loading instances…</Text>
        </div>
      )}
      {state && !state.available ? (
        <Text variant="muted">
          instance management is unavailable — the portal-api is not running in a cluster.
        </Text>
      ) : (
        state && (
          <>
            <InstanceGroup
              title={words.services}
              rows={grouped.platform}
              columns={all}
            />
            {grouped.addons?.map(({ addon, rows }) => (
              <InstanceGroup
                key={addon.key}
                title={addon.title || addon.key}
                facts={addonGroupFacts(addon)}
                rows={rows}
                columns={all}
                emptyText={words.noContainers}
              />
            ))}
            <InstanceGroup
              title={grouped.addons === null ? words.addons : words.undeclared}
              meaning={grouped.addons === null ? undefined : words.undeclaredMeans}
              rows={grouped.undeclared}
              columns={all}
              emptyText={grouped.addons === null || grouped.addons.length === 0 ? words.noAddons : ''}
            />
            <InstanceGroup
              title={words.unclaimed}
              meaning={words.unclaimedMeans}
              rows={grouped.unclaimed}
              columns={all}
              emptyText=""
            />
          </>
        )
      )}
    </div>
  );
}

// VerificationCard is the platform checking itself: how the last run went,
// after which update, and what failed — and "verify now" to ask for another.
//
// The operator runs the checks, after every update and on request; the card
// shows its record and asks, and decides nothing itself. The button waits
// while a run is in progress or a request waits for one, because asking again
// then changes nothing; a platform with verification switched off gets no
// button at all, since the run it would ask for never comes.
function VerificationCard({
  v,
  operatorVersion,
  requesting,
  onVerify,
}: {
  v: OperatorVerification;
  operatorVersion: string;
  requesting: boolean;
  onVerify: () => void;
}) {
  const now = Date.now();
  const running = v.result === RESULT_RUNNING;
  const waiting = verificationWaiting(v, now);
  // A request nothing started is no work in progress: nothing spins for it.
  const stalled = waiting === WAITING_NOT_STARTED;
  const busy = !stalled && (requesting || verificationBusy(v));
  const when = running || !v.finishedAt ? v.startedAt : v.finishedAt;
  const attention = verificationAttention(v);
  const details = verificationDetails(v);
  // Switched off, nothing runs: no result of an earlier run stands beside that.
  if (!v.enabled) {
    return (
      <Card header={<span className="op__card-title">{words.verification}</span>}>
        <div className="op__grid">
          <Field label={words.result}>
            <span className="op__status">
              <Badge tone="neutral">{words.off}</Badge>
            </span>
          </Field>
          <Field label={words.setting}>
            <span className="op__mono">{words.settingOff}</span>
          </Field>
        </div>
        {v.note && <Details text={v.note} />}
      </Card>
    );
  }
  return (
    <Card
      header={<span className="op__card-title">{words.verification}</span>}
      headerAside={
        <Button
          size="sm"
          leading={<ShieldCheck size={14} />}
          loading={busy}
          disabled={stalled}
          onClick={onVerify}
          title={busy || stalled ? (running ? 'a run is in progress' : 'a run is requested') : 'run the platform checks now'}
        >
          verify now
        </Button>
      }
    >
      <div className="op__grid">
        <Field label={words.result}>
          <span className="op__status">
            <Badge tone={verificationTone(v.result)} dot>
              {verificationLabel(v)}
            </Badge>
          </span>
        </Field>
        {waiting && (
          <>
            <Field label={words.nextRun}>
              <span className="op__mono">{waiting}</span>
            </Field>
            {v.pendingSince && (
              <Field label={words.requested}>
                <Text variant="dim" title={v.pendingSince}>
                  {since(v.pendingSince, now) || '—'}
                </Text>
              </Field>
            )}
            {stalled && (
              <Field label={words.operatorVersion}>
                <span className="op__mono">{operatorVersion}</span>
              </Field>
            )}
          </>
        )}
        {v.result && (
          <>
            {verificationCounts(v).map((count) => (
              <Field key={count.id} label={count.name}>
                <span className="op__mono">{count.value}</span>
              </Field>
            ))}
            <Field label={running || !v.finishedAt ? words.started : words.finished}>
              <Text variant="dim" title={when}>
                {since(when, now) || '—'}
              </Text>
            </Field>
            {verificationOrigin(v).map((fact) => (
              <Field key={fact.id} label={fact.name}>
                <span className="op__mono">{fact.value}</span>
              </Field>
            ))}
            {v.job && (
              <Field label={words.job}>
                <span className="op__mono op__wrap">{v.job}</span>
              </Field>
            )}
          </>
        )}
      </div>
      {attention.length > 0 && (
        <ul className="op__checks">
          {attention.map((c, i) => (
            <li key={`${i}-${c.name}`} className="op__check">
              <Badge tone="amber" dot={c.status === 'fail'}>
                {c.status}
              </Badge>
              <span className="op__mono">{c.name}</span>
              {c.detail && <Text variant="dim">{c.detail}</Text>}
            </li>
          ))}
        </ul>
      )}
      {details && <Details text={details} />}
    </Card>
  );
}

// ControllerCard is the operator's own controller: what is in charge, how it
// got here, and whether something newer exists.
//
// It is read-only, and deliberately so. The controller runs in its own
// namespace, outside the portal's permissions, and is installed and upgraded
// outside the product — by OLM, by applying its install manifest, or with the
// appliance. A button here could only ever fail, or worse, look like it
// worked. Every operator older than the field reports nothing, and the card
// says so rather than rendering a row of dashes.
function ControllerCard({ controller }: { controller?: OperatorController }) {
  const label = controllerUpdateLabel(controller);
  const { installed, known } = controllerInstalled(controller?.source);
  const w = controllerWords;
  const fact = (name: string, value: ReactNode) => ({ id: name, name, value });
  const mono = (value: string) => <span className="op__mono op__wrap">{value}</span>;
  const places = controllerPlaces.map((p) => fact(p.name, p.value));
  const facts = hasController(controller)
    ? [
        fact(w.version, mono(controllerVersion(controller))),
        fact(w.installedBy, installed),
        fact(w.updatedName, w.updated),
        ...(known ? [] : places),
        ...(controller?.image ? [fact(w.image, mono(controller.image))] : []),
        ...(controller?.observedAt ? [fact(w.observed, controller.observedAt)] : []),
      ]
    : [fact(w.controller, w.notReported), fact(w.updatedName, w.updated), ...places];
  return (
    <Card
      header={<span className="op__card-title">{w.title}</span>}
      headerAside={label ? <Badge tone="blue">{label}</Badge> : undefined}
    >
      <Facts items={facts} />
    </Card>
  );
}

// tiny inline field (label + control) reused in the operator panel grid.
function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <label className="op__field">
      <span className="op__field-label">{label}</span>
      {children}
    </label>
  );
}

// InstanceGroup renders one section. A group with nothing in it is HIDDEN when
// emptyText is empty (the "unclaimed" case is normal and does not need a row
// saying so) but SHOWN when it is set — "no addons are running" is information,
// whereas an empty unclaimed list is just tidy.
function InstanceGroup({
  title,
  meaning,
  facts,
  rows,
  columns,
  emptyText,
}: {
  title: string;
  meaning?: string;
  facts?: Fact[];
  rows: Row[];
  columns: DataTableColumn<Row>[];
  emptyText?: string;
}) {
  if (rows.length === 0 && !emptyText) return null;
  return (
    <section className="op__group">
      <Heading level={2} title={meaning}>
        {title}
      </Heading>
      {facts && <Facts items={facts} />}
      {rows.length > 0 ? (
        <DataTable
          aria-label={title}
          columns={columns}
          rows={rows}
          rowKey={(i) => i.name}
          popinBelow={{ low: 1000, medium: 640 }}
          dense
          stickyHeader={false}
        />
      ) : (
        <Text variant="muted">{emptyText}</Text>
      )}
    </section>
  );
}
