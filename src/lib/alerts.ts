// The alerts (R.C9, spec/portal/operations.md, section Alerts): what
// GET /api/portal/alerts answers, the words of the alerts page and of the
// bell, and how both read it. Pure, so npm test runs it under node.

// ─── the document (mirrors server/internal/api/alerts.go) ───────────────────

export interface Alert {
  id: string;
  kind: string;
  about: string;
  title: string;
  text: string;
  // link: the page of the portal that explains it.
  link: string;
  startedAt: string;
  // endedAt: null while it is active.
  endedAt: string | null;
  // mail.message: what became of its mail, as the column mail says it.
  mail: { state: string; message: string };
  // seen: the admin who asks has seen it since it last changed.
  seen: boolean;
}

export interface Setting {
  value: number;
  least: number;
  most: number;
}

export interface Watched {
  kind: string;
  // setting: null for an alert without a threshold, and where the platform's
  // status could not be read.
  setting: Setting | null;
  // when: the sentence of the column when, as portal-api writes it.
  when?: string;
  // now.message: what the status says at the moment, as the column now says
  // it; absent where the status could not be read.
  now: { state: string; message?: string };
}

export interface AlertsDoc {
  // available: false where the operator does not run the platform; the rest
  // is absent then.
  available: boolean;
  alerts?: Alert[];
  more?: boolean;
  unseen?: number;
  watched?: Watched[];
}

// ─── the words, as the chapter's Words section has them ─────────────────────

const many = (n: string, one: string) => (n.trim() === '1' ? one : `${one}s`);

export const alertsWords = {
  title: 'alerts',
  watched: 'what is watched',
  column: { alert: 'alert', when: 'when', now: 'now', state: 'state', started: 'started', ended: 'ended', mail: 'mail' },
  // The alerts by their kind.
  name: {
    'part-not-ready': 'A part is not ready',
    'volume-full': 'A volume is almost full',
    'certificate-ends': 'The certificate ends soon',
    'no-good-backup': 'No good backup',
    'update-failed': 'An update failed',
    'automation-stopped': 'An automation stopped',
  } as Record<string, string>,
  // What stands before and after a threshold's field.
  when: {
    'part-not-ready': (n) => ['for', many(n, 'minute')],
    'volume-full': () => ['at', '% full'],
    'certificate-ends': (n) => ['within', many(n, 'day')],
    'no-good-backup': (n) => ['for', `${many(n, 'day')}, or when the last one failed`],
  } as Record<string, (n: string) => [string, string]>,
  whenUpdate: 'when a rollout gives up, or the check after an update fails',
  // What the status says could not be read, as the mail page says it.
  unread: "couldn't load",
  state: { active: 'active', ended: 'ended' },
  last90: 'last 90 days',
  save: 'save',
  saved: 'Saved.',
  outside: (s: Setting) => `A number from ${s.least} to ${s.most}.`,
  nothing: 'nothing is wrong',
  noneActive: 'No alert is active.',
  notRun: 'This platform is not run by the operator, so nothing watches it from here.',
  couldntLoad: "couldn't load the alerts",
  tryAgain: 'try again',
  bell: { notices: 'notices', open: 'open', ended: (title: string) => `Ended: ${title}` },
} as const;

// ─── what is watched ────────────────────────────────────────────────────────

// The field of spec.alerts each alert's threshold is.
const FIELD: Record<string, string> = {
  'part-not-ready': 'partNotReadyMinutes',
  'volume-full': 'volumeFullPercent',
  'certificate-ends': 'certificateDays',
  'no-good-backup': 'backupAgeDays',
};

// What was typed over the thresholds, by the alert's kind.
export type Typed = Record<string, string>;

export interface WatchedRow {
  kind: string;
  name: string;
  // threshold: null where there is none, or none could be read.
  threshold: { value: string; before: string; after: string } | null;
  // when: the sentence of an alert without a threshold.
  when: string;
  now: string;
}

export function watchedRows(doc: AlertsDoc, typed: Typed): WatchedRow[] {
  return (doc.watched ?? []).map(({ kind, setting, when, now }) => {
    const around = alertsWords.when[kind];
    const value = typed[kind] ?? String(setting?.value ?? '');
    const [before, after] = around ? around(value) : ['', ''];
    return {
      kind,
      name: alertsWords.name[kind] ?? kind,
      threshold: setting && around ? { value, before, after } : null,
      when: kind === 'update-failed' ? alertsWords.whenUpdate : kind === 'automation-stopped' ? (when ?? '') : '',
      now: now.message || alertsWords.unread,
    };
  });
}

// typedOver is what was typed, less what is set: a value typed back, or saved
// by another admin meanwhile, is no change. Where the settings can't be read
// it all stays.
export function typedOver(doc: AlertsDoc, typed: Typed): Typed {
  const set = settingsOf(doc);
  return Object.fromEntries(Object.entries(typed).filter(([kind, value]) => !(kind in set) || value.trim() !== String(set[kind])));
}

