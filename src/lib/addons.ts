import type { BadgeTone } from '@nalet/design-system';
import type {
  AddonChart,
  AddonComponent,
  AddonContribution,
  AppContribution,
  ChartComponentStatus,
  InstallResult,
  InstalledAddon,
  SetupState,
  SetupStatus,
} from './api';

// The SPA ships in its own image, so during a rollout it can run against an
// older portal-api. That one answers GET /addons with 200 and rows of
// {key, title, proxyUrl, tiles, slots} — no version, components or setup — and
// ignores dryRun on POST /addons, installing instead of checking.

// hasComponentGroups answers whether an /addons answer comes from a portal-api
// that knows component groups.
export function hasComponentGroups(rows: unknown): rows is InstalledAddon[] {
  return Array.isArray(rows) && rows.every((r) => !!r && Array.isArray((r as { components?: unknown }).components));
}

// withAddonDefaults fills what an older portal-api leaves out, so a row of
// either shape renders: no containers, no setup, nothing to refresh.
export function withAddonDefaults(a: Partial<InstalledAddon> & { key: string }): InstalledAddon {
  return {
    ...a,
    title: a.title ?? '',
    proxyUrl: a.proxyUrl ?? '',
    version: a.version ?? '',
    installedAt: a.installedAt ?? '',
    refreshedAt: a.refreshedAt ?? '',
    tiles: a.tiles ?? 0,
    slots: a.slots ?? 0,
    components: Array.isArray(a.components) ? a.components : [],
    setup: a.setup ?? null,
    refreshAvailable: a.refreshAvailable ?? false,
    // A portal-api without chart addons lists only what the registry holds.
    chart: a.chart ?? null,
    phase: a.phase ?? '',
    suspended: a.suspended ?? false,
    registered: a.registered ?? true,
    registrationError: a.registrationError ?? '',
    // A portal-api older than the switches lists no contributions.
    contributions: Array.isArray(a.contributions) ? a.contributions : [],
  };
}

// ─── what an addon adds to the apps (chapter 19, 19.4.3) ─────────────────────

// The portal's words over the install's list and for a contribution that
// waits (chapter 19, 19.13). Where each goes and what the addon is handed for
// it portal-api answers in the same words.
export const ADDS_TO_THE_APPS = 'adds to the apps';
export const WAITS_FOR_APPROVAL = 'waits for your approval';
export const ADMINS_ONLY = 'admins only';

// addsToTheApps is what an install's check, or its answer, lists of what the
// addon adds to the apps; nothing from a portal-api older than approval.
export function addsToTheApps(r: Pick<InstallResult, 'adds'> | null | undefined): AppContribution[] {
  return Array.isArray(r?.adds) ? r.adds : [];
}

// contributionLine is one contribution as the list writes it: where it goes,
// its title — a page for one thing has none — what the addon is handed, and
// "admins only" for one only the admins are answered, so the role an admin
// approves is one they were shown.
export function contributionLine(c: AppContribution): { where: string; title: string; handed: string[]; only: string } {
  return {
    where: c.where,
    title: c.title,
    handed: c.handed ?? [],
    only: c.role === 'admin' ? ADMINS_ONLY : '',
  };
}

// waiting are the contributions an install or a refresh left waiting for an
// admin's approval.
export function waiting(r: Pick<InstallResult, 'adds'> | null | undefined): AppContribution[] {
  return addsToTheApps(r).filter((c) => c.waits);
}

// checkedInstall is the call that confirms an install in the check's dialog:
// from the address and into the space the check was made with — not what the
// form holds now — moving the addon where the check said it moves, and
// approving what it listed (approval).
export function checkedInstall(
  checkedWith: { proxyUrl: string; space: string },
  check: Pick<InstallResult, 'adds' | 'manifestSha256' | 'previousAddress'>,
): Record<string, unknown> {
  return {
    proxyUrl: checkedWith.proxyUrl,
    ...(checkedWith.space ? { space: checkedWith.space } : {}),
    ...(check.previousAddress ? { replaceAddress: true } : {}),
    ...approval(check),
  };
}

// approval is what confirming an install in the check's dialog adds to its
// call: it approves what the check listed, and names the manifest the check
// read, so an addon that changed since is refused rather than approved. A
// check that listed nothing approves nothing.
export function approval(
  check: Pick<InstallResult, 'adds' | 'manifestSha256'> | null | undefined,
): { approveContributions?: true; manifestSha256?: string } {
  if (!check || addsToTheApps(check).length === 0) return {};
  return { approveContributions: true, manifestSha256: check.manifestSha256 ?? '' };
}

