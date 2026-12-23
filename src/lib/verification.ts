import type { BadgeTone } from '@nalet/design-system';
import type { OperatorVerification, VerificationCheck } from './api';

// The platform checking itself, worded for the console.
//
// After every update the operator runs the platform's checks as a Job and
// records how it went; between updates an administrator may ask for a run.
// The console shows the record and asks — it runs nothing and judges nothing.
// What it has to get right is the reading: "never" is not a run of zero
// checks, and a request waiting is not the run that answers it.

// Results a run reports, in the operator's words. Anything else is shown as
// written: a result this build has not heard of is still the operator's.
export const RESULT_PASSED = 'Passed';
export const RESULT_FAILED = 'Failed';
export const RESULT_RUNNING = 'Running';
export const RESULT_SKIPPED = 'Skipped';
export const RESULT_ERROR = 'Error';

// verificationTone colours a result. Failed and Error are both amber: the
// design system has no red, and both want an administrator's attention.
export function verificationTone(result: string | null | undefined): BadgeTone {
  switch (result) {
    case RESULT_PASSED:
      return 'green';
    case RESULT_RUNNING:
      return 'blue';
    case RESULT_FAILED:
    case RESULT_ERROR:
      return 'amber';
    default:
      return 'neutral';
  }
}

// verificationLabel words a result for its badge: lower case like every badge
// in the console, "never" when no run was reported — and "unknown" when the
// record could not be read, which is not the same as there being none.
export function verificationLabel(v: Pick<OperatorVerification, 'result' | 'note'> | undefined): string {
  const r = (v?.result ?? '').trim();
  if (r) return r.toLowerCase();
  return v?.note ? 'unknown' : 'never';
}

// verificationBusy: a run is in progress, or a request waits for one. Asking
// again changes nothing then — the server joins a request that waits — so the
// button waits too.
export function verificationBusy(v: OperatorVerification | undefined): boolean {
  return !!v && (!!v.pendingRequest || v.result === RESULT_RUNNING);
}

// NOT_STARTED_AFTER_MS: how long a request may wait, with no run in progress,
// before the console says that none started.
export const NOT_STARTED_AFTER_MS = 10 * 60_000;

export const WAITING_REQUESTED = 'requested';
export const WAITING_QUEUED = 'queued';
export const WAITING_NOT_STARTED = 'not started';

// verificationWaiting says where a request stands that no run has answered:
// queued behind the run in progress, requested, or not started — where the
// operator reports nothing of verification, as one older than it does, or
// where nothing has started for ten minutes. '' when none waits.
export function verificationWaiting(v: OperatorVerification | undefined, now: number): string {
  if (!v?.enabled || !v.pendingRequest) return '';
  if (v.result === RESULT_RUNNING) return WAITING_QUEUED;
  if (!v.result && !v.condition) return WAITING_NOT_STARTED;
  const asked = Date.parse(v.pendingSince ?? '');
  return now - asked >= NOT_STARTED_AFTER_MS ? WAITING_NOT_STARTED : WAITING_REQUESTED;
}

// isAnswered: the run that answers request has ended. It is the run carrying
// the request's own token — not whichever run happens to be newest.
export function isAnswered(v: OperatorVerification | undefined, request: string): boolean {
  return !!v && !!request && v.request === request && !!v.result && v.result !== RESULT_RUNNING;
}

// counted: a run has ended, so its counts mean something. Never, and a run
// still in progress, have counted nothing — a row of zeros would say that
// checks ran.
const counted = (v: OperatorVerification | undefined): v is OperatorVerification =>
  !!v?.result && v.result !== RESULT_RUNNING;

// The names of a run's facts.
export const verificationWords = {
  passed: 'passed',
  failed: 'failed',
  warned: 'warned',
  skipped: 'skipped',
  trigger: 'trigger',
  version: 'version',
} as const;

const fact = (name: string, value: string | number) => ({ id: name, name, value: String(value) });

// verificationCounts is what a run counted, each count by its name. None
// when nothing has been counted.
export function verificationCounts(v: OperatorVerification | undefined) {
  if (!counted(v)) return [];
  const w = verificationWords;
  return [fact(w.passed, v.passed ?? 0), fact(w.failed, v.failed ?? 0), fact(w.warned, v.warned ?? 0), fact(w.skipped, v.skipped ?? 0)];
}

// verificationOrigin is what the run came after, and the version it checked.
export function verificationOrigin(v: OperatorVerification | undefined) {
  if (!v?.result) return [];
  const trigger = (v.trigger ?? '').trim();
  const version = (v.version ?? '').trim();
  return [
    ...(trigger ? [fact(verificationWords.trigger, trigger)] : []),
    ...(version ? [fact(verificationWords.version, version)] : []),
  ];
}

// verificationAttention is what needs a reader: the failed checks first, then
// the warnings. ok and skip are counted, not listed.
export function verificationAttention(v: OperatorVerification | undefined): VerificationCheck[] {
  const checks = v?.checks ?? [];
  return [...checks.filter((c) => c.status === 'fail'), ...checks.filter((c) => c.status === 'warn')];
}

// since says how long ago an RFC 3339 time was, in short words: "just now",
// "40 s ago", "3 min ago", "5 h ago", "4 d ago". '' for a time it cannot read;
// a time ahead of this browser's clock is "just now", not a negative age.
export function since(iso: string | undefined, now: number): string {
  if (!iso) return '';
  const t = Date.parse(iso);
  if (Number.isNaN(t)) return '';
  const s = Math.max(0, Math.round((now - t) / 1000));
  if (s < 10) return 'just now';
  if (s < 60) return `${s} s ago`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m} min ago`;
  const h = Math.floor(m / 60);
  if (h < 48) return `${h} h ago`;
  return `${Math.floor(h / 24)} d ago`;
}

// verificationDetails is what the operator said of the record, which stands
// under details: why it could not be read, else the run's message, and the
// Verified condition. '' when it said neither. A run that waits has none: its
// message is of the run before.
export function verificationDetails(v: OperatorVerification): string {
  const said = v.note || (v.pendingRequest ? '' : (v.message ?? '').trim());
  const c = v.condition;
  const condition = c?.status
    ? `Verified ${c.status}${c.reason ? ` (${c.reason})` : ''}${c.lastTransitionTime ? ` since ${c.lastTransitionTime}` : ''}`
    : '';
  return [said, condition].filter(Boolean).join('\n');
}

// verificationFinished is the toolbar's line once a run this console asked
// for has ended. What the run said is in the card's details.
export function verificationFinished(v: OperatorVerification): string {
  return `verification ${verificationLabel(v)}`;
}
