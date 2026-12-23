import { useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  DataTable,
  Facts,
  Banner,
  Button,
  Badge,
  Modal,
  Field,
  Input,
  Select,
  Spinner,
  Switch,
  Text,
} from '@nalet/design-system';
import type { DataTableColumn } from '@nalet/design-system';
import { ArrowUpFromLine, ExternalLink, ListChecks, Plus, Puzzle, RefreshCw, Search, SlidersHorizontal, Trash2 } from 'lucide-react';
import {
  ApiError,
  usePortalApi,
  type AddonChartsStatus,
  type AddonComponent,
  type AddonContribution,
  type AddonSetup,
  type AppContribution,
  type InstallResult,
  type InstalledAddon,
  type RemoveResult,
  type SetupStatus,
  type Space,
} from '../lib/api';
import {
  ADDS_TO_THE_APPS,
  UNKNOWN_SETUP,
  WAITS_FOR_APPROVAL,
  addonFacts,
  addonWords as words,
  addsToTheApps,
  appRoute,
  approveCall,
  changesPlanned,
  checkedInstall,
  contributionControls,
  contributionLine,
  chartPhaseTone,
  rowWaits,
  componentPhase,
  containersCount,
  containersState,
  createsFacts,
  isPlanOnly,
  parseSetupStatus,
  phaseLabel,
  phaseTone,
  setupTone,
  setupWords,
  switchCall,
  upgradePlanned,
  withAddonDefaults,
} from '../lib/addons';
import { AddonChartWizard } from './AddonChartWizard';
import { ChartValuesDialog, RemoveChartDialog, UpgradeChartDialog } from './ChartDialogs';
import { useResource } from './useResource';

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

// What a reader does to take the page over from the portal.
const TAKES_OVER = ['wheel', 'touchstart', 'pointerdown', 'keydown'] as const;

// holdInView scrolls to the target and keeps it there while what is around it
// still changes size: a table above it turns to its phone layout only after it
// is first drawn. It lets go at the reader's first move, or after a moment. It
// answers how to let go.
function holdInView(watched: Element[], target: () => Element | null): () => void {
  const scroll = () => target()?.scrollIntoView({ block: 'start' });
  const sizes = new ResizeObserver(scroll);
  const stop = () => {
    sizes.disconnect();
    window.clearTimeout(later);
    TAKES_OVER.forEach((e) => window.removeEventListener(e, stop));
  };
  const later = window.setTimeout(stop, 2000);
  TAKES_OVER.forEach((e) => window.addEventListener(e, stop, { passive: true }));
  scroll();
  watched.forEach((el) => sizes.observe(el));
  return stop;
}

// A chart row's pending dialog.
type ChartAction = { kind: 'upgrade' | 'values' | 'remove'; addon: InstalledAddon };

