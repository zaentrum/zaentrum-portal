import { useCallback, useEffect, useRef, useState } from 'react';
import { useAuth } from 'react-oidc-context';
import { failureOf } from './couldntLoad';
import { following } from './restoring';

// The portal-api (the launchpad registry) is published under /api/portal behind
// the demo's path-routing. Override with VITE_PORTAL_API.
export const PORTAL_API: string =
  (import.meta.env.VITE_PORTAL_API as string | undefined) ?? '/api/portal';

// ─── registry types (mirror server/internal/model) ──────────────────────────

export interface LaunchTile {
  // group: the settings space's tile group (H.C6); none for a registry tile.
  group?: string;
  key: string;
  title: string;
  description: string;
  icon: string;
  href: string;
  order: number;
  badge: string;
  badgeTone: string;
  status: string;
  external: boolean;
  open: string; // inline|newtab (resolved server-side)
  disabled: boolean;
  // setup: an addon's setup tile alone (H.C17): what to ask the addon.
  // Absent from an older portal-api, which answers no such tile.
  setup?: LaunchSetup;
}
export interface LaunchSetup {
  addon: string;
  // path: the addon's setup path, reached through the app proxy.
  path: string;
  // sections: the keys of the sections its manifest declares.
  sections: string[];
}
export interface LaunchSpace {
  key: string;
  title: string;
  order: number;
  tiles: LaunchTile[];
}
export interface Launchpad {
  spaces: LaunchSpace[];
}

export interface App {
  key: string;
  title: string;
  description: string;
  baseUrl: string;
  kind: string;
  healthUrl: string;
  icon: string;
  enabled: boolean;
  // The in-cluster address the shell proxies to when hosting this app inside
  // the portal. The server has always stored and returned it; the client type
  // omitted it, so the registry console could not set it and every app an admin
  // created was permanently non-embeddable — while the error told them to set a
  // field the form did not have.
  proxyUrl: string;
  // core: the platform stands on it — it can be edited and disabled, never
  // deleted. Set by the platform; absent from an older portal-api.
  core?: boolean;
}
export interface Space {
  key: string;
  title: string;
  order: number;
  // audience: the realm roles that may see it on the launchpad; [] is
  // everyone signed in. Left out of a write, the stored one is kept.
  audience?: string[];
  // core: one of the platform's own spaces, never deleted.
  core?: boolean;
}
export interface Tile {
  key: string;
  appKey: string;
  spaceKey: string;
  title: string;
  description: string;
  icon: string;
  target: string;
  order: number;
  badge: string;
  badgeTone: string;
  status: string;
  external: boolean;
  open: string; // inline|newtab|'' (unset -> external decides)
  enabled: boolean;
  // audience: the realm roles that may see it on the launchpad; [] is
  // everyone signed in. Left out of a write, the stored one is kept.
  audience?: string[];
}
// Extension: an addon-contributed UI element for a named slot in a product app.
export interface Extension {
  key: string;
  addon: string;
  slot: string;
  kind: string; // link|action
  label: string;
  icon: string;
  url: string;
  method: string; // for kind=action
  statusUrl: string;
  ord: number;
  enabled: boolean;
}
export interface Me {
  username: string;
  roles: string[];
  // isAdmin: the admin role, on a token of one of the portal's own clients —
  // the gate the admin routes apply.
  isAdmin: boolean;
  // adminRole: the role portal-api runs with; client: the client this token
  // was issued to. Absent from an older portal-api.
  adminRole?: string;
  client?: string;
  // subject: the token's sub; expiresAt: when portal-api stops taking it
  // (RFC 3339), null when no token stands behind the caller. Absent from an
  // older portal-api.
  subject?: string;
  expiresAt?: string | null;
}

// ─── operator / instances ────────────────────────────────────────────────────

