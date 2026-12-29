// An automation's definition (section Automations of the specification, R.C45):
// its types, the table of its fields, and what the reader, the writer, the check
// and the drawing share. The server's package server/internal/flow is the other
// reader of the same code; where the two differ, this one is wrong.
//
// A definition's maps have names that data gives, `__proto__` and `constructor`
// among them: read one with own() and write it with put(), never with `in` or a
// plain index.
import { SHAPE_JSON } from './shape.ts';
import { SIGNS_JSON } from './signs.ts';

export type Scalar = string | number | boolean | null;
export type Value = Scalar | Value[] | M;
export type M = { [name: string]: unknown };
/** Maps, lists, texts, numbers, booleans and null; "notes" holds the remarks, by path. */
export type Definition = M;
export interface Note { above?: string[]; beside?: string }

export function own(o: unknown, key: string): unknown {
  return typeof o === 'object' && o !== null && Object.hasOwn(o, key) ? (o as M)[key] : undefined;
}

export function put(o: M, key: string, v: unknown): void {
  if (key === '__proto__') Object.defineProperty(o, key, { value: v, enumerable: true, writable: true, configurable: true });
  else o[key] = v;
}

export const isMap = (v: unknown): v is M => typeof v === 'object' && v !== null && !Array.isArray(v);
export const items = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);
/** The entries of a list that are maps: the lists of named entries. */
export const entries = (v: unknown): M[] => items(v) as M[];
export const str = (v: unknown): string => (typeof v === 'string' ? v : '');
export const isText = (v: unknown): v is string => typeof v === 'string';

/** A copy that shares nothing with what it was made of. */
export function clone<T>(v: T): T {
  if (Array.isArray(v)) return v.map(clone) as T;
  if (!isMap(v)) return v;
  const out: M = {};
  for (const k of Object.keys(v)) put(out, k, clone(v[k]));
  return out as T;
}

/** The same data: the order of a map's names says nothing, -0 is not 0. */
export function same(a: unknown, b: unknown): boolean {
  if (Array.isArray(a)) return Array.isArray(b) && a.length === b.length && a.every((x, i) => same(x, b[i]));
  if (!isMap(a)) return Object.is(a, b);
  if (!isMap(b)) return false;
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length && keys.every((k) => Object.hasOwn(b, k) && same(a[k], b[k]));
}

/** The order of code points, which is the server's; UTF-16's differs past U+FFFF. */
export function byPoints(a: string, b: string): number {
  const n = Math.min(a.length, b.length);
  for (let i = 0; i < n; i++) {
    if (a.charCodeAt(i) === b.charCodeAt(i)) continue;
    // At the second half of a pair the first halves were equal.
    return a.codePointAt(i)! - b.codePointAt(i)!;
  }
  return a.length - b.length;
}
export const sorted = (m: M): string[] => Object.keys(m).sort(byPoints);

/** The length of a text in code points. */
export function points(s: string): number {
  let n = 0;
  for (let i = 0; i < s.length; i++, n++) if (s.codePointAt(i)! > 0xffff) i++;
  return n;
}

/** The length of a text in bytes of UTF-8. */
export function bytes(s: string): number {
  let n = 0;
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i);
    if (c < 0x80) n += 1;
    else if (c < 0x800) n += 2;
    else if (c >= 0xd800 && c < 0xdc00 && (s.charCodeAt(i + 1) & 0xfc00) === 0xdc00) { n += 4; i++; }
    else n += 3;
  }
  return n;
}

/** Spaces alone off both ends; a regular expression would take the square of an inner run. */
export function trim(s: string, sign = ' '): string {
  let a = 0, b = s.length;
  while (a < b && s[a] === sign) a++;
  while (b > a && s[b - 1] === sign) b--;
  return s.slice(a, b);
}

export interface Field { name: string; how: string; form: string; takes: string; needs: string }

/** The table Every field: the fields of each type in the order they are written. */
export const shape: ReadonlyMap<string, Field[]> = new Map(
  Object.entries(JSON.parse(SHAPE_JSON) as Record<string, string[][]>).map(([type, rows]) =>
    [type, rows.map(([name, how, form, takes, needs]) => ({ name, how, form, takes, needs }))]));
export const fieldsOf = (type: string): Field[] => shape.get(type)!;

/** How a list of named entries is written: the type of its entries, the field that names them, the name's rule. */
export function listOf(how: string): { type: string; name: string; rule: string } {
  const [, type = '', name = '', rule = ''] = how.split(':');
  return { type, name, rule };
}

/** A name as a part of a path. */
export const seg = (s: string): string => s.replaceAll('~', '~0').replaceAll('/', '~1');
export const join = (path: string, key: string): string => (path === '' ? key : `${path}/${key}`);

export const hiddenRanges: [number, number][] = (JSON.parse(SIGNS_JSON) as { hidden: string[] }).hidden.map((r) => {
  const [from, to = from] = r.split('-');
  return [parseInt(from, 16), parseInt(to, 16)];
});
export const hidden = (c: number): boolean => hiddenRanges.some(([a, b]) => c >= a && c <= b);
export function hasHidden(s: string): boolean {
  for (let i = 0; i < s.length; i++) {
    const c = s.codePointAt(i)!;
    if (c > 0xffff) i++;
    if (hidden(c)) return true;
  }
  return false;
}

export const ID = /^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$/;
/** What a value can begin with beside a step's id: no start and no step is called so. */
export const RESERVED: readonly string[] = ['start', 'setting', 'run', 'item', 'index', 'results'];
export const EXITS: readonly string[] = ['next', 'yes', 'no', 'otherwise', 'late', 'failed'];

/** The size a code may have, in bytes of UTF-8. */
export const MOST_WRITTEN = 256 * 1024;

/** The ids of a definition in the order of its code: the starts, then the steps with what stands in them. */
export function stepIDs(d: Definition): string[] {
  const ids = entries(own(d, 'starts')).map((s) => str(s.id));
  const walk = (v: unknown) => {
    for (const s of entries(v)) {
      ids.push(str(s.id));
      walk(own(s, 'steps'));
      for (const b of entries(own(s, 'branches'))) walk(own(b, 'steps'));
    }
  };
  walk(own(d, 'steps'));
  return ids;
}
