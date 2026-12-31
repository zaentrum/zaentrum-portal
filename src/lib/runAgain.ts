// Running a failed run again from a step (R.C50): what a look answers, what a
// press sends, when it may be pressed and why the button is off. Pure, so
// npm test runs it under node. portal-api: server/internal/api/automationagain.go.
import { refusalOf, type Refusal } from './automations.ts';

export type AgainVersion = 'its-own' | 'now';

// What is chosen. step is null until one is picked: the server's own then, the
// one that failed.
export interface Choice {
  step: string | null;
  version: AgainVersion;
}

// A call made once more that was done, or may have been. cleared stands for all
// the calls of a run inside whose log is gone: it has no command.
export interface Repeated {
  run: string;
  automation: string;
  path: string;
  command?: string;
  at: string;
  result: string;
  cleared?: boolean;
}

export interface Missing {
  run: string;
  automation: string;
  step: string;
  value: string;
}

export interface Look {
  run: string;
  automation: string;
  version: number;
  step: string;
  path: string;
  // The steps it may go on from, the first first.
  steps: string[];
  // Of a frame it goes on inside: the path of the step each of its items and
  // branches goes on at.
  inside?: string[];
  // How many such places there are: inside names the first of them.
  insideTotal?: number;
  repeated: Repeated[];
  missing: Missing[];
  told: string;
  beside?: { id: string; state: string; at: string };
}

// The run that took this one's place, as far as it is known.
export interface Taken {
  id: string;
  state?: string;
  at?: string;
}

export const againPath = (id: string): string => `/automation-runs/${encodeURIComponent(id)}/again`;

export const choiceKey = (c: Choice): string => `${c.version} ${c.step ?? ''}`;

export function lookPath(id: string, c: Choice): string {
  const step = c.step === null ? '' : `&step=${encodeURIComponent(c.step)}`;
  return `${againPath(id)}?version=${c.version}${step}`;
}

// A call whose end nobody knows needs the tick.
export const needsTick = (look: Look): boolean => look.repeated.some((r) => r.result !== 'done');

// The press names what was told. unknown is the server's yes to the repeated
// calls, the done ones too: those stand on the form that is pressed.
export function pressBody(c: Choice, look: Look) {
  return { ...(c.step === null ? {} : { step: c.step }), version: c.version, unknown: look.repeated.length > 0, told: look.told };
}

// look is the answer to what is chosen now, and undefined while it is on its
// way or where there is none.
export function mayPress(of: { look: Look | undefined; ticked: boolean; sending: boolean; taken: boolean }): boolean {
  return !!of.look && !of.sending && !of.taken && (of.ticked || !needsTick(of.look));
}

// The version that runs now, null where none does.
export const currentOf = (doc: { version: number | null; state: string } | null): number | null =>
  doc && (doc.state === 'on' || doc.state === 'paused') ? doc.version : null;

// The one that runs now is set where it differs, else the run's own.
export function defaultVersion(of: number, current: number | null): AgainVersion {
  return current !== null && current !== of ? 'now' : 'its-own';
}

// The id of the step a path ends at: "each:1[3]/copy:1" is of copy.
export const stepOfPath = (path: string): string => path.slice(path.lastIndexOf('/') + 1).split(':')[0];

// The numbers of the items a path stands in, from the outside in: none for a
// branch side by side, which its step names.
export const itemsOfPath = (path: string): number[] => Array.from(path.matchAll(/\[(\d+)\]/g), (m) => Number(m[1]));

export interface CallGroup {
  key: string;
  automation: string;
  step: string;
  calls: Repeated[];
}

// Rows in groups by automation and step, in the order they came.
function bySteps<R extends { automation: string }>(rows: R[], stepOf: (row: R) => string) {
  const groups = new Map<string, { key: string; automation: string; step: string; rows: R[] }>();
  for (const row of rows) {
    const step = stepOf(row);
    const key = `${row.automation} ${step}`;
    const group = groups.get(key) ?? { key, automation: row.automation, step, rows: [] };
    groups.set(key, group);
    group.rows.push(row);
  }
  return [...groups.values()];
}

// The repeated calls in groups by step. In a group those nobody knows the end
// of stand first, so that none waits behind "show more" while one that was done
// is shown. What stands for a cleared log is no call of a group.
export function callGroups(repeated: Repeated[]): CallGroup[] {
  const done = (r: Repeated) => (r.result === 'done' ? 1 : 0);
  return bySteps(
    repeated.filter((r) => !r.cleared),
    (r) => stepOfPath(r.path),
  ).map(({ rows, ...g }) => ({ ...g, calls: [...rows].sort((a, b) => done(a) - done(b)) }));
}

// The runs inside whose logs are cleared, by the step they were inside.
export const clearedGroups = (repeated: Repeated[]) =>
  bySteps(
    repeated.filter((r) => r.cleared),
    (r) => stepOfPath(r.path),
  ).map(({ rows, ...g }) => ({ ...g, runs: rows }));

export const missingGroups = (missing: Missing[]) => bySteps(missing, (m) => m.step).map(({ rows, ...g }) => ({ ...g, values: rows }));

// The steps of the run's own flow that it came to, on its top level, in the
// order they began: what there is to choose from where no look said it.
export function ownSteps(flow: Record<string, unknown> | null | undefined, marks: { step: string; state: string; began: string }[] | undefined): { steps: string[]; step: string } | null {
  const top = Array.isArray(flow?.steps) ? (flow.steps as { id: string; kind: string }[]) : [];
  const came = top.flatMap((s) => (s.kind === 'end' ? [] : (marks?.filter((m) => m.step === s.id) ?? []))).sort((a, b) => Date.parse(a.began) - Date.parse(b.began));
  if (came.length === 0) return null;
  return { steps: came.map((m) => m.step), step: (came.find((m) => m.state === 'failed') ?? came[came.length - 1]).step };
}

// ─── whether it is offered ──────────────────────────────────────────────────

// What the server said of a run again of this run, asked as the page is opened:
// absent where there is none to offer, beside an older server or without
// administrator's rights.
export type Offer = 'absent' | { refusal: Refusal | null };

export function offerOf(e: unknown): Offer {
  const status = (e as { status?: unknown } | null)?.status;
  if (status === 403 || status === 404) return 'absent';
  return { refusal: refusalOf(e) };
}

export function takenOf(refusal: Refusal | null | undefined): Taken | null {
  if (refusal?.code !== 'run-again') return null;
  const { run, state, at } = refusal.values as { run?: string; state?: string; at?: string };
  return run ? { id: run, state, at } : null;
}

// Why run again is off: a newer run took this one's place, the log is gone, or
// the automation is as its state says. Any other refusal is of what is chosen,
// which the form says.
export type Off = { run: Taken } | { log: true } | { state: 'removed' | 'paused' | 'waiting' | 'draft' };

export function offOf(wentOn: Taken | undefined, refusal: Refusal | null, state: string | undefined): Off | null {
  const taken = wentOn ?? takenOf(refusal);
  if (taken) return { run: taken };
  if (refusal?.code === 'log-gone') return { log: true };
  if (refusal?.code === 'removed' || refusal?.code === 'paused') return { state: refusal.code };
  return state === 'removed' || state === 'paused' || state === 'waiting' || state === 'draft' ? { state } : null;
}