export interface Instance {
  name: string;
  image: string;
  desiredReplicas: number;
  // status.replicas: the TOTAL pods across every ReplicaSet, not the count
  // asked for. Mid-surge it exceeds desiredReplicas, and that difference is
  // the only thing that says an old pod is still running. Optional because a
  // portal-api that predates it sends none.
  replicas?: number;
  readyReplicas: number;
  updatedReplicas: number;
  availableReplicas: number;
  // null when the pods can't be listed.
  restarts: number | null;
  phase: string; // ready|progressing|degraded|stopped
  protected: boolean;
  // adminStack: the console runs on it, so the platform keeps at least one
  // replica of it. strategy: RollingUpdate replaces pods one at a time,
  // Recreate stops the old pod first. Both absent from an older portal-api.
  adminStack?: boolean;
  strategy?: string;
  operatorManaged: boolean;
  // platform | addon | other — see groupOf() in server/internal/operator.
  group: string;
  // Why it is unhealthy, in the cluster's own words (ImagePullBackOff,
  // CrashLoopBackOff, OOMKilled …). Empty when it is fine.
  reason: string;
  alwaysPull: boolean;
  // The zaentrum.io/addon and zaentrum.io/component labels, when the addon's
  // deployment channel stamped them. Grouping metadata only.
  addon?: string;
  component?: string;
  // What a client waits on. The replica counters above cannot answer "has my
  // rollout started?" — for a few seconds after a restart they describe the
  // pods from BEFORE it. generation counts spec changes, observedGeneration
  // says which one the Deployment controller has acted on, and restartedAt is
  // the rollout-restart stamp ('' when there is none). Optional here because
  // a portal-api that predates them sends none.
  generation?: number;
  observedGeneration?: number;
  restartedAt?: string;
}
export interface OperatorComponent {
  name: string;
  ready: boolean;
  image: string;
}
// OperatorController is the operator's OWN controller — what reconciles the
// CR, not anything the platform runs. Read-only here and everywhere: it is
// installed and upgraded outside the product (OLM, its install manifest, the
// appliance), so the console shows what runs and names the path, and offers
// nothing that would imply it could do it. Every field is optional, and the
// whole object is absent against an operator that does not report it.
export interface OperatorController {
  image?: string;
  version?: string;
  source?: string; // olm | manifest | appliance | unknown
  availableUpdate?: string;
  observedAt?: string;
}
// VerificationCheck is one check of a verification run.
export interface VerificationCheck {
  name: string;
  status: string; // ok | warn | fail | skip
  detail: string;
}
// OperatorVerification is the platform checking itself: the run the operator
// last recorded (status.verification of its resource), whether it runs one at
// all, its Verified condition, and a request still waiting. result is null
// when no run was ever reported — which is also what every operator older
// than verification reports — and the run's fields are then absent, not zero.
export interface OperatorVerification {
  enabled: boolean; // spec.verification.enabled; on unless switched off
  result: string | null; // Passed | Failed | Running | Skipped | Error
  trigger?: string; // update | request
  // The token of the request the run answers. A console that asked follows
  // the document until this is its token and result is no longer Running.
  request?: string;
  fingerprint?: string;
  version?: string; // the platform version the run checked
  startedAt?: string;
  finishedAt?: string; // '' while the run is in progress
  job?: string;
  passed?: number;
  failed?: number;
  warned?: number;
  skipped?: number;
  checks?: VerificationCheck[];
  message?: string;
  condition?: { status: string; reason: string; lastTransitionTime: string };
  // A request no run has answered yet; absent when none is waiting.
  pendingRequest?: string;
  // When it was asked for (RFC 3339); absent where the portal did not ask.
  pendingSince?: string;
  // Why the record could not be read, when it could not.
  note?: string;
}
// VerifyRequest answers POST /operator/verify: the token the run that answers
// the request will carry as verification.request.
export interface VerifyRequest {
  request: string;
}
// When present is false (the demo / no operator) the backend omits the rest and
// may include a note, so the detail fields are optional.
export interface OperatorInfo {
  present: boolean;
  note?: string;
  name?: string;
  channel?: string;
  version?: string;
  updateMode?: string;
  hostname?: string;
  phase?: string;
  currentVersion?: string;
  availableUpdate?: string;
  components?: OperatorComponent[];
  // The same gate one level up: the spec generation of the operator's
  // resource, and the one its status was written for.
  generation?: number;
  observedGeneration?: number;
  // The controller in charge of all of the above, when the operator reports
  // it. Absent against every operator older than the field.
  controller?: OperatorController;
  // How the platform last verified itself. Absent against a portal-api older
  // than the field; present otherwise whenever the operator is.
  verification?: OperatorVerification;
}
export interface OperatorState {
  available: boolean;
  operator: OperatorInfo;
  instances: Instance[];
  error?: string;
}

