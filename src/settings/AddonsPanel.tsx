import { Fragment, useEffect, useMemo, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import {
  Table,
  Thead,
  Tbody,
  Tr,
  Th,
  Td,
  Button,
  IconButton,
  Badge,
  Modal,
  Field,
  Input,
  Select,
  Spinner,
  Switch,
  Text,
} from '@nalet/design-system';
import type { TableColumn } from '@nalet/design-system';
import { ArrowUpFromLine, ChevronDown, ChevronRight, ExternalLink, ListChecks, Plus, Puzzle, RefreshCw, Search, SlidersHorizontal, Trash2 } from 'lucide-react';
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
  containersSummary,
  isPlanOnly,
  parseSetupStatus,
  phaseLabel,
  phaseTone,
  setupTone,
  switchCall,
  upgradePlanned,
  withAddonDefaults,
} from '../lib/addons';
import { AddonChartWizard } from './AddonChartWizard';
import { ChartValuesDialog, RemoveChartDialog, UpgradeChartDialog } from './ChartDialogs';
import { useResource } from './useResource';

// What an install created (or a check would create), in the order it matters
// to the admin.
function summarise(r: InstallResult) {
  const n = (count: number, one: string, many: string) => `${count} ${count === 1 ? one : many}`;
  const parts = [];
  if (r.space) parts.push(`space "${r.space.title || r.space.key}"`);
  if (r.tiles) parts.push(n(r.tiles, 'tile', 'tiles'));
  if (r.slots) parts.push(n(r.slots, 'slot row', 'slot rows'));
  if (r.commands) parts.push(n(r.commands, 'CLI command', 'CLI commands'));
  if (r.components?.length) parts.push(n(r.components.length, 'container', 'containers'));
  return parts.length ? parts.join(', ') : 'nothing to show — the addon declares no UI';
}

// The design system's Table aligns its own headers; the primitives used for
// the expandable table do not.
const LEFT = { textAlign: 'left' } as const;

