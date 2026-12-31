// A value from before (R.C46): what the button in a field lists, of the start,
// the parameters, the steps before and the run, by the paths their declarations
// name. What may stand there is found by the check itself: each one is tried in
// the field, and one the check says anything of is not listed. Pure, so npm test
// runs it under node.
import { words } from './automationsWords.ts';
import { trial, type Installation } from './flow/check.ts';
import { exitsOf } from './flow/drawing.ts';
import { clone, entries, own, seg, str, type Definition, type M } from './flow/form.ts';
import { Graph, reached, type Place } from './flow/graph.ts';
import { installationOf, type Palette, type PaletteCommand, type PaletteFact, type PaletteOutput } from './palette.ts';
import { answerKey, MOST_PATHS, pathsOf, type Answers } from './runValues.ts';

export interface Given {
  group: 'start' | 'parameters' | 'steps' | 'run';
  // of: the step's title or id, "item" for a column of an each's item, "" for
  // the start's, a parameter's, the run's, the item itself and its number.
  of: string;
  // label: the path's label, or the parameter's.
  label: string;
  // value: as it is written into the field.
  value: string;
}

const SEGMENT = /^[A-Za-z0-9_-]+$/;
const path = (p: string) => p.split('.').every((s) => SEGMENT.test(s));

// The each the step stands in, the nearest one; "" outside of any.
function eachOf(g: Graph, here: Place[]): string {
  return here.map((p) => p.level.frame).find((f) => f !== '' && own(g.at.get(f)!.step, 'kind') === 'each') ?? '';
}

// A list that is one value from before: its step and its path.
export const LIST = /^\{([a-z0-9][a-z0-9-]*)((?:\.[A-Za-z0-9_-]+)*)\}$/;

// The columns of the list an each walks, where the list's declaration names
// them: of a command's output, or of a column of the list around it.
function columnsOf(g: Graph, commands: Map<string, PaletteCommand>, each: string, seen = new Set<string>()): PaletteOutput[] {
  if (seen.has(each)) return [];
  seen.add(each);
  const list = LIST.exec(str(own(g.at.get(each)!.step, 'in')));
  if (!list) return [];
  const [, head, tail] = list;
  const rest = tail.slice(1);
  const column = (columns: PaletteOutput[], name: string) => columns.find((c) => c.path === name)?.columns ?? [];
  if (head === 'item') {
    const outer = eachOf(g, g.places(each));
    return outer === '' || rest === '' ? [] : column(columnsOf(g, commands, outer, seen), rest);
  }
  const step = g.at.get(head)?.step;
  if (!step) return [];
  if (own(step, 'kind') === 'action') return column(commands.get(str(own(step, 'command')))?.outputs ?? [], rest);
  if (own(step, 'kind') === 'each' && rest === 'results') return RESULT;
  if (own(step, 'kind') === 'each' && rest.startsWith('item.')) return column(columnsOf(g, commands, head, seen), rest.slice('item.'.length));
  return [];
}

// The parts of an entry of a loop's results, as the server writes them: what was
// kept, how the item ended, its number and, where it didn't end well, why.
const RESULT: PaletteOutput[] = ['value', 'state', 'index', 'reason'].map((path) => ({ path }));

const isObject = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v);
const within = (of: unknown, path: string): unknown =>
  path === '' ? of : path.split('.').reduce((v, name) => (isObject(v) && Object.hasOwn(v, name) ? v[name] : undefined), of);

