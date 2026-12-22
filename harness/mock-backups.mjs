// The backups routes of portal-api as the backups page reads them (R.C15). The
// harness page's ?backups= picks where the platform stands: none (no backup
// yet), failed, old, disk (backups and databases on one disk), off, no-volume
// (the databases are not on a volume of their own), running, restore-asked (a
// restore nothing has taken up), restore-failed, restore-refused, external,
// unmanaged, forbidden (the platform's resource can't be read); else backups as
// they should be. A schedule with a time zone: zone (Europe/Zurich), zone-none
// (no backup yet), zone-refused (the operator refuses the zone asked for),
// zone-waits (the zone refused, another schedule running than the one asked
// for), zone-own (the schedule names its zone itself), every (an interval); in
// every other state the operator reports no zone, and in none but zone-waits
// the schedule that runs, as an older one does. The cluster's
// time is UTC. A backup asked for is made, a reading is answered and settings
// are written after a moment; a restore is taken, then nothing answers for a
// while, then it has ended.
const ANSWER_MS = 1000;
const TAKE_MS = 3000;
const DOWN_MS = 12_000;

const PLATFORM = 'media.example.org';
const DAY_MS = 24 * 60 * 60 * 1000;

// Midnight of the day, so many days ago, as a set is named.
const night = (days) => {
  const d = new Date(Date.now() - days * DAY_MS);
  d.setUTCHours(0, 0, 5, 0);
  return d.toISOString().replace(/\.\d+Z$/, 'Z');
};
const nameOf = (iso) => iso.replaceAll(':', '-');
// Midnight in Zurich in winter, the next one: when a zoned schedule is due.
const tonight = () => {
  const d = new Date();
  d.setUTCHours(23, 0, 0, 0);
  if (d <= new Date()) d.setUTCDate(d.getUTCDate() + 1);
  return d.toISOString().replace(/\.\d+Z$/, 'Z');
};

const set = (days, over = {}) => {
  const at = night(days);
  return { name: nameOf(at), madeAt: at, bytes: 1_240_000_000 - days * 9_000_000, version: 'v0.6.0', whole: true, own: true, restorable: 'yes', ...over };
};

export const LONG_MESSAGE =
  'zaentrum-restore-7kq2m failed: the databases are restored from the backup, the identity provider is not in step with this install: ' +
  "the realm master of the set holds an account admin that is not marked as the provider's own admin, and it was left as it is: " +
  'name another username in Secret zaentrum-keycloak-admin. The accounts of the set are as they were when it was made. ' +
  'The Job log says which account was looked up and what the identity provider answered';

const seed = (mode) => {
  const sets = [
    set(0),
    set(1),
    set(2, { own: false }),
    set(3, { version: 'v0.7.0', restorable: 'newer' }),
    set(4, { version: '', own: null, restorable: 'not-comparable' }),
    set(5, { bytes: 310_000_000, whole: false, restorable: 'incomplete' }),
  ];
  const lastAt = (s) => new Date(Date.parse(s.madeAt) + 40_000).toISOString();
  const doc = {
    available: true,
    platform: PLATFORM,
    version: 'v0.6.0',
    enabled: true,
    noVolume: false,
    restoreAsked: '',
    schedule: '@daily',
    retention: 7,
    claim: { name: 'backups', sizeBytes: 50_000_000_000, freeBytes: 41_600_000_000, withDatabases: false, measuredAt: lastAt(sets[0]), request: '' },
    state: 'ok',
    last: { name: sets[0].name, at: lastAt(sets[0]), bytes: sets[0].bytes },
    failure: null,
    backups: sets,
    restore: null,
    request: '',
    timeZone: '',
    nextRun: null,
    timeZoneRefused: '',
  };
  const zoned = { ...doc, timeZone: 'Europe/Zurich', nextRun: tonight() };
  const restored = { request: `${sets[1].name}#harness`, finishedAt: new Date(Date.now() - 3 * 60 * 60_000).toISOString() };
  const noneYet = { state: 'none-yet', last: null, backups: [], claim: { ...doc.claim, freeBytes: 49_900_000_000 } };
  switch (mode) {
    case 'none':
      return { ...doc, ...noneYet };
    case 'zone':
      return zoned;
    case 'zone-none':
      return { ...zoned, ...noneYet };
    case 'zone-refused':
      return {
        ...doc,
        schedule: '30 2 * * *',
        timeZoneRefused:
          'spec.backup.timeZone "Europe/Zuerich" is not a name of the time zone database, such as Europe/Zurich; the schedule is applied without a zone',
      };
    case 'zone-waits':
      return {
        ...zoned,
        schedule: '30 2 * * *',
        runningSchedule: '0 0 * * *',
        timeZoneRefused:
          'spec.backup.timeZone "Europe/Zuerich" is not a name of the time zone database, such as Europe/Zurich; the CronJob keeps the schedule and zone it has: a changed spec.backup.schedule waits too',
      };
    case 'zone-own':
      return { ...doc, schedule: 'CRON_TZ=Asia/Tokyo 30 2 * * *' };
    case 'every':
      return { ...doc, schedule: '@every 5h' };
    case 'failed':
      return { ...doc, state: 'failed', failure: { at: new Date().toISOString(), reason: 'pg_dump: error: could not write to the backups claim: no space left on device' } };
    case 'old':
      return { ...doc, state: 'old', last: { name: sets[4].name, at: lastAt(sets[4]), bytes: sets[4].bytes }, backups: sets.slice(4) };
    case 'disk':
      return { ...doc, claim: { ...doc.claim, withDatabases: true } };
    case 'off':
      return { ...doc, enabled: false, state: 'off' };
    case 'no-volume':
      return { ...doc, enabled: false, noVolume: true, state: 'off', last: null, backups: [] };
    case 'running':
      return { ...doc, state: 'running' };
    case 'restore-asked':
      return { ...doc, restoreAsked: `${sets[1].name}#harness` };
    case 'restore-failed':
      return { ...doc, restore: { ...restored, result: 'Failed', message: LONG_MESSAGE } };
    case 'restore-refused':
      return {
        ...doc,
        restore: {
          ...restored,
          result: 'Refused',
          reason: 'ClaimUnreadable',
          message: `refused: the claim backups could not be read, so the version of ${sets[1].name} is not known: the backup zaentrum-backup-x2k9p runs; nothing was changed`,
        },
      };
    default:
      return doc;
  }
};