// settingsOf are the thresholds that could be read, by the alert's kind.
export function settingsOf(doc: AlertsDoc): Record<string, number> {
  return Object.fromEntries((doc.watched ?? []).flatMap(({ kind, setting }) => (setting ? [[kind, setting.value]] : [])));
}

// changedOf is what was typed and is not what is set.
export function changedOf(doc: AlertsDoc, typed: Typed): Typed {
  const out: Typed = {};
  for (const { kind, setting } of doc.watched ?? []) {
    const value = typed[kind];
    if (setting && value !== undefined && value.trim() !== String(setting.value)) out[kind] = value;
  }
  return out;
}

// refusedOf names what is typed and is no whole number in its range, by the
// alert's kind, with the field's error.
export function refusedOf(doc: AlertsDoc, typed: Typed): Record<string, string> {
  const out: Record<string, string> = {};
  for (const { kind, setting } of doc.watched ?? []) {
    const value = typed[kind]?.trim();
    if (!setting || value === undefined) continue;
    const n = Number(value);
    if (!/^\d+$/.test(value) || n < setting.least || n > setting.most) out[kind] = alertsWords.outside(setting);
  }
  return out;
}

// patchOf is what a save sends: the thresholds that were changed alone.
export function patchOf(changed: Typed): Record<string, number> {
  return Object.fromEntries(Object.entries(changed).map(([kind, value]) => [FIELD[kind], Number(value)]));
}

// savedDoc is the document once a save was taken, before it is read again.
export function savedDoc(doc: AlertsDoc, saved: Typed): AlertsDoc {
  return {
    ...doc,
    watched: doc.watched?.map((w) => (w.setting && saved[w.kind] !== undefined ? { ...w, setting: { ...w.setting, value: Number(saved[w.kind]) } } : w)),
  };
}

// ─── the alerts ─────────────────────────────────────────────────────────────

export type Shown = 'active' | 'last90';

// opensOn is what the filter opens on: active where an alert is.
export const opensOn = (doc: AlertsDoc): Shown => (doc.alerts?.some((a) => a.endedAt === null) ? 'active' : 'last90');

// The states of now that say what was read. Any other, one a later portal-api
// adds too, counts as not read: not-learned, unreadable and status-unreadable
// are today's.
const READ = new Set([
  'ready',
  'not-ready',
  'fullest',
  'not-measured',
  'ends',
  'no-certificate',
  'newest',
  'no-backup',
  'backups-off',
  'external',
  'no-volume',
  'runs',
  'operator-older',
  'automations',
  'automations-off',
]);

// allRead says whether all of what is watched could be read: only then does no
// alert mean that nothing is wrong.
export const allRead = (doc: AlertsDoc) => !!doc.watched?.every((w) => READ.has(w.now.state));

// alertsShown are the alerts the filter keeps, in the order they are
// answered: the active ones first, then the newest.
export function alertsShown(doc: AlertsDoc, shown: Shown): Alert[] {
  const all = doc.alerts ?? [];
  return shown === 'active' ? all.filter((a) => a.endedAt === null) : all;
}

// ─── the bell ───────────────────────────────────────────────────────────────

const IN_BELL_MS = 7 * 24 * 60 * 60_000;

export interface BellAlerts {
  alerts: Alert[];
  unseen: number;
}

// bellAlertsOf is what the bell shows of an answer at now: the active alerts,
// and those that ended within 7 days.
export function bellAlertsOf(doc: AlertsDoc | null | undefined, now: number): BellAlerts {
  const alerts = (doc?.alerts ?? []).filter((a) => a.endedAt === null || now - Date.parse(a.endedAt) <= IN_BELL_MS);
  return { alerts, unseen: Math.max(doc?.unseen ?? 0, alerts.filter((a) => !a.seen).length) };
}

export const bellTitle = (a: Alert) => (a.endedAt === null ? a.title : alertsWords.bell.ended(a.title));

// changedAt is when an alert last changed: when it ended, else when it started.
export const changedAt = (a: Alert) => a.endedAt ?? a.startedAt;

// seeAlert is the list once an alert is seen, before portal-api answers.
export function seeAlert(list: BellAlerts, id: string): BellAlerts {
  const unseen = list.alerts.some((a) => a.id === id && !a.seen) ? list.unseen - 1 : list.unseen;
  return { alerts: list.alerts.map((a) => (a.id === id ? { ...a, seen: true } : a)), unseen: Math.max(0, unseen) };
}

// seeAllAlerts is the list once every alert is seen.
export const seeAllAlerts = (list: BellAlerts): BellAlerts => ({ alerts: list.alerts.map((a) => ({ ...a, seen: true })), unseen: 0 });
