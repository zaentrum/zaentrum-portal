// A test of a flow (R.C51): when it may be asked for, what is typed for its
// input and for a step that wasn't called, what is sent, and what a refusal
// says. Pure, so npm test runs it under node.
import { refusalOf, saidOf, typedValue, type Parameter, type Said } from './automations.ts';
import { reasonWord, type StepRow, type Take } from './automationRuns.ts';
import { problemWord, words } from './automationsWords.ts';
import { entries, own, str, type Definition, type M } from './flow/form.ts';
import { fieldsOfFact } from './factForm.ts';
import type { PaletteFact, PaletteField } from './palette.ts';
import { entryOfID } from './steps.ts';

// ─── when ────────────────────────────────────────────────────────────────────

// Off with a fault in the code, in a new and empty flow, and while a form holds
// what the flow didn't take, as what is tested is what is seen. On with
// problems.
export const testOff = (s: { fault: boolean; blank: boolean; untaken: number }): boolean => s.fault || s.blank || s.untaken > 0;

// The server takes a test by POST alone: it answers a read of the address with
// 405, and one that has no test with 404.
export const testsAt = (error: unknown): boolean => (error as { status?: unknown } | null)?.status === 405;

// The kinds of start no run begins by yet.
const NOT_YET = ['measured', 'point'];

export interface TestStart {
  id: string;
  title: string;
  kind: string;
  takes: Take[];
  // Of a start by a fact: the fact's name.
  fact: string;
}

export function testStarts(d: Definition | null): TestStart[] {
  return entries(own(d, 'starts'))
    .filter((s) => str(own(s, 'kind')) !== '' && !NOT_YET.includes(str(own(s, 'kind'))))
    .map((s) => ({
      id: str(own(s, 'id')),
      title: str(own(s, 'title')) || str(own(s, 'id')),
      kind: str(own(s, 'kind')),
      takes: entries(own(s, 'takes')) as unknown as Take[],
      fact: str(own(s, 'fact')),
    }));
}

// ─── fields ──────────────────────────────────────────────────────────────────

const isMap = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v);

export function parsedJSON(text: string): { v: unknown } | null {
  try {
    return { v: JSON.parse(text) };
  } catch {
    return null;
  }
}

// An object as JSON, each value as the JSON text it already is: what was typed
// is sent as it was typed, a long number with all of its digits.
type Tree = Map<string, string | Tree>;

const written = (of: Tree): string => `{${[...of].map(([name, v]) => `${JSON.stringify(name)}:${typeof v === 'string' ? v : written(v)}`).join(',')}}`;

const treeOf = (v: unknown): Tree => new Map(isMap(v) ? Object.entries(v).map(([name, x]) => [name, isMap(x) ? treeOf(x) : JSON.stringify(x)]) : []);

// raw null takes the value away, and with it what would be left empty.
function put(tree: Tree, path: string[], raw: string | null): void {
  const [name, ...rest] = path;
  if (rest.length === 0) {
    if (raw === null) tree.delete(name);
    else tree.set(name, raw);
    return;
  }
  let within = tree.get(name);
  if (!(within instanceof Map)) {
    if (raw === null) return;
    tree.set(name, (within = new Map()));
  }
  put(within, rest, raw);
  if (within.size === 0) tree.delete(name);
}

const at = (v: unknown, path: string[]): unknown => path.reduce<unknown>((x, name) => (isMap(x) && Object.hasOwn(x, name) ? x[name] : undefined), v);

// What a field starts with where the schema brings an example.
export function fieldText(field: PaletteField, example: unknown): string {
  const v = at(example, field.path.split('.'));
  if (v === undefined) return '';
  if (field.values?.length) return JSON.stringify(v);
  return typeof v === 'string' ? v : JSON.stringify(v);
}

