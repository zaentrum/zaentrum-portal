// The backups page (R.C15, spec/portal/operations.md, sections The backups
// page and Restoring, From the portal): what there is, the settings, a backup
// now, a reading of the claim and a restore. portal-api does the work (GET,
// PATCH and POST /api/portal/backups, POST /api/portal/backups/look and POST
// /api/portal/backups/{name}/restore) and keeps the rules. What is here is the
// reading: the chapter's words, what the summary and the warnings say, what the
// restore's dialog says, and how a restore that was asked for is followed while
// the platform is away. Pure, so npm test runs it under node.
import { causeOf, couldntLoadWords, detailsOf, failureOf } from './couldntLoad.ts';

// ─── the documents (mirror server/internal/operator/backups.go) ─────────────

export type BackupState = 'ok' | 'failed' | 'old' | 'none-yet' | 'off' | 'running';
export type Restorable = 'yes' | 'newer' | 'not-comparable' | 'incomplete';

export interface BackupSet {
  name: string;
  madeAt: string | null;
  bytes: number;
  // version: "" where the set does not say what made it, and own then null.
  version: string;
  whole: boolean;
  own: boolean | null;
  restorable: Restorable;
}

export interface Restore {
  request: string;
  result: string; // Stopping | Running | Succeeded | Failed | Refused
  finishedAt?: string;
  message?: string;
  // reason: the reason of the condition Restore, where it was refused.
  reason?: string;
}

export interface BackupsDoc {
  available: true;
  platform: string;
  version: string;
  enabled: boolean;
  // noVolume: no backup is made, and not because it was switched off.
  noVolume: boolean;
  schedule: string;
  retention: number;
  claim: {
    name: string;
    sizeBytes: number | null;
    freeBytes: number | null;
    withDatabases: boolean;
    // request: the reading of the claim answered last.
    request: string;
  };
  state: BackupState;
  last: { name: string; at: string; bytes: number | null } | null;
  failure: { at: string; reason: string } | null;
  backups: BackupSet[];
  restore: Restore | null;
  // restoreAsked: a restore asked for that the operator has not taken up, "" for none.
  restoreAsked: string;
  // request: the backup asked for that was answered last.
  request: string;
  // timeZone: the zone the schedule is read in, nextRun when it is next due
  // there and timeZoneRefused why the zone asked for is not used, as the
  // operator reports them: "", null and "" where it says none, and all three
  // left out by an older portal-api.
  timeZone?: string;
  nextRun?: string | null;
  timeZoneRefused?: string;
  // runningSchedule: the schedule that runs, where the operator names one:
  // schedule is the one asked for. "" where it names none, left out by an
  // older portal-api.
  runningSchedule?: string;
}

export type BackupsAnswer = BackupsDoc | { available: false; reason: string };

// ─── the words (the chapter's section Words) ────────────────────────────────

