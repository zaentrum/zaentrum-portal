// A value from before (R.C46): what the button in a field lists, of the start,
// the parameters and the steps before, by the paths their declarations name.
// What may stand there is found by the check itself: each one is tried in the
// field, and one the check says anything of is not listed. Pure, so npm test
// runs it under node.
import { words } from './automationsWords.ts';
import { trial, type Installation } from './flow/check.ts';
import { exitsOf } from './flow/drawing.ts';
import { clone, entries, own, seg, str, type Definition, type M } from './flow/form.ts';
import { Graph, reached } from './flow/graph.ts';
import { installationOf, type Palette, type PaletteCommand } from './palette.ts';

export interface Given {
  group: 'start' | 'parameters' | 'steps';
  // of: the step's title or id, "" for the start's and a parameter's.
  of: string;
  // label: the path's label, or the parameter's.
  label: string;
  // value: as it is written into the field.
  value: string;
}

const SEGMENT = /^[A-Za-z0-9_-]+$/;
const path = (p: string) => p.split('.').every((s) => SEGMENT.test(s));

// Every value there is to name, whether or not it may stand somewhere.
function candidates(d: Definition, id: string, g: Graph, commands: Map<string, PaletteCommand>): Given[] {
  const out: Given[] = [];
  const given = (group: Given['group'], of: string, label: string, value: string) => out.push({ group, of, label, value: `{${value}}` });

  const taken = new Set<string>();
  for (const start of entries(own(d, 'starts'))) {
    for (const take of entries(own(start, 'takes'))) {
      const name = str(own(take, 'name'));
      if (!name || !path(name) || taken.has(name)) continue;
      taken.add(name);
      given('start', '', str(own(take, 'label')) || name, `start.${name}`);
    }
  }

  for (const p of entries(own(d, 'parameters'))) {
    const name = str(own(p, 'name'));
    if (name && path(name)) given('parameters', '', str(own(p, 'label')) || name, `setting.${name}`);
  }

  const here = g.places(id);
  const title = (step: string) => str(own(g.at.get(step)!.step, 'title')) || step;
  // Inside a for each, its item and the item's number.
  for (const p of here) {
    const frame = p.level.frame;
    if (frame === '' || own(g.at.get(frame)!.step, 'kind') !== 'each') continue;
    given('steps', title(frame), 'item', 'item');
    given('steps', title(frame), 'index', 'index');
    break;
  }
  for (const y of g.ids) {
    if (y === id || g.unread(y, here) !== '') continue;
    const { step, level } = g.at.get(y)!;
    const kind = own(step, 'kind');
    if (kind === 'action') {
      for (const o of commands.get(str(own(step, 'command')))?.outputs ?? []) {
        if (path(o.path)) given('steps', title(y), o.label || o.path, `${y}.${o.path}`);
      }
    } else if (kind === 'each') {
      given('steps', title(y), 'results', `${y}.results`);
    }
    // Why it failed or came late, where this step is after that way out.
    const ways = exitsOf(step, false).flatMap((e) => ((e.id === 'failed' || e.id === 'late') && e.to !== undefined ? [e.to] : []));
    const after = reached(level, ways);
    if (here.some((p) => p.level === level && after.has(p.at))) given('steps', title(y), 'reason', `${y}.reason`);
  }
  return out;
}

// Where a value goes: a field of a step, as the path of its problems below the
// step, and the step with another value in it.
export interface Field {
  at: string;
  put: (step: M, value: string) => void;
}

const inMap = (field: 'with' | 'show' | 'where') => (name: string): Field => ({
  at: `${field}/${seg(name)}`,
  put: (step, value) => {
    step[field] = { ...(step[field] as M | undefined), [name]: value };
  },
});

export const fieldAt = {
  input: inMap('with'),
  shown: inMap('show'),
  own: (name: string): Field => ({ at: name, put: (step, value) => void (step[name] = value) }),
  // What a case is held against: is, or is not.
  held: (index: number, name: string, how: 'is' | 'not'): Field => ({
    at: `cases/${seg(name)}/${how}`,
    put: (step, value) => void ((entries(step.cases)[index] as M)[how] = value),
  }),
};

// valuesFor are those that may stand in the field of the step, in the order of
// their groups.
export function valuesFor(d: Definition, id: string, field: Field, palette: Palette | null): Given[] {
  const g = new Graph(d);
  const spot = g.at.get(id);
  if (!spot) return [];
  const commands = new Map((palette?.services ?? []).flatMap((s) => s.commands).map((c) => [c.name, c]));
  const inst: Installation | null = palette ? installationOf(palette) : null;
  const says = trial(d, inst);
  return candidates(d, id, g, commands).filter(({ value }) => {
    const step = clone(spot.step);
    field.put(step, value);
    return says(id, step, field.at).length === 0;
  });
}

// What a value alone in braces names among those listed.
export const namedBy = (values: Given[], value: unknown): Given | undefined => values.find((v) => v.value === value);

export const GROUPS: { key: Given['group']; title: string }[] = [
  { key: 'start', title: words.edit.start },
  { key: 'parameters', title: words.part.parameters },
  { key: 'steps', title: words.part.steps },
];