// AddonsPanel is the install path and the addon overview. An addon is added
// two ways:
//
//   - from a Helm chart (the "+" wizard): the operator installs the chart's
//     workloads from a ZaentrumAddon, and the portal registers the addon once
//     they are ready;
//   - by the in-cluster address of an addon deployed some other way: portal-api
//     pulls the addon's manifest and creates its app, tiles and slot rows.
//
// Either way the portal shows the containers the addon consists of, the
// addon's own setup checklist, and links to where the addon is configured.
//
// openKey: the addon whose setup checklist the address names (H.C17): its row
// is open, and brought into view.
export function AddonsPanel({ openKey }: { openKey?: string }) {
  const api = usePortalApi();
  const navigate = useNavigate();
  const [spaces, setSpaces] = useState<Space[]>([]);
  const { items: rows, loading, error, reload } = useResource<InstalledAddon>('/addons');
  // An older portal-api answers with rows that carry no version, components or
  // setup; render them as addons with nothing declared rather than crash.
  const items = useMemo(() => rows.map(withAddonDefaults), [rows]);
  const [url, setUrl] = useState('');
  const [space, setSpace] = useState('');
  const [busy, setBusy] = useState<string | null>(null);
  const [msg, setMsg] = useState<string | null>(null);
  const [err, setErr] = useState<string | null>(null);
  // left: the workloads of a removed addon that still run.
  const [left, setLeft] = useState<string[]>([]);
  const [secretsKept, setSecretsKept] = useState(false);
  const [preview, setPreview] = useState<InstallResult | null>(null);
  // checkedWith: the address and space the check in the dialog was made
  // with, which confirming it installs from; previewErr: why confirming was
  // refused, shown in the dialog.
  const [checkedWith, setCheckedWith] = useState<{ proxyUrl: string; space: string } | null>(null);
  const [previewErr, setPreviewErr] = useState<string | null>(null);
  // done: what the last install or refresh wrote, for what it adds to the
  // apps and which of it waits for approval.
  const [done, setDone] = useState<InstallResult | null>(null);
  const [removing, setRemoving] = useState<InstalledAddon | null>(null);
  const [open, setOpen] = useState<ReadonlySet<string>>(() => new Set(openKey ? [openKey] : []));
  // The row the address names is drawn: its setup checklist is brought into
  // view, once.
  const panel = useRef<HTMLDivElement>(null);
  const shown = useRef<string | null>(null);
  const letGo = useRef<() => void>(undefined);
  useEffect(() => () => letGo.current?.(), []);
  const show = (key: string) => (detail: HTMLDivElement | null) => {
    if (!detail || !panel.current || key !== openKey || shown.current === key) return;
    shown.current = key;
    letGo.current?.();
    const row = () => panel.current?.querySelector(`[data-addon="${CSS.escape(key)}"]`) ?? null;
    letGo.current = holdInView([panel.current, document.body], () => row()?.querySelector('[data-setup]') ?? row());
  };
  const [setup, setSetup] = useState<Record<string, SetupStatus | undefined>>({});
  // charts: whether this portal-api and cluster can install chart addons.
  const [charts, setCharts] = useState<AddonChartsStatus | null>(null);
  const [wizard, setWizard] = useState<{ resume?: string } | null>(null);
  const [action, setAction] = useState<ChartAction | null>(null);
  // contributionErr: why a switch or an approval of an addon's contribution
  // was refused, shown with that addon's contributions.
  const [contributionErr, setContributionErr] = useState<{ addon: string; text: string } | null>(null);

  useEffect(() => {
    let live = true;
    api<AddonChartsStatus>('/addon-charts')
      .then((s) => live && setCharts({ available: !!s?.available, note: s?.note ?? '' }))
      .catch((e) => {
        if (!live) return;
        // An older portal-api has no such endpoint: no chart addons, and no
        // "+" that could only fail.
        const old = e instanceof ApiError && (e.status === 404 || e.status === 405);
        setCharts({
          available: false,
          note: old ? 'this portal-api cannot install addons from charts yet — update it to add addons from a chart' : errText(e),
        });
      });
    return () => {
      live = false;
    };
  }, [api]);

  useEffect(() => {
    let live = true;
    api<Space[]>('/spaces')
      .then((s) => live && setSpaces(s))
      .catch(() => undefined);
    return () => {
      live = false;
    };
  }, [api]);

  // The browser asks each addon for its own setup state, through the app
  // proxy and with the admin's token: the portal-api never sees the answer,
  // and a failure only ever reads as "unknown".
  useEffect(() => {
    let live = true;
    setSetup({});
    for (const a of items) {
      if (!a.setup || !a.registered) continue;
      api<unknown>(`/apps/${encodeURIComponent(a.key)}${a.setup.path}`)
        .then((raw) => live && setSetup((s) => ({ ...s, [a.key]: parseSetupStatus(raw) })))
        .catch(() => live && setSetup((s) => ({ ...s, [a.key]: UNKNOWN_SETUP })));
    }
    return () => {
      live = false;
    };
  }, [api, items]);

  const post = (proxyUrl: string, extra: Record<string, unknown>) =>
    api<InstallResult>('/addons', {
      method: 'POST',
      body: JSON.stringify({ proxyUrl, ...(space ? { space } : {}), ...extra }),
    });

  async function check() {
    const proxyUrl = url.trim();
    if (!proxyUrl) {
      setErr('the addon address is required');
      return;
    }
    setBusy('check');
    setErr(null);
    setMsg(null);
    setLeft([]);
    setSecretsKept(false);
    setDone(null);
    try {
      const r = await post(proxyUrl, { dryRun: true });
      if (r.dryRun !== true) {
        // An older portal-api does not know dryRun and installed the addon.
        setMsg(`${r.refresh ? 'refreshed' : 'installed'} ${r.key} without a check: this portal-api cannot check first`);
        setDone(r);
        setUrl('');
        reload();
        return;
      }
      setPreview(r);
      setCheckedWith({ proxyUrl, space });
      setPreviewErr(null);
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(null);
    }
  }

  // install installs from the form without a check: it moves nothing and
  // approves nothing of what the addon adds to the apps.
  async function install() {
    const proxyUrl = url.trim();
    if (!proxyUrl) {
      setErr('the addon address is required');
      return;
    }
    setBusy('install');
    setErr(null);
    setMsg(null);
    setLeft([]);
    setSecretsKept(false);
    setDone(null);
    try {
      const r = await post(proxyUrl, {});
      setMsg(`${r.refresh ? 'refreshed' : 'installed'} ${r.key}`);
      setDone(r);
      setUrl('');
      reload();
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(null);
    }
  }

  // confirmCheck installs what the check's dialog shows (checkedInstall): the
  // admin's consent to the move it names, and their approval of what it
  // lists of what the addon adds to the apps. A refusal — the addon changed
  // since the check, say — is said in the dialog.
  async function confirmCheck() {
    if (!preview || !checkedWith) return;
    setBusy('install');
    setPreviewErr(null);
    setErr(null);
    setMsg(null);
    setLeft([]);
    setSecretsKept(false);
    setDone(null);
    try {
      const r = await api<InstallResult>('/addons', {
        method: 'POST',
        body: JSON.stringify(checkedInstall(checkedWith, preview)),
      });
      setMsg(`${r.refresh ? 'refreshed' : 'installed'} ${r.key}`);
      setDone(r);
      setUrl('');
      closePreview();
      reload();
    } catch (e) {
      setPreviewErr(errText(e));
    } finally {
      setBusy(null);
    }
  }

  function closePreview() {
    setPreview(null);
    setCheckedWith(null);
    setPreviewErr(null);
  }

  async function refresh(row: InstalledAddon) {
    // Re-pull the manifest: the addon shipped a new version and declares
    // different contributions. Same call as install; rows are replaced. It
    // approves nothing: what it adds to the apps anew, moves or hands more
    // waits for approval.
    setBusy(row.key);
    setMsg(null);
    setLeft([]);
    setSecretsKept(false);
    setErr(null);
    setDone(null);
    try {
      const r = await api<InstallResult>('/addons', {
        method: 'POST',
        body: JSON.stringify({ proxyUrl: row.proxyUrl }),
      });
      setMsg(`refreshed ${r.key}`);
      setDone(r);
      reload();
    } catch (e) {
      setErr(errText(e));
    } finally {
      setBusy(null);
    }
  }

  async function remove(row: InstalledAddon) {
    setBusy(row.key);
    setMsg(null);
    setLeft([]);
    setSecretsKept(false);
    setErr(null);
    setDone(null);
    try {
      // 200 with what was removed; an older portal-api answers 204.
      const r = await api<RemoveResult | undefined>(`/addons/${encodeURIComponent(row.key)}`, { method: 'DELETE' });
      setLeft(r?.remainingWorkloads ?? []);
      setMsg(`${words.removed} ${row.key}`);
      setRemoving(null);
      reload();
    } catch (e) {
      setErr(errText(e));
      setRemoving(null);
    } finally {
      setBusy(null);
    }
  }

  // changeContribution switches one contribution of an addon, or approves
  // one that waits (19.4.4), and reads the list again: what the addon adds
  // to the apps is shown as portal-api keeps it, whether it was changed or
  // refused — an approval of what changed since the list was shown is.
  async function changeContribution(a: InstalledAddon, c: AddonContribution, call: { path: string; init: RequestInit }) {
    setBusy(`${a.key}/${c.key}`);
    setContributionErr(null);
    try {
      await api<unknown>(call.path, call.init);
    } catch (e) {
      setContributionErr({ addon: a.key, text: errText(e) });
    } finally {
      setBusy(null);
      reload();
    }
  }

  // The addons, a fact a column: on a narrow page the columns that matter
  // less go under the addon's name.
  const columns: DataTableColumn<InstalledAddon>[] = [
    {
      id: 'addon',
      header: words.addon,
      cell: (a) => (
        <span className="set__addon">
          <b>{a.title || a.key}</b>
          {a.chart && <ChartBadges addon={a} />}
          {rowWaits(a) && <Badge tone="amber">{rowWaits(a)}</Badge>}
          {a.refreshAvailable && <Badge tone="blue">refresh available</Badge>}
        </span>
      ),
    },
    { id: 'key', header: 'key', importance: 'low', cell: (a) => <span className="set__mono">{a.key}</span> },
    { id: 'version', header: words.version, importance: 'medium', cell: (a) => a.version && <span className="set__mono">{a.version}</span> },
    {
      id: 'status',
      header: words.status,
      importance: 'medium',
      cell: (a) => {
        const state = containersState(a.components);
        return state.status && <Badge tone={state.tone} dot>{state.status}</Badge>;
      },
    },
    {
      id: 'containers',
      header: words.containers,
      align: 'right',
      importance: 'medium',
      cell: (a) => containersCount(a.components),
    },
    { id: 'setup', header: 'setup', importance: 'medium', cell: (a) => a.setup && <SetupBadge setup={a.setup} status={setup[a.key]} /> },
    {
      id: 'actions',
      header: '',
      align: 'right',
      importance: 'medium',
      popinLabel: '',
      cell: (a) =>
        a.chart ? (
          <ChartActions
            addon={a}
            onReview={() => {
              clearSaid();
              setWizard({ resume: a.key });
            }}
            onAction={(kind) => {
              clearSaid();
              setAction({ kind, addon: a });
            }}
          />
        ) : (
          <span className="set__actions">
            <Button variant="ghost" size="sm" leading={<RefreshCw size={13} />} loading={busy === a.key} onClick={() => refresh(a)}>
              refresh
            </Button>
            <Button variant="ghost" size="sm" leading={<Trash2 size={13} />} onClick={() => setRemoving(a)}>
              remove
            </Button>
          </span>
        ),
    },
  ];

  // What the last action said goes when the next one starts.
  function clearSaid() {
    setMsg(null);
    setErr(null);
    setLeft([]);
    setSecretsKept(false);
    setDone(null);
  }

  return (
    <div ref={panel}>
      <div className="set__toolbar">
        {charts?.available && (
          <Button leading={<Plus size={15} />} onClick={() => setWizard({})}>
            add from a chart
          </Button>
        )}
        {charts && !charts.available && <Text variant="dim">{charts.note}</Text>}
      </div>
      <div className="set__form" style={{ maxWidth: 640, marginBottom: 16 }}>
        <Field
          label="add an addon by its address"
          hint="for an addon deployed some other way: its in-cluster address — the Service name of the addon's primary container, e.g. http://example. The platform reads the addon's manifest and creates what it declares. Check first to see what that is."
        >
          <Input
            value={url}
            placeholder="http://example"
            onChange={(e) => setUrl(e.target.value)}
            onKeyDown={(e) => e.key === 'Enter' && check()}
          />
        </Field>
        {spaces.length > 0 && (
          <Field
            label="space"
            hint="where tiles are placed, unless the addon brings its own section; default is the space it was installed into, else the first"
          >
            <Select
              value={space}
              onChange={(e) => setSpace(e.target.value)}
              options={[{ label: '(default)', value: '' }, ...spaces.map((s) => ({ label: s.title || s.key, value: s.key }))]}
            />
          </Field>
        )}
        <div className="set__toolbar">
          <Button variant="default" leading={<Search size={15} />} loading={busy === 'check'} onClick={check}>
            check
          </Button>
          <Button leading={<Puzzle size={15} />} loading={busy === 'install'} onClick={() => install()}>
            install
          </Button>
          {msg && <span className="set__ok">{msg}</span>}
        </div>
        {err && <span className="set__err">{err}</span>}
        {done && <Facts aria-label={words.creates} items={createsFacts(done)} />}
        {left.length > 0 && <Facts items={[{ name: words.stillRunning, value: <Lines of={left} /> }]} />}
        {secretsKept && <Facts items={[{ name: words.secretsKept, value: words.kept }]} />}
        {done && <AddsToTheApps adds={addsToTheApps(done)} note={done.contributionsNote} showWaits />}
      </div>

      {error && <span className="set__err">error: {error}</span>}
      {loading && !items.length ? (
        <div className="set__state">
          <Spinner /> <Text variant="muted">loading…</Text>
        </div>
      ) : (
        <DataTable
          aria-label="addons"
          columns={columns}
          rows={items}
          rowKey={(a) => a.key}
          rowLabel={(a) => a.title || a.key}
          popinBelow={{ low: 1200 }}
          dense
          stickyHeader={false}
          openRows={open}
          onOpenRowsChange={setOpen}
          rowDetails={(a) => (
            // The keys of the component table's rows stay in it: the addons'
            // table around it would take them as its own.
            <div
              ref={show(a.key)}
              data-addon={a.key}
              onKeyDown={(e) => {
                if ((e.target as Element).matches('tr[data-nc-item]')) e.stopPropagation();
              }}
            >
              <AddonDetail
                addon={a}
                status={setup[a.key]}
                onConfigure={(target) => navigate(appRoute(a.key, target))}
                contributions={{
                  busy,
                  error: contributionErr?.addon === a.key ? contributionErr.text : null,
                  onSwitch: (c, on) => changeContribution(a, c, switchCall(c, on)),
                  onApprove: (c) => changeContribution(a, c, approveCall(a, c)),
                }}
              />
            </div>
          )}
          empty="no addons installed. Add one from a chart, or deploy one next to the platform and add it by its address."
        />
      )}

      {preview && (
        <Modal
          open
          width={760}
          onClose={closePreview}
          title={`check ${preview.key}`}
          footer={
            <>
              <Button variant="ghost" size="sm" onClick={closePreview}>
                cancel
              </Button>
              <Button
                size="sm"
                variant={preview.previousAddress ? 'danger' : undefined}
                loading={busy === 'install'}
                onClick={confirmCheck}
              >
                {preview.previousAddress ? 'move and refresh' : preview.refresh ? 'refresh' : 'install'}
              </Button>
            </>
          }
        >
          <div className="set__form">
            {previewErr && <span className="set__err">{previewErr}</span>}
            <Facts
              items={[
                { name: words.title, value: preview.app?.title || preview.key },
                ...(preview.version ? [{ name: words.version, value: preview.version }] : []),
                { name: words.installation, value: preview.adopt ? words.registered : preview.refresh ? words.installed : words.notInstalled },
                ...(preview.previousAddress
                  ? [
                      { name: words.installedFrom, value: <span className="set__mono">{preview.previousAddress}</span> },
                      { name: words.movesTo, value: <span className="set__mono">{checkedWith?.proxyUrl || preview.app?.proxyUrl}</span> },
                    ]
                  : []),
              ]}
            />
            {preview.previousAddress && <Banner state="warning">{words.moves}</Banner>}
            <div className="set__checklist-head">
              <b>{words.creates}</b>
            </div>
            <Facts aria-label={words.creates} items={createsFacts(preview)} />
            <AddsToTheApps adds={addsToTheApps(preview)} note={preview.contributionsNote} />
            <ComponentTable components={preview.components ?? []} />
            {preview.setup && <SetupChecklist setup={preview.setup} />}
          </div>
        </Modal>
      )}

      {wizard && (
        <AddonChartWizard
          resume={wizard.resume}
          existing={items}
          onClose={() => {
            setWizard(null);
            reload();
          }}
          onChanged={reload}
          onUnsupported={(note) => {
            setWizard(null);
            setCharts({ available: false, note });
          }}
        />
      )}
      {action?.kind === 'upgrade' && (
        <UpgradeChartDialog
          addon={action.addon}
          onClose={() => {
            setAction(null);
            reload();
          }}
          onChanged={reload}
        />
      )}
      {action?.kind === 'values' && (
        <ChartValuesDialog
          addon={action.addon}
          onClose={() => {
            setAction(null);
            reload();
          }}
          onChanged={reload}
        />
      )}
      {action?.kind === 'remove' && (
        <RemoveChartDialog
          addon={action.addon}
          planOnly={isPlanOnly(action.addon)}
          onClose={() => setAction(null)}
          onRemoved={(message, kept) => {
            setAction(null);
            clearSaid();
            setMsg(message);
            setSecretsKept(kept);
            reload();
          }}
        />
      )}

      {removing && (
        <Modal
          open
          onClose={() => setRemoving(null)}
          title={`remove ${removing.title || removing.key}`}
          footer={
            <>
              <Button variant="ghost" size="sm" onClick={() => setRemoving(null)}>
                cancel
              </Button>
              <Button variant="danger" size="sm" loading={busy === removing.key} onClick={() => remove(removing)}>
                remove
              </Button>
            </>
          }
        >
          <div className="set__form">
            <Text as="p">
              Its app, tiles, slot rows and any space it brought are deleted from the portal.
            </Text>
            {removing.components.length > 0 ? (
              <>
                <Text variant="muted" as="p">
                  The platform does not delete containers. Whatever of these is deployed keeps running until you
                  remove it through your deployment channel:
                </Text>
                <DataTable
                  aria-label={words.containers}
                  columns={[
                    { id: 'workload', header: words.workload, cell: (c: AddonComponent) => <span className="set__mono">{c.workload}</span> },
                    { id: 'component', header: words.component, importance: 'medium', cell: (c: AddonComponent) => c.name },
                    { id: 'role', header: words.role, importance: 'medium', cell: (c: AddonComponent) => c.role },
                    {
                      id: 'status',
                      header: words.status,
                      importance: 'medium',
                      cell: (c: AddonComponent) => (
                        <Badge tone={phaseTone(c.phase)} dot>
                          {componentPhase(c)}
                        </Badge>
                      ),
                    },
                  ]}
                  rows={removing.components}
                  rowKey={(c) => c.name}
                  dense
                  stickyHeader={false}
                />
              </>
            ) : (
              <Text variant="muted" as="p">
                The platform does not delete containers; the addon&apos;s workload is yours to remove.
              </Text>
            )}
          </div>
        </Modal>
      )}
    </div>
  );
}