export const backupsWords = {
  title: 'backups',
  summary: { last: 'last backup', where: 'where', schedule: 'schedule', next: 'next backup', kept: 'kept', waiting: 'waiting schedule', timeZone: 'time zone' },
  // The time zone asked for that the schedule is not read in.
  refused: 'refused',
  columns: { made: 'made', size: 'size', version: 'version', state: 'state' },
  lastRestore: 'the last restore',
  running: 'a backup runs',
  noneYet: 'none yet',
  // Where no last restore is.
  none: 'none',
  // What opens the operator's message.
  details: 'details',
  buttons: {
    backUpNow: 'back up now',
    settings: 'settings',
    lookAgain: 'look again',
    restore: 'restore',
    turnOn: 'turn on',
    how: 'how',
    save: 'save',
    cancel: 'cancel',
    signIn: 'sign in',
    tryAgain: 'try again',
  },
  state: { whole: 'whole', incomplete: 'incomplete' },
  fromAnother: 'from another platform',
  versionUnknown: 'version unknown',
  madeBy: (version: string) => `made by ${version}`,
  oneDisk: 'The backups are on the same disk as the databases: a dead disk takes both. Keep them on other storage.',
  off: 'Backups are off. No new backup is made.',
  noVolume: 'The databases are not on a volume of their own yet. Backups start once they are.',
  // What stands behind a time of day of a schedule without a time zone: the
  // dates on the page are in the browser's, and nothing says which the
  // cluster's is.
  clustersTime: "the cluster's time",
  external: {
    title: "not the platform's to back up",
    text: 'The databases run outside the platform. Back them up where they run.',
  },
  empty: {
    title: 'no backups yet',
    first: (time: string) => `The first backup runs at ${time}.`,
    moving: 'Moving from another machine? Copy its backups into this claim, then look again.',
  },
  settingsDialog: {
    title: 'backup settings',
    enabled: 'back up on a schedule',
    howOften: 'how often',
    every: { daily: 'every day', twelve: 'every 12 hours', six: 'every 6 hours', weekly: 'every week', other: 'another schedule' },
    schedule: 'schedule',
    scheduleHint: "A cron schedule, in the cluster's time zone.",
    scheduleHintIn: (zone: string) => `A cron schedule, in ${zone}.`,
    keep: 'keep',
    keepHint: 'The newest backups are kept. Older ones are deleted.',
    claim: 'claim',
    claimHint: "The claim that holds the backups. Empty: the platform's own.",
    notASchedule: 'This is not a cron schedule.',
  },
  made: (size: string) => `A backup was made: ${size}.`,
  failed: (reason: string) => `The backup failed: ${reason}`,
  dialog: {
    title: (date: string) => `restore from ${date}?`,
    down: 'The platform goes down for a few minutes.',
    setBack:
      "Its databases are set back to this backup: the accounts, the watch history, the lists, the catalog and the portal's settings as they were then. Everything written since is lost.",
    library: "The library's files are not set back.",
    signInAgain: 'Whoever signed in after this backup was made signs in again.',
    another: 'This backup is from another platform. Afterwards, sign in with an account of that platform.',
    anyUnknown: 'Restore although its version is unknown.',
    anyVersion: (version: string) => `Restore although its version, ${version}, cannot be compared with this platform's.`,
    newer: (version: string, platform: string) =>
      `This backup was made by ${version}, which is newer than this platform (${platform}). Update the platform first.`,
    typeName: (name: string) => `type the platform's name, ${name}, to restore`,
  },
  restoring: {
    title: 'restoring',
    down: 'The platform is down while its databases are set back. This takes a few minutes.',
    keep: 'Keep this page open, or come back later.',
    ended: 'The restore has ended. Sign in to see how it went.',
  },
  notByOperator: 'This platform is not run by the operator, so its backups cannot be read from here.',
  couldntLoad: "couldn't load the backups",
  // Said to a screen reader alone, while the answer is on its way.
  loading: 'loading the backups',
} as const;

// Where how leads: the self-hosting guide, where what persists is described.
export const BACKUPS_DOCS = 'https://github.com/zaentrum/zaentrum/blob/main/docs/self-hosting.md#persistence';

// ─── sizes and dates ────────────────────────────────────────────────────────

const oneDecimal = (v: number) => String(Math.round(v * 10) / 10);

// sizeText is a size as the storage page and the alerts write it: in decimal
// units, in MB below 1 GB, then in GB with one decimal and no trailing zero,
// and in TB from 1,000 GB.
export function sizeText(bytes: number): string {
  if (Math.round(bytes / 1e6) < 1000) return `${Math.round(bytes / 1e6)} MB`;
  if (Math.round(bytes / 1e8) / 10 < 1000) return `${oneDecimal(bytes / 1e9)} GB`;
  return `${oneDecimal(bytes / 1e12)} TB`;
}

const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
const two = (n: number) => String(n).padStart(2, '0');