// A field's typed text as JSON; undefined where nothing is typed, null where
// what is typed is no value of the field's type.
export function fieldRaw(field: PaletteField, typed: string): string | null | undefined {
  if (typed === '') return undefined;
  if (field.values?.length || field.type === 'bool') return typed;
  if (field.type === 'string') return JSON.stringify(typed);
  if (field.type === 'int') return /^-?(0|[1-9]\d*)$/.test(typed.trim()) ? typed.trim() : null;
  if (field.type === 'number') return /^-?(0|[1-9]\d*)(\.\d+)?([eE][+-]?\d+)?$/.test(typed.trim()) ? typed.trim() : null;
  const read = parsedJSON(typed);
  if (!read || (field.type === 'list' && !Array.isArray(read.v)) || (field.type === 'map' && !isMap(read.v))) return null;
  return typed;
}

// ─── the typed input ─────────────────────────────────────────────────────────

// What a failure gives the start it makes.
export const FAILURE_FIELDS = ['run', 'automation', 'reason', 'step', 'ended'] as const;
// The one field of a fact whose fields aren't known.
export const BODY = 'body';

// Two starts may take the same name, each its own.
export const slot = (start: TestStart, name: string): string => `${start.id}/${name}`;

// What a take's value starts as: its default; off for a yes or no without one;
// else nothing, which has to be given.
export const takeText = (t: Take): string => (t.default !== undefined ? String(t.default) : t.type === 'bool' ? 'false' : '');
export const takeRead = (t: Take, typed: string): unknown => (t.type === 'bool' ? typed === 'true' : typedValue(t as Parameter, typed));

export const bodyText = (fact: PaletteFact | undefined): string => (fact?.example === undefined ? '{}' : JSON.stringify(fact.example, null, 2));

// The input that was typed for a start, as JSON. null while a value is missing
// or can't be taken; undefined of a start that gives nothing.
export function typedInput(start: TestStart, fact: PaletteFact | undefined, typed: Record<string, string>): string | null | undefined {
  const of = (name: string) => typed[slot(start, name)];
  if (start.kind === 'schedule') return undefined;
  if (start.kind === 'hand' || start.kind === 'flow') {
    const out: Tree = new Map();
    for (const t of start.takes) {
      const value = of(t.name) ?? takeText(t);
      if ((t.default === undefined && value === '') || takeRead(t, value) === null) return null;
      // A default that was left alone is the server's to fill in.
      if (t.default === undefined || value !== String(t.default)) out.set(t.name, JSON.stringify(takeRead(t, value)));
    }
    return written(out);
  }
  if (start.kind === 'failed') {
    return written(new Map(FAILURE_FIELDS.flatMap((name) => (of(name) ? [[name, JSON.stringify(of(name))] as const] : []))));
  }
  const fields = fieldsOfFact(fact);
  if (fields.length === 0) {
    const text = of(BODY) ?? bodyText(fact);
    return isMap(parsedJSON(text)?.v) ? text : null;
  }
  const out = treeOf(fact?.example);
  for (const field of fields) {
    const text = of(field.path);
    // What was left alone stays as the example has it.
    if (text === undefined) continue;
    const raw = fieldRaw(field, text);
    if (raw === null) return null;
    put(out, field.path.split('.'), raw ?? null);
  }
  return written(out);
}

// ─── the typed answers ───────────────────────────────────────────────────────

export interface HeldAnswer {
  // The kind of the step it was typed for.
  kind: string;
  // What stands in its fields.
  typed: Record<string, string>;
  // What is sent for the step; null where nothing is.
  wire: string | null;
  // What is typed can't be sent.
  wrong: boolean;
}

export const exitAnswer = (exit: string): HeldAnswer => ({ kind: 'ask', typed: { exit }, wire: exit ? JSON.stringify({ exit }) : null, wrong: false });

// An answer typed as JSON.
export function jsonAnswer(kind: string, text: string): HeldAnswer {
  const empty = text.trim() === '';
  const wrong = !empty && !parsedJSON(text);
  return { kind, typed: { text }, wire: empty || wrong ? null : `{"answer":${text}}`, wrong };
}