function SetupBadge({ setup, status }: { setup: AddonSetup | null; status: SetupStatus | undefined }) {
  if (!setup) return <Text variant="dim">—</Text>;
  if (!status) return <Text variant="dim">checking…</Text>;
  return (
    <Badge tone={setupTone(status.state)} dot>
      {setupWords[status.state]}
    </Badge>
  );
}

// AddonDetail is the expanded row: what the addon runs, and what it still
// needs before it works.
function AddonDetail({
  addon,
  status,
  onConfigure,
  contributions,
}: {
  addon: InstalledAddon;
  status: SetupStatus | undefined;
  onConfigure: (target?: string) => void;
  contributions: ContributionSwitches;
}) {
  return (
    <div className="set__detail-body">
      <Facts items={addonFacts(addon)} />
      {addon.registrationError && <span className="set__err">registration: {addon.registrationError}</span>}
      <ComponentTable components={addon.components} />
      <AddsToTheApps adds={addon.contributions} switches={contributions} />
      {addon.setup && <SetupChecklist setup={addon.setup} status={status} onConfigure={onConfigure} />}
    </div>
  );
}

function ComponentTable({ components }: { components: AddonComponent[] }) {
  const cols: DataTableColumn<AddonComponent>[] = [
    { id: 'name', header: words.component, cell: (c) => <b>{c.name}</b> },
    { id: 'role', header: words.role, importance: 'medium', cell: (c) => <Badge tone={c.role === 'primary' ? 'blue' : 'neutral'}>{c.role}</Badge> },
    { id: 'workload', header: words.workload, importance: 'medium', cell: (c) => <span className="set__mono">{c.workload}</span> },
    {
      id: 'status',
      header: words.status,
      importance: 'medium',
      cell: (c) => (
        <span className="set__addon">
          <Badge tone={phaseTone(c.phase)} dot>
            {componentPhase(c)}
          </Badge>
          {c.reason && <Text variant="dim">{c.reason}</Text>}
        </span>
      ),
    },
    {
      id: 'ready',
      header: 'replicas',
      align: 'right',
      importance: 'low',
      cell: (c) => (c.ready === null || c.desired === null ? null : `${c.ready}/${c.desired}`),
    },
    { id: 'restarts', header: 'restarts', align: 'right', importance: 'low', cell: (c) => c.restarts ?? '—' },
    { id: 'summary', header: 'does', importance: 'low', cell: (c) => c.summary && <Text variant="dim">{c.summary}</Text> },
  ];
  return (
    <DataTable
      aria-label={words.containers}
      columns={cols}
      rows={components}
      rowKey={(c) => c.name}
      dense
      stickyHeader={false}
      empty="no containers declared."
    />
  );
}