// dateText is a time as the chapter writes dates, “15 November 2026, 00:00”,
// in the browser's time zone. What is no time stays as it is.
export function dateText(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${d.getDate()} ${MONTHS[d.getMonth()]} ${d.getFullYear()}, ${two(d.getHours())}:${two(d.getMinutes())}`;
}

// A set's name is when its backup began, in UTC: 2026-11-15T00-00-05Z.
export function setDateText(name: string): string {
  const m = /^(\d{4}-\d{2}-\d{2})T(\d{2})-(\d{2})-(\d{2})Z$/.exec(name);
  return m ? dateText(`${m[1]}T${m[2]}:${m[3]}:${m[4]}Z`) : name;
}

export const madeText = (set: BackupSet) => (set.madeAt ? dateText(set.madeAt) : setDateText(set.name));

// The server's own words, ended as a sentence, where the chapter's sentence
// goes on behind them.
export function sentence(text: string): string {
  const t = text.trim();
  return !t || /[.!?…]$/.test(t) ? t : `${t}.`;
}

// ─── the schedule ───────────────────────────────────────────────────────────

export type Every = 'daily' | 'twelve' | 'six' | 'weekly' | 'other';

// What the select writes for each choice.
export const CRON: Record<Exclude<Every, 'other'>, string> = {
  daily: '@daily',
  twelve: '0 */12 * * *',
  six: '0 */6 * * *',
  weekly: '@weekly',
};

// The cron schedules that say the same as a choice.
const SAME: Record<string, Exclude<Every, 'other'>> = {
  '@daily': 'daily',
  '@midnight': 'daily',
  '0 0 * * *': 'daily',
  '0 */12 * * *': 'twelve',
  '@every 12h': 'twelve',
  '0 */6 * * *': 'six',
  '@every 6h': 'six',
  '@weekly': 'weekly',
  '0 0 * * 0': 'weekly',
};

export const everyOf = (schedule: string): Every => (Object.hasOwn(SAME, schedule) ? SAME[schedule] : 'other');

// A schedule that names its zone itself: TZ= or CRON_TZ=, the zone, then the
// times.
const OWN_ZONE = /^\s*(?:CRON_TZ|TZ)=(\S+)\s+(.+?)\s*$/;

// timesOf are a schedule's times and the zone they are read in: the schedule's
// own where it names one, else the one the operator reports.
function timesOf(schedule: string, zone = ''): { times: string; zone: string } {
  const own = OWN_ZONE.exec(schedule);
  return own ? { times: own[2], zone: own[1] } : { times: schedule, zone };
}

// A time of day of the schedule's, in its zone: without one, what unzoned says,
// and nothing where it says nothing.
const inZone = (time: string, zone: string, unzoned: string = backupsWords.clustersTime) =>
  [time, zone || unzoned].filter(Boolean).join(', ');

export function scheduleText(schedule: string, timeZone?: string, unzoned?: string): string {
  const { times, zone } = timesOf(schedule, timeZone);
  switch (everyOf(times)) {
    case 'daily':
      return inZone('every day at 00:00', zone, unzoned);
    case 'twelve':
      return 'every 12 hours';
    case 'six':
      return 'every 6 hours';
    case 'weekly':
      return 'every week';
    default:
      // An interval hangs on the run before it, in no zone.
      return times.startsWith('@every') ? times : inZone(times, zone, unzoned);
  }
}

// The schedule that runs: the one the operator names, else the one asked for.
const runsOf = (doc: BackupsDoc): string => doc.runningSchedule || doc.schedule;

// scheduleHintOf is what stands under the field of another schedule: the zone
// the schedule there is read in, its own where it names one.
export const scheduleHintOf = (doc: BackupsDoc): string => {
  const { zone } = timesOf(doc.schedule, doc.timeZone);
  return zone ? backupsWords.settingsDialog.scheduleHintIn(zone) : backupsWords.settingsDialog.scheduleHint;
};

// timeOfDay is the one time of day a schedule runs at, "" where it names none
// or several.
function timeOfDay(schedule: string): string {
  if (everyOf(schedule) === 'daily') return '00:00';
  const m = /^(\d{1,2}) (\d{1,2}) \* \* \*$/.exec(schedule);
  return m && Number(m[1]) < 60 && Number(m[2]) < 24 ? `${two(Number(m[2]))}:${two(Number(m[1]))}` : '';
}

// firstRunText says when the first backup runs, while none has: at the
// schedule's time of day, in its zone or else the cluster's. "" for a schedule
// without one, as when it next runs would depend on the time it is there, and
// where the status says when the next run is: the summary's next backup says
// it then.
export function firstRunText(doc: BackupsDoc): string {
  const { times, zone } = timesOf(runsOf(doc), doc.timeZone);
  const time = doc.state === 'none-yet' && !doc.nextRun ? timeOfDay(times) : '';
  return time ? backupsWords.empty.first(inZone(time, zone)) : '';
}

// ─── the summary and the warnings ───────────────────────────────────────────

export interface SummaryField {
  label: string;
  value: string;
  // detail: the operator's words, which stand under details.
  detail?: string;
}

export function summaryOf(doc: BackupsDoc): SummaryField[] {
  const w = backupsWords;
  const { claim, last } = doc;
  let lastText: string = w.noneYet;
  if (doc.state === 'running') lastText = w.running;
  else if (last) lastText = [dateText(last.at), ...(last.bytes === null ? [] : [sizeText(last.bytes)])].join(' · ');
  const room =
    claim.sizeBytes === null || claim.freeBytes === null ? '' : ` · ${sizeText(claim.sizeBytes)}, ${sizeText(claim.freeBytes)} free`;
  return [
    { label: w.summary.last, value: lastText },
    { label: w.summary.where, value: `claim ${claim.name}${room}` },
    { label: w.summary.schedule, value: scheduleText(runsOf(doc), doc.timeZone) },
    // In the browser's time zone, as every date on the page.
    ...(doc.nextRun ? [{ label: w.summary.next, value: dateText(doc.nextRun) }] : []),
    { label: w.summary.kept, value: `the newest ${doc.retention}` },
    // Nothing says which zone a schedule that waits will be read in.
    ...(runsOf(doc) === doc.schedule ? [] : [{ label: w.summary.waiting, value: scheduleText(doc.schedule, '', '') }]),
    ...(doc.timeZoneRefused ? [{ label: w.summary.timeZone, value: w.refused, detail: doc.timeZoneRefused }] : []),
  ];
}

export interface Warning {
  state: 'error' | 'warning' | 'information';
  text: string;
  action?: 'how' | 'turnOn';
}

const DAY_MS = 24 * 60 * 60 * 1000;

// warningsOf are the banners above the table. portal-api decides what failed
// and what is too old (state), by spec.alerts.backupAgeDays.
export function warningsOf(doc: BackupsDoc, now: number): Warning[] {
  const out: Warning[] = [];
  if (doc.state === 'failed') {
    const reason = sentence(doc.failure?.reason ?? '');
    const good = doc.last ? `The newest good one is from ${dateText(doc.last.at)}.` : '';
    out.push({ state: 'error', text: ['The last backup failed:', reason, good].filter(Boolean).join(' ') });
  }
  if (doc.state === 'old' && doc.last) {
    const days = Math.floor((now - Date.parse(doc.last.at)) / DAY_MS);
    out.push({ state: 'error', text: `No backup for ${days} ${days === 1 ? 'day' : 'days'}. The newest is from ${dateText(doc.last.at)}.` });
  }
  if (doc.claim.withDatabases) out.push({ state: 'warning', text: backupsWords.oneDisk, action: 'how' });
  if (doc.noVolume) out.push({ state: 'information', text: backupsWords.noVolume });
  else if (!doc.enabled) out.push({ state: 'information', text: backupsWords.off, action: 'turnOn' });
  return out;
}

// ─── the table ──────────────────────────────────────────────────────────────

// Newest first: a set's name is the time it began.
export const setsOf = (doc: BackupsDoc): BackupSet[] => [...doc.backups].sort((a, b) => (a.name < b.name ? 1 : a.name > b.name ? -1 : 0));

// underDate is what stands under a set's date.
export function underDate(set: BackupSet): string[] {
  const out: string[] = [];
  if (set.own === false) out.push(backupsWords.fromAnother);
  if (!set.version) out.push(backupsWords.versionUnknown);
  else if (set.restorable === 'not-comparable') out.push(backupsWords.madeBy(set.version));
  return out;
}

// ─── the restore's dialog ───────────────────────────────────────────────────

export interface RestoreDialogText {
  title: string;
  lines: string[];
  // blocked: a newer release made the set, which is never restored; the dialog
  // says to update first and offers no restore.
  blocked: string | null;
  // anyVersion: the checkbox of a set whose version cannot be compared.
  anyVersion: string | null;
}

export function restoreDialogOf(set: BackupSet, platformVersion: string): RestoreDialogText {
  const w = backupsWords.dialog;
  const title = w.title(madeText(set));
  if (set.restorable === 'newer') return { title, lines: [], blocked: w.newer(set.version, platformVersion), anyVersion: null };
  return {
    title,
    lines: [w.down, w.setBack, w.library, w.signInAgain, ...(set.own === false ? [w.another] : [])],
    blocked: null,
    anyVersion: set.restorable === 'not-comparable' ? (set.version ? w.anyVersion(set.version) : w.anyUnknown) : null,
  };
}

// mayRestore: the dialog's restore is on. The name is the platform's to the
// letter, as portal-api takes it.
export function mayRestore(dialog: RestoreDialogText, platform: string, typed: string, anyVersion: boolean): boolean {
  return dialog.blocked === null && typed === platform && (dialog.anyVersion === null || anyVersion);
}

// ─── the last restore ───────────────────────────────────────────────────────

export const restoreRuns = (restore: Restore | null): boolean => restore?.result === 'Stopping' || restore?.result === 'Running';

// restoreToFollow is the request of the restore the page is the restoring page
// for: one that runs, else one asked for that the operator has not taken up,
// which a page opened in that moment would else not know of. "" for none.
export const restoreToFollow = (doc: BackupsDoc): string =>
  restoreRuns(doc.restore) ? doc.restore!.request : (doc.restoreAsked ?? '');

export interface LastRestore {
  text: string;
  // detail: the operator's message, which stands under details.
  detail?: string;
  failed?: boolean;
}

// reasonText is why the operator refused, by the reason of the condition
// Restore; "" where it cannot be told.
function reasonText(doc: BackupsDoc, restore: Restore, set: string): string {
  switch (restore.reason) {
    case 'NewerVersion': {
      const version = doc.backups.find((b) => b.name === set)?.version;
      return version ? `It was made by ${version}, which is newer than this platform (${doc.version}).` : '';
    }
    case 'VersionNotComparable':
      return "Its version cannot be compared with this platform's.";
    case 'NoClaim':
      return "There is no backups' claim to restore from.";
    case 'NotOnClaim':
      return "The backups' claim does not hold it.";
    case 'ClaimUnreadable':
      return "The backups' claim could not be read.";
    case 'Refused':
      return "It did not pass the restore's check.";
    default:
      return '';
  }
}

export function lastRestoreOf(doc: BackupsDoc): LastRestore {
  const restore = doc.restore;
  if (!restore || restoreRuns(restore)) return { text: backupsWords.none };
  const set = restore.request.split('#')[0];
  const from = setDateText(set);
  const detail = restore.message?.trim() || undefined;
  switch (restore.result) {
    case 'Succeeded':
      return { text: restore.finishedAt ? `Restored from ${from}, on ${dateText(restore.finishedAt)}.` : `Restored from ${from}.`, detail };
    case 'Refused': {
      const reason = reasonText(doc, restore, set);
      return {
        text: [`The restore from ${from} was refused:`, reason, 'Nothing was changed.'].filter(Boolean).join(' '),
        detail,
        failed: true,
      };
    }
    case 'Failed':
      // The operator's message, whole: what failed is in it, and it may be
      // several sentences.
      return {
        text: [`The restore from ${from} failed:`, sentence(restore.message ?? ''), 'Restore again.'].filter(Boolean).join(' '),
        failed: true,
      };
    default:
      return { text: backupsWords.none };
  }
}

// ─── following a restore ────────────────────────────────────────────────────

// A restore stops portal-api with the other parts, so the page cannot follow
// it: it asks until portal-api answers again.
export type Answer = { doc: BackupsAnswer } | { error: unknown };

export type Followed = 'restoring' | 'ended' | 'refused' | 'left' | 'unsigned';

// notTaken: portal-api answered, and takes no sign-in of this one's.
const notTaken = (error: unknown): boolean => {
  const { status } = failureOf(error);
  return status === 401 || status === 403;
};

// unanswered: nothing of the platform's came back.
export const unanswered = (answer: Answer): boolean => ('error' in answer ? !notTaken(answer.error) : !answer.doc?.available);

// followed is where the restore asked for (request) stands, by an answer.
// missed: a poll before this one got no answer.
//
// - No answer, or one that is not the platform's: the platform is down or
//   stopping.
// - The sign-in is not taken: it went with what was written since the set was
//   made, or its token has run out, which a renewal tells apart.
// - The operator answers the request with an end: the restore has ended. One it
//   refused changed nothing, and the sign-in stands.
// - The request still waits to be taken up, or a restore runs: restoring.
// - Else portal-api says the request neither waits nor runs: another restore
//   has ended after it, or it is gone. After the platform was away, the restore
//   has ended; while portal-api has answered all along, nothing was restored
//   from here, and the page is left for the backups page.
// - An older portal-api does not say what waits: only another restore that has
//   ended while the platform was away tells.
export function followed(request: string, answer: Answer, missed = false): Followed {
  if ('error' in answer) return notTaken(answer.error) ? 'unsigned' : 'restoring';
  const { doc } = answer;
  // An empty answer, or one of no platform, is none.
  if (!doc?.available) return 'restoring';
  const { restore, restoreAsked } = doc;
  const over = restore?.result === 'Succeeded' || restore?.result === 'Failed' || restore?.result === 'Refused';
  if (restore?.request === request) {
    if (restore.result === 'Refused') return 'refused';
    return over ? 'ended' : 'restoring';
  }
  if (typeof restoreAsked !== 'string') return missed && over ? 'ended' : 'restoring';
  if (restoreAsked === request || restoreRuns(restore)) return 'restoring';
  return missed ? 'ended' : 'left';
}

// mayHaveRestored: a request for a restore that failed may have been taken all
// the same, its answer lost or garbled on the way. Only a refusal of
// portal-api's by name says that nothing was asked for, and not the one for a
// write the cluster may have taken.
export function mayHaveRestored(e: unknown): boolean {
  try {
    const body = JSON.parse(e instanceof Error ? e.message : String(e)) as { error?: unknown; message?: unknown } | null;
    return typeof body?.error !== 'string' || typeof body.message !== 'string' || body.error === 'cluster_unexpected_answer';
  } catch {
    return true;
  }
}

// ─── a backup now, and a reading of the claim ───────────────────────────────

// backupOutcome is what to say of the backup asked for, once the operator has
// answered the request: null while there is nothing to say yet. before is the
// newest good backup when it was asked for. done says whether to stop asking.
export function backupOutcome(doc: BackupsDoc, request: string, before: string): { done: boolean; made?: string; failed?: string } {
  if (doc.request !== request) return { done: false };
  if (doc.state === 'failed') return { done: true, failed: backupsWords.failed(doc.failure?.reason ?? '') };
  // Answered without a new backup: refused, or one that could not be read.
  if (!doc.last || doc.last.name === before) return { done: true };
  // Its size is known once the claim has been read again.
  if (doc.last.bytes === null) return { done: false };
  return { done: true, made: backupsWords.made(sizeText(doc.last.bytes)) };
}

// ─── the settings' dialog ───────────────────────────────────────────────────

export interface SettingsForm {
  enabled: boolean;
  every: Every;
  // schedule: the field of another schedule.
  schedule: string;
  keep: string;
  claim: string;
}

// The claim the platform makes itself, which the field leaves empty.
const OWN_CLAIM = 'backups';

export function settingsFormOf(doc: BackupsDoc): SettingsForm {
  return {
    enabled: doc.enabled,
    every: everyOf(doc.schedule),
    schedule: doc.schedule,
    keep: String(doc.retention),
    claim: doc.claim.name === OWN_CLAIM ? '' : doc.claim.name,
  };
}

// settingsPatch is what save sends to PATCH /backups: what was changed, and
// nothing else. A keep that is no whole number goes as typed, so that
// portal-api refuses it with its sentence.
export function settingsPatch(base: SettingsForm, form: SettingsForm): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  if (form.enabled !== base.enabled) out.enabled = form.enabled;
  const changed = form.every !== base.every || (form.every === 'other' && form.schedule.trim() !== base.schedule);
  if (changed) out.schedule = form.every === 'other' ? form.schedule.trim() : CRON[form.every];
  const keep = form.keep.trim();
  if (keep !== base.keep) out.retention = /^[0-9]+$/.test(keep) ? Number(keep) : keep;
  if (form.claim.trim() !== base.claim) out.claimName = form.claim.trim();
  return out;
}

export type SettingsField = 'schedule' | 'keep' | 'claim';

// The field a refusal of portal-api's belongs under.
const FIELD_OF: Record<string, SettingsField> = {
  backups_schedule_invalid: 'schedule',
  backups_retention_invalid: 'keep',
  backups_claim_invalid: 'claim',
};

// ─── a request that didn't go through ───────────────────────────────────────

export interface Problem {
  message: string;
  // detail: what stands under details.
  detail?: string;
  field?: SettingsField;
}

// problemOf is a failed request as the page shows it. portal-api's refusals
// bring the chapter's sentence and, apart, the cluster's own words, which
// stand under details. Any other failure is told by its cause, and the status
// and the server's text stand under details.
export function problemOf(e: unknown): Problem {
  const text = e instanceof Error ? e.message : String(e);
  const refusal = refusalOf(text);
  if (refusal) return refusal;
  const failure = failureOf(e);
  const cause = causeOf(failure);
  const message = couldntLoadWords.reasons[cause === 'signedOut' ? 'refused' : cause];
  const said = failure.status !== null && !text.startsWith('<') && !text.startsWith('portal-api ') ? text.slice(0, 300) : null;
  const detail = [detailsOf(failure), said].filter(Boolean).join('\n');
  return detail ? { message, detail } : { message };
}

function refusalOf(text: string): Problem | null {
  try {
    const body = JSON.parse(text) as { error?: unknown; message?: unknown; detail?: unknown } | null;
    if (typeof body?.error !== 'string' || typeof body.message !== 'string') return null;
    return {
      message: body.message,
      ...(typeof body.detail === 'string' && body.detail ? { detail: body.detail } : {}),
      ...(Object.hasOwn(FIELD_OF, body.error) ? { field: FIELD_OF[body.error] } : {}),
    };
  } catch {
    return null;
  }
}