// ─── the switch of each contribution (chapter 19, 19.4.4) ────────────────────

// APPROVE is the button beside a contribution that waits (chapter 19, 19.13:
// "waits for your approval · approve").
export const APPROVE = 'approve';

// contributionControls is what settings, addons shows beside a contribution
// of an installed addon: "waits for your approval" and approve while it
// waits, and its switch, on or off, which a screen reader names by the
// contribution's title, or by where it goes where it has none.
export function contributionControls(c: AddonContribution): { waits: string; approve: string; on: boolean; label: string } {
  return {
    waits: c.waits ? WAITS_FOR_APPROVAL : '',
    approve: c.waits ? APPROVE : '',
    on: c.on,
    label: c.title || c.where,
  };
}

// rowWaits is what an addon's row says while it is collapsed: "waits for your
// approval" while any of its contributions waits, as a chart addon's upgrade
// may leave one, so it is seen without opening the row; nothing otherwise.
export function rowWaits(a: Pick<InstalledAddon, 'contributions'>): string {
  return (a.contributions ?? []).some((c) => c.waits) ? WAITS_FOR_APPROVAL : '';
}

// contributionsPath is where an addon's contributions are switched and
// approved, under the portal's API.
function contributionsPath(addon: string): string {
  return `/addons/${encodeURIComponent(addon)}/contributions`;
}

// switchCall is the call that switches one contribution on or off, and
// nothing else of it.
export function switchCall(c: Pick<AddonContribution, 'addon' | 'key'>, on: boolean): { path: string; init: RequestInit } {
  return {
    path: `${contributionsPath(c.addon)}/${encodeURIComponent(c.key)}`,
    init: { method: 'PATCH', body: JSON.stringify({ on }) },
  };
}

// approveCall is the call behind approve: it approves that contribution as
// the list showed it, naming the manifest the list holds for and the
// fingerprint of what of that contribution waited there, so one that changed
// since — under the same manifest too — is refused rather than approved.
export function approveCall(
  addon: Pick<InstalledAddon, 'key' | 'manifestSha256'>,
  c: Pick<AddonContribution, 'key' | 'waitingSha256'>,
): { path: string; init: RequestInit } {
  return {
    path: `${contributionsPath(addon.key)}/approve`,
    init: {
      method: 'POST',
      body: JSON.stringify({ manifestSha256: addon.manifestSha256 ?? '', waitingSha256: c.waitingSha256 ?? '', key: c.key }),
    },
  };
}

// ─── chart addons ────────────────────────────────────────────────────────────

// chartPhaseTone colours a ZaentrumAddon phase.
export function chartPhaseTone(phase: string | undefined): BadgeTone {
  switch (phase) {
    case 'Ready':
      return 'green';
    case 'Pending':
    case 'Planned':
    case 'Installing':
      return 'blue';
    case 'PlanFailed':
    case 'Failed':
    case 'Degraded':
      return 'amber';
    default:
      return 'neutral';
  }
}

// phaseLabel is a ZaentrumAddon phase as the console words it: "PlanFailed"
// reads "plan failed"; no phase yet reads "pending".
export function phaseLabel(phase: string | undefined): string {
  if (!phase) return 'pending';
  return phase.replace(/([a-z])([A-Z])/g, '$1 $2').toLowerCase();
}

// isPlanOnly: a chart addon that was planned and never applied. Cancelling it
// removes nothing that runs.
export function isPlanOnly(a: InstalledAddon): boolean {
  return !!a.chart && a.suspended && !a.chart.lastApplied && !a.registered;
}

// upgradePlanned: an applied chart addon whose spec names another chart than
// the one running, planned and waiting to be applied.
export function upgradePlanned(a: InstalledAddon): boolean {
  const c = a.chart;
  return !!c && !!c.lastApplied && a.suspended && (c.lastApplied.ref !== c.ref || (c.lastApplied.version ?? '') !== (c.version ?? ''));
}

// planCurrent: the operator has planned the addon's current generation, so
// the plan shown is the plan an install applies.
export function planCurrent(c: AddonChart | null): boolean {
  return !!c && !!c.plan && c.observedGeneration === c.generation;
}

