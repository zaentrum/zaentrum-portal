// What the form of a start by a fact, and of a wait for one, reads of the
// palette and of the entry (R.C49): the facts by service, a line of where for
// each field, and which lines stay when another fact is chosen. Pure, so npm
// test runs it under node.
import { own, str, type M } from './flow/form.ts';
import type { Palette, PaletteFact, PaletteField } from './palette.ts';

export const factOf = (palette: Palette | null, name: unknown): PaletteFact | undefined => palette?.facts.find((f) => f.name === name);

export interface FactGroup {
  service: string;
  title: string;
  facts: PaletteFact[];
}

// The facts on offer by their service, in the palette's order of services; a
// service that offers facts and no command comes after those.
export function factGroups(palette: Palette | null): FactGroup[] {
  if (!palette) return [];
  const out = new Map<string, FactGroup>(palette.services.map((s) => [s.service, { service: s.service, title: s.title || s.service, facts: [] }]));
  for (const fact of palette.facts) {
    let group = out.get(fact.service);
    if (!group) out.set(fact.service, (group = { service: fact.service, title: fact.title || fact.service, facts: [] }));
    group.facts.push(fact);
  }
  return [...out.values()].filter((g) => g.facts.length > 0);
}

export const whereOf = (entry: M): M => {
  const where = own(entry, 'where');
  return where !== null && typeof where === 'object' && !Array.isArray(where) ? (where as M) : {};
};

// The fields a fact is known to have; none where its declaration says none that
// could be read.
export const fieldsOfFact = (fact: PaletteFact | undefined): PaletteField[] => fact?.fields ?? [];

export const fieldOfFact = (fact: PaletteFact | undefined, path: string): PaletteField | undefined => fieldsOfFact(fact).find((f) => f.path === path);

// The fields a line may name: its own, and those no other line holds.
export function lineFields(fact: PaletteFact | undefined, where: M, name: string): string[] {
  return fieldsOfFact(fact)
    .map((f) => f.path)
    .filter((path) => path === name || !Object.hasOwn(where, path));
}

// The name a new line starts with: the first field no line holds, and where the
// fields aren't known one to be typed over. null where every field has one.
export function newLine(fact: PaletteFact | undefined, where: M): string | null {
  const fields = fieldsOfFact(fact);
  if (fields.length) return fields.find((f) => !Object.hasOwn(where, f.path))?.path ?? null;
  let name = 'field';
  for (let n = 2; Object.hasOwn(where, name); n++) name = `field-${n}`;
  return name;
}

// A path is under a field that holds more than its own name says.
const under = (field: PaletteField, path: string) => path === field.path || ((field.type === 'map' || field.type === 'any') && path.startsWith(`${field.path}.`));

// where of an entry once another fact is chosen: the lines whose field it has.
// One whose fields aren't known takes every line. undefined: none is left.
export function keptWhere(where: M, fact: PaletteFact | undefined): M | undefined {
  const fields = fieldsOfFact(fact);
  const kept = Object.fromEntries(Object.entries(where).filter(([name]) => !fields.length || fields.some((f) => under(f, name))));
  return Object.keys(kept).length ? kept : undefined;
}

export const asList = (v: unknown): unknown[] | undefined => (v === undefined ? undefined : Array.isArray(v) ? v : [v]);

// What a line writes for the values it holds: one alone as itself.
export const oneOrList = (values: unknown[]): unknown => (values.length === 0 ? '' : values.length === 1 ? values[0] : values);

// The control a field's values take.
export type ValueControl = 'choices' | 'switch' | 'text' | 'scalar';

export function controlOf(field: PaletteField | undefined): ValueControl {
  if (field?.values?.length) return 'choices';
  if (field?.type === 'bool') return 'switch';
  return str(field?.type) === 'string' ? 'text' : 'scalar';
}
