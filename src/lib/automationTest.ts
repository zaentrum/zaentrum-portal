// A test of a flow (R.C51): when it may be asked for, what is typed for its
// input and for a step that wasn't called, what is sent, and what a refusal
// says. Pure, so npm test runs it under node.
import { refusalOf, saidOf, typedValue, type Parameter, type Said } from './automations.ts';
import { reasonWord, type ShownText, type StepRow, type Take } from './automationRuns.ts';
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

// A value as one text, whatever the order its fields were written in.
const canon = (v: unknown): string => JSON.stringify(v, (_, x: unknown) => (isMap(x) ? Object.fromEntries(Object.entries(x).sort(([a], [b]) => (a < b ? -1 : 1))) : x));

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

// What a step is by the server's own measure (sameStep): two flows call the
// same thing with a step of one id.
export interface Same {
  kind: string;
  command: string;
  flow: string;
  fact: string;
}

export const sameOf = (entry: M): Same => ({ kind: str(own(entry, 'kind')), command: str(own(entry, 'command')), flow: str(own(entry, 'flow')), fact: str(own(entry, 'fact')) });

export const sameStep = (a: Same, b: Same): boolean => a.kind === b.kind && a.command === b.command && a.flow === b.flow && a.fact === b.fact;

export interface HeldAnswer {
  // The step it was typed for.
  of: Same;
  // What stands in its fields.
  typed: Record<string, string>;
  // What is sent for the step; null where nothing is, and of a script, whose
  // calls are put together as they are sent.
  wire: string | null;
  // What is typed can't be sent.
  wrong: boolean;
  // Of a script: the test and the time its calls were typed at.
  at?: { run: string; path: string };
  // The typed calls that couldn't be sent, and with which past run.
  unsent?: { past: string; calls: number[] };
}

// The exits a step of a kind may end by in place of an answer, and 'call' for
// what a script asks for (the server's typedAnswer.of).
export function exitsOf(kind: string): string[] {
  if (kind === 'action' || kind === 'flow' || kind === 'call') return ['failed', 'late'];
  if (kind === 'ask') return ['yes', 'no', 'late'];
  if (kind === 'wait') return ['late'];
  return kind === 'model' ? ['failed'] : [];
}

// Why a call fails that its service answered, or didn't.
export const REASONS = ['refused', 'no-answer', 'selection-changed', 'answer-too-large'];

const exitWire = (exit: string, reason: string) => JSON.stringify(exit === 'failed' ? { exit, reason: reason || REASONS[0] } : { exit });

const faulty = (text: string) => text.trim() !== '' && !parsedJSON(text);

// An answer typed as JSON, or the exit chosen in its place.
export function jsonAnswer(of: Same, typed: Record<string, string>): HeldAnswer {
  const { text = '', exit = '', reason = '' } = typed;
  if (exit) return { of, typed, wire: exitWire(exit, reason), wrong: false };
  return { of, typed, wire: text.trim() === '' || faulty(text) ? null : `{"answer":${text}}`, wrong: faulty(text) };
}

// A fact's field among what stands in an answer's fields: its path may be any.
export const fieldKey = (path: string): string => `=${path}`;

// The answer of a wait for a fact, by the fact's fields: what is left empty is
// no part of it.
export function factAnswer(of: Same, fields: PaletteField[], typed: Record<string, string>): HeldAnswer {
  if (typed.exit) return { of, typed, wire: exitWire(typed.exit, ''), wrong: false };
  const out: Tree = new Map();
  let wrong = false;
  for (const field of fields) {
    const raw = fieldRaw(field, typed[fieldKey(field.path)] ?? '');
    if (raw === null) wrong = true;
    else if (raw !== undefined) put(out, field.path.split('.'), raw);
  }
  return { of, typed, wire: wrong || out.size === 0 ? null : `{"answer":${written(out)}}`, wrong };
}

// What stands in the fields of one call of a script, by its place.
export const callTyped = (typed: Record<string, string>, index: number) => ({
  text: typed[`${index}.text`] ?? '',
  exit: typed[`${index}.exit`] ?? '',
  reason: typed[`${index}.reason`] ?? '',
});