// The answer of a wait for a fact, by the fact's fields: what is left empty is
// no part of it.
export function factAnswer(fields: PaletteField[], typed: Record<string, string>): HeldAnswer {
  const out: Tree = new Map();
  let wrong = false;
  for (const field of fields) {
    const raw = fieldRaw(field, typed[field.path] ?? '');
    if (raw === null) wrong = true;
    else if (raw !== undefined) put(out, field.path.split('.'), raw);
  }
  return { kind: 'wait', typed, wire: wrong || out.size === 0 ? null : `{"answer":${written(out)}}`, wrong };
}

// A call a script asked for that wasn't made, in the order it asked. shown is
// its answer as the test has it, where that is whole.
export interface Ask {
  shown: string | null;
}

export function shownWire(row: StepRow): string | null {
  if (!row.answerFrom) return null;
  if (row.state === 'failed') return JSON.stringify(row.exit === 'late' ? { exit: 'late' } : { exit: 'failed', reason: row.reason });
  return row.answer && !row.answer.cut && parsedJSON(row.answer.text) ? `{"answer":${row.answer.text}}` : null;
}

// The answers of a script's calls, by their place. A call before a typed one
// is sent with the answer the test has, as they are taken in their order; where
// that can't be had, what stands after it is not sent.
export function callsAnswer(asks: Ask[], typed: Record<string, string>): HeldAnswer {
  const given = Object.entries(typed).filter(([, text]) => text.trim() !== '');
  const wrong = given.some(([, text]) => !parsedJSON(text));
  const last = Math.max(-1, ...given.map(([i]) => Number(i)));
  const calls: string[] = [];
  for (let i = 0; i <= last; i++) {
    const text = typed[i] ?? '';
    const one = text.trim() ? `{"answer":${text}}` : (asks[i]?.shown ?? null);
    if (one === null) break;
    calls.push(one);
  }
  return { kind: 'script', typed, wire: wrong || calls.length === 0 ? null : `{"calls":[${calls.join(',')}]}`, wrong };
}

// ─── which field a step's row has ────────────────────────────────────────────

const uncalled = (row: StepRow) => row.state === 'not-called' || !!row.answerFrom;

export type Answerable =
  | { form: 'exit' }
  | { form: 'json'; kind: string }
  | { form: 'fact'; fact: string; given: string }
  | { form: 'call'; index: number; asks: Ask[] };

// What may be typed at a row: at a step that wasn't called or whose answer was
// taken. rows are those of the same time the step began, the newest first, and
// place is the row's among them.
export function answerable(rows: StepRow[], place: number, definition: Definition | null): Answerable | null {
  const row = rows[place];
  const entry = row && definition ? entryOfID(definition, row.step) : null;
  if (!entry || entry.start || !uncalled(row)) return null;
  const kind = str(own(entry.entry, 'kind'));
  if (kind === 'script') {
    if (!row.asked) return null;
    // The calls in the order the script asked: the oldest first.
    const asked = rows.map((r, i) => ({ r, i })).filter(({ r }) => r.asked && uncalled(r)).reverse();
    return { form: 'call', index: asked.findIndex(({ i }) => i === place), asks: asked.map(({ r }) => ({ shown: shownWire(r) })) };
  }
  if (row.asked || row.kind === 'plan') return null;
  if (kind === 'ask') return { form: 'exit' };
  if (kind === 'wait') {
    const fact = str(own(entry.entry, 'fact'));
    return fact ? { form: 'fact', fact, given: row.given?.text ?? '' } : null;
  }
  return kind === 'action' || kind === 'flow' || kind === 'model' ? { form: 'json', kind } : null;
}

// ─── the steps that are gone ─────────────────────────────────────────────────

const holds = (a: HeldAnswer) => Object.values(a.typed).some((v) => v !== '');