const errText = (e: unknown) => (e instanceof Error ? e.message : String(e));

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
  const [open, setOpen] = useState<Record<string, boolean>>(() => (openKey ? { [openKey]: true } : {}));
  // The row the address names is drawn: its checklist is scrolled to, once.
  const shown = useRef<string | null>(null);
  const show = (key: string) => (row: HTMLTableRowElement | null) => {
    if (!row || key !== openKey || shown.current === key) return;
    shown.current = key;
    (row.querySelector('.set__checklist') ?? row).scrollIntoView({ block: 'start' });
    // Up and down only: the table, wider than a phone, stays at its start.
    const table = row.closest('.nc-table__scroll');
    if (table) table.scrollLeft = 0;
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
    setDone(null);
    try {
      const r = await post(proxyUrl, { dryRun: true });
      if (r.dryRun !== true) {
        // An older portal-api does not know dryRun and installed the addon.
        setMsg(`this portal-api cannot check first — it ${r.refresh ? 'refreshed' : 'installed'} ${r.key}: ${summarise(r)}`);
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
    setDone(null);
    try {
      const r = await post(proxyUrl, {});
      setMsg(`${r.refresh ? 'refreshed' : 'installed'} ${r.key}: ${summarise(r)}`);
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
    setDone(null);
    try {
      const r = await api<InstallResult>('/addons', {
        method: 'POST',
        body: JSON.stringify(checkedInstall(checkedWith, preview)),
      });
      setMsg(`${r.refresh ? 'refreshed' : 'installed'} ${r.key}: ${summarise(r)}`);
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
    setErr(null);
    setDone(null);
    try {
      const r = await api<InstallResult>('/addons', {
        method: 'POST',
        body: JSON.stringify({ proxyUrl: row.proxyUrl }),
      });
      setMsg(`refreshed ${r.key}: ${summarise(r)}`);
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
    setErr(null);
    setDone(null);
    try {
      // 200 with what was removed; an older portal-api answers 204.
      const r = await api<RemoveResult | undefined>(`/addons/${encodeURIComponent(row.key)}`, { method: 'DELETE' });
      const left = r?.remainingWorkloads ?? [];
      setMsg(
        left.length
          ? `removed ${row.key} — still running, remove through your deployment channel: ${left.join(', ')}`
          : `removed ${row.key}`,
      );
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

  const toggle = (key: string) => setOpen((o) => ({ ...o, [key]: !o[key] }));
  const COLS = 7;

  return (
    <div>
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
        {done && <AddsToTheApps adds={addsToTheApps(done)} note={done.contributionsNote} showWaits />}
      </div>

      {error && <span className="set__err">error: {error}</span>}
      {loading && !items.length ? (
        <div className="set__state">
          <Spinner /> <Text variant="muted">loading…</Text>
        </div>
      ) : (
        <div className="nc-table__scroll set__addons">
          <table className="nc-table nc-table--dense">
            <Thead>
              <tr>
                <Th style={{ width: 36 }} aria-label="expand" />
                <Th style={LEFT}>addon</Th>
                <Th style={LEFT}>key</Th>
                <Th style={LEFT}>version</Th>
                <Th style={LEFT}>containers</Th>
                <Th style={LEFT}>setup</Th>
                <Th />
              </tr>
            </Thead>
            <Tbody>
              {items.length === 0 && (
                <tr>
                  <td className="nc-table__empty" colSpan={COLS}>
                    no addons installed. Add one from a chart, or deploy one next to the platform and add it by its address.
                  </td>
                </tr>
              )}
              {items.map((a) => {
                const expanded = !!open[a.key];
                const containers = containersSummary(a.components);
                return (
                  <Fragment key={a.key}>
                    <Tr>
                      <Td>
                        <IconButton
                          label={expanded ? `collapse ${a.key}` : `expand ${a.key}`}
                          size="sm"
                          variant="ghost"
                          aria-expanded={expanded}
                          onClick={() => toggle(a.key)}
                        >
                          {expanded ? <ChevronDown size={14} /> : <ChevronRight size={14} />}
                        </IconButton>
                      </Td>
                      <Td>
                        <span className="set__addon">
                          <b>{a.title || a.key}</b>
                          {a.chart && <ChartBadges addon={a} />}
                          {rowWaits(a) && <Badge tone="amber">{rowWaits(a)}</Badge>}
                          {a.refreshAvailable && (
                            <Badge tone="blue" title="the addon now serves a different manifest — refresh to apply it">
                              refresh available
                            </Badge>
                          )}
                        </span>
                      </Td>
                      <Td>
                        <span className="set__mono">{a.key}</span>
                      </Td>
                      <Td>
                        <span className="set__mono">{a.version || '—'}</span>
                        {a.chart && (
                          <Text variant="dim" className="set__chart-version">
                            chart {a.chart.lastApplied?.version || a.chart.version || 'archive'}
                          </Text>
                        )}
                      </Td>
                      <Td>
                        <Badge tone={containers.tone} dot>
                          {containers.text}
                        </Badge>
                      </Td>
                      <Td>
                        <SetupBadge setup={a.setup} status={setup[a.key]} />
                      </Td>
                      <Td style={{ textAlign: 'right' }}>
                        {a.chart ? (
                          <ChartActions
                            addon={a}
                            onReview={() => setWizard({ resume: a.key })}
                            onAction={(kind) => setAction({ kind, addon: a })}
                          />
                        ) : (
                          <span style={{ display: 'inline-flex', gap: 4 }}>
                            <Button
                              variant="ghost"
                              size="sm"
                              leading={<RefreshCw size={13} />}
                              loading={busy === a.key}
                              onClick={() => refresh(a)}
                            >
                              refresh
                            </Button>
                            <Button variant="ghost" size="sm" leading={<Trash2 size={13} />} onClick={() => setRemoving(a)}>
                              remove
                            </Button>
                          </span>
                        )}
                      </Td>
                    </Tr>
                    {expanded && (
                      <tr className="set__detail" ref={show(a.key)}>
                        <td className="nc-table__td" colSpan={COLS}>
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
                        </td>
                      </tr>
                    )}
                  </Fragment>
                );
              })}
            </Tbody>
          </table>
        </div>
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
            <Text as="p">
              <b>{preview.app?.title || preview.key}</b>
              {preview.version ? ` ${preview.version}` : ''} —{' '}
              {preview.adopt
                ? 'registered at this address before addons were recorded; installing records it as an addon.'
                : preview.refresh
                  ? 'already installed; installing again refreshes it.'
                  : 'not installed yet.'}
            </Text>
            {preview.previousAddress && (
              <span className="set__err">
                installed from <span className="set__mono">{preview.previousAddress}</span>. Installing from{' '}
                <span className="set__mono">{checkedWith?.proxyUrl || preview.app?.proxyUrl}</span> moves it: the portal proxy
                then sends every request for {preview.key}, with the caller&apos;s token, to the new address.
              </span>
            )}
            <Text variant="muted" as="p">
              creates: {summarise(preview)}
            </Text>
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
          onRemoved={(message) => {
            setAction(null);
            setMsg(message);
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
                <ul className="set__list">
                  {removing.components.map((c) => (
                    <li key={c.name}>
                      <span className="set__mono">{c.workload}</span>{' '}
                      <Text variant="dim">
                        {c.name} · {c.role} · {componentPhase(c)}
                      </Text>
                    </li>
                  ))}
                </ul>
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
      {status.state}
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
      {addon.chart ? (
        <Text variant="dim" as="p">
          chart <span className="set__mono">{addon.chart.ref}</span>
          {addon.chart.version && <span className="set__mono"> {addon.chart.version}</span>}
          {addon.chart.lastApplied ? (
            <>
              {' '}· runs <span className="set__mono">{addon.chart.lastApplied.version || addon.chart.lastApplied.ref}</span>
            </>
          ) : (
            ' · not installed yet'
          )}
          {addon.registered && (
            <>
              {' '}· serves at <span className="set__mono">{addon.proxyUrl || '—'}</span> · {addon.tiles}{' '}
              {addon.tiles === 1 ? 'tile' : 'tiles'} · {addon.slots} {addon.slots === 1 ? 'slot row' : 'slot rows'}
            </>
          )}
        </Text>
      ) : (
        <Text variant="dim" as="p">
          installed from <span className="set__mono">{addon.proxyUrl || '—'}</span> · {addon.tiles}{' '}
          {addon.tiles === 1 ? 'tile' : 'tiles'} · {addon.slots} {addon.slots === 1 ? 'slot row' : 'slot rows'}
        </Text>
      )}
      {addon.registrationError && <span className="set__err">registration: {addon.registrationError}</span>}
      <ComponentTable components={addon.components} />
      <AddsToTheApps adds={addon.contributions} switches={contributions} />
      {addon.setup && <SetupChecklist setup={addon.setup} status={status} onConfigure={onConfigure} />}
    </div>
  );
}

function ComponentTable({ components }: { components: AddonComponent[] }) {
  const cols: TableColumn<AddonComponent>[] = [
    {
      key: 'name',
      header: 'container',
      render: (c) => (
        <span className="set__addon">
          <b>{c.name}</b>
          <Badge tone={c.role === 'primary' ? 'blue' : 'neutral'}>{c.role}</Badge>
        </span>
      ),
    },
    { key: 'workload', header: 'workload', render: (c) => <span className="set__mono">{c.workload}</span> },
    {
      key: 'phase',
      header: 'status',
      render: (c) => (
        <span className="set__addon">
          <Badge tone={phaseTone(c.phase)} dot>
            {componentPhase(c)}
          </Badge>
          {c.reason && <Text variant="dim">{c.reason}</Text>}
        </span>
      ),
    },
    {
      key: 'ready',
      header: 'replicas',
      align: 'right',
      render: (c) => (c.ready === null || c.desired === null ? '—' : `${c.ready}/${c.desired}`),
    },
    {
      key: 'restarts',
      header: 'restarts',
      align: 'right',
      render: (c) => (c.restarts ? c.restarts : '—'),
    },
    { key: 'summary', header: 'does', render: (c) => <Text variant="dim">{c.summary || '—'}</Text> },
  ];
  return (
    <Table columns={cols} rows={components} rowKey={(c) => c.name} dense empty={<Text variant="muted">no containers declared.</Text>} />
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
                <Text variant="dim">{line.handed}</Text>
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
    <div className="set__checklist">
      <div className="set__checklist-head">
        <b>setup</b>
        {status && (
          <Badge tone={setupTone(status.state)} dot>
            {status.state}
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
                    {r?.state ?? 'unknown'}
                  </Badge>
                ) : (
                  <Badge tone="neutral">{sec.required ? 'required' : 'optional'}</Badge>
                )}
              </span>
              <span className="set__check-text">
                <span>
                  <b>{sec.title || sec.key}</b>{' '}
                  {status && <Text variant="dim">{sec.required ? 'required' : 'optional'}</Text>}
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
      <span style={{ display: 'inline-flex', gap: 4 }}>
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
    <span style={{ display: 'inline-flex', gap: 4 }}>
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
