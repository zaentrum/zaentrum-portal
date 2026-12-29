// Serves the portal-api surface the operator and settings consoles read,
// shaped like a running platform (14 platform services) plus one installed
// addon made of three containers, a few addon workloads no installed addon
// declares, and one deliberately unclaimed workload so every group renders.
import { randomBytes } from 'node:crypto';
import { createServer } from 'node:http';
import { serveAlerts } from './mock-alerts.mjs';
import { serveBackups } from './mock-backups.mjs';
import { serveStorage } from './mock-storage.mjs';
import { automationsMock } from './mock-automations.mjs';

const platform = [
  'analyzer','chino-api','chino-stream','chino-web','katalog-api','katalog-ingest',
  'katalog-manage-ui','katalog-manager-api','katalog-manager-ui','packager',
  'portal-api','transcoder','valkey','zaentrum-portal',
];
// Names are deliberately generic: the harness exercises the GROUPING, not
// any particular addon, and this repo is public.
const undeclared = ['addon-alpha','addon-beta','addon-gamma'];

// 13 of the 14 platform services are in ImagePullBackOff right now; valkey is
// the one still up. Reproduced faithfully so the reason column is exercised.
const inst = (name, group, broken, labels = {}) => ({
  name,
  // Platform images are digest-pinned by the operator; addons run tags.
  // Mirroring that is the point — a fixture where everything is a short
  // tag hides the column-width problem that digests cause.
  image:
    group === 'platform'
      ? `ghcr.io/zaentrum/${name}@sha256:56268318f11a2083bc3f03da3b7720ead6e1bdfb0f86da7de5746b1bcad3a7dd`
      : `ghcr.io/zaentrum/${name}:latest`,
  desiredReplicas: 1,
  // status.replicas is the total across every ReplicaSet: a broken workload is
  // mid-surge here, one new pod beside the old one, which is the state the
  // other counters describe wrongly.
  replicas: broken ? 2 : 1,
  readyReplicas: broken ? 0 : 1,
  updatedReplicas: 1,
  availableReplicas: broken ? 0 : 1,
  restarts: broken ? 3 : 0,
  phase: broken ? 'degraded' : 'ready',
  protected: name === 'valkey',
  // The console runs on these: the platform keeps one replica of each.
  adminStack: ['portal-api', 'zaentrum-portal', 'katalog-manager-api'].includes(name),
  // As the demo runs them: the stateful and single-writer workloads recreate
  // their pods, everything else rolls.
  strategy: ['analyzer', 'katalog-ingest', 'transcoder'].includes(name) ? 'Recreate' : 'RollingUpdate',
  operatorManaged: group === 'platform',
  alwaysPull: true,
  group,
  reason: broken ? 'ImagePullBackOff' : '',
  // What a client waits on: the spec generation, the one the Deployment
  // controller has acted on, and the rollout-restart stamp. A broken workload
  // is mid-rollout here — observed one behind — which is exactly the state
  // the replica counters describe wrongly.
  generation: broken ? 4 : 3,
  observedGeneration: 3,
  restartedAt: '2026-09-21T08:00:00Z',
  ...labels,
});

// The installed "example" addon: its primary and worker run (the worker is
// crash-looping), its optional sync container is not deployed at all.
const example = { addon: 'example' };
const instances = [
  ...platform.map((n) => inst(n, 'platform', n !== 'valkey')),
  inst('example', 'addon', false, { ...example, component: 'example' }),
  { ...inst('example-worker', 'addon', true, { ...example, component: 'worker' }), reason: 'CrashLoopBackOff' },
  ...undeclared.map((n) => inst(n, 'addon', false)),
  { ...inst('leftover-job-runner', 'other', false), image: 'docker.io/library/busybox:latest' },
];

// The operator's own controller, as status.controller reports it. The source
// decides what the console tells an administrator to go and do, so the harness
// can play each one — and `none` plays every operator older than the field,
// which reports no controller at all.
const controllers = {
  olm: { image: 'ghcr.io/zaentrum/operator:v0.4.1', version: 'v0.4.1', source: 'olm',
    availableUpdate: 'v0.5.0', observedAt: new Date().toISOString() },
  manifest: { image: 'ghcr.io/zaentrum/operator@sha256:56268318f11a2083bc3f03da3b7720ead6e1bdfb0f86da7de5746b1bcad3a7dd',
    version: 'sha256:56268318f11a', source: 'manifest', availableUpdate: '', observedAt: new Date().toISOString() },
  appliance: { image: 'ghcr.io/zaentrum/operator:v0.4.1', version: 'v0.4.1', source: 'appliance',
    availableUpdate: '', observedAt: new Date().toISOString() },
  unknown: { image: 'ghcr.io/zaentrum/operator:v0.4.1', version: 'v0.4.1', source: 'unknown',
    availableUpdate: '', observedAt: '' },
  // The live shape on demo and beta: pinned to a commit image, following a
  // moving channel tag. `latest` is not a version anyone can be "on", so the
  // card says the channel moved rather than naming it as an update.
  moving: { image: 'ghcr.io/zaentrum/operator:sha-19ea431', version: 'sha-19ea431', source: 'manifest',
    availableUpdate: 'latest', observedAt: new Date().toISOString() },
};
const controllerMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-controller=([a-z]*)/)?.[1] ?? '';

// ─── verification ────────────────────────────────────────────────────────────
//
// A stand-in for the operator verifying the platform. ?verification= picks the
// record the console starts from, and "verify now" plays the whole round trip:
// the request waits VERIFY_WAIT_MS for the operator, the run takes
// VERIFY_RUN_MS, and it ends the way the mode's record did — failed in the
// default mode, which matches the degraded estate above. A request made while
// a run is in progress waits for it; one made while another waits joins it.
const VERIFY_WAIT_MS = 1500;
const VERIFY_RUN_MS = 4000;
const minutesAgo = (m) => new Date(Date.now() - m * 60_000).toISOString();

const checksFor = (result) => [
  { name: 'workloads ready', status: result === 'Failed' ? 'fail' : 'ok',
    detail: result === 'Failed' ? '1/14 platform workloads ready — 13 in ImagePullBackOff' : '' },
  { name: 'portal launchpad', status: 'ok', detail: '' },
  { name: 'issuer discovery', status: 'warn', detail: 'answered in 1.8 s, over 1 s' },
  { name: 'katalog-api health', status: result === 'Failed' ? 'fail' : 'ok',
    detail: result === 'Failed' ? 'GET /actuator/health/readiness: connection refused' : '' },
  { name: 'event bus', status: 'skip', detail: 'no bus is configured' },
  ...['chino-api health', 'chino-stream health', 'packager health', 'transcoder health', 'database', 'cache',
    'tls certificates', 'routes', 'addon registry'].map((name) => ({ name, status: 'ok', detail: '' })),
];

// ended is a finished record: the counts are the checks', as the operator's are.
const ended = (result, base) => {
  const checks = checksFor(result);
  const count = (s) => checks.filter((c) => c.status === s).length;
  const failed = count('fail');
  return {
    ...base, result, finishedAt: base.finishedAt || new Date().toISOString(),
    passed: count('ok'), failed, warned: count('warn'), skipped: count('skip'), checks,
    message: failed ? `${failed} of ${checks.length} checks failed` : `all ${checks.length - count('skip')} checks passed`,
  };
};
const runBase = (trigger, request, startedAt) => ({
  trigger, request, fingerprint: 'sha256:5626831', version: 'v0.3.0', startedAt, finishedAt: '',
  job: `zaentrum-verify-${Math.random().toString(36).slice(2, 7)}`,
});
const running = (trigger, request) => ({
  ...runBase(trigger, request, new Date().toISOString()),
  result: 'Running', passed: 0, failed: 0, warned: 0, skipped: 0, checks: [], message: '',
});

// The record each mode starts from: the run, the annotation, and how a run
// asked for in this mode ends.
const seedVerification = (mode) => {
  const update = (result, m) => ended(result, { ...runBase('update', '', minutesAgo(m + 2)), finishedAt: minutesAgo(m) });
  switch (mode) {
    case 'passed': return { record: update('Passed', 3), annotation: '', ends: 'Passed' };
    case 'running': return { record: running('update', ''), annotation: '', ends: 'Passed' };
    case 'requested': return { record: update('Passed', 50), annotation: 'harness-seed', ends: 'Passed' };
    // A request an older operator never starts.
    case 'stalled': return { record: update('Passed', 50), annotation: 'harness-seed', ends: 'Passed', ignores: true,
      requestedAt: Date.now() - 25 * 60_000 };
    case 'never': return { record: null, annotation: '', ends: 'Passed' };
    case 'off': return { record: update('Passed', 3 * 24 * 60), annotation: '', ends: 'Passed', off: true };
    case 'unreadable': return { record: null, annotation: '', ends: 'Passed', unreadable: true };
    default: return { record: update('Failed', 12), annotation: '', ends: 'Failed' };
  }
};

let verify = null;
const verificationMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-verification=([a-z]*)/)?.[1] ?? '';

// verifyState is the stand-in operator, evaluated whenever it is read.
const verifyState = (mode) => {
  if (!verify || verify.mode !== mode) verify = { mode, requestedAt: Date.now(), ...seedVerification(mode) };
  const v = verify;
  const now = Date.now();
  if (v.record?.result === 'Running' && now - Date.parse(v.record.startedAt) >= VERIFY_RUN_MS) {
    v.record = ended(v.ends, { ...v.record, finishedAt: new Date().toISOString() });
  }
  const waiting = v.annotation && v.annotation !== v.record?.request;
  if (waiting && !v.off && !v.ignores && v.record?.result !== 'Running' && now - v.requestedAt >= VERIFY_WAIT_MS) {
    v.record = running('request', v.annotation);
  }
  return v;
};

// verificationView is operator.verification as portal-api answers it.
const verificationView = (mode) => {
  const v = verifyState(mode);
  if (v.unreadable) {
    return { enabled: true, result: null,
      note: "the operator's verification record cannot be read: json: cannot unmarshal string into Go struct field verificationRecord.passed of type int" };
  }
  const out = { enabled: !v.off, result: v.record ? v.record.result : null };
  if (v.record) {
    const { result, ...run } = v.record;
    Object.assign(out, run);
    if (result !== 'Running') {
      out.condition = { status: result === 'Passed' ? 'True' : 'False',
        reason: result === 'Passed' ? 'ChecksPassed' : 'ChecksFailed', lastTransitionTime: v.record.finishedAt };
    }
  }
  if (v.annotation && v.annotation !== v.record?.request) {
    out.pendingRequest = v.annotation;
    out.pendingSince = new Date(v.requestedAt).toISOString();
  }
  return out;
};