// installBlockers is why installing is refused right now; [] when it is not.
// Mirrors installable() in server/internal/api/addoncharts.go.
export function installBlockers(c: AddonChart | null): string[] {
  if (!c || !planCurrent(c)) return ['the operator has not planned the current configuration yet'];
  return [...(c.plan?.violations ?? []), ...(c.plan?.valuesErrors ?? [])];
}

// changesPlanned: an installed chart addon whose spec waits to be applied —
// new values, secret inputs or a chart, planned and not installed. Until it
// is applied or put back, the operator does not reconcile the addon.
export function changesPlanned(a: InstalledAddon): boolean {
  return !!a.chart?.lastApplied && a.suspended && a.registered !== false;
}

// ─── values: planned first, applied on confirmation ─────────────────────────

// The values an addon had before a write, which putting it back restores.
export interface ValuesBefore {
  values: Record<string, unknown> | null;
  suspended: boolean;
}

// valuesPatch is the PATCH that saves values and secret inputs. It suspends
// the addon, as zae's upgrade does: the operator plans the new spec and
// applies nothing until it is installed. setKeys are the inputs the addon
// has, the only ones a clear can name.
export function valuesPatch(
  values: Record<string, unknown>,
  secrets: Record<string, string>,
  clears: string[],
  setKeys: string[],
): Record<string, unknown> {
  const body: Record<string, unknown> = { values: Object.keys(values).length ? values : null, suspend: true };
  if (Object.keys(secrets).length) body.secretValues = secrets;
  const cleared = clears.filter((k) => setKeys.includes(k));
  if (cleared.length) body.clearSecrets = cleared;
  return body;
}

// restorePatch puts an addon back to the values and suspension it had.
// Secret inputs cannot be put back: the console never reads a secret value.
export function restorePatch(before: ValuesBefore): Record<string, unknown> {
  return {
    values: before.values && Object.keys(before.values).length ? before.values : null,
    suspend: before.suspended,
  };
}

// writeState says where a write stands: the operator is planning it, has
// planned it — the plan shown is the one installing applies — or the addon
// has moved on since: someone else changed it, and this dialog's plan is not
// the one on it any more.
export function writeState(c: AddonChart | null, generation: number): 'planning' | 'planned' | 'moved' {
  if (!c) return 'planning';
  if (c.generation !== generation) return 'moved';
  return planCurrent(c) ? 'planned' : 'planning';
}

// chartReady: installed and registered — what the wizard waits for.
export function chartReady(c: AddonChart | null): boolean {
  return !!c && !c.suspended && c.phase === 'Ready' && c.registered;
}

// componentsProgress sums a chart addon's workloads: "1/2 ready".
export function componentsProgress(components: ChartComponentStatus[] | null | undefined): string {
  const cs = components ?? [];
  if (cs.length === 0) return 'no workloads reported yet';
  const ready = cs.filter((c) => c.desired > 0 && c.ready >= c.desired).length;
  return `${ready}/${cs.length} ready`;
}

// portLabel renders a workload port in whatever shape the operator reports it:
// a number, a name, or a container port object.
export function portLabel(p: unknown): string {
  if (typeof p === 'number' || typeof p === 'string') return String(p);
  if (p && typeof p === 'object') {
    const o = p as Record<string, unknown>;
    const port = o.containerPort ?? o.port;
    if (typeof port === 'number' || typeof port === 'string') {
      const name = typeof o.name === 'string' && o.name ? `${o.name} ` : '';
      const proto = typeof o.protocol === 'string' && o.protocol && o.protocol !== 'TCP' ? `/${o.protocol.toLowerCase()}` : '';
      return `${name}${port}${proto}`;
    }
  }
  return JSON.stringify(p);
}