// The first entry the last run had of the list an each walks: in the answer of
// the step the list is of, or in the entry of the list around it.
function firstOf(g: Graph, answers: Answers, each: string, seen = new Set<string>()): unknown {
  if (seen.has(each)) return undefined;
  seen.add(each);
  const list = LIST.exec(str(own(g.at.get(each)!.step, 'in')));
  if (!list) return undefined;
  const [, head, tail] = list;
  const rest = tail.slice(1);
  let value: unknown;
  const step = g.at.get(head)?.step;
  if (head === 'item') {
    const outer = eachOf(g, g.places(each));
    if (outer !== '') value = within(firstOf(g, answers, outer, seen), rest);
  } else if (own(step, 'kind') === 'action') {
    const answer = answers.get(answerKey(head, str(own(step, 'command'))))?.answer;
    try {
      if (answer && !answer.cut) value = within(JSON.parse(answer.text), rest);
    } catch {
      // What can't be read names nothing.
    }
  } else if (own(step, 'kind') === 'each' && rest.startsWith('item.')) {
    value = within(firstOf(g, answers, head, seen), rest.slice('item.'.length));
  }
  return Array.isArray(value) ? value[0] : undefined;
}

// The parts of an item: those the list's declaration names, then those the
// first entry of the last run's had.
function partsOf(g: Graph, commands: Map<string, PaletteCommand>, each: string, answers?: Answers): { path: string; label: string }[] {
  const out = columnsOf(g, commands, each).filter((c) => path(c.path)).map((c) => ({ path: c.path, label: c.label || c.path }));
  const first = answers && firstOf(g, answers, each);
  if (isObject(first)) {
    for (const p of pathsOf(JSON.stringify(first), MOST_PATHS)) {
      if (!out.some((c) => c.path === p)) out.push({ path: p, label: p });
    }
  }
  return out;
}