// requestVerification answers POST /operator/verify as portal-api does.
const requestVerification = (req, res) => {
  const mode = verificationMode(req);
  if (mode === 'old') return text(res, 404, '404 page not found');
  const v = verifyState(mode);
  if (v.off) {
    return text(res, 409, 'verification is disabled: spec.verification.enabled is false on zaentrum, so the operator runs no checks — enable it to verify the platform');
  }
  const waiting = v.annotation && v.annotation !== v.record?.request;
  if (!waiting) {
    v.annotation = `harness-${Math.random().toString(36).slice(2, 10)}`;
    v.requestedAt = Date.now();
  }
  console.log(`mock: verification requested — ${waiting ? 'joins' : 'writes'} request ${v.annotation}`);
  return json(res, 202, { request: v.annotation });
};

// The platform's spec as the console changes it: channel and update mode are
// written by PATCH, and "update to" pins the version on offer.
const spec = { channel: 'stable', updateMode: 'manual', version: 'v0.3.0', availableUpdate: 'v0.4.0', generation: 7 };

const operatorState = (req) => {
  const mode = controllerMode(req);
  const controller = mode === 'none' ? null : (controllers[mode] ?? controllers.olm);
  const vmode = verificationMode(req);
  return {
    available: true,
    operator: {
      present: true, name: 'zaentrum', channel: spec.channel, updateMode: spec.updateMode,
      version: spec.version, currentVersion: 'v0.3.0', availableUpdate: spec.availableUpdate, phase: 'Degraded',
      components: [], generation: spec.generation, observedGeneration: spec.generation,
      // Absent, not empty: an operator that predates the field sends no key.
      ...(controller ? { controller } : {}),
      // `old` is a portal-api older than verification, which sends no key.
      ...(vmode === 'old' ? {} : { verification: verificationView(vmode) }),
    },
    instances,
  };
};

// The registry, as seeded by migrations 002/003/004, with the words 017 and
// 018 give chino and the catalog's two apps — note every seeded app has an
// EMPTY proxyUrl, which is the state that made the "embeddable" column worth
// adding: nothing in a fresh install can be hosted inside the portal shell.
const apps = [
  // core: the platform stands on it — edited and disabled, never deleted.
  { key: 'chino', title: 'chino', description: 'Movies and shows', baseUrl: 'https://chino.example.com',
    kind: 'product', healthUrl: '', icon: 'film', enabled: true, proxyUrl: '', core: true },
  { key: 'katalog', title: 'catalog', description: 'Every title and its files', baseUrl: '/katalog',
    kind: 'admin', healthUrl: '', icon: 'library', enabled: true, proxyUrl: '' },
  { key: 'katalog-manage', title: 'catalog admin', description: 'Scans, processing and rules', baseUrl: '/katalog-manage',
    kind: 'admin', healthUrl: '', icon: 'settings', enabled: true, proxyUrl: '' },
  // One app WITH a proxyUrl, so the embeddable column shows both states.
  { key: 'example', title: 'Example', description: 'the example addon', baseUrl: '/portal/app/example',
    kind: 'tool', healthUrl: '', icon: 'puzzle', enabled: true, proxyUrl: 'http://example' },
];
const spaces = [
  { key: 'apps', title: 'apps', order: 10, audience: [], core: true },
  { key: 'manage', title: 'manage', order: 20, audience: [], core: true },
  { key: 'ops', title: 'ops', order: 30, audience: ['ops'], core: false },
];
// The tiles as the seed leaves them: the catalog for admins, the products for
// everyone signed in, none with a badge or a status (migration 016 clears the
// seed's own); plus one only operations see, with a status an admin wrote in
// the registry, which the home page still draws.
const tile = (key, appKey, spaceKey, title, order, audience, extra = {}) => ({
  key, appKey, spaceKey, title, description: '', icon: '', target: '', order, badge: '', badgeTone: '',
  status: '', external: false, open: 'inline', enabled: true, audience, ...extra,
});
const tiles = [
  tile('chino.open', 'chino', 'apps', 'chino', 10, [], { open: 'newtab' }),
  tile('katalog.catalog', 'katalog', 'manage', 'catalog', 10, ['zaentrum-admin']),
  tile('katalog-manage.open', 'katalog-manage', 'manage', 'catalog admin', 20, ['zaentrum-admin']),
  tile('example.ops', 'example', 'ops', 'example queue', 10, [], { status: 'online' }),
];
const registry = { apps, spaces, tiles };

// serveRegistry answers the registry console's CRUD the way portal-api does:
// a core entry is refused 409, a write that names no audience keeps the
// stored one, and core is never written.
async function serveRegistry(req, res, pathname) {
  const m = pathname.match(/^\/api\/portal\/(apps|spaces|tiles)(?:\/([^/]+))?$/);
  if (!m) return false;
  const [, kind, key] = m;
  const rows = registry[kind];
  const one = kind.slice(0, -1);
  if (req.method === 'GET' && !key) return json(res, 200, rows), true;
  if (req.method === 'DELETE' && key) {
    const i = rows.findIndex((r) => r.key === key);
    if (i < 0) return text(res, 404, 'not found'), true;
    if (rows[i].core) return text(res, 409, `${one} "${key}" is a core entry of the platform and cannot be deleted`), true;
    rows.splice(i, 1);
    if (kind !== 'tiles') {
      const field = kind === 'apps' ? 'appKey' : 'spaceKey';
      for (let t = tiles.length - 1; t >= 0; t--) if (tiles[t][field] === key) tiles.splice(t, 1);
    }
    console.log(`mock: deleted ${one} ${key}`);
    res.writeHead(204);
    res.end();
    return true;
  }
  if ((req.method === 'POST' && !key) || (req.method === 'PATCH' && key)) {
    const body = await readBody(req);
    if (!body) return text(res, 400, 'invalid json'), true;
    const k = key ?? body.key;
    const i = rows.findIndex((r) => r.key === k);
    const old = i >= 0 ? rows[i] : undefined;
    const row = { ...body, key: k, core: old?.core ?? false };
    if (kind !== 'apps' && row.audience == null) row.audience = old?.audience ?? [];
    if (i >= 0) rows[i] = row;
    else rows.push(row);
    console.log(`mock: wrote ${one} ${k}${row.audience ? ` visible to [${row.audience}]` : ''}`);
    return json(res, 200, row), true;
  }
  return false;
}

// What GET /api/portal/addons answers: component state is null when a
// workload is not deployed.
const component = (name, workload, role, summary) => {
  const live = instances.find((i) => i.name === workload);
  return {
    name, workload, role, summary,
    phase: live ? live.phase : null,
    ready: live ? live.readyReplicas : null,
    desired: live ? live.desiredReplicas : null,
    restarts: live ? live.restarts : null,
    reason: live ? live.reason : null,
  };
};
const setup = {
  path: '/api/setup',
  sections: [
    { key: 'sources', title: 'sources', description: 'where items come from', required: true, target: '#/sources', ord: 10 },
    { key: 'workers', title: 'workers', description: 'what processes the queue', required: true, target: '#/workers', ord: 20 },
    { key: 'policy', title: 'policy', required: false, target: '#/settings', ord: 30 },
  ],
};
// What example adds to the apps, as an install's check and its answer list it
// (19.C2): a group in search and a page, the page for the admins only, were
// approved when it was installed;
// the manifest it serves now adds a section on a title's page, which a
// refresh leaves waiting for approval and a confirmed install approves.
const exampleAdds = (approve) => [
  { key: 'find', slot: 'search.group', where: 'a group in search', title: 'not in the library',
    handed: ['the words people type in search', 'who the person is'], role: 'user', waits: false },
  { key: 'like', slot: 'title.section', where: "a section on a title's page", title: 'like this, not in the library',
    handed: ['the title a person has open', 'who the person is'], role: 'user', waits: !approve },
  { key: 'discover', slot: 'page', where: 'a page', title: 'discover', handed: ['who the person is'], role: 'admin', waits: false },
  { key: 'title', slot: 'detail', where: 'a page for one thing', title: '', handed: ['who the person is'], role: 'user', waits: false },
];
const exampleManifestSha256 = '5'.repeat(64);
// What example adds to the apps as settings, addons lists it, each with its
// switch (19.C3): the section on a title's page waits for approval, and the
// page for the admins is switched off. A switch and an approval change it;
// with the cookie mock-contributions=changed, an approval is refused as one
// of a list whose addon was refreshed since.
const exampleContributions = exampleAdds(false).map((c) => ({ ...c, addon: 'example', on: c.key !== 'discover', waitingSha256: '6'.repeat(64) }));
const contributionsMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-contributions=([a-z]*)/)?.[1] ?? '';
const addons = [
  {
    key: 'example', title: 'Example', proxyUrl: 'http://example', version: '2.0.0',
    installedAt: '2026-09-10T08:00:00Z', refreshedAt: '2026-09-12T08:00:00Z', tiles: 3, slots: 1,
    components: [
      component('example', 'example', 'primary', 'serves the manifest and the console'),
      component('worker', 'example-worker', 'required', 'processes the queue'),
      component('sync', 'example-sync', 'optional', 'mirrors items elsewhere'),
    ],
    setup,
    refreshAvailable: true,
    contributions: exampleContributions,
    manifestSha256: exampleManifestSha256,
  },
  // Installed before the addons table existed: no manifest, one implicit
  // primary whose workload is not running here.
  {
    key: 'legacy', title: 'legacy', proxyUrl: 'http://legacy', version: '',
    installedAt: '2026-08-01T08:00:00Z', refreshedAt: '2026-08-01T08:00:00Z', tiles: 1, slots: 0,
    components: [component('legacy', 'legacy', 'primary', '')],
    setup: null,
    refreshAvailable: false,
    contributions: [],
  },
];

// The addon's own answer at its setup path. Summaries are plain text — one
// carries markup on purpose, to show it is rendered as text.
const setupStatus = {
  state: 'needs-setup',
  sections: [
    { key: 'sources', state: 'ready', summary: '2 sources enabled' },
    { key: 'workers', state: 'needs-setup', summary: 'no worker is configured <b>yet</b>' },
    { key: 'policy', state: 'ready', summary: 'defaults' },
  ],
};

const json = (res, status, body) => {
  res.writeHead(status, { 'Content-Type': 'application/json' });
  res.end(JSON.stringify(body));
};

const text = (res, status, body) => {
  res.writeHead(status, { 'Content-Type': 'text/plain' });
  res.end(body);
};

const readBody = (req) =>
  new Promise((resolve) => {
    let b = '';
    req.on('data', (c) => (b += c));
    req.on('end', () => {
      try {
        resolve(b ? JSON.parse(b) : {});
      } catch {
        resolve(null);
      }
    });
  });

// ─── chart addons ────────────────────────────────────────────────────────────
//
// An in-memory ZaentrumAddon per addon, and a stand-in operator: it plans a
// changed generation after PLAN_MS, brings an installed addon's workloads up
// one by one, and the addon counts as registered REGISTER_MS after it is ready.
// Any chart reference works; the plan is generated from the chart's name. A
// reference containing "privileged" plans with a violation, so the refusal
// renders. The harness page's ?charts=off makes this an older portal-api (no
// /addon-charts), ?charts=nocrd a cluster without the resource type.
const PLAN_MS = 1200;
const WORKLOAD_MS = 1500;
const REGISTER_MS = 1000;