// ─── addons (mirror server/internal/api/addons.go) ───────────────────────────

// AddonComponent is one declared workload with its live state. The state
// fields are null when the workload is not deployed; phase is "unknown" (the
// rest null) when the portal cannot see workloads at all.
export interface AddonComponent {
  name: string;
  workload: string;
  role: string; // primary|required|optional
  summary: string;
  topics?: string[];
  phase: string | null;
  ready: number | null;
  desired: number | null;
  restarts: number | null;
  reason: string | null;
}
export interface AddonSetupSection {
  key: string;
  title: string;
  description?: string;
  required: boolean;
  target?: string;
  ord: number;
}
// AddonSetup is what the addon DECLARES: where its setup status is served
// (relative to the addon, reached through the app proxy) and the sections.
export interface AddonSetup {
  path: string;
  sections?: AddonSetupSection[];
}
export interface InstalledAddon {
  key: string;
  title: string;
  proxyUrl: string;
  version: string;
  installedAt: string;
  refreshedAt: string;
  tiles: number;
  slots: number;
  components: AddonComponent[];
  setup: AddonSetup | null;
  refreshAvailable: boolean;
  // chart: the Helm chart the operator installs the addon from; null for an
  // addon added by its address. phase and suspended are its ZaentrumAddon's.
  chart: AddonChartInfo | null;
  phase: string;
  suspended: boolean;
  // registered: the registry holds the addon. A chart addon the operator has
  // not made ready yet is listed with nothing registered.
  registered: boolean;
  registrationError: string;
  // contributions: what the addon adds to the apps, each with its switch
  // (19.C3); manifestSha256: the hash of the manifest they hold for, which
  // an approval from this list names. Absent from an older portal-api.
  contributions: AddonContribution[];
  manifestSha256?: string;
}

// ─── addons as Helm charts (mirror server/internal/api/addoncharts.go) ───────