// The places of the calls something was typed for, or an exit chosen.
export function typedCalls(typed: Record<string, string>): number[] {
  const places = new Set(Object.keys(typed).map((key) => Number(key.split('.')[0])));
  return [...places].filter((i) => Number.isInteger(i) && (callTyped(typed, i).exit !== '' || callTyped(typed, i).text.trim() !== '')).sort((a, b) => a - b);
}

export function callsAnswer(of: Same, typed: Record<string, string>, at: { run: string; path: string }): HeldAnswer {
  const wrong = typedCalls(typed).some((i) => !callTyped(typed, i).exit && faulty(callTyped(typed, i).text));
  return { of, typed, wire: null, wrong, at };
}

const uncalled = (row: StepRow) => row.state === 'not-called' || !!row.answerFrom;

// The rows of the calls a script asked for at one time, in its order. rows are
// the newest first. unmade: those a test didn't make, which alone are counted
// where an answer is typed.
export const askedRows = (rows: StepRow[], unmade: boolean): StepRow[] => rows.filter((r) => r.asked && (!unmade || uncalled(r))).reverse();

// The text a row has, null where only its beginning is here.
const wholeText = (t: ShownText | undefined): string | null => (t?.cut ? null : (t?.text ?? ''));

// A script's typed calls as they are sent. They are taken in their order, so a
// call before a typed one is sent with the answer of the past run chosen now:
// that of the same command, asked with the same inputs, that no call before it
// took. Where one of them isn't there whole, what stands after it is not sent,
// and is named as unsent.
export function callsWire(typed: Record<string, string>, asked: StepRow[], past: StepRow[]): { wire: string | null; unsent: number[] } {
  const given = typedCalls(typed);
  const calls: string[] = [];
  const used = new Set<StepRow>();
  for (let i = 0; i <= (given.at(-1) ?? -1); i++) {
    if (given.includes(i)) {
      const c = callTyped(typed, i);
      calls.push(c.exit ? exitWire(c.exit, c.reason) : `{"answer":${c.text}}`);
      continue;
    }
    const ask = asked[i];
    const inputs = ask ? wholeText(ask.given) : null;
    const was = inputs === null ? undefined : past.find((p) => !used.has(p) && p.kind === ask.kind && p.command === ask.command && wholeText(p.given) === inputs);
    if (!was || was.state !== 'done' || !was.answer || was.answer.cut || !parsedJSON(was.answer.text)) break;
    used.add(was);
    calls.push(`{"answer":${was.answer.text}}`);
  }
  return { wire: calls.length ? `{"calls":[${calls.join(',')}]}` : null, unsent: given.filter((i) => i >= calls.length) };
}

// ─── which field a step's row has ────────────────────────────────────────────

export type Answerable =
  | { form: 'exit'; of: Same }
  | { form: 'json'; of: Same }
  // given: what the wait was given, '' where only its beginning is here.
  | { form: 'fact'; of: Same; given: string }
  | { form: 'call'; of: Same; index: number };

// What may be typed at a row: at a step that wasn't called or whose answer was
// taken. rows are those of the same time the step began, the newest first, and
// place is the row's among them.
export function answerable(rows: StepRow[], place: number, definition: Definition | null): Answerable | null {
  const row = rows[place];
  const entry = row && definition ? entryOfID(definition, row.step) : null;
  if (!entry || entry.start || !uncalled(row)) return null;
  const of = sameOf(entry.entry);
  if (of.kind === 'script') return row.asked ? { form: 'call', of, index: askedRows(rows, true).indexOf(row) } : null;
  if (row.asked || row.kind === 'plan') return null;
  if (of.kind === 'ask') return { form: 'exit', of };
  if (of.kind === 'wait') return of.fact ? { form: 'fact', of, given: wholeText(row.given) ?? '' } : null;
  return of.kind === 'action' || of.kind === 'flow' || of.kind === 'model' ? { form: 'json', of } : null;
}

// ─── what a wait waits for ───────────────────────────────────────────────────

const oneOf = (is: unknown, want: unknown): boolean => {
  const have = Array.isArray(is) ? is : [is];
  const wanted = Array.isArray(want) ? want : [want];
  return have.some((h) => h !== null && h !== undefined && wanted.some((w) => w !== null && canon(h) === canon(w)));
};