const valuesSchema = JSON.stringify({
  $schema: 'http://json-schema.org/draft-07/schema#',
  type: 'object',
  required: ['config'],
  properties: {
    replicas: { type: 'integer', title: 'worker replicas', default: 1, minimum: 1, description: 'how many workers process the queue' },
    logLevel: { type: 'string', title: 'log level', enum: ['info', 'debug', 'warn'], default: 'info' },
    metrics: {
      type: 'object',
      title: 'metrics',
      properties: { enabled: { type: 'boolean', title: 'expose metrics', default: false } },
    },
    config: {
      type: 'object',
      title: 'configuration',
      required: ['password', 'key'],
      properties: {
        password: { type: 'string', writeOnly: true, title: 'database password' },
        key: { type: 'string', writeOnly: true, title: 'encryption key', 'x-zaentrum-generate': 'random-base64-32' },
        url: { type: 'string', title: 'public url', description: 'where the console is reached, if not through the portal' },
      },
    },
    tolerations: { type: 'array', title: 'tolerations', description: 'scheduling tolerations for every workload' },
  },
});

// defaultName mirrors the server: the last path segment, without tag,
// version or archive extension.
const defaultName = (ref) => {
  const path = ref.replace(/^[a-z]+:\/\//i, '').replace(/[?#].*$/, '');
  const last = path.slice(path.lastIndexOf('/') + 1).replace(/[:@].*$/, '').replace(/(\.tar\.gz|\.tgz)$/i, '');
  return last.replace(/-v?[0-9]+\.[0-9]+\.[0-9]+([-+][0-9A-Za-z.+-]*)?$/, '').toLowerCase();
};
const archiveVersion = (ref) => (ref.match(/-v?([0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]*)\.(tgz|tar\.gz)$/i) ?? [])[1] ?? '';
const shownVersion = (chart) => chart.version || archiveVersion(chart.ref) || '0.0.0';

// normaliseChart: what POST and PATCH accept, as the server does.
const normaliseChart = (ref, version, digest) => {
  ref = (ref ?? '').trim();
  version = (version ?? '').trim();
  if (!ref) return { error: 'chart is required: an oci:// reference or an https:// link to a chart archive' };
  if (/^oci:\/\//i.test(ref)) {
    const m = ref.match(/^(oci:\/\/.+\/[^/:@]+)(?::([^/@]+))?$/i);
    if (!m) return { error: `chart "${ref}": an oci:// reference is a registry and a repository` };
    if (m[2] && version && m[2] !== version) return { error: `version "${version}" does not match the tag "${m[2]}" in the chart reference` };
    version = version || m[2] || '';
    if (!version) return { error: 'version is required for an oci:// chart' };
    return { chart: { ref: m[1].replace(/^oci/i, 'oci'), version, ...(digest ? { digest } : {}) } };
  }
  if (/^https:\/\//i.test(ref)) return { chart: { ref, ...(digest ? { digest } : {}) } };
  return { error: 'chart must be an oci:// reference or an https:// link to a chart archive' };
};

const chartAddons = new Map();

const planFor = (a) => {
  const version = shownVersion(a.chart);
  const title = a.name.charAt(0).toUpperCase() + a.name.slice(1);
  const img = (w, v) => `ghcr.io/example/${w}:${v}`;
  const plan = {
    chart: {
      name: a.name, version, appVersion: '2.0.0', description: 'an addon made of a console and a worker',
      digest: a.chart.digest ?? '',
      annotations: { 'zaentrum.io/addon': 'true', 'zaentrum.io/primary': a.name, 'zaentrum.io/title': title },
    },
    valuesSchema,
    valuesErrors: a.inputs.has('config.password') ? [] : ['config.password: required — the database password is not set'],
    violations: a.chart.ref.includes('privileged') ? [`Deployment/${a.name}-worker: privileged containers are not allowed`] : [],
    objects: [
      { kind: 'ServiceAccount', name: a.name },
      { kind: 'ConfigMap', name: `${a.name}-config` },
      { kind: 'PersistentVolumeClaim', name: `${a.name}-data` },
      { kind: 'Service', name: a.name },
      { kind: 'Deployment', name: a.name },
      { kind: 'Deployment', name: `${a.name}-worker` },
    ],
    workloads: [
      { kind: 'Deployment', name: a.name, images: [img(a.name, version)], ports: [{ name: 'http', containerPort: 8080, protocol: 'TCP' }] },
      { kind: 'Deployment', name: `${a.name}-worker`, images: [img(`${a.name}-worker`, version)], ports: [] },
    ],
    changes: null,
  };
  const old = a.lastAppliedChart && shownVersion(a.lastAppliedChart);
  if (old && old !== version) {
    plan.changes = {
      added: [],
      removed: [],
      images: [`Deployment/${a.name}: ${img(a.name, old)} → ${img(a.name, version)}`, `Deployment/${a.name}-worker: ${img(`${a.name}-worker`, old)} → ${img(`${a.name}-worker`, version)}`],
    };
  }
  return plan;
};

// tick is the operator, evaluated whenever the addon is read.
const tick = (a) => {
  const now = Date.now();
  if (a.observedGeneration !== a.generation && now - a.changedAt >= PLAN_MS) {
    a.observedGeneration = a.generation;
    a.plan = planFor(a);
    const refused = a.plan.violations.length + a.plan.valuesErrors.length > 0;
    if (a.suspend) {
      // An applied addon keeps reporting its running workloads while a new
      // plan waits; one never applied is planned, or failed to plan.
      if (!a.lastAppliedChart || refused) a.phase = refused ? 'PlanFailed' : 'Planned';
      else if (a.phase === 'PlanFailed' || a.phase === 'Failed') a.phase = 'Ready';
      a.message = refused ? 'the plan has problems; nothing is applied' : 'planned; nothing is applied while suspended';
    } else if (refused) {
      a.phase = 'Failed';
      a.message = 'the plan has problems; the running release is left as it is';
    } else {
      const sameChart = a.lastAppliedChart && shownVersion(a.lastAppliedChart) === shownVersion(a.chart) && a.lastAppliedChart.ref === a.chart.ref;
      a.lastAppliedChart = { ...a.chart };
      if (!sameChart || !a.installStartedAt) {
        a.installStartedAt = now;
        a.readyAt = 0;
      }
      a.phase = 'Installing'; // settles to Ready below once the workloads are
      a.message = '';
    }
  }
  if (!a.suspend && a.installStartedAt && a.phase !== 'Failed') {
    const elapsed = now - a.installStartedAt;
    a.components = [
      { name: a.name, kind: 'Deployment', ready: elapsed >= WORKLOAD_MS ? 1 : 0, desired: 1, reason: '' },
      { name: `${a.name}-worker`, kind: 'Deployment', ready: elapsed >= 2 * WORKLOAD_MS ? 1 : 0, desired: 1, reason: '' },
    ];
    const ready = a.components.every((c) => c.ready >= c.desired);
    if (ready && !a.readyAt) a.readyAt = now;
    if (a.observedGeneration === a.generation) a.phase = ready ? 'Ready' : 'Installing';
    if (ready && now - a.readyAt >= REGISTER_MS) a.registered = true;
  }
};

const chartView = (a) => {
  tick(a);
  return {
    name: a.name, chart: a.chart, suspended: a.suspend, phase: a.phase, message: a.message,
    generation: a.generation, observedGeneration: a.observedGeneration, plan: a.plan,
    components: a.components, lastAppliedChart: a.lastAppliedChart, values: a.values,
    secretKeys: [...a.inputs.keys()].sort(), secretRefs: Object.fromEntries(a.inputs), registered: a.registered,
  };
};

// The addons list row of a chart addon, as GET /addons merges it.
const chartRow = (a) => {
  tick(a);
  const primary = a.plan?.chart.annotations['zaentrum.io/primary'];
  return {
    key: a.name,
    title: a.plan?.chart.annotations['zaentrum.io/title'] || a.name,
    proxyUrl: a.registered ? `http://${a.name}` : '',
    version: a.registered ? '2.0.0' : '',
    installedAt: '2026-09-15T08:00:00Z', refreshedAt: '2026-09-15T08:00:00Z',
    tiles: a.registered ? 1 : 0, slots: 0,
    components: a.components.map((c) => ({
      name: c.name, workload: c.name, role: c.name === primary ? 'primary' : 'required', summary: '',
      phase: c.desired === 0 ? 'stopped' : c.ready >= c.desired ? 'ready' : c.ready === 0 ? 'degraded' : 'progressing',
      ready: c.ready, desired: c.desired, restarts: 0, reason: c.reason,
    })),
    setup: null,
    refreshAvailable: false,
    chart: { ...a.chart, lastApplied: a.lastAppliedChart },
    phase: a.phase, suspended: a.suspend, registered: a.registered,
  };
};

// writeInputs is what portal-api does with secret inputs: the values of one
// write go to a new Secret, references point at Secrets that exist.
const writeInputs = (a, body) => {
  const set = Object.keys(body.secretValues ?? {});
  const secret = `zaentrum-addon-${a.name}-values-${Math.random().toString(36).slice(2, 7)}`;
  set.forEach((path) => a.inputs.set(path, { name: secret, key: path }));
  Object.entries(body.secretRefs ?? {}).forEach(([path, ref]) => a.inputs.set(path, { name: ref.name, key: ref.key || path }));
  (body.clearSecrets ?? []).forEach((path) => a.inputs.delete(path));
  return set.length > 0 || Object.keys(body.secretRefs ?? {}).length > 0 || (body.clearSecrets ?? []).length > 0;
};

const newChartAddon = (name, chart, values) => ({
  name, chart, values, inputs: new Map(), suspend: true,
  generation: 1, observedGeneration: 0, changedAt: Date.now(), phase: 'Pending', message: '',
  plan: null, components: [], lastAppliedChart: null, registered: false, installStartedAt: 0, readyAt: 0,
});

// Seeded: "sample", installed from its chart and registered, one version behind.
{
  const sample = newChartAddon('sample', { ref: 'oci://registry.example.org/charts/sample', version: '1.0.0' }, { replicas: 2 });
  sample.inputs.set('config.password', { name: 'zaentrum-addon-sample-values-7kq2x', key: 'config.password' });
  sample.suspend = false;
  sample.observedGeneration = 1;
  sample.plan = planFor(sample);
  sample.phase = 'Ready';
  sample.lastAppliedChart = { ...sample.chart };
  sample.installStartedAt = Date.now() - 60_000;
  sample.readyAt = Date.now() - 50_000;
  sample.registered = true;
  chartAddons.set('sample', sample);
}

// accepted is how portal-api answers a write: the generation it made, the one
// planned so far, and the chart the addon names.
const accepted = (a) => ({ name: a.name, generation: a.generation, observedGeneration: a.observedGeneration, chart: a.chart });

const chartsMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-charts=([a-z]*)/)?.[1] ?? '';

// serveCharts answers /api/portal/addon-charts…; false when the request is not one.
async function serveCharts(req, res, pathname, query) {
  if (!pathname.startsWith('/api/portal/addon-charts')) return false;
  const mode = chartsMode(req);
  if (mode === 'off') return text(res, 404, '404 page not found'), true;
  const rest = pathname.slice('/api/portal/addon-charts'.length).split('/').filter(Boolean);
  if (rest.length === 0 && req.method === 'GET') {
    return json(res, 200, mode === 'nocrd'
      ? { available: false, note: 'this cluster serves no ZaentrumAddon resource — update the zaentrum-operator to install addons from charts' }
      : { available: true, note: '' }), true;
  }
  if (mode === 'nocrd') return text(res, 503, 'this cluster serves no ZaentrumAddon resource — update the zaentrum-operator to install addons from charts'), true;

  if (rest.length === 0 && req.method === 'POST') {
    const body = await readBody(req);
    if (!body) return text(res, 400, 'invalid json'), true;
    const { chart, error } = normaliseChart(body.chart, body.version, body.digest);
    if (error) return text(res, 400, error), true;
    const name = (body.name ?? '').trim() || defaultName(chart.ref);
    if (!/^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/.test(name) || name.length > 40) {
      return text(res, 400, `name "${name}" must be a DNS-1123 label of at most 40 characters: lower-case letters, digits and '-'`), true;
    }
    if (body.values && (typeof body.values !== 'object' || Array.isArray(body.values))) return text(res, 400, 'values must be a JSON object'), true;
    const taken = addons.find((a) => a.key === name);
    if (taken && !chartAddons.has(name)) {
      return text(res, 409, `an addon "${name}" is already installed from ${taken.proxyUrl} — remove it first, or choose another name`), true;
    }
    const existing = chartAddons.get(name);
    if (existing) {
      Object.assign(existing, { chart, values: body.values ?? null, suspend: true, changedAt: Date.now() });
      writeInputs(existing, body);
      existing.generation++;
    } else {
      const a = newChartAddon(name, chart, body.values ?? null);
      writeInputs(a, body);
      chartAddons.set(name, a);
    }
    return json(res, 202, accepted(chartAddons.get(name))), true;
  }

  const a = chartAddons.get(rest[0]);
  if (!a) return text(res, 404, `no addon "${rest[0]}" is installed from a chart`), true;

  if (rest.length === 1 && req.method === 'GET') return json(res, 200, chartView(a)), true;

  if (rest.length === 2 && rest[1] === 'install' && req.method === 'POST') {
    tick(a);
    const current = a.plan && a.observedGeneration === a.generation;
    if (!current) return text(res, 409, 'the addon has no plan for its current configuration yet — wait for the operator to plan it'), true;
    const blockers = [...a.plan.violations, ...a.plan.valuesErrors];
    if (blockers.length) return text(res, 409, `the plan refuses the chart: ${blockers.join('; ')}`), true;
    if (a.suspend) {
      a.suspend = false;
      a.generation++;
      a.changedAt = Date.now();
      a.phase = 'Installing';
      a.message = '';
    }
    return json(res, 202, accepted(a)), true;
  }

  if (rest.length === 1 && req.method === 'PATCH') {
    const body = await readBody(req);
    if (!body) return text(res, 400, 'invalid json'), true;
    const clear = body.clearSecrets ?? [];
    if (clear.some((k) => k in (body.secretValues ?? {}))) return text(res, 400, 'a secret input is both set and cleared'), true;
    let changed = false;
    if (body.chart !== undefined || body.version !== undefined || body.digest !== undefined) {
      const ref = body.chart ?? a.chart.ref;
      const version = body.version !== undefined ? body.version : body.chart !== undefined && /:[^/]+$/.test(body.chart.replace(/^oci:\/\//, '')) ? '' : a.chart.version;
      const { chart, error } = normaliseChart(ref, version, body.digest !== undefined ? body.digest : undefined);
      if (error) return text(res, 400, error), true;
      const applied = a.lastAppliedChart;
      const runs = applied && applied.ref === chart.ref && (applied.version ?? '') === (chart.version ?? '') && (!chart.digest || chart.digest === applied.digest);
      changed = !runs || chart.ref !== a.chart.ref || (chart.version ?? '') !== (a.chart.version ?? '') || (chart.digest ?? '') !== (a.chart.digest ?? '');
      a.chart = chart;
    }
    // Whatever the request changes is planned first, as the server does:
    // values, secret inputs, a chart. A request that sends suspend wins.
    if ('values' in body) {
      if (JSON.stringify(body.values ?? {}) !== JSON.stringify(a.values ?? {})) changed = true;
      a.values = body.values;
    }
    if (writeInputs(a, body)) changed = true;
    if (body.suspend !== undefined) a.suspend = body.suspend;
    else if (changed) a.suspend = true;
    a.generation++;
    a.changedAt = Date.now();
    return json(res, 202, accepted(a)), true;
  }

  if (rest.length === 1 && req.method === 'DELETE') {
    const keep = query.get('keepValues');
    if (keep && keep !== 'true' && keep !== 'false') return text(res, 400, 'keepValues must be true or false'), true;
    chartAddons.delete(a.name);
    console.log(`mock: removed chart addon ${a.name}${keep === 'true' ? ' (values Secrets kept)' : ''}`);
    return json(res, 200, { name: a.name, resource: true, keptValues: keep === 'true', warnings: [] }), true;
  }
  return text(res, 405, 'method not allowed'), true;
}

// ─── first-run setup ─────────────────────────────────────────────────────────
//
// A stand-in for portal-api's setup checklist and the backends it reads: the
// catalog manager (the TMDB key, the titles, the scans) and the operator (the
// media pipeline, its workers). ?setup= picks where the instance starts —
// fresh by default, the appliance as it boots — and every action plays out:
// a key saved is set, a scan runs SCAN_MS and finds files, the pipeline
// switched on brings its workers up within PIPELINE_MS — the transcoder stays
// Unschedulable, as on a box with no GPU node, unless ?gpu=1.
const SCAN_MS = 4000;
const PIPELINE_MS = 3000;
const setupMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-setup=([a-z]*)/)?.[1] ?? '';
const gpuMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-gpu=([0-9]*)/)?.[1] === '1';

let setupState = null;
// Modes: '' a fresh appliance; filled a key and a library; scanning a scan
// under way; https a public host served over https; ready all of it, the
// pipeline on (done with ?gpu=1); done setup marked done; unknown a catalog
// manager that does not answer; old a portal-api without setup.
const seedSetup = (mode) => {
  const filled = ['filled', 'done', 'ready'].includes(mode);
  return {
    mode,
    completed: mode === 'done' ? { at: minutesAgo(90), by: 'admin' } : null,
    key: filled ? 'setting' : 'none',
    keyAt: minutesAgo(40),
    titles: filled ? 214 : 0,
    scan: mode === 'scanning'
      ? { id: 'scan-1', status: 'running', startedAt: new Date().toISOString(), finishedAt: null, filesSeen: 0, itemsInserted: 0, itemsUpdated: 0 }
      : filled
        ? { id: 'scan-1', status: 'done', startedAt: minutesAgo(31), finishedAt: minutesAgo(30), filesSeen: 230, itemsInserted: 214, itemsUpdated: 0 }
        : null,
    pipeline: mode === 'ready',
    pipelineAt: mode === 'ready' ? Date.now() - 10 * PIPELINE_MS : 0,
    https: mode === 'https' || mode === 'ready',
    unreachable: mode === 'unknown',
  };
};
const setupFor = (req) => {
  const mode = setupMode(req);
  if (!setupState || setupState.mode !== mode) setupState = seedSetup(mode);
  return setupState;
};

// setupDoc is GET /api/portal/setup as portal-api reads it — the same rules.
const setupDoc = (req) => {
  const s = setupFor(req);
  const now = Date.now();
  if (s.scan?.status === 'running' && now - Date.parse(s.scan.startedAt) >= SCAN_MS) {
    s.scan = { ...s.scan, status: 'done', finishedAt: new Date().toISOString(), filesSeen: 14, itemsInserted: 12, itemsUpdated: 0 };
    s.titles += 12;
  }
  const unknown = { state: 'unknown', note: 'the catalog manager did not answer: dial tcp: lookup katalog-manager-api: no such host' };
  const metadata = s.unreachable ? { ...unknown, key: 'none' }
    : s.key === 'none' ? { state: 'todo', key: 'none' }
      : { state: 'done', key: s.key, updatedAt: s.keyAt };
  const place = { path: '/var/lib/katalog/media', volume: 'media', folder: 'media', appliance: !s.https };
  const library = s.unreachable
    ? { ...unknown, titles: 0, titlesMore: false, ...place, scan: null }
    : { state: s.scan?.status === 'running' ? 'working' : s.titles > 0 ? 'done' : 'todo', titles: s.titles, titlesMore: false, ...place, scan: s.scan };
  const workers = [];
  if (s.pipeline) {
    const up = now - s.pipelineAt >= PIPELINE_MS;
    for (const name of ['analyzer', 'katalog-ingest', 'packager', 'transcoder']) {
      if (!up) workers.push({ name, phase: now - s.pipelineAt < PIPELINE_MS / 2 ? 'absent' : 'degraded', reason: '', ready: 0, desired: 1 });
      else if (name === 'transcoder' && !gpuMode(req)) workers.push({ name, phase: 'degraded', reason: 'Unschedulable', ready: 0, desired: 1 });
      else workers.push({ name, phase: 'ready', reason: '', ready: 1, desired: 1 });
    }
  }
  const processingState = !s.pipeline ? 'optional'
    : workers.some((w) => w.reason) ? 'todo'
      : workers.some((w) => w.phase !== 'ready') ? 'working' : 'done';
  const gpu = gpuMode(req);
  return {
    completed: s.completed,
    metadata,
    library,
    processing: {
      state: processingState, pipeline: s.pipeline, gpu: false,
      gpuNodes: gpu ? 1 : null,
      ...(gpu ? {} : { gpuNote: "portal-api's Role grants no reads of the cluster's nodes, so whether one offers a GPU cannot be told from here" }),
      workers, switchable: true,
    },
    devices: s.https
      ? { state: 'done', origin: 'https://media.example.com', https: true, issuer: 'https://media.example.com/auth/realms/zaentrum', issuerHttps: true, localOnly: false, source: 'operator' }
      : { state: 'todo', origin: 'http://zaentrum.localhost', https: false, issuer: 'http://zaentrum.localhost/auth/realms/zaentrum', issuerHttps: false, localOnly: true, source: 'operator' },
    people: peopleMode(req) === 'external'
      ? { state: 'info', mode: 'external', manageUrl: 'https://sso.example.org/admin/household/console/' }
      : peopleMode(req) === 'unavailable'
        ? { state: 'info', mode: 'unavailable', note: 'The People page is not set up: it needs Secret zaentrum-people (key client-secret).' }
        : { state: 'info', mode: 'bundled' },
  };
};

// serveSetup answers /api/portal/setup…; false when the request is not one.
async function serveSetup(req, res, pathname) {
  if (pathname !== '/api/portal/setup' && !pathname.startsWith('/api/portal/setup/')) return false;
  // ?setup=old: a portal-api older than setup, which serves none of it.
  if (setupMode(req) === 'old') return text(res, 404, '404 page not found'), true;
  const s = setupFor(req);
  const route = `${req.method} ${pathname}`;
  switch (route) {
    case 'GET /api/portal/setup':
      return json(res, 200, setupDoc(req)), true;
    case 'GET /api/portal/setup/complete':
      return json(res, 200, { completed: s.completed }), true;
    case 'POST /api/portal/setup/complete':
      s.completed ??= { at: new Date().toISOString(), by: 'harness' };
      console.log('mock: setup marked done');
      return json(res, 200, { completed: s.completed }), true;
    case 'DELETE /api/portal/setup/complete':
      s.completed = null;
      console.log('mock: setup reopened');
      res.writeHead(204);
      res.end();
      return true;
    case 'POST /api/portal/setup/metadata': {
      const body = await readBody(req);
      const key = typeof body?.tmdbKey === 'string' ? body.tmdbKey.trim() : '';
      if (!key) return text(res, 400, "tmdbKey is empty — paste the API read access token from your TMDB account's API settings"), true;
      if (/\s/.test(key)) return text(res, 400, 'tmdbKey holds spaces or line breaks, which no TMDB token does — paste it again'), true;
      if (s.unreachable) return text(res, 502, 'the catalog manager did not answer: dial tcp: lookup katalog-manager-api: no such host'), true;
      // Like portal-api: the key goes on, and is never logged or answered.
      s.key = 'setting';
      s.keyAt = new Date().toISOString();
      console.log('mock: TMDB key set');
      return json(res, 200, setupDoc(req)), true;
    }
    case 'POST /api/portal/setup/library/scan':
      if (s.unreachable) return text(res, 502, 'the catalog manager did not answer: dial tcp: lookup katalog-manager-api: no such host'), true;
      s.scan = { id: `scan-${Date.now()}`, status: 'running', startedAt: new Date().toISOString(), finishedAt: null, filesSeen: 0, itemsInserted: 0, itemsUpdated: 0 };
      console.log('mock: scan started');
      return json(res, 202, setupDoc(req)), true;
  }
  return text(res, 405, 'method not allowed'), true;
}

// ─── people ──────────────────────────────────────────────────────────────────
//
// The people console and the invite page, as portal-api answers them, with the
// same rules: the last enabled admin stays one, nobody changes their own role
// or switches themselves off, the first admin is Keycloak's, a limit is for a
// user, an invite works once and a new one revokes the old. ?people= picks
// the mode: '' the platform's own realm, external an identity provider,
// unavailable the people client without its secret. ?libraries= picks what the
// catalog answers: '' three libraries, one, empty (none yet), more (a fourth),
// or none (it does not say).
// ?security= picks what the security tab meets: '' answers and clearings that
// work, nolock a chino-api that does not answer about codes, stays an identity
// provider that keeps a second factor, down a person that can't be read.
// ?change=stops makes a promotion stop part way, once for each person: the role
// is granted, the limits stay. ?view=invite&token=… opens an invite: the token
// of the seeded open invite is logged at start.

const peopleMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-people=([a-z]*)/)?.[1] ?? '';
const librariesMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-libraries=([a-z]*)/)?.[1] ?? '';
const changeMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-change=([a-z]*)/)?.[1] ?? '';
const securityMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-security=([a-z]*)/)?.[1] ?? '';
const LIBRARIES = [{ id: 'movies', name: 'Movies' }, { id: 'shows', name: 'Shows' }, { id: 'kids', name: 'Kids' }];
// What the catalog names by ?libraries=: none is a catalog that does not say;
// more has a library the other modes have not, as one deleted since.
const CATALOGS = { none: null, empty: [], one: LIBRARIES.slice(0, 1), more: [...LIBRARIES, { id: 'attic', name: 'Attic' }] };
const librariesFor = (req) => {
  const mode = librariesMode(req);
  return Object.hasOwn(CATALOGS, mode) ? CATALOGS[mode] : LIBRARIES;
};
const stopped = new Set();
const DAY_MS = 24 * 60 * 60 * 1000;
const isoIn = (ms) => new Date(Date.now() + ms).toISOString();
const newToken = () => randomBytes(32).toString('base64url');
const POLICY = { minLength: 8, notUsername: true, notEmail: true, hints: ['At least 8 characters.', 'Not your username.'] };