// Every value there is to name, whether or not it may stand somewhere. self: the
// field may name what the step itself answers, as its progress does. inside: the
// field is read at the end of the step's frame, as what an each keeps. answers:
// what the last run answered, whose paths come after those a command declares.
function candidates(d: Definition, id: string, g: Graph, commands: Map<string, PaletteCommand>, self: boolean, answers?: Answers, inside = false, facts: PaletteFact[] = []): Given[] {
  const fieldsOfFact = (name: unknown) => facts.find((f) => f.name === name)?.fields ?? [];
  const out: Given[] = [];
  const given = (group: Given['group'], of: string, label: string, value: string) => out.push({ group, of, label, value: `{${value}}` });

  const taken = new Set<string>();
  // What an each keeps is of the item: its own steps, the item and its number.
  for (const start of inside ? [] : entries(own(d, 'starts'))) {
    for (const take of entries(own(start, 'takes'))) {
      const name = str(own(take, 'name'));
      if (!name || !path(name) || taken.has(name)) continue;
      taken.add(name);
      given('start', '', str(own(take, 'label')) || name, `start.${name}`);
    }
    // Of a failure the run that failed: its id and automation, why, at which
    // step and when it ended.
    if (own(start, 'kind') === 'failed') {
      const failure = { run: words.run.run, automation: words.field.automation, reason: words.run.reason, step: words.run.step, ended: words.run.ended };
      for (const [name, label] of Object.entries(failure)) {
        if (taken.has(name)) continue;
        taken.add(name);
        given('start', '', label, `start.${name}`);
      }
    }
    // Of a fact its fields.
    for (const field of own(start, 'kind') === 'fact' ? fieldsOfFact(own(start, 'fact')) : []) {
      if (!path(field.path) || taken.has(field.path)) continue;
      taken.add(field.path);
      given('start', '', field.path, `start.${field.path}`);
    }
  }

  for (const p of inside ? [] : entries(own(d, 'parameters'))) {
    const name = str(own(p, 'name'));
    if (name && path(name)) given('parameters', '', str(own(p, 'label')) || name, `setting.${name}`);
  }

  const level = inside ? g.inner.get(id) : undefined;
  const here: Place[] = level ? [{ level, at: '' }, ...g.places(id)] : g.places(id);
  const title = (step: string) => str(own(g.at.get(step)!.step, 'title')) || step;
  // Inside a for each, its item, the item's number and the item's columns. A
  // column is "item · name", as figure 7 writes it; the item itself and its
  // number stand alone. The item of a loop further out is named by that loop.
  const frame = eachOf(g, here);
  if (frame !== '') {
    given('steps', '', 'item', 'item');
    for (const c of partsOf(g, commands, frame, answers)) given('steps', 'item', c.label, `item.${c.path}`);
    given('steps', '', 'index', 'index');
    const further = new Set(here.map((p) => p.level.frame).filter((f) => f !== '' && f !== frame && own(g.at.get(f)!.step, 'kind') === 'each'));
    for (const f of further) {
      given('steps', title(f), 'item', `${f}.item`);
      for (const c of partsOf(g, commands, f, answers)) given('steps', title(f), c.label, `${f}.item.${c.path}`);
      given('steps', title(f), 'index', `${f}.index`);
    }
  }
  // The frames the field is read in: a loop answers once it is through, so
  // nothing of one of these is named there.
  const around = new Set(here.map((p) => p.level.frame).filter((f) => f !== ''));
  for (const y of g.ids) {
    const mine = y === id;
    if (mine ? !self : around.has(y) || g.unread(y, here) !== '') continue;
    if (inside && !g.places(y).some((p) => p.level.frame === id)) continue;
    const { step, level } = g.at.get(y)!;
    const kind = own(step, 'kind');
    if (kind === 'action') {
      const command = str(own(step, 'command'));
      const declared = new Set<string>();
      for (const o of commands.get(command)?.outputs ?? []) {
        declared.add(o.path);
        if (path(o.path)) given('steps', title(y), o.label || o.path, `${y}.${o.path}`);
      }
      // An answer that is cut can't be read, so it names nothing.
      const answer = answers?.get(answerKey(y, command))?.answer;
      if (answer && !answer.cut) {
        for (const p of pathsOf(answer.text, MOST_PATHS)) {
          if (!declared.has(p)) given('steps', title(y), p, `${y}.${p}`);
        }
      }
    } else if (kind === 'wait' && Object.hasOwn(step, 'fact')) {
      const fact = str(own(step, 'fact'));
      const declared = new Set<string>();
      for (const field of fieldsOfFact(fact)) {
        declared.add(field.path);
        if (path(field.path)) given('steps', title(y), field.path, `${y}.${field.path}`);
      }
      const answer = answers?.get(answerKey(y, fact))?.answer;
      if (answer && !answer.cut) {
        for (const p of pathsOf(answer.text, MOST_PATHS)) {
          if (!declared.has(p)) given('steps', title(y), p, `${y}.${p}`);
        }
      }
    } else if (kind === 'flow' && !mine) {
      // Of another automation's run its id and how it ended.
      given('steps', title(y), words.run.run, `${y}.run`);
      given('steps', title(y), words.field.state, `${y}.state`);
    } else if (kind === 'ask') {
      given('steps', title(y), 'by', `${y}.by`);
      given('steps', title(y), 'at', `${y}.at`);
    } else if (kind === 'each') {
      // Out of an each a value comes through these alone. While it goes on it
      // has counted, and has no results yet.
      if (!mine) given('steps', title(y), 'results', `${y}.results`);
      given('steps', title(y), words.fieldOf.done, `${y}.done`);
      given('steps', title(y), words.exit.failed, `${y}.failed`);
      given('steps', title(y), words.edit.left, `${y}.left`);
    }
    if (mine) continue;
    // Why it failed or came late, where this step is after that way out.
    const ways = exitsOf(step, false).flatMap((e) => ((e.id === 'failed' || e.id === 'late') && e.to !== undefined ? [e.to] : []));
    const after = reached(level, ways);
    if (here.some((p) => p.level === level && after.has(p.at))) given('steps', title(y), 'reason', `${y}.reason`);
  }
  if (!inside) {
    given('run', '', words.fieldOf.id, 'run.id');
    given('run', '', words.edit.began, 'run.began');
  }
  return out;
}

// Where a value goes: a field of a step, as the path of its problems below the
// step, and the step with another value in it.
export interface Field {
  at: string;
  put: (step: M, value: string) => void;
}