// defaultChartName mirrors defaultAddonName in server/internal/api/addoncharts.go:
// the last path segment of a chart reference without a tag, a version or an
// archive extension.
export function defaultChartName(ref: string): string {
  const withoutScheme = ref.trim().replace(/^[a-z][a-z0-9+.-]*:\/\//i, '');
  const path = withoutScheme.replace(/[?#].*$/, '').replace(/\/+$/, '');
  const slash = path.indexOf('/');
  if (slash < 0) return '';
  let last = path.slice(path.lastIndexOf('/') + 1);
  last = last.replace(/[:@].*$/, '');
  last = last.replace(/(\.tar\.gz|\.tgz)$/i, '');
  last = last.replace(/-v?[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]*)?$/, '');
  return last.toLowerCase();
}

// isChartRef: what the server accepts as a chart reference, roughly — the
// server has the final word.
export function isChartRef(ref: string): boolean {
  return /^(oci|https):\/\/[^\s/]+\/\S+$/i.test(ref.trim());
}

// joinTarget mirrors trimLeadingSlash in server/internal/api/addons.go: a
// target is a hash route, a query or a path INSIDE the addon's console, joined
// to /portal/app/<key> without doubling the separator.
export function joinTarget(target?: string): string {
  const t = (target ?? '').trim();
  if (!t || t.startsWith('#') || t.startsWith('?')) return t;
  return '/' + t.replace(/^\/+/, '');
}

// appRoute is the shell route (the router is based at /portal) that opens a
// place inside an installed addon's console.
export function appRoute(key: string, target?: string): string {
  return `/app/${encodeURIComponent(key)}${joinTarget(target)}`;
}

export function phaseTone(phase: string | null | undefined): BadgeTone {
  switch (phase) {
    case 'ready':
      return 'green';
    case 'progressing':
      return 'blue';
    case 'degraded':
      return 'amber';
    default:
      return 'neutral';
  }
}

// componentPhase is what a component's status cell says: the workload's phase,
// "not deployed" when nothing by that name runs, "unknown" when the portal
// cannot see workloads.
export function componentPhase(c: AddonComponent): string {
  return c.phase ?? 'not deployed';
}

// The names of an addon's facts, and its statuses, each written once.
export const addonWords = {
  addon: 'addon',
  title: 'title',
  version: 'version',
  status: 'status',
  // Whether the addon is installed, which is another fact than its status.
  installation: 'installation',
  installed: 'installed',
  notInstalled: 'not installed',
  registered: 'registered',
  registering: 'registering',
  chart: 'chart',
  chartVersion: 'chart version',
  archive: 'archive',
  runs: 'runs',
  runsFrom: 'runs from',
  ownChannel: 'own channel',
  servesAt: 'serves at',
  installedFrom: 'installed from',
  movesTo: 'moves to',
  moves: 'requests and sign-in tokens then go to the new address',
  setupPath: 'setup path',
  space: 'space',
  tiles: 'tiles',
  slotRows: 'slot rows',
  commands: 'CLI commands',
  containers: 'containers',
  running: 'running',
  component: 'component',
  workload: 'workload',
  role: 'role',
  creates: 'creates',
  removed: 'removed',
  cancelled: 'cancelled',
  stillRunning: 'still running',
  secretsKept: 'values Secrets',
  kept: 'kept',
  setup: 'setup',
  required: 'required',
  optional: 'optional',
  // A number the portal did not count, and containers it can't see.
  notCounted: '—',
  unseen: 'unknown',
} as const;

// The words of an addon's setup states.
export const setupWords: Record<SetupState, string> = {
  ready: 'ready',
  'needs-setup': 'needs setup',
  degraded: 'degraded',
  unknown: 'unknown',
};

export interface Fact {
  id: string;
  name: string;
  value: string;
}

const fact = (name: string, value: string | number): Fact => ({ id: name, name, value: String(value) });

// addonFacts is what an installed addon's row says of it: each fact by its
// name. A chart addon has its chart and what runs of it; what the registry
// holds only once it is registered.
export function addonFacts(a: InstalledAddon): Fact[] {
  const w = addonWords;
  const out: Fact[] = [];
  const runs = a.chart?.lastApplied;
  out.push(fact(w.installation, !a.chart || runs ? w.installed : w.notInstalled));
  if (a.chart) {
    out.push(fact(w.chart, a.chart.ref));
    if (a.chart.version) out.push(fact(w.chartVersion, a.chart.version));
    if (runs) out.push(fact(w.runs, runs.version || runs.ref));
    if (!a.registered) return out;
  }
  if (a.proxyUrl) out.push(fact(a.chart ? w.servesAt : w.installedFrom, a.proxyUrl));
  out.push(fact(w.tiles, a.tiles), fact(w.slotRows, a.slots));
  return out;
}

// createsFacts is what an install created, or a check would, in the order it
// matters to the admin. A count an older portal-api does not answer is not 0.
export function createsFacts(r: InstallResult): Fact[] {
  const w = addonWords;
  return [
    ...(r.space ? [fact(w.space, r.space.title || r.space.key)] : []),
    fact(w.tiles, r.tiles ?? w.notCounted),
    fact(w.slotRows, r.slots ?? w.notCounted),
    fact(w.commands, r.commands ?? w.notCounted),
    fact(w.containers, r.components?.length ?? w.notCounted),
  ];
}

// containersSummary is the one-line state of an addon's workloads, which the
// operator console still shows: "2/2 running".
export function containersSummary(components: AddonComponent[] | undefined): { text: string; tone: BadgeTone } {
  const cs = components ?? [];
  if (cs.length === 0) return { text: '—', tone: 'neutral' };
  if (cs.some((c) => c.phase === 'unknown')) return { text: `${cs.length} declared · unknown`, tone: 'neutral' };
  const running = cs.filter((c) => c.phase === 'ready').length;
  if (running === cs.length) return { text: `${running}/${cs.length} running`, tone: 'green' };
  const requiredDown = cs.some((c) => c.role !== 'optional' && c.phase !== 'ready');
  return { text: `${running}/${cs.length} running`, tone: requiredDown ? 'amber' : 'blue' };
}

// containersState is the state of an addon's workloads: one status, in a
// component's own words, and the counts apart from it. A required component
// that is not ready degrades the addon, or has it progressing while each such
// one is; an optional one takes nothing from it. status is '' for an addon
// that declares none, and running null where the portal can't see them.
export function containersState(components: AddonComponent[] | undefined): {
  status: '' | 'ready' | 'progressing' | 'degraded' | 'unknown';
  tone: BadgeTone;
  declared: number;
  running: number | null;
} {
  const cs = components ?? [];
  const declared = cs.length;
  if (declared === 0) return { status: '', tone: 'neutral', declared, running: null };
  if (cs.some((c) => c.phase === 'unknown')) return { status: 'unknown', tone: 'neutral', declared, running: null };
  const running = cs.filter((c) => c.phase === 'ready').length;
  const down = cs.filter((c) => c.role !== 'optional' && c.phase !== 'ready');
  const status = down.length === 0 ? 'ready' : down.every((c) => c.phase === 'progressing') ? 'progressing' : 'degraded';
  return { status, tone: phaseTone(status), declared, running };
}

// containersCount is what the addons list says of an addon's containers: how
// many of those declared run, "unknown" where the portal can't see them, and
// no number where none is declared, as for an addon that is only planned.
export function containersCount(components: AddonComponent[] | undefined): string {
  const { declared, running } = containersState(components);
  if (declared === 0) return addonWords.notCounted;
  return running === null ? addonWords.unseen : `${running}/${declared}`;
}

export function setupTone(state: SetupState): BadgeTone {
  switch (state) {
    case 'ready':
      return 'green';
    case 'needs-setup':
    case 'degraded':
      return 'amber';
    default:
      return 'neutral';
  }
}

const SETUP_STATES: readonly string[] = ['ready', 'needs-setup', 'degraded'];
const MAX_SUMMARY = 200;

export const UNKNOWN_SETUP: SetupStatus = { state: 'unknown', sections: [] };

const asState = (v: unknown): SetupState =>
  typeof v === 'string' && SETUP_STATES.includes(v) ? (v as SetupState) : 'unknown';

// parseSetupStatus accepts only the documented shape of an addon's setup
// answer. It is addon-authored: anything else becomes "unknown", and summaries
// are clipped plain text — the console renders them as text, never markup.
export function parseSetupStatus(raw: unknown): SetupStatus {
  if (!raw || typeof raw !== 'object') return UNKNOWN_SETUP;
  const r = raw as { state?: unknown; sections?: unknown };
  const sections = Array.isArray(r.sections)
    ? r.sections.flatMap((s: unknown) => {
        if (!s || typeof s !== 'object') return [];
        const sec = s as { key?: unknown; state?: unknown; summary?: unknown };
        if (typeof sec.key !== 'string') return [];
        const summary = typeof sec.summary === 'string' ? sec.summary.slice(0, MAX_SUMMARY) : '';
        return [{ key: sec.key, state: asState(sec.state), summary }];
      })
    : [];
  return { state: asState(r.state), sections };
}