let personSeq = 0;
const person = (over) => ({
  id: `p-${++personSeq}`, username: '', displayName: '', enabled: true, role: 'user', maxRating: null,
  libraries: null, downloads: true, maxHeight: null, maxStreams: null,
  createdAt: isoIn(-3 * DAY_MS), managed: '', ...over,
});
const people = [
  person({ id: 'user-owner', username: 'admin', displayName: 'Zaentrum Administrator', email: 'administrator@example.org', role: 'admin', createdAt: null, managed: 'keycloak' }),
  person({ id: 'user-harness', username: 'harness', displayName: 'Anna', role: 'admin' }),
  person({ username: 'lukas', displayName: 'Lukas', role: 'admin', createdAt: isoIn(-2 * DAY_MS) }),
  person({ username: 'mia', displayName: 'Mia', email: 'mia@example.org', maxRating: 12, libraries: ['kids', 'shows'],
    downloads: false, maxHeight: 1080, maxStreams: 2, createdAt: isoIn(-1 * DAY_MS) }),
  person({ username: 'leo', displayName: 'Leo', maxRating: 6, createdAt: isoIn(-2 * DAY_MS) }),
  person({ username: 'opa', displayName: 'Opa Hans', createdAt: isoIn(-9 * DAY_MS) }),
  person({ username: 'gast', displayName: 'Gast', enabled: false, createdAt: isoIn(-20 * DAY_MS) }),
];
// The codes chino-api keeps, since when, and the second factors of the identity
// provider's, by the person's id. Neither is ever the code or a secret.
const codes = new Map([['user-owner', '2026-10-12T09:00:00Z'], [people[3].id, '2026-11-03T18:42:00Z']]);
const factors = new Map([['user-owner', ['otp']], ['user-harness', ['otp']], [people[3].id, ['otp']], [people[4].id, ['webauthn', 'webauthn-passwordless']]]);
// Everyone here has a password but Opa Hans, whose invite ran out unused.
const passwords = new Set(people.filter((p) => p.username !== 'opa').map((p) => p.id));
const securityOf = (req, p) => ({
  lock: securityMode(req) === 'nolock' ? null : codes.has(p.id) ? { set: true, setAt: codes.get(p.id) } : { set: false },
  secondFactor: { set: factors.has(p.id), kinds: factors.get(p.id) ?? [] },
  password: { set: passwords.has(p.id) || [...invites.values()].some((i) => i.personId === p.id && !!i.usedAt) },
});
// invites: token -> {personId, createdAt, expiresAt, usedAt, revokedAt}
const invites = new Map();
const invite = (personId, created, expires, extra = {}) => {
  const token = newToken();
  invites.set(token, { personId, createdAt: isoIn(created), expiresAt: isoIn(expires), usedAt: null, revokedAt: null, ...extra });
  return token;
};
const miaToken = invite(people[3].id, -1 * DAY_MS, 6 * DAY_MS);
invite(people[4].id, -2 * DAY_MS, 5 * DAY_MS, { usedAt: isoIn(-1 * DAY_MS) });
invite(people[5].id, -9 * DAY_MS, -2 * DAY_MS);
invite(people[6].id, -20 * DAY_MS, -13 * DAY_MS, { revokedAt: isoIn(-15 * DAY_MS) });
console.log(`mock: an open invite — /?view=invite&token=${miaToken}`);