export interface ChartSource {
  ref: string;
  version?: string;
  digest?: string;
}
export interface AddonChartInfo extends ChartSource {
  // lastApplied: the chart running; null while nothing was applied.
  lastApplied: ChartSource | null;
}
export interface ChartWorkload {
  kind: string;
  name: string;
  images: string[] | null;
  ports: unknown[] | null;
}
// ChartPlan is what the operator reports for the addon's spec: the chart as
// rendered, what it would apply and what it refuses. Nothing of it is applied
// while the addon is suspended.
export interface ChartPlan {
  chart: {
    name: string;
    version: string;
    appVersion?: string;
    description?: string;
    digest?: string;
    annotations?: Record<string, string> | null;
  };
  valuesSchema: string;
  valuesErrors: string[] | null;
  violations: string[] | null;
  objects: { kind: string; name: string }[] | null;
  workloads: ChartWorkload[] | null;
  changes?: { added?: string[] | null; removed?: string[] | null; images?: string[] | null } | null;
}
export interface ChartComponentStatus {
  name: string;
  kind: string;
  ready: number;
  desired: number;
  reason?: string;
}
// AddonChart is GET /addon-charts/{name}. No secret value: secretKeys names
// the secret inputs that are set.
export interface AddonChart {
  name: string;
  chart: ChartSource;
  suspended: boolean;
  phase: string;
  message: string;
  generation: number;
  observedGeneration: number;
  plan: ChartPlan | null;
  components: ChartComponentStatus[];
  lastAppliedChart: ChartSource | null;
  values: Record<string, unknown> | null;
  secretKeys: string[];
  // secretRefs: where each secret input is read from — a key of a Secret.
  secretRefs?: Record<string, { name: string; key: string }>;
  registered: boolean;
  registrationError?: string;
}
export interface AddonChartsStatus {
  available: boolean;
  note: string;
}
// InstallResult answers both a dry run ("check") and a real install.
export interface InstallResult {
  key: string;
  app: App;
  space: Space | null;
  tiles: number;
  slots: number;
  commands: number;
  checks: number;
  version: string;
  components: AddonComponent[];
  setup: AddonSetup | null;
  refresh: boolean;
  // adopt: an app of this key exists at this address without an addon record
  // (installed before component groups, with no tile or slot row); installing
  // records it as the addon.
  adopt?: boolean;
  // previousAddress: the addon is installed from another address; installing
  // from this one moves it and must be confirmed with replaceAddress.
  previousAddress?: string;
  dryRun: boolean;
  // contributions: how many contributions to the apps the manifest's section
  // adds; contributionsNote: the sentence that says a section was set aside.
  contributions?: number;
  contributionsNote?: string;
  // adds: what the addon adds to the apps, each contribution in the words of
  // chapter 19; absent from a portal-api older than approval. manifestSha256:
  // the hash of the manifest read, which an install that approves names.
  adds?: AppContribution[];
  manifestSha256?: string;
}
// AppContribution is one thing an addon adds to the apps, as an install's
// check and its answer list it (mirror contributionView in
// server/internal/api/approval.go): where it goes and what the addon is
// handed for it, in words, its title, its role (user or admin), and whether
// it waits for approval.
export interface AppContribution {
  key: string;
  slot: string;
  where: string;
  title: string;
  handed: string[];
  role?: string;
  waits: boolean;
}
// AddonContribution is one contribution as settings, addons lists it (mirror
// contributionRow in server/internal/api/switches.go): as the check lists it,
// with the addon's key, its switch, and the fingerprint of what of it waits,
// which its approve names.
export interface AddonContribution extends AppContribution {
  addon: string;
  on: boolean;
  waitingSha256?: string;
}
export interface RemoveResult {
  removed: { tiles: number; rows: number; space: string };
  remainingWorkloads: string[];
}
// SetupStatus is what the ADDON answers at its setup path. Addon-authored, so
// the console treats every field as untrusted plain text.
export type SetupState = 'ready' | 'needs-setup' | 'degraded' | 'unknown';
export interface SetupStatus {
  state: SetupState;
  sections: { key: string; state: SetupState; summary: string }[];
}

// ApiError is a non-2xx answer: the server's message, and the status a caller
// may branch on (404 from an older portal-api, 409 from a refused install).
export class ApiError extends Error {
  readonly status: number;
  constructor(status: number, message: string) {
    super(message);
    this.name = 'ApiError';
    this.status = status;
  }
}

// callPortal is one call of portal-api with an access token. It throws an
// ApiError (with the server message) on any non-2xx.
export async function callPortal<T>(token: string | undefined, path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(`${PORTAL_API}${path}`, {
    ...init,
    headers: {
      Accept: 'application/json',
      ...(init?.body ? { 'Content-Type': 'application/json' } : {}),
      ...(token ? { Authorization: `Bearer ${token}` } : {}),
      ...(init?.headers ?? {}),
    },
  });
  const text = await res.text();
  if (!res.ok) throw new ApiError(res.status, text.trim() || `portal-api ${res.status}`);
  return (text ? JSON.parse(text) : undefined) as T;
}