// The answers of steps the flow doesn't have any more, or has of another kind.
export function goneAnswers(answers: Record<string, HeldAnswer>, definition: Definition | null): string[] {
  return Object.keys(answers).filter((id) => {
    const entry = definition ? entryOfID(definition, id) : null;
    return !entry || entry.start || str(own(entry.entry as M, 'kind')) !== answers[id].kind;
  });
}

// How many of those hold something a person typed.
export const droppedCount = (answers: Record<string, HeldAnswer>, gone: string[]): number => gone.filter((id) => holds(answers[id])).length;

// What is sent of the answers: of the steps of the flow that is tested.
export function sentAnswers(answers: Record<string, HeldAnswer>, definition: Definition | null): [string, string][] {
  const gone = new Set(goneAnswers(answers, definition));
  return Object.entries(answers).flatMap(([id, a]) => (a.wire !== null && !gone.has(id) ? [[id, a.wire] as [string, string]] : []));
}

export const wrongAnswers = (answers: Record<string, HeldAnswer>, definition: Definition | null): boolean => {
  const gone = new Set(goneAnswers(answers, definition));
  return Object.entries(answers).some(([id, a]) => a.wrong && !gone.has(id));
};

// ─── what is sent ────────────────────────────────────────────────────────────

// The draft by the revision the page shows, or a version by its number.
export type Target = { revision: number } | { version: number };

export interface Asking {
  target: Target;
  // Left out where there is only one.
  start?: string;
  // Typed, as JSON, or that of a past run.
  input?: string;
  run?: string;
  answers: [string, string][];
}

export function testBody({ target, start, input, run, answers }: Asking): string {
  const out: Tree = new Map(Object.entries(target).map(([name, n]) => [name, String(n)]));
  if (start) out.set('start', JSON.stringify(start));
  if (run) out.set('run', JSON.stringify(run));
  else if (input !== undefined) out.set('input', input);
  if (answers.length) out.set('answers', new Map(answers));
  return written(out);
}

// ─── refusals ────────────────────────────────────────────────────────────────

export interface TestSaid extends Said {
  // The test of one's own that goes on.
  going?: string;
}

const failed = () => `${words.test.test}: ${words.runFailed}`;

// A refusal of a test in the words of the pages; what has none is the test that
// failed, with the code under details.
export function testSaid(error: unknown, definition: Definition | null): TestSaid {
  const r = refusalOf(error);
  if (!r) return { message: failed(), detail: (error as { message?: string } | null)?.message };
  const said = saidOf(words.test.test, r);
  const v = r.values;
  const say = (message: string): TestSaid => ({ message, detail: said.detail });
  // A value of a step, or of the input, by its name.
  const of = (word: string) => {
    if (typeof v.step === 'string') {
      const entry = definition ? entryOfID(definition, v.step) : null;
      return say(`${(entry && str(own(entry.entry, 'title'))) || v.step}: ${word}`);
    }
    return say(typeof v.input === 'string' ? `${v.input}: ${word}` : word);
  };
  switch (r.code) {
    case 'test-goes-on':
      return { ...say(words.test.goesOn), going: typeof v.id === 'string' ? v.id : undefined };
    case 'tests-full':
      return say(words.test.full);
    case 'too-large':
      return say(words.test.tooLarge);
    case 'cut':
      return say(`${words.run.again.log}: ${words.run.again.cleared}`);
    case 'fault':
      return say(`${words.reasonLine(Number(v.line))}: ${words.fault[String(v.code)] ?? String(v.code)}`);
    case 'no-start':
    case 'start-needed':
      return say(problemWord('no-start'));
    case 'no-draft':
      return say(words.edit.changed);
    case 'value':
      return v.input === 'where' ? say(words.test.where) : of(said.message);
    case 'value-missing':
      return of(words.problem.missing);
    case 'not-declared':
      return of(reasonWord('not-declared'));
    case 'changed-meanwhile':
    case 'automations-off':
    case 'removed':
    case 'no-run':
      return say(said.message);
    default:
      return say(failed());
  }
}