const inviteStatus = (i) => (i.usedAt ? 'used' : i.revokedAt ? 'revoked' : Date.parse(i.expiresAt) <= Date.now() ? 'expired' : 'pending');
const latestInvite = (id) => {
  let latest = null;
  for (const i of invites.values()) if (i.personId === id && (!latest || i.createdAt > latest.createdAt)) latest = i;
  return latest && { status: inviteStatus(latest), createdAt: latest.createdAt, expiresAt: latest.expiresAt, ...(latest.usedAt ? { usedAt: latest.usedAt } : {}) };
};
const view = (p) => ({ ...p, invite: latestInvite(p.id), self: p.id === 'user-harness' });
// An address is one account's (the page itself refuses one that is none).
const takenAddress = (email, except) => !!email && people.some((p) => p.id !== except && p.email?.toLowerCase() === email.toLowerCase());
const ADDRESS_TAKEN = { error: 'address_taken', message: 'Another account already has this address.' };
// What became of an invite's mail, as ?mail= has mail: not set up by default
// and with external-off, refused by the server with sendfail, sent else.
const mailed = (req, p) => {
  const mode = mailMode(req);
  if (mode === '' || mode === 'external-off') return { mail: 'not-set-up' };
  if (!p.email) return { mail: 'no-address' };
  if (mode === 'sendfail') {
    return { mail: 'failed', mailError: { error: 'mail_server_unreachable', message: "Can't reach the mail server. Check its name and its port." } };
  }
  return { mail: 'sent' };
};
const enabledAdmins = (except) => people.filter((p) => p.id !== except && p.role === 'admin' && p.enabled).length;
const issue = (p) => {
  for (const i of invites.values()) if (i.personId === p.id && !i.usedAt && !i.revokedAt) i.revokedAt = new Date().toISOString();
  const token = invite(p.id, 0, 7 * DAY_MS);
  return { url: `https://media.example.org/portal/invite/${token}`, path: `/portal/invite/${token}`, token, expiresAt: invites.get(token).expiresAt };
};
const CLOSED_INVITE = { valid: false, message: 'This invite link does not work: it was used, it expired, or a newer one replaced it. Ask whoever invited you for a new link.' };