const modeOf = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-backups=([a-z-]*)/)?.[1] ?? '';
const held = new Map();

const send = (res, status, body) => {
  res.writeHead(status, { 'Content-Type': 'application/json' });
  res.end(JSON.stringify(body));
};

const read = (req) =>
  new Promise((resolve) => {
    let b = '';
    req.on('data', (c) => (b += c));
    req.on('end', () => {
      try {
        resolve(b ? JSON.parse(b) : {});
      } catch {
        resolve({});
      }
    });
  });

const token = () => `harness-${Math.random().toString(36).slice(2, 10)}`;

// settle does what has come due since the last request.
const settle = (s) => {
  const now = Date.now();
  if (s.backup && now - s.backup.at >= ANSWER_MS) {
    const made = set(0, { name: nameOf(new Date().toISOString().replace(/\.\d+Z$/, 'Z')), madeAt: new Date().toISOString(), bytes: 1_250_000_000 });
    s.doc.backups = [made, ...s.doc.backups];
    s.doc.last = { name: made.name, at: made.madeAt, bytes: made.bytes };
    s.doc.state = 'ok';
    s.doc.request = s.backup.request;
    s.backup = null;
  }
  if (s.look && now - s.look.at >= ANSWER_MS) {
    s.doc.claim.request = s.look.request;
    s.look = null;
  }
  if (s.restore && now - s.restore.at >= TAKE_MS + DOWN_MS) {
    s.doc.restore = { request: s.restore.request, result: 'Succeeded', finishedAt: new Date().toISOString(), message: `restored ${s.restore.request.split('#')[0]}` };
    s.doc.restoreAsked = '';
    s.restore = null;
  }
};

export async function serveBackups(req, res, pathname) {
  if (pathname !== '/api/portal/backups' && !pathname.startsWith('/api/portal/backups/')) return false;
  const mode = modeOf(req);
  if (mode === 'external') return send(res, 200, { available: false, reason: 'external-databases' }), true;
  if (mode === 'unmanaged') return send(res, 200, { available: false, reason: 'no-operator' }), true;
  if (mode === 'forbidden') {
    return (
      send(res, 503, {
        error: 'resource_read_forbidden',
        message: "The portal is not allowed to read the platform's settings. Update the operator, which gives the portal that right.",
        detail: 'zaentrums.zaentrum.io is forbidden: User cannot list resource "zaentrums" in API group "zaentrum.io"',
      }),
      true
    );
  }
  if (!held.has(mode)) held.set(mode, { doc: seed(mode) });
  const s = held.get(mode);
  settle(s);
  if (s.restore && Date.now() - s.restore.at >= TAKE_MS) return send(res, 503, { error: 'unavailable' }), true;

  if (pathname === '/api/portal/backups' && req.method === 'GET') return send(res, 200, s.doc), true;
  if (pathname === '/api/portal/backups' && req.method === 'PATCH') {
    const body = await read(req);
    // Refused whole: nothing is written where one value is wrong.
    if (body.retention !== undefined && (!Number.isInteger(body.retention) || body.retention < 1 || body.retention > 365)) {
      return send(res, 400, { error: 'backups_retention_invalid', message: 'A number from 1 to 365.' }), true;
    }
    if (body.enabled !== undefined) {
      s.doc.enabled = body.enabled;
      s.doc.noVolume = false;
      s.doc.state = body.enabled ? (s.doc.last ? 'ok' : 'none-yet') : 'off';
    }
    if (body.schedule !== undefined) s.doc.schedule = body.schedule || '@daily';
    if (body.retention !== undefined) s.doc.retention = body.retention;
    if (body.claimName !== undefined) s.doc.claim.name = body.claimName || 'backups';
    return send(res, 200, { enabled: s.doc.enabled, schedule: s.doc.schedule, retention: s.doc.retention, claimName: body.claimName ?? '' }), true;
  }
  if (pathname === '/api/portal/backups' && req.method === 'POST') {
    if (s.doc.state === 'running' || s.backup) return send(res, 409, { error: 'backups_running', message: 'A backup already runs.' }), true;
    s.backup = { request: token(), at: Date.now() };
    return send(res, 202, { request: s.backup.request }), true;
  }
  if (pathname === '/api/portal/backups/look' && req.method === 'POST') {
    s.look = { request: token(), at: Date.now() };
    return send(res, 202, { request: s.look.request }), true;
  }
  const restore = pathname.match(/^\/api\/portal\/backups\/([^/]+)\/restore$/);
  if (restore && req.method === 'POST') {
    const body = await read(req);
    if (body.confirm !== PLATFORM) return send(res, 400, { error: 'restore_name_mismatch', message: "The name typed is not the platform's." }), true;
    if (s.restore) return send(res, 409, { error: 'restore_waiting', message: 'A restore asked for has not started yet.' }), true;
    s.restore = { request: `${decodeURIComponent(restore[1])}#${token()}`, at: Date.now() };
    s.doc.restoreAsked = s.restore.request;
    return send(res, 202, { request: s.restore.request }), true;
  }
  return false;
}