// Lines is several values of one fact, one a line.
function Lines({ of }: { of: string[] }) {
  return (
    <span className="set__lines">
      {of.map((value) => (
        <span key={value}>{value}</span>
      ))}
    </span>
  );
}

// ContributionSwitches are what an installed addon's row offers of each of
// its contributions (chapter 19, 19.4.4): its switch, and approve where it
// waits. busy names the contribution being changed, addon/key; error says
// why the last change of the addon's was refused.
type ContributionSwitches = {
  busy: string | null;
  error: string | null;
  onSwitch: (c: AddonContribution, on: boolean) => void;
  onApprove: (c: AddonContribution) => void;
};

// isSwitched tells an installed addon's contribution, which has a switch,
// from one an install's check lists.
const isSwitched = (c: AppContribution): c is AddonContribution => 'on' in c && 'addon' in c;

// AddsToTheApps lists what an addon adds to the apps, as the install's check
// and its answer have it (chapter 19, 19.4.3): each contribution, where it
// goes, its title and what the addon is handed for it. In the check the list
// is what confirming approves; after an install or a refresh, showWaits marks
// each that waits for an admin's approval. In an installed addon's row,
// switches gives each its switch and, while it waits, "waits for your
// approval" and approve (19.4.4). Titles are the addon's own words, plain
// text.
function AddsToTheApps({
  adds,
  note,
  showWaits = false,
  switches,
}: {
  adds: AppContribution[];
  note?: string;
  showWaits?: boolean;
  switches?: ContributionSwitches;
}) {
  if (adds.length === 0 && !note) return null;
  return (
    <div className="set__checklist">
      <div className="set__checklist-head">
        <b>{ADDS_TO_THE_APPS}</b>
      </div>
      {note && <Text variant="muted">{note}</Text>}
      {switches?.error && <span className="set__err">{switches.error}</span>}
      <ul className="set__list">
        {adds.map((c) => {
          const line = contributionLine(c);
          // An installed addon's contribution, with its switch.
          const own = switches && isSwitched(c) ? c : null;
          const controls = own ? contributionControls(own) : null;
          const busy = !!own && switches?.busy === `${own.addon}/${own.key}`;
          return (
            <li key={c.key} className={`set__check set__adds${controls ? ' set__adds--switched' : ''}`}>
              <span>{line.where}</span>
              <span className="set__check-text">
                {(line.title || line.only) && (
                  <span className="set__addon">
                    {line.title && <b>{line.title}</b>}
                    {line.only && <Badge tone="neutral">{line.only}</Badge>}
                  </span>
                )}
                <Text variant="dim" className="set__lines">
                  {line.handed.map((value) => (
                    <span key={value}>{value}</span>
                  ))}
                </Text>
                {((showWaits && c.waits) || controls?.waits) && (
                  <span className="set__addon">
                    <Badge tone="amber">{WAITS_FOR_APPROVAL}</Badge>
                    {own && controls?.approve && switches && (
                      <Button variant="ghost" size="sm" loading={busy} onClick={() => switches.onApprove(own)}>
                        {controls.approve}
                      </Button>
                    )}
                  </span>
                )}
              </span>
              {own && controls && switches && (
                <Switch
                  size="sm"
                  checked={controls.on}
                  disabled={busy}
                  aria-label={controls.label}
                  onChange={(e) => switches.onSwitch(own, e.target.checked)}
                />
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

// SetupChecklist renders the addon's declared sections with the state the
// addon reported for each. Summaries are addon-authored plain text.
function SetupChecklist({
  setup,
  status,
  onConfigure,
}: {
  setup: AddonSetup;
  status?: SetupStatus;
  onConfigure?: (target?: string) => void;
}) {
  const sections = setup.sections ?? [];
  const reported = new Map((status?.sections ?? []).map((s) => [s.key, s]));
  return (
    <div className="set__checklist" data-setup>
      <div className="set__checklist-head">
        <b>{words.setup}</b>
        {status && (
          <Badge tone={setupTone(status.state)} dot>
            {setupWords[status.state]}
          </Badge>
        )}
        {status?.state === 'unknown' && (
          <Text variant="dim">the addon did not answer its setup check at {setup.path}</Text>
        )}
      </div>
      {sections.length === 0 && <Text variant="muted">the addon declares no setup sections.</Text>}
      <ul className="set__list">
        {sections.map((sec) => {
          const r = reported.get(sec.key);
          return (
            <li key={sec.key} className="set__check">
              <span className="set__check-state">
                {status ? (
                  <Badge tone={setupTone(r?.state ?? 'unknown')} dot>
                    {setupWords[r?.state ?? 'unknown']}
                  </Badge>
                ) : (
                  <Badge tone="neutral">{sec.required ? words.required : words.optional}</Badge>
                )}
              </span>
              <span className="set__check-text">
                <span>
                  <b>{sec.title || sec.key}</b>{' '}
                  {status && <Text variant="dim">{sec.required ? words.required : words.optional}</Text>}
                </span>
                {sec.description && <Text variant="dim">{sec.description}</Text>}
                {r?.summary && <Text variant="muted">{r.summary}</Text>}
              </span>
              {onConfigure && sec.target && (
                <Button variant="ghost" size="sm" leading={<ExternalLink size={13} />} onClick={() => onConfigure(sec.target)}>
                  configure
                </Button>
              )}
            </li>
          );
        })}
      </ul>
    </div>
  );
}

// ChartBadges says where a chart addon is: planned, installing, failing — or
// ready and waiting for an upgrade to be applied. A ready, registered addon
// needs no badge.
function ChartBadges({ addon }: { addon: InstalledAddon }) {
  const phase = addon.phase;
  return (
    <>
      {isPlanOnly(addon) ? (
        <Badge tone={chartPhaseTone(addon.phase)} title="planned from its chart, not installed">
          {phaseLabel(phase)}
        </Badge>
      ) : (
        (phase !== 'Ready' || !addon.registered) && (
          <Badge tone={chartPhaseTone(addon.phase)} dot>
            {phase === 'Ready' ? 'registering' : phaseLabel(phase)}
          </Badge>
        )
      )}
      {upgradePlanned(addon) ? (
        <Badge tone="blue" title="another chart version is planned and waits to be applied">
          upgrade planned
        </Badge>
      ) : (
        changesPlanned(addon) && (
          <Badge tone="blue" title="new values are planned and wait to be applied — open values to review and apply them">
            changes planned
          </Badge>
        )
      )}
    </>
  );
}

// ChartActions are a chart addon's row actions. A plan that was never
// installed is reviewed or cancelled; an installed addon is upgraded,
// reconfigured or removed.
function ChartActions({
  addon,
  onReview,
  onAction,
}: {
  addon: InstalledAddon;
  onReview: () => void;
  onAction: (kind: ChartAction['kind']) => void;
}) {
  if (isPlanOnly(addon)) {
    return (
      <span className="set__actions">
        <Button variant="ghost" size="sm" leading={<ListChecks size={13} />} onClick={onReview}>
          review
        </Button>
        <Button variant="ghost" size="sm" leading={<Trash2 size={13} />} onClick={() => onAction('remove')}>
          cancel
        </Button>
      </span>
    );
  }
  return (
    <span className="set__actions">
      <Button variant="ghost" size="sm" leading={<ArrowUpFromLine size={13} />} onClick={() => onAction('upgrade')}>
        {upgradePlanned(addon) ? 'review upgrade' : 'upgrade'}
      </Button>
      <Button variant="ghost" size="sm" leading={<SlidersHorizontal size={13} />} onClick={() => onAction('values')}>
        values
      </Button>
      <Button variant="ghost" size="sm" leading={<Trash2 size={13} />} onClick={() => onAction('remove')}>
        remove
      </Button>
    </span>
  );
}