async function servePeople(req, res, pathname) {
  const inv = pathname.match(/^\/api\/portal\/invites\/([^/]+)$/);
  if (inv) {
    const i = invites.get(inv[1]);
    const p = i && people.find((x) => x.id === i.personId);
    if (!i || !p || !p.enabled || inviteStatus(i) !== 'pending') return json(res, 404, CLOSED_INVITE), true;
    if (req.method === 'GET') {
      return json(res, 200, { valid: true, username: p.username, displayName: p.displayName, expiresAt: i.expiresAt, passwordPolicy: POLICY }), true;
    }
    const body = await readBody(req);
    const pw = typeof body?.password === 'string' ? body.password : '';
    if ([...pw].length < 8) return json(res, 400, { error: 'password', message: 'The password needs at least 8 characters.' }), true;
    if (pw.toLowerCase() === p.username) return json(res, 400, { error: 'password', message: 'The password may not be your username.' }), true;
    i.usedAt = new Date().toISOString();
    console.log(`mock: ${p.username} chose a password with their invite`);
    return json(res, 200, { username: p.username, signIn: '/portal/' }), true;
  }
  if (pathname !== '/api/portal/people' && !pathname.startsWith('/api/portal/people/')) return false;
  const mode = peopleMode(req);
  if (mode === 'external') {
    if (req.method !== 'GET') return text(res, 409, 'People live in your identity provider: add and change them there.'), true;
    return json(res, 200, { mode: 'external', manageUrl: 'https://sso.example.org/admin/household/console/', people: [], libraries: null, deletesData: false, inviteDays: 7 }), true;
  }
  if (mode === 'unavailable') {
    const note = 'The People page is not set up: it needs Secret zaentrum-people (key client-secret). The operator makes it; where Secrets are made by hand, make it with a random value, and the realm Job sets it in the realm.';
    if (req.method !== 'GET') return text(res, 503, note), true;
    return json(res, 200, { mode: 'unavailable', note, people: [], libraries: null, deletesData: false, inviteDays: 7 }), true;
  }
  const m = pathname.match(/^\/api\/portal\/people(?:\/([^/]+))?(?:\/(invite|lock|second-factor))?$/);
  if (!m) return text(res, 404, '404 page not found'), true;
  const [, id, part] = m;
  const inviting = part === 'invite';
  if (!id && req.method === 'GET') {
    const list = [...people].sort((a, b) => a.displayName.localeCompare(b.displayName)).map(view);
    return json(res, 200, { mode: 'bundled', people: list, libraries: librariesFor(req), deletesData: true, inviteDays: 7 }), true;
  }
  if (!id && req.method === 'POST') {
    const b = (await readBody(req)) ?? {};
    const username = String(b.username ?? '').trim().toLowerCase();
    if (!/^[a-z0-9]([a-z0-9._-]{1,62})[a-z0-9]$/.test(username)) return text(res, 400, 'A username has letters a to z, digits, and . _ - between them.'), true;
    if (people.some((p) => p.username === username)) return text(res, 409, 'That username is taken: choose another.'), true;
    if (b.role === 'admin' && b.maxRating != null) return text(res, 400, 'An admin has no limits: a limit is for a user.'), true;
    const email = String(b.email ?? '').trim();
    if (takenAddress(email)) return json(res, 409, ADDRESS_TAKEN), true;
    const p = person({ username, displayName: String(b.displayName ?? '').trim(), role: b.role === 'admin' ? 'admin' : 'user',
      ...(email ? { email } : {}), maxRating: b.maxRating ?? null, createdAt: new Date().toISOString() });
    people.push(p);
    const link = issue(p);
    console.log(`mock: added ${username}`);
    return json(res, 201, { person: view(p), invite: link, ...(b.sendInvite ? mailed(req, p) : {}) }), true;
  }
  const p = people.find((x) => x.id === id);
  if (!p) return text(res, 404, 'No such person.'), true;
  const self = p.id === 'user-harness';
  if (!part && req.method === 'GET') {
    if (securityMode(req) === 'down') return text(res, 502, 'Keycloak did not answer. Try again in a moment.'), true;
    return json(res, 200, { ...view(p), security: securityOf(req, p) }), true;
  }
  // A code may be cleared of any account, the admin's own and the first admin's
  // too.
  if (part === 'lock' && req.method === 'DELETE') {
    if (securityMode(req) === 'nolock') return text(res, 502, `chino-api did not clear ${p.displayName}'s code. Try again.`), true;
    return json(res, 200, { id: p.id, cleared: codes.delete(p.id) }), true;
  }
  if (p.managed === 'keycloak') return text(res, 409, `${p.displayName} administers Keycloak itself: change this account in Keycloak's admin console.`), true;
  if (part === 'second-factor' && req.method === 'DELETE') {
    if (self) return text(res, 409, 'Your own second factor is changed under sign-in and security, not here.'), true;
    if (securityMode(req) === 'stays') return text(res, 502, `The identity provider did not remove ${p.displayName}'s second factor. Try again.`), true;
    const kinds = factors.get(p.id) ?? [];
    return json(res, 200, { id: p.id, removed: factors.delete(p.id), kinds }), true;
  }
  if (inviting && req.method === 'POST') {
    if (self) return text(res, 409, 'You are signed in already: change your own password in your account settings.'), true;
    if (!p.enabled) return text(res, 409, `${p.displayName} is switched off: switch them on first, or the invite leads nowhere.`), true;
    console.log(`mock: invited ${p.username} again`);
    const { send } = (await readBody(req)) ?? {};
    return json(res, 201, { ...issue(p), ...(send ? { ...mailed(req, p), email: p.email } : {}) }), true;
  }
  if (req.method === 'PATCH') {
    const b = (await readBody(req)) ?? {};
    // As portal-api, in its order: the catalog is asked about a list first,
    // then the two conditions are judged on the account as it stands.
    const known = librariesFor(req);
    const named = Array.isArray(b.libraries) && b.libraries.length > 0;
    if (named && known === null) return text(res, 502, 'The catalog did not say which libraries it has, so nothing was changed. Try again in a moment.'), true;
    if (b.ifRole && b.ifRole !== p.role) {
      return json(res, 409, { error: 'role_changed', values: { name: p.displayName }, message: `The role of ${p.displayName} has changed. Nothing was saved.` }), true;
    }
    const sorted = (ids) => JSON.stringify([...new Set(ids ?? [])].sort());
    if ('ifLibraries' in b && sorted(b.ifLibraries) !== sorted(p.libraries)) {
      return json(res, 409, { error: 'libraries_changed', values: { name: p.displayName }, message: `The libraries of ${p.displayName} have changed. Nothing was saved.` }), true;
    }
    const role = b.role ?? p.role;
    const enabled = b.enabled ?? p.enabled;
    const next = {};
    for (const right of ['maxRating', 'libraries', 'downloads', 'maxHeight', 'maxStreams']) next[right] = right in b ? b[right] : p[right];
    const limited = (l) => l.maxRating != null || l.libraries != null || l.downloads === false || l.maxHeight != null || l.maxStreams != null;
    const sets = limited({ maxRating: null, libraries: null, downloads: true, maxHeight: null, maxStreams: null, ...b });
    if (role === 'admin' && (sets || (p.role !== 'admin' && limited(next)))) return text(res, 400, 'An admin has no limits: a limit is for a user.'), true;
    // As portal-api: ids are held to what the catalog names; one the account
    // holds already stays.
    if (named && b.libraries.some((l) => !known.some((k) => k.id === l) && !p.libraries?.includes(l))) {
      return text(res, 400, 'The catalog has no library with that id.'), true;
    }
    const onlyAdmin = p.role === 'admin' && p.enabled && enabledAdmins(p.id) === 0;
    const youAreLast = 'You are the last admin: make someone else an admin first.';
    if (self && (role !== p.role || enabled !== p.enabled)) return text(res, 409, onlyAdmin ? youAreLast : 'You cannot change your own role or switch yourself off: another admin can.'), true;
    if (p.role === 'admin' && p.enabled && (role !== 'admin' || !enabled) && enabledAdmins(p.id) === 0) {
      return text(res, 409, `${p.displayName} is the last admin: make someone else an admin first.`), true;
    }
    if (changeMode(req) === 'stops' && role === 'admin' && p.role !== 'admin' && limited(p) && !stopped.has(p.id)) {
      stopped.add(p.id);
      p.role = 'admin';
      return text(res, 502, `The change did not finish: ${p.displayName} is an admin with limits now. Send the change again.`), true;
    }
    const email = typeof b.email === 'string' ? b.email.trim() : null;
    if (takenAddress(email, p.id)) return json(res, 409, ADDRESS_TAKEN), true;
    // An empty one removes it.
    if (email !== null) p.email = email || undefined;
    Object.assign(p, { role, enabled, ...next, ...(b.displayName ? { displayName: b.displayName } : {}) });
    if (!enabled) for (const i of invites.values()) if (i.personId === p.id && !i.usedAt && !i.revokedAt) i.revokedAt = new Date().toISOString();
    console.log(`mock: changed ${p.username}`);
    return json(res, 200, view(p)), true;
  }
  if (!part && req.method === 'DELETE') {
    if (self) return text(res, 409, p.role === 'admin' && p.enabled && enabledAdmins(p.id) === 0 ? 'You are the last admin: make someone else an admin first.' : 'You cannot delete your own account here: another admin can, or you delete it from the apps.'), true;
    if (p.role === 'admin' && p.enabled && enabledAdmins(p.id) === 0) return text(res, 409, `${p.displayName} is the last admin: make someone else an admin first.`), true;
    people.splice(people.indexOf(p), 1);
    for (const [t, i] of invites) if (i.personId === p.id) invites.delete(t);
    console.log(`mock: deleted ${p.username}`);
    return json(res, 200, { deleted: p.id, data: 'deleted' }), true;
  }
  return text(res, 405, 'method not allowed'), true;
}