// The paths of a wait's where that a typed answer doesn't meet, by the server's
// measure (facts.go, meets). given is what the wait was given.
export function unmet(given: string, wire: string | null): string[] {
  const where = (parsedJSON(given)?.v as { where?: unknown } | undefined)?.where;
  const body = wire === null ? undefined : (parsedJSON(wire)?.v as { answer?: unknown }).answer;
  if (!isMap(where) || body === undefined) return [];
  return Object.entries(where)
    .filter(([path, want]) => !oneOf(at(body, path.split('.')), want))
    .map(([path]) => path);
}

// ─── the steps that are gone ─────────────────────────────────────────────────

const holds = (a: HeldAnswer) => Object.values(a.typed).some((v) => v !== '');

// The answers of steps the flow doesn't have any more, or has as another step
// by the server's measure.
export function goneAnswers(answers: Record<string, HeldAnswer>, definition: Definition | null): string[] {
  return Object.keys(answers).filter((id) => {
    const entry = definition ? entryOfID(definition, id) : null;
    return !entry || entry.start || !sameStep(sameOf(entry.entry), answers[id].of);
  });
}

// How many of those hold something a person typed.
export const droppedCount = (answers: Record<string, HeldAnswer>, gone: string[]): number => gone.filter((id) => holds(answers[id])).length;

// The steps of the flow whose typed answer has a fault: while there is one,
// nothing is tested.
export function wrongAnswers(answers: Record<string, HeldAnswer>, definition: Definition | null): string[] {
  const gone = new Set(goneAnswers(answers, definition));
  return Object.keys(answers).filter((id) => answers[id].wrong && !gone.has(id));
}

// What is sent of the answers, of the steps of the flow that is tested, and the
// calls of each script that can't be. past: the past run chosen now. read
// answers the rows of one time of a run, the newest first.
export async function answersToSend(
  answers: Record<string, HeldAnswer>,
  definition: Definition | null,
  past: string | undefined,
  read: (run: string, path: string) => Promise<StepRow[]>,
): Promise<{ sent: [string, string][]; unsent: Record<string, number[]> }> {
  const gone = new Set(goneAnswers(answers, definition));
  const sent: [string, string][] = [];
  const unsent: Record<string, number[]> = {};
  for (const [id, a] of Object.entries(answers)) {
    if (gone.has(id)) continue;
    if (a.of.kind !== 'script') {
      if (a.wire !== null) sent.push([id, a.wire]);
      continue;
    }
    const given = typedCalls(a.typed);
    if (given.length === 0 || !a.at) continue;
    // Only a call before a typed one that nothing was typed for is looked up.
    const earlier = past !== undefined && given.at(-1)! >= given.length;
    const asked = earlier ? askedRows(await read(a.at.run, a.at.path), true) : [];
    const before = earlier ? askedRows(await read(past, a.at.path), false) : [];
    const calls = callsWire(a.typed, asked, before);
    if (calls.wire !== null) sent.push([id, calls.wire]);
    if (calls.unsent.length) unsent[id] = calls.unsent;
  }
  return { sent, unsent };
}

// The scripts whose unsent calls weren't said yet, with this past run: they are
// said before anything is sent without them.
export const untold = (answers: Record<string, HeldAnswer>, unsent: Record<string, number[]>, past: string | undefined): string[] =>
  Object.keys(unsent).filter((id) => JSON.stringify(answers[id]?.unsent) !== JSON.stringify({ past: past ?? '', calls: unsent[id] }));

// Whether the field of a typed answer holds the very answer the row has, which
// then stands in the field alone.
export function holdsAnswer(held: HeldAnswer | undefined, row: StepRow): boolean {
  if (!held || row.answerFrom !== 'typed') return false;
  if (held.of.kind === 'ask') return !!row.exit && held.typed.exit === row.exit;
  const said = row.answer && !row.answer.cut ? parsedJSON(row.answer.text) : null;
  if (!said) return false;
  const typed =
    held.of.kind === 'script'
      ? typedCalls(held.typed).map((i) => parsedJSON(callTyped(held.typed, i).exit ? '' : callTyped(held.typed, i).text))
      : [held.wire === null ? null : parsedJSON(held.wire)];
  return typed.some((t) => {
    const value = held.of.kind === 'script' ? t?.v : (t?.v as { answer?: unknown } | undefined)?.answer;
    return value !== undefined && canon(value) === canon(said.v);
  });
}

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