const inMap = (field: 'with' | 'show' | 'where' | 'progress') => (name: string): Field => ({
  at: `${field}/${seg(name)}`,
  put: (step, value) => {
    step[field] = { ...(step[field] as M | undefined), [name]: value };
  },
});

export const fieldAt = {
  input: inMap('with'),
  shown: inMap('show'),
  progress: inMap('progress'),
  where: inMap('where'),
  own: (name: string): Field => ({ at: name, put: (step, value) => void (step[name] = value) }),
  // What a case is held against: is, or is not. Both are lists.
  held: (index: number, name: string, how: 'is' | 'not'): Field => ({
    at: `cases/${seg(name)}/${how}`,
    put: (step, value) => void ((entries(step.cases)[index] as M)[how] = [value]),
  }),
};

// valuesFor are those that may stand in the field of the step, in the order of
// their groups.
export function valuesFor(d: Definition, id: string, field: Field, palette: Palette | null, answers?: Answers): Given[] {
  const g = new Graph(d);
  const spot = g.at.get(id);
  if (!spot) return [];
  const commands = new Map((palette?.services ?? []).flatMap((s) => s.commands).map((c) => [c.name, c]));
  const inst: Installation | null = palette ? installationOf(palette) : null;
  const says = trial(d, inst);
  return candidates(d, id, g, commands, field.at.startsWith('progress/'), answers, field.at === 'gives', palette?.facts).filter(({ value }) => {
    const step = clone(spot.step);
    field.put(step, value);
    return says(id, step, field.at).length === 0;
  });
}

// The steps a value may be named of in the fields of a step: those before it.
export function stepsBefore(d: Definition, id: string): Set<string> {
  const g = new Graph(d);
  if (!g.at.has(id)) return new Set();
  const here = g.places(id);
  return new Set(g.ids.filter((y) => y !== id && g.unread(y, here) === ''));
}

// What a value alone in braces names among those listed.
export const namedBy = (values: Given[], value: unknown): Given | undefined => values.find((v) => v.value === value);

// How a card says what stands in a field: a value from before as the forms name
// it, its step and its path; of a start, the decision point's title. Nothing
// where there is no such name: the card shows it as it is written.
export function namer(d: Definition, palette: Palette | null): (id: string, value: unknown) => string | undefined {
  const g = new Graph(d);
  const commands = new Map((palette?.services ?? []).flatMap((s) => s.commands).map((c) => [c.name, c]));
  const points = new Map<string, string>();
  for (const point of entries(palette?.points)) {
    const [service, name, title] = [str(own(point, 'service')), str(own(point, 'name')), str(own(point, 'label')) || str(own(point, 'title'))];
    if (!name || !title) continue;
    points.set(name, title);
    if (service) points.set(`${service}.${name}`, title);
  }
  const facts = new Map((palette?.facts ?? []).map((f) => [f.name, f.label || f.name]));
  const starts = new Map(entries(own(d, 'starts')).map((s) => [str(own(s, 'id')), s]));
  return (id, value) => {
    if (typeof value !== 'string') return undefined;
    // A start, or a wait, by a fact says the fact's label.
    const entry = g.at.get(id)?.step ?? starts.get(id);
    if (own(entry, 'fact') === value && facts.has(value)) return facts.get(value);
    if (!g.at.has(id)) return points.get(value);
    if (!/^\{[^{}]+\}$/.test(value)) return undefined;
    const its = namedBy(candidates(d, id, g, commands, false, undefined, false, palette?.facts), value);
    return its && [its.of, its.label].filter(Boolean).join(' · ');
  };
}

export const GROUPS: { key: Given['group']; title: string }[] = [
  { key: 'start', title: words.edit.start },
  { key: 'parameters', title: words.part.parameters },
  { key: 'steps', title: words.part.steps },
  { key: 'run', title: words.edit.run },
];