// ─── notices ─────────────────────────────────────────────────────────────────
//
// What addons told the signed-in person, as GET /api/portal/me/notices
// answers it: newest first, the unread count, read / read-all / delete as
// portal-api does them — someone else's id is 404. One body carries markup on
// purpose (it renders as text), one is as long as a body may be, one has
// lines, one link leads off the instance (the bell does not follow it).
// ?notices=none: nothing yet; old: a portal-api without notices (404, no
// bell); down: one that does not answer.
const noticesMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-notices=([a-z]*)/)?.[1] ?? '';
const ago = (ms) => new Date(Date.now() - ms).toISOString();
const MIN_MS = 60_000;
let noticeSeq = 0;
const seedNotice = (over) => ({
  id: `0000000${++noticeSeq}-0000-4000-8000-00000000000${noticeSeq}`,
  addon: 'example', addonTitle: 'Example', addonIcon: 'puzzle', link: '', itemId: '', readAt: null, ...over,
});
const notices = [
  seedNotice({ title: 'Your title is ready', body: 'It is in your library now: open it from the Example console.',
    link: '/portal/app/example', itemId: 'item-1', createdAt: ago(4 * MIN_MS) }),
  seedNotice({ title: 'Three titles are ready', body: 'First one\nSecond one\nThird one', createdAt: ago(3 * 60 * MIN_MS) }),
  seedNotice({ addon: 'sample', addonTitle: 'Sample addon', title: 'Hello from the sample addon',
    body: 'Sent from its console. <b>This is not bold</b>: a notice is plain text.', createdAt: ago(26 * 60 * MIN_MS),
    readAt: ago(25 * 60 * MIN_MS) }),
  seedNotice({ title: 'A link off the instance', body: 'The bell does not follow it.', link: 'https://elsewhere.example/x',
    createdAt: ago(3 * DAY_MS), readAt: ago(3 * DAY_MS) }),
  seedNotice({ title: 'As long as a body may be',
    body: 'Lorem ipsum dolor sit amet, consectetur adipiscing elit, sed do eiusmod tempor incididunt ut labore et dolore magna aliqua. Ut enim ad minim veniam, quis nostrud exercitation ullamco laboris nisi ut aliquip ex ea commodo consequat. Duis aute irure dolor in reprehenderit in voluptate velit esse.',
    createdAt: ago(9 * DAY_MS), readAt: ago(8 * DAY_MS) }),
];
const unreadNotices = () => notices.filter((n) => n.readAt === null).length;
// ?notices=space adds, first, a notice whose link leads to a space at its own
// address, /portal/spaces/extra: a space the browser tests add while the
// shell is open; and one whose link leads to another page inside the shell.
// Neither is kept: reading them changes nothing.
const spaceNotices = [
  seedNotice({ title: 'A space of its own', body: 'Open the extra space.', link: '/portal/spaces/extra', createdAt: ago(MIN_MS) }),
  seedNotice({ title: 'A page inside the shell', body: 'Open another page.', link: '/portal/elsewhere', createdAt: ago(2 * MIN_MS) }),
];

// The mail page's routes (server/internal/api/mail.go), as ?mail= plays them.
// GET answers where mail stands; a write is answered and changes nothing, so
// a test that needs the state after it answers the route itself.
const mailMode = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-mail=([a-z-]*)/)?.[1] ?? '';
const MAIL_ADMINS = [
  { name: 'Anna Urban', address: 'anna.urban@example.org' },
  { name: 'Ben Weber', address: '' },
];
const mailDoc = (mode) => {
  const off = {
    host: '', port: 587, encryption: 'starttls', from: '', fromName: 'zaentrum', user: '', alertsTo: [],
    passwordSet: false, setUp: false, ready: false, secretMissing: false, runByOperator: true,
    identity: 'bundled', alertMail: true, recipients: { admins: MAIL_ADMINS, further: [] },
  };
  const external = { identity: 'external', recipients: { admins: [], further: [] } };
  if (mode === '') return off;
  if (mode === 'external-off') return { ...off, ...external };
  const ready = {
    ...off, host: 'smtp.example.org', from: 'zaentrum@example.org', user: 'zaentrum@example.org',
    alertsTo: ['ops@example.org'], passwordSet: true, setUp: true, ready: true,
    recipients: { admins: MAIL_ADMINS, further: ['ops@example.org'] },
  };
  if (mode === 'applying') return { ...ready, ready: false };
  if (mode === 'missing') return { ...ready, ready: false, secretMissing: true };
  if (mode === 'unmanaged') return { ...ready, runByOperator: false };
  if (mode === 'nobody') return { ...ready, alertsTo: [], recipients: { admins: [{ name: 'Ben Weber', address: '' }], further: [] } };
  if (mode === 'unread') return { ...ready, recipients: { admins: null, further: ['ops@example.org'] } };
  if (mode === 'external') return { ...ready, identity: 'external', recipients: { admins: [], further: ['ops@example.org'] } };
  return ready;
};
async function serveMail(req, res, pathname) {
  if (pathname !== '/api/portal/mail' && pathname !== '/api/portal/mail/test') return false;
  const mode = mailMode(req);
  if (pathname === '/api/portal/mail/test' && req.method === 'POST') {
    const { to } = (await readBody(req)) ?? {};
    if (mode === 'testfail') {
      return json(res, 502, { error: 'mail_sign_in_refused', message: 'The mail server refused the user or the password.' }), true;
    }
    return json(res, 200, { to, message: `A test mail was sent to ${to}.` }), true;
  }
  if (req.method === 'GET') {
    if (mode === 'forbidden') {
      return json(res, 503, {
        error: 'platform_read_forbidden',
        message: "The portal is not allowed to read the platform's settings. Update the operator, which gives the portal that right.",
        detail: 'zaentrums.zaentrum.io is forbidden: User "system:serviceaccount:zaentrum:portal-api" cannot list resource "zaentrums"',
      }), true;
    }
    if (mode === 'down') return text(res, 500, 'internal error'), true;
    return json(res, 200, mailDoc(mode)), true;
  }
  await readBody(req);
  return json(res, 200, { generation: 2 }), true;
}

function serveNotices(req, res, pathname) {
  if (pathname !== '/api/portal/me/notices' && !pathname.startsWith('/api/portal/me/notices/')) return false;
  const mode = noticesMode(req);
  if (mode === 'old') return text(res, 404, '404 page not found'), true;
  if (mode === 'down') return text(res, 502, 'portal-api did not answer'), true;
  if (pathname === '/api/portal/me/notices' && req.method === 'GET') {
    if (mode === 'space') return json(res, 200, { notices: [...spaceNotices, ...notices], unread: unreadNotices() + spaceNotices.length }), true;
    return json(res, 200, mode === 'none' ? { notices: [], unread: 0 } : { notices, unread: unreadNotices() }), true;
  }
  if (pathname === '/api/portal/me/notices/read-all' && req.method === 'POST') {
    let read = 0;
    for (const n of notices) if (n.readAt === null) (n.readAt = new Date().toISOString()), read++;
    console.log(`mock: read all notices (${read})`);
    return json(res, 200, { read, unread: 0 }), true;
  }
  const m = pathname.match(/^\/api\/portal\/me\/notices\/([^/]+)(\/read)?$/);
  const n = m && notices.find((x) => x.id === m[1]);
  if (!n) return text(res, 404, 'no such notice'), true;
  if (m[2] && req.method === 'POST') {
    n.readAt ??= new Date().toISOString();
    console.log(`mock: read notice ${n.id}`);
    return json(res, 200, { unread: unreadNotices() }), true;
  }
  if (!m[2] && req.method === 'DELETE') {
    notices.splice(notices.indexOf(n), 1);
    console.log(`mock: deleted notice ${n.id}`);
    return res.writeHead(204).end(), true;
  }
  return text(res, 405, 'method not allowed'), true;
}

// The launchpad as portal-api assembles it from the registry: spaces in
// order, each with the tiles the caller's roles see. ?me=viewer signs in
// someone who is not an admin, and has one space; ?me=ops someone of the ops
// role, who is no admin either and has two.
// ?me=elsewhere signs in someone who holds the admin role in a token of a
// client the admin routes don't take: no admin, and the home page says why.
const ROLES = new Map([['viewer', ['zaentrum-user']], ['ops', ['ops', 'zaentrum-user']], ['elsewhere', ['zaentrum-admin', 'zaentrum-user']]]);
const meOf = (req) => /(?:^|;\s*)mock-me=([a-z]+)/.exec(req.headers.cookie ?? '')?.[1] ?? '';
const rolesOf = (req) => ROLES.get(/(?:^|;\s*)mock-me=([a-z]+)/.exec(req.headers.cookie ?? '')?.[1]) ?? ['zaentrum-admin', 'zaentrum-user'];
const visible = (audience, roles) => !audience?.length || audience.some((r) => roles.includes(r));
const registrySpaces = (roles) => ({
  spaces: [...spaces].sort((a, b) => a.order - b.order).filter((sp) => visible(sp.audience, roles)).map((sp) => ({
    key: sp.key, title: sp.title, order: sp.order,
    tiles: tiles.filter((t) => t.spaceKey === sp.key && visible(t.audience, roles)).sort((a, b) => a.order - b.order).map((t) => {
      const app = apps.find((a) => a.key === t.appKey);
      return {
        key: t.key, title: t.title, description: t.description || app?.description || '', icon: t.icon || app?.icon || '',
        href: t.target && /^https?:/.test(t.target) ? t.target : `${app?.baseUrl ?? ''}${t.target}`,
        order: t.order, badge: t.badge, badgeTone: t.badgeTone, status: t.status, external: t.external,
        open: t.open || 'inline', disabled: !t.enabled || !app?.enabled,
      };
    }),
  })).filter((sp) => sp.tiles.length > 0),
});

// The settings space as portal-api answers it to an admin of the portal's own
// clients since H.C4: last, with the consoles in their groups (H.C6), then the tiles of a
// registry space keyed settings. ?settings=old plays a portal-api from
// before, which answers the registry's spaces alone.
const SETTINGS_TILES = [
  ['registry', 'Apps, spaces, tiles and addons', 'settings', '/portal/settings'],
  ['people', 'Accounts, invites and rating caps', 'users', '/portal/people'],
  ['operator', 'Instances, scaling and updates', 'boxes', '/portal/operator'],
  ['mail', 'Mail server, and what is sent', 'mail', '/portal/mail'],
  ['alerts', 'What is watched, and what is wrong', 'bell', '/portal/alerts'],
  ['backups', 'Backups of the databases, and restoring', 'database-backup', '/portal/backups'],
  ['storage', 'Volumes, and what takes the room', 'hard-drive', '/portal/storage'],
  ['automations', 'Flows, runs, decision points', 'workflow', '/portal/automations'],
  ['logs', "Every container's logs, redacted", 'scroll-text', '/portal/logs'],
  ['events', 'The event bus and a live tail', 'radio', '/portal/events'],
  ['database', 'Chosen tables, read-only', 'database', '/portal/database'],
  ['export', 'A support bundle, redacted', 'life-buoy', '/portal/export'],
].map(([title, description, icon, href], i) => ({
  key: `settings.${title}`, title, description, icon, href, order: (i + 1) * 10,
  badge: '', badgeTone: '', status: '', external: false, open: 'inline', disabled: false,
  group: ['logs', 'events', 'database', 'export'].includes(title) ? 'diagnostics' : 'platform',
}));
// The setup tiles of the installed addons (H.C17): one for each that declares
// setup sections, in the group addons, with what the browser asks the addon.
const setupTiles = () =>
  addons.filter((a) => a.setup?.sections?.length).map((a, i) => ({
    key: `settings.addon.${a.key}`, title: a.title, description: '', icon: apps.find((x) => x.key === a.key)?.icon || 'puzzle',
    href: `/portal/settings/addons/${a.key}`, order: (SETTINGS_TILES.length + i + 1) * 10,
    badge: '', badgeTone: '', status: '', external: false, open: 'inline', disabled: false, group: 'addons',
    setup: { addon: a.key, path: a.setup.path, sections: a.setup.sections.map((s) => s.key) },
  }));