// usePortalApi returns a fetcher bound to the current access token.
export function usePortalApi() {
  const auth = useAuth();
  const token = auth.user?.access_token;
  return useCallback(<T,>(path: string, init?: RequestInit) => callPortal<T>(token, path, init), [token]);
}

// usePortalText fetches a text/plain endpoint (container logs) with auth and
// returns the raw body — usePortalApi always JSON-parses, which logs are not.
export function usePortalText() {
  const auth = useAuth();
  const token = auth.user?.access_token;
  return useCallback(
    async function text(path: string, init?: RequestInit): Promise<string> {
      const res = await fetch(`${PORTAL_API}${path}`, {
        ...init,
        headers: {
          Accept: 'text/plain',
          ...(token ? { Authorization: `Bearer ${token}` } : {}),
          ...(init?.headers ?? {}),
        },
      });
      const body = await res.text();
      if (!res.ok) throw new Error(body.trim() || `portal-api ${res.status}`);
      return body;
    },
    [token],
  );
}

// DebugPod is one pod + its container names for the log-viewer selector.
export interface DebugPod {
  pod: string;
  phase: string;
  containers: string[];
  // workload: what runs the pod (its owner references), workloadKind its
  // kind — '' for a pod nothing owns. Absent from an older portal-api.
  workload?: string;
  workloadKind?: string;
}

// ─── kafka event tap (mirror server/internal/eventtap) ───────────────────────

export interface KafkaTopic {
  topic: string;
  partitions: number;
  consumers: string[];
  seen: number;
  lastEvent?: string;
}
export interface KafkaTopology {
  available: boolean;
  brokers?: string[];
  topics?: KafkaTopic[];
  groups?: string[];
  note?: string;
}
export interface KafkaEvent {
  seq: number;
  topic: string;
  partition: number;
  offset: number;
  key: string;
  time: string;
  type?: string;
  itemId?: string;
  payload: string;
  size: number;
}

// ─── curated db browser (mirror server/internal/dbbrowse) ────────────────────

export interface DbTable {
  key: string;
  db: string;
  label: string;
  description: string;
  rows: number;
}
export interface DbPage {
  table: string;
  db: string;
  columns: string[];
  rows: string[][];
  total: number;
  limit: number;
  offset: number;
}

// How long until /me is asked again, while a restore is followed and nothing is
// known of the caller.
const ME_AGAIN_MS = 10_000;

// useMe resolves the caller's identity + admin flag from the portal-api. Where
// portal-api answered with nothing, an empty body or null, the caller is nobody
// and askAgain is set: the home page shows that as it does a launchpad with
// nothing in it (H.C15).
export function useMe(): (Me & { askAgain?: () => void }) | null {
  const api = usePortalApi();
  const [me, setMe] = useState<(Me & { askAgain?: () => void }) | null>(null);
  const [round, setRound] = useState(0);
  const known = useRef(me);
  known.current = me;
  useEffect(() => {
    let live = true;
    let again = 0;
    const nobody: Me = { username: '', roles: [], isAdmin: false };
    const askAgain = () => {
      setMe(null);
      setRound((n) => n + 1);
    };
    api<Me | null | undefined>('/me')
      .then((m) => live && setMe(m || { ...nobody, askAgain }))
      // While a restore is followed (R.C15) portal-api is away, and the sign-in
      // may not be taken until the person signs in again: neither says that
      // whoever asked for the restore is no admin. A 403 does.
      .catch((e: unknown) => {
        if (!live) return;
        if (!following() || failureOf(e).status === 403) return setMe(nobody);
        // What is known stays, and is not asked for again: a failure once the
        // restore is over would drop it after all. Where nothing is known, as
        // after a reload, ask on.
        if (!known.current) again = window.setTimeout(() => setRound((n) => n + 1), ME_AGAIN_MS);
      });
    return () => {
      live = false;
      window.clearTimeout(again);
    };
  }, [api, round]);
  return me;
}
