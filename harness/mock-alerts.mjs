// The alerts' routes (server/internal/api/alerts.go), as ?alerts= plays them:
//
//   (none)     what is watched, and no alert
//   some       two active alerts and three that ended, two of the five unseen
//   ended      alerts that ended alone
//   unread     the platform's status can't be read: the alerts kept stay
//   older      an operator older than the facts
//   unmanaged  a platform the operator does not run
//   refused    the settings are not saved
//   down       portal-api does not answer
//   old        a portal-api without alerts
//
// Seeing an alert and saving a threshold are kept, as portal-api keeps them.

const modeOf = (req) => (req.headers.cookie ?? '').match(/(?:^|;\s*)mock-alerts=([a-z]*)/)?.[1] ?? '';

const MIN = 60_000;
const HOUR = 60 * MIN;
const DAY = 24 * HOUR;
const ago = (ms) => new Date(Date.now() - ms).toISOString();

const alert = (n, over) => ({
  id: `a000000${n}-0000-4000-8000-00000000000${n}`, values: {}, endedAt: null, seen: false,
  mail: { state: 'sent', addresses: 2, sent: 2, message: 'sent to 2 addresses' }, ...over,
});

const ALERTS = [
  alert(1, {
    kind: 'part-not-ready', about: 'transcoder', link: '/portal/operator', title: 'A part is not ready: transcoder',
    text: 'transcoder has not been ready for more than 10 minutes. Open operator to see why.', startedAt: ago(14 * MIN),
  }),
  alert(2, {
    kind: 'volume-full', about: 'media', link: '/portal/storage', title: 'A volume is almost full: library, databases and backups',
    text: 'The disk of library, databases and backups is 93 % full: 139.9 GB of 2 TB are free. Open storage to see what takes the room.',
    startedAt: ago(5 * HOUR), seen: true,
    mail: { state: 'failed', addresses: 2, sent: 1, message: 'sent to 1 of 2 addresses; could not be sent to the others: The mail server did not answer in time.' },
  }),
  alert(3, {
    kind: 'no-good-backup', about: 'backups', link: '/portal/backups', title: 'The last backup failed',
    text: 'The backup of 20 December 2026, 00:00 UTC failed. The newest good one is from 19 December 2026, 00:00 UTC. Open backups to see why.',
    startedAt: ago(2 * DAY + 3 * HOUR), endedAt: ago(DAY + 3 * HOUR),
  }),
  alert(4, {
    kind: 'certificate-ends', about: 'certificate', link: '/portal/alerts', title: 'The certificate ends in 9 days',
    text: "The platform's certificate ends on 28 December 2026, 09:00 UTC. After that browsers warn and the apps stop connecting. Renew it.",
    startedAt: ago(9 * DAY), endedAt: ago(4 * DAY), seen: true, mail: { state: 'off', addresses: 0, sent: 0, message: 'not sent: alert mail is off' },
  }),
  alert(5, {
    kind: 'update-failed', about: 'update', link: '/portal/operator', title: 'The update to v1.4.0 did not finish',
    text: 'This part could not start: packager. What ran before keeps running where it can. Open operator to see why.',
    startedAt: ago(31 * DAY), endedAt: ago(30 * DAY), mail: { state: 'not-set-up', addresses: 0, sent: 0, message: 'not sent: mail is not set up' },
  }),
];

const settings = { partNotReadyMinutes: 10, volumeFullPercent: 90, certificateDays: 14, backupAgeDays: 2 };

const watchedOf = (mode) => {
  const s = (value, least, most) => ({ value, least, most });
  const row = (kind, setting, state, message) =>
    mode === 'unread' ? { kind, setting: null, now: { state: 'status-unreadable', message: "couldn't load" } } : { kind, setting, now: { state, message } };
  const older = mode === 'older';
  return [
    row('part-not-ready', s(settings.partNotReadyMinutes, 1, 1440),
      older ? 'operator-older' : mode === 'some' ? 'not-ready' : 'ready',
      older ? 'not watched: update the operator, which says since when a part is not ready' : mode === 'some' ? '1 part is not ready' : 'all 17 parts are ready'),
    row('volume-full', s(settings.volumeFullPercent, 50, 99),
      older ? 'operator-older' : 'fullest',
      older ? 'not watched: update the operator, which measures the volumes' : `the fullest is at ${mode === 'some' ? 93 : 62} %`),
    row('certificate-ends', s(settings.certificateDays, 1, 90), 'no-certificate', 'not watched: the platform serves no certificate of its own'),
    row('no-good-backup', s(settings.backupAgeDays, 1, 30), 'newest', 'the newest is from 22 December 2026, 00:00 UTC'),
    row('update-failed', null, 'runs', 'v1.4.0 runs'),
  ];
};

const listOf = (mode) => (mode === 'some' || mode === 'unread' ? ALERTS : mode === 'ended' ? ALERTS.filter((a) => a.endedAt) : []);
const unseenOf = (list) => list.filter((a) => !a.seen && (!a.endedAt || Date.now() - Date.parse(a.endedAt) <= 7 * DAY)).length;

export async function serveAlerts(req, res, pathname, readBody) {
  if (pathname !== '/api/portal/alerts' && !pathname.startsWith('/api/portal/alerts/')) return false;
  const mode = modeOf(req);
  const json = (status, body) => {
    res.writeHead(status, { 'Content-Type': 'application/json' });
    res.end(JSON.stringify(body));
    return true;
  };
  if (mode === 'old') return json(404, { error: 'not_found', message: 'not found' });
  if (mode === 'down') return json(502, { error: 'platform_call_failed', message: 'The call to the cluster failed.', detail: 'the harness plays it' });
  const list = listOf(mode);
  if (pathname === '/api/portal/alerts' && req.method === 'GET') {
    if (mode === 'unmanaged') return json(200, { available: false, reason: 'no-operator' });
    return json(200, { available: true, alerts: list, more: false, unseen: unseenOf(list), watched: watchedOf(mode) });
  }
  if (pathname === '/api/portal/alerts/settings' && req.method === 'PATCH') {
    const body = (await readBody(req)) ?? {};
    if (mode === 'refused') {
      return json(503, {
        error: 'alerts_write_forbidden',
        message: 'The portal is not allowed to change the alert settings. Update the operator, which gives the portal that right.',
        detail: 'zaentrums is forbidden',
      });
    }
    for (const field of Object.keys(settings)) if (Number.isInteger(body[field])) settings[field] = body[field];
    return json(200, { generation: 2 });
  }
  if (pathname === '/api/portal/alerts/read-all' && req.method === 'POST') {
    const read = list.filter((a) => !a.seen).length;
    for (const a of list) a.seen = true;
    return json(200, { read, unseen: 0 });
  }
  const seen = req.method === 'POST' && list.find((a) => pathname === `/api/portal/alerts/${a.id}/read`);
  if (!seen) return json(404, { error: 'not_found', message: 'no such alert' });
  seen.seen = true;
  return json(200, { unseen: unseenOf(list) });
}