const settingsMode = (req) => /(?:^|;\s*)mock-settings=([a-z]+)/.exec(req.headers.cookie ?? '')?.[1] ?? '';
const launchpad = (req) => {
  const roles = rolesOf(req);
  const lp = registrySpaces(roles);
  const admin = roles.includes('zaentrum-admin') && meOf(req) !== 'elsewhere';
  if (!admin || settingsMode(req) === 'old') return lp;
  const joined = lp.spaces.filter((sp) => sp.key === 'settings').flatMap((sp) => sp.tiles);
  const rest = lp.spaces.filter((sp) => sp.key !== 'settings');
  const last = Math.max(0, ...rest.map((sp) => sp.order));
  return { spaces: [...rest, { key: 'settings', title: 'settings', order: last + 10, tiles: [...SETTINGS_TILES, ...setupTiles(), ...joined] }] };
};

const MOCK_PORT = Number(process.env.MOCK_PORT || 8791);
const serveAutomations = automationsMock();

createServer(async (req, res) => {
  res.setHeader('Access-Control-Allow-Origin', '*');
  const url = req.url;
  const { pathname, searchParams } = new URL(url, 'http://mock');
  if (await serveCharts(req, res, pathname, searchParams)) return;
  if (await serveRegistry(req, res, pathname)) return;
  if (await serveSetup(req, res, pathname)) return;
  if (await servePeople(req, res, pathname)) return;
  if (await serveMail(req, res, pathname)) return;
  if (await serveAlerts(req, res, pathname, readBody)) return;
  if (serveStorage(req, res, pathname, searchParams)) return;
  if (await serveAutomations(req, res, pathname, searchParams, readBody)) return;
  if (serveNotices(req, res, pathname)) return;
  if (await serveBackups(req, res, pathname)) return;
  if (pathname === '/api/portal/launchpad') return json(res, 200, launchpad(req));
  if (pathname === '/api/portal/me') {
    const roles = rolesOf(req);
    return json(res, 200, {
      username: 'harness', subject: 'user-harness', roles, isAdmin: roles.includes('zaentrum-admin') && meOf(req) !== 'elsewhere', adminRole: 'zaentrum-admin',
      client: meOf(req) === 'elsewhere' ? 'another-client' : 'zaentrum-web',
      expiresAt: new Date(Date.now() + 5 * 60_000).toISOString(),
    });
  }
  // Through the app proxy: the example addon's console stylesheet. Like a
  // console's own copy of the design system, it restyles a class the shell
  // uses too: the home page's title turns red while the sheet is in the page.
  if (pathname === '/api/portal/apps/example/embed/assets/console.css') {
    res.writeHead(200, { 'Content-Type': 'text/css' });
    return res.end('.harness-console, .nc-portal__title { color: rgb(255, 0, 0); }\n');
  }
  // Through the app proxy: the example addon's setup endpoint.
  if (url.startsWith('/api/portal/apps/example/api/setup')) return json(res, 200, setupStatus);
  if (url.startsWith('/api/portal/apps/')) return json(res, 502, { error: 'app unreachable' });
  if (url.startsWith('/api/portal/apps')) return json(res, 200, apps);
  if (url.startsWith('/api/portal/spaces')) return json(res, 200, spaces);
  if (pathname === '/api/portal/operator/verify' && req.method === 'POST') return requestVerification(req, res);
  if (pathname === '/api/portal/operator' && req.method === 'PATCH') {
    const body = await readBody(req);
    if (!body) return text(res, 400, 'invalid json');
    if (body.channel) spec.channel = body.channel;
    if (body.updateMode) spec.updateMode = body.updateMode;
    if (typeof body.pipeline === 'boolean') {
      // The media pipeline, switched on the operator's resource: its
      // workers come up after a while (setupDoc plays them).
      const s = setupFor(req);
      s.pipeline = body.pipeline;
      s.pipelineAt = Date.now();
      console.log(`mock: media pipeline ${body.pipeline ? 'on' : 'off'}`);
    }
    spec.generation++;
    console.log(`mock: platform now follows ${spec.channel}, updates ${spec.updateMode}`);
    return json(res, 200, { version: spec.version, generation: spec.generation });
  }
  // apply-update names the update it applies, as the server requires; one the
  // operator replaced meanwhile is refused 409. ?update= is not needed: send a
  // stale version by hand to see the refusal.
  if (pathname === '/api/portal/operator/apply-update' && req.method === 'POST') {
    const body = await readBody(req);
    if (!body?.version) return text(res, 400, 'apply-update names the update it applies: {"version": "<operator.availableUpdate>"}');
    if (body.version !== spec.availableUpdate) {
      return text(res, 409, `the available update changed: ${spec.availableUpdate} is on the ${spec.channel} channel now, not ${body.version}`);
    }
    spec.version = body.version;
    spec.generation++;
    console.log(`mock: platform pinned to ${body.version}`);
    return json(res, 200, { version: body.version, generation: spec.generation });
  }
  const write = pathname.match(/^\/api\/portal\/operator\/instances\/([^/]+)\/(scale|restart)$/);
  if (write && req.method === 'POST') {
    const i = instances.find((x) => x.name === write[1]);
    if (!i) return text(res, 404, `no such workload: ${write[1]}`);
    if (i.protected) return text(res, 400, `"${i.name}" is a protected (stateful) service and cannot be ${write[2] === 'scale' ? 'scaled' : 'restarted'} from here`);
    if (write[2] === 'scale') {
      const body = await readBody(req);
      if (i.adminStack && body?.replicas === 0) {
        return text(res, 400, `"${i.name}" keeps at least one replica here — the admin console runs on it, and scaling it to 0 would leave nothing to scale it back up from`);
      }
      i.desiredReplicas = body?.replicas ?? i.desiredReplicas;
      return json(res, 200, { name: i.name, generation: ++i.generation });
    }
    if (i.adminStack && i.strategy === 'Recreate') return text(res, 400, `"${i.name}" is not restarted from here — its Deployment recreates its pods`);
    i.restartedAt = new Date().toISOString();
    return json(res, 200, { name: i.name, generation: ++i.generation, restartedAt: i.restartedAt });
  }
  if (url.startsWith('/api/portal/operator')) return json(res, 200, operatorState(req));
  // What the addons add to the apps: the list, a switch, an approval (19.C3).
  if (pathname === '/api/portal/contributions' && req.method === 'GET') {
    return json(res, 200, { contributions: addons.flatMap((a) => a.contributions ?? []) });
  }
  const contributionsAt = pathname.match(/^\/api\/portal\/addons\/([^/]+)\/contributions(?:\/([^/]+))?$/);
  if (contributionsAt) {
    const [, key, rest] = contributionsAt.map((p) => (p === undefined ? p : decodeURIComponent(p)));
    const a = addons.find((x) => x.key === key);
    if (!a) return text(res, 404, `no addon "${key}" is installed`);
    const list = () => ({ addon: a.key, manifestSha256: a.manifestSha256 ?? '', waitingSha256: '6'.repeat(64), contributions: a.contributions });
    if (!rest && req.method === 'GET') {
      const all = list();
      return json(res, 200, searchParams.get('waits') === 'true' ? { ...all, contributions: all.contributions.filter((c) => c.waits) } : all);
    }
    const body = await readBody(req);
    if (rest === 'approve' && req.method === 'POST') {
      if (contributionsMode(req) === 'changed' || body?.manifestSha256 !== a.manifestSha256) {
        return text(res, 409, 'what the addon adds to the apps changed since it was listed: its manifest is not the one the list showed, so nothing is approved — list it again, and approve what that list shows');
      }
      if (body.key && !a.contributions.some((c) => c.key === body.key)) {
        return text(res, 404, `the addon "${a.key}" adds no contribution "${body.key}" to the apps`);
      }
      const approved = a.contributions.filter((c) => c.waits && (!body.key || c.key === body.key));
      for (const c of approved) c.waits = false;
      return json(res, 200, { ...list(), approved: approved.map((c) => c.key) });
    }
    if (rest && req.method === 'PATCH') {
      const c = a.contributions.find((x) => x.key === rest);
      if (!c) return text(res, 404, `the addon "${a.key}" adds no contribution "${rest}" to the apps`);
      if (typeof body?.on !== 'boolean') return text(res, 400, "on is the contribution's switch: true or false");
      c.on = body.on;
      return json(res, 200, c);
    }
  }
  if (url.startsWith('/api/portal/addons') && req.method === 'GET') {
    // An older portal-api lists what the registry holds; this one merges the
    // chart addons, registered or not.
    const charted = chartsMode(req) === '' ? [...chartAddons.values()].map(chartRow) : [];
    return json(res, 200, [...addons, ...charted]);
  }
  if (url.startsWith('/api/portal/addons') && req.method === 'POST') {
    const body = await readBody(req);
    const a = addons[0];
    // Every address serves example's manifest here, so any other address is a
    // move: check reports it, install refuses it until it is confirmed.
    const moved = body.proxyUrl !== a.proxyUrl;
    if (moved && !body.dryRun && !body.replaceAddress) {
      res.writeHead(409, { 'Content-Type': 'text/plain' });
      return res.end(`addon "example" is installed from ${a.proxyUrl} — installing it from ${body.proxyUrl} moves it there; check shows the move, and installing must confirm it with replaceAddress`);
    }
    // An install that approves names the manifest its check read.
    if (!body.dryRun && body.approveContributions && body.manifestSha256 !== exampleManifestSha256) {
      return text(res, 409, 'the addon changed since the check: it serves another manifest than the one the check listed, so nothing is approved — check it again, and approve what that check lists');
    }
    // Installed, the section on a title's page is approved, or else waits;
    // each switch stays as it is.
    if (!body.dryRun) exampleContributions.find((c) => c.key === 'like').waits = !body.approveContributions;
    return json(res, 200, {
      key: a.key, app: { ...apps[3], proxyUrl: body.proxyUrl }, space: null, tiles: a.tiles, slots: a.slots, commands: 2, checks: 1,
      version: a.version, components: a.components, setup, refresh: true, adopt: false,
      previousAddress: moved ? a.proxyUrl : '', dryRun: !!body.dryRun,
      contributions: 4, adds: exampleAdds(!!body.approveContributions), manifestSha256: exampleManifestSha256,
    });
  }
  if (url.startsWith('/api/portal/addons/') && req.method === 'DELETE') {
    const key = pathname.split('/').pop();
    if (chartAddons.has(key)) {
      return text(res, 409, `addon "${key}" is installed from a chart — remove it as a chart addon (DELETE /api/portal/addon-charts/${key})`);
    }
    return json(res, 200, { removed: { tiles: 3, rows: 1, space: '' }, remainingWorkloads: ['example', 'example-worker'] });
  }
  json(res, 200, []);
}).listen(MOCK_PORT, function () {
  // MOCK_PORT=0 takes a free port: the line says which, and the browser tests
  // read it (browser/test.ts).
  console.log(`mock portal-api on :${this.address().port}`);
});
