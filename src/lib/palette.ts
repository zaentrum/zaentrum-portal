// The palette as portal-api answers it (GET /api/portal/automation-steps,
// R.C47), the installation the browser's check is held to, made of it, and the
// problems of a definition as the server would list them (R.C46). Pure, so npm
// test runs it under node.
import type { Parameter } from './automations.ts';
import { check, locate, type Command, type Found, type Installation } from './flow/check.ts';
import { entries, fieldsOf, items, own, str, type Definition, type M } from './flow/form.ts';
import type { Lines } from './flow/read.ts';

export interface PaletteInput {
  name: string;
  type: 'string' | 'int' | 'bool' | 'list';
  required: boolean;
  values?: string[];
  default?: unknown;
  summary?: string;
}
export interface PaletteOutput {
  path: string;
  label?: string;
  columns?: PaletteOutput[];
}
// What a command's pages are counted by: the list its output shows, "" where
// the answer is that list, and where it says how many there are in all.
export interface PalettePage {
  list: string;
  total?: string;
}
export interface PaletteCommand {
  // There for a command with pages.
  page?: PalettePage;
  name: string;
  summary: string;
  changes: boolean;
  key: boolean;
  letsGo: boolean;
  // data: null where the command says nothing of its answer's data.
  data: string[] | null;
  plan: boolean;
  wait: boolean;
  inputs: PaletteInput[];
  outputs: PaletteOutput[];
  // The paths of its plan's answer, where the plan says how that is shown.
  planOutputs?: PaletteOutput[];
}
export interface PaletteService {
  service: string;
  title?: string;
  commands: PaletteCommand[];
}
// A fact a service declares (R.C47): where its fields are known, each with its
// type and the values its schema names.
export interface PaletteField {
  path: string;
  type: string;
  values?: unknown[];
}
export interface PaletteFact {
  name: string;
  label: string;
  labels?: Record<string, string>;
  service: string;
  // An addon's app's.
  title?: string;
  data?: string[] | null;
  fields?: PaletteField[] | null;
  // A body as the fact's schema brings one, where it brings one.
  example?: unknown;
}
// What a start by another automation takes: a line of its takes[].
export interface PaletteTake {
  name: string;
  type: Parameter['type'];
  label?: string;
  default?: unknown;
  least?: unknown;
  most?: unknown;
  values?: string[];
}
// An automation with such a start, as its approved version has it (R.C48), and
// every automation it leads to.
export interface PaletteAutomation {
  name: string;
  title?: string;
  takes: PaletteTake[];
  runs?: string[];
}
export interface Palette {
  services: PaletteService[];
  starts: string[];
  steps: string[];
  automations: PaletteAutomation[];
  points: unknown[];
  facts: PaletteFact[];
  adapters: unknown[];
  leftOut: { name: string; why: string }[];
  noAnswer: string[];
}

// Every kind a definition's form has, so that those the palette leaves out are
// known as not run yet.
const kinds = (type: 'start' | 'step'): string[] => fieldsOf(type).find((f) => f.name === 'kind')!.form.slice('word:'.length).split('|');

export function installationOf(palette: Palette): Installation {
  const commands: Record<string, Command> = {};
  for (const c of palette.services.flatMap((s) => s.commands)) {
    commands[c.name] = {
      inputs: Object.fromEntries(c.inputs.map((i) => [i.name, i.required])),
      changes: c.changes,
      letsGo: c.letsGo,
      data: c.data,
    };
  }
  // A command left out is closed. The palette says nothing else of it, so its
  // inputs are not known and nothing is held to them.
  for (const { name, why } of palette.leftOut) commands[name] = { inputs: null, closed: why === 'not-a-read' ? 'not-a-read' : 'not-open' };
  // A server from before facts ran them names no start by one: nothing is
  // said of which facts are offered.
  const facts = palette.starts.includes('fact')
    ? Object.fromEntries(
        palette.facts.map((f) => {
          const fields = f.fields ?? [];
          const open = fields.filter((x) => x.type === 'map' || x.type === 'any').map((x) => x.path);
          return [f.name, fields.length ? { fields: Object.fromEntries(fields.map((x) => [x.path, true])), open } : { fields: null }];
        }),
      )
    : undefined;
  // A server that runs no step of another automation names none, and nothing is
  // said of which there are.
  const automations = palette.steps.includes('flow')
    ? Object.fromEntries(
        palette.automations.map((a) => [
          a.name,
          { takes: Object.fromEntries(a.takes.map((t) => [t.name, !Object.hasOwn(t, 'default')])), declared: Object.fromEntries(a.takes.map((t) => [t.name, t])) },
        ]),
      )
    : undefined;
  return {
    commands,
    ...(automations ? { automations } : null),
    ...(facts ? { facts, factsUnsure: items(palette.noAnswer).length > 0 } : null),
    // The platform has none yet; where the palette names some, their form is
    // not read and nothing is held to them.
    ...(palette.points.length === 0 ? { points: {} } : null),
    notYet: {
      starts: kinds('start').filter((k) => !palette.starts.includes(k)),
      steps: kinds('step').filter((k) => !palette.steps.includes(k)),
    },
  };
}

// The automations a step of the automation self may run: neither itself nor one
// that leads back to it, which would close a circle.
export const offered = (palette: Palette, self: string): PaletteAutomation[] =>
  palette.steps.includes('flow') ? palette.automations.filter((a) => a.name !== self && !(a.runs ?? []).includes(self)) : [];

// What stands at a problem's path: an entry of a list is named by its id or its
// name.
export function valueAt(d: unknown, path: string): unknown {
  let v = d;
  for (const part of path.split('/').map((p) => p.replaceAll('~1', '/').replaceAll('~0', '~'))) {
    v = Array.isArray(v) ? v.find((e, i) => own(e, 'id') === part || own(e, 'name') === part || String(i) === part) : own(v, part);
  }
  return v;
}

// A wait for a fact, which a server without a start by one doesn't run.
function factWaits(steps: unknown, path: string): { path: string; code: 'not-yet' }[] {
  return entries(steps).flatMap((s) => {
    const here = `${path}/${str(own(s, 'id')).replaceAll('~', '~0').replaceAll('/', '~1')}`;
    return [
      ...(own(s, 'kind') === 'wait' && Object.hasOwn(s, 'fact') ? [{ path: `${here}/fact`, code: 'not-yet' as const }] : []),
      ...factWaits(own(s, 'steps'), `${here}/steps`),
      ...entries(own(s, 'branches')).flatMap((b) => factWaits(own(b, 'steps'), `${here}/branches/${str(own(b, 'name'))}/steps`)),
    ];
  });
}

export interface Problem extends Omit<Found, 'code'> {
  code: string;
}

// problemsOf is the server's list, made in the browser: the check's problems
// against the installation the palette tells, a command of a service that
// didn't answer as no-answer, and the waits a server doesn't run yet. Without
// a palette nothing is held to an installation.
export function problemsOf(d: Definition, lines: Lines, palette: Palette | null): Problem[] {
  const found = check(d, palette ? installationOf(palette) : null) as { path: string; code: string }[];
  if (!palette) return locate(found as never, lines);
  const silent = new Set(items(palette.noAnswer));
  const problems = found.map((p) => {
    if (p.code !== 'not-offered') return p;
    const command = valueAt(d as M, p.path);
    return typeof command === 'string' && silent.has(command.split(' ', 1)[0]) ? { path: p.path, code: 'no-answer' } : p;
  });
  if (!palette.starts.includes('fact')) problems.push(...factWaits(own(d, 'steps'), 'steps'));
  return locate(problems as never, lines);
}
