// The reader: code to a definition with the line of each path, or one fault with
// its line and code. The code is a strict part of YAML that no library reads.
// server/internal/flow/read.go, line by line.
import {
  type Definition, type M, ID, MOST_WRITTEN, RESERVED, bytes, fieldsOf, hasHidden, join, listOf, own, points, put, seg, stepIDs, trim,
} from './form.ts';
import { LETTER } from './unicode.ts';

export type FaultCode =
  | 'tab' | 'open-quote' | 'text' | 'number' | 'quote' | 'not-taken' | 'list' | 'indent' | 'key' | 'unknown-key' | 'twice'
  | 'no-value' | 'one-value' | 'name-first' | 'name' | 'reserved' | 'position' | 'version' | 'too-large';

/** Code that can't be read: the line and why. */
export interface Fault { line: number; code: FaultCode }

/** By path, the line of the code an entry stands at. */
export type Lines = Map<string, number>;

export type Read =
  | { definition: Definition; lines: Lines; fault?: undefined }
  | { fault: Fault; definition?: undefined; lines?: undefined };

/** The line of a path, or of the closest entry it is part of, and 0 where there is none. */
export function near(lines: Lines, path: string): number {
  while (path !== '' && !lines.get(path)) path = path.slice(0, Math.max(path.lastIndexOf('/'), 0));
  return lines.get(path) ?? 0;
}

class Stop { fault: Fault; constructor(fault: Fault) { this.fault = fault; } }
const fail = (line: number, code: FaultCode): never => { throw new Stop({ line, code }); };

const NUMBER = /^-?(0|[1-9][0-9]*)(\.[0-9]*[1-9])?$/;
// What a YAML reader takes for a number or for nothing, written in a way the platform doesn't.
const ODD = /^(~|Null|NULL|True|TRUE|False|FALSE|[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?|0o[0-7]+|0x[0-9a-fA-F]+|[-+]?\.(inf|Inf|INF)|\.(nan|NaN|NAN))$/;
const NOT_OURS = /^[&*!%@`|>{}[\],?]|^-( |$)/;
export const HEADER = /^\|([1-9])?([-+])?$/;
const ESCAPE = /\\(u[0-9a-fA-F]{4}|U[0-9a-fA-F]{8}|.)/gsu;
// The names some YAML reader takes for something else than a text.
const OTHER_NAME = /^(true|True|TRUE|false|False|FALSE|null|Null|NULL)$/;

// A name of a map or of a list's entry stands in the path of all that is in it,
// so it is short: 200 signs at most.
const tooLong = (name: string) => name.length > 200 && points(name) > 200;
const spaces = (s: string) => { let i = 0; while (s[i] === ' ') i++; return i; };
const tr = (s: string) => trim(s);

/**
 * Holds a line to the characters a YAML text may have as they are: no control
 * character but the tab, none that some YAML reader takes for the end of a line,
 * and no half of a pair. Another is written as an escape in quotes.
 */
const UNPRINTABLE = /[^\t\x20-\x7e\u{a0}-\u{d7ff}\u{e000}-\u{fffd}\u{10000}-\u{10ffff}]|[\u2028\u2029]/u;

// at: where the remark's "#" stands.
interface Line { n: number; indent: number; text: string; comment?: string; at?: number }

/**
 * Takes a line apart: how far it stands in, what it says, and the remark behind
 * it. A quote opens a text only where a name, a value or an item of a list
 * begins; anywhere else it is a sign like another, as it is to YAML.
 */
export function split(raw: string, n: number): Line {
  if (UNPRINTABLE.test(raw)) fail(n, 'text');
  const indent = spaces(raw);
  let quote = '';
  // What may begin here; inside [ ]; the name of the line is behind.
  let begins = true, list = false, named = false;
  let end = raw.length;
  let comment: string | undefined;
  for (let i = indent; i < raw.length; i++) {
    const c = raw[i];
    if (quote !== '') {
      if (quote === '"' && c === '\\') i++;
      else if (c === quote) {
        if (quote === "'" && raw[i + 1] === "'") i++;
        else quote = '';
      }
      continue;
    }
    if (c === '#' && (i === indent || raw[i - 1] === ' ')) {
      end = i;
      let to = raw.length;
      const from = raw[i + 1] === ' ' ? i + 2 : i + 1;
      while (to > from && raw[to - 1] === ' ') to--;
      comment = raw.slice(from, to);
      if (hasHidden(comment)) fail(n, 'text');
      break;
    }
    if (c === ' ') continue;
    if (c === '\t') fail(n, 'tab');
    const spaced = i + 1 === raw.length || raw[i + 1] === ' ';
    if (begins && (c === '"' || c === "'")) {
      quote = c;
      begins = false;
    } else if (begins && !list && !named && c === '-' && spaced) {
      // The dash of an entry: what it holds begins behind it.
    } else if (begins && !list && c === '[') list = true;
    else if (list && c === ',') begins = true;
    else if (!list && !named && c === ':' && spaced) named = begins = true;
    else begins = false;
  }
  if (quote !== '') fail(n, 'open-quote');
  return { n, indent, text: tr(raw.slice(indent, end)), comment, at: comment === undefined ? undefined : end };
}

/** One value of a line. */
export function text(s: string, n: number): string | number | boolean | null {
  if (s.startsWith('"')) {
    // YAML's escape of eight digits, which JSON doesn't have, as the one of four.
    let ok = true;
    const json = s.replace(ESCAPE, (e) => {
      if (e.length !== 10) return e;
      const c = parseInt(e.slice(2), 16);
      if (c > 0x10ffff || (c >= 0xd800 && c <= 0xdfff)) { ok = false; return e; }
      return [...String.fromCodePoint(c)].map((ch) => [...Array(ch.length).keys()]
        .map((i) => '\\u' + ch.charCodeAt(i).toString(16).padStart(4, '0')).join('')).join('');
    });
    if (ok) {
      let v: unknown;
      try { v = JSON.parse(json); } catch { /* no text */ }
      // Half of a pair is no sign.
      if (typeof v === 'string' && !/\p{Surrogate}/u.test(v)) return v;
    }
    return fail(n, 'text');
  }
  if (s.startsWith("'")) {
    if (!singleQuoted(s)) fail(n, 'text');
    return s.slice(1, -1).replaceAll("''", "'");
  }
  if (s === 'true') return true;
  if (s === 'false') return false;
  if (s === 'null') return null;
  if (NUMBER.test(s)) {
    const v = Number(s);
    // The bounds first: past them a number is written with an exponent here.
    if (Math.abs(v) > Number.MAX_SAFE_INTEGER || (v === 0 && s !== '0') || (v !== 0 && Math.abs(v) < 1e-6) || String(v) !== s) fail(n, 'number');
    return v;
  }
  if (ODD.test(s)) fail(n, 'quote');
  if (NOT_OURS.test(s)) fail(n, 'not-taken');
  if (s.includes(': ') || s.endsWith(':')) fail(n, 'text');
  return s;
}

/** `'…'` with every quote inside written twice. */
function singleQuoted(s: string): boolean {
  if (s.length < 2 || !s.endsWith("'")) return false;
  for (let i = 1; i < s.length - 1; i++) {
    if (s[i] !== "'") continue;
    if (s[i + 1] !== "'" || i + 1 === s.length - 1) return false;
    i++;
  }
  return true;
}

/** A list written as [a, b]. */
export function inline(s: string, n: number): unknown[] {
  if (!s.endsWith(']') || s.length < 2) fail(n, 'list');
  const out: unknown[] = [];
  const body = s.slice(1, -1);
  if (tr(body) === '') return out;
  let from = 0, begun = false, quote = '';
  const push = (to: number) => {
    const t = tr(body.slice(from, to));
    if (t === '') fail(n, 'list');
    if (t[0] === '[' || t[0] === '{') fail(n, 'not-taken');
    if (t[0] !== '"' && t[0] !== "'" && /[[\]{}]/.test(t)) fail(n, 'list');
    out.push(text(t, n));
    from = to + 1;
    begun = false;
  };
  for (let i = 0; i < body.length; i++) {
    const c = body[i];
    if (quote !== '') {
      if (quote === '"' && c === '\\' && i + 1 < body.length) i++;
      else if (c === quote) {
        if (quote === "'" && body[i + 1] === "'") i++;
        else quote = '';
      }
      continue;
    }
    if ((c === '"' || c === "'") && !begun) { quote = c; begun = true; }
    else if (c === ',') push(i);
    else if (c !== ' ') begun = true;
  }
  push(body.length);
  return out;
}

const KEYED_QUOTED = /^("(?:[^"\\]|\\.)*"):(?: +(.*))?$/su;

/** "name: rest" apart: a name in quotes, or a letter and then no `:`, `#` or `"` up to the colon. */
export function keyOf(n: number, s: string): [string, string] {
  if (s.startsWith('"')) {
    const m = KEYED_QUOTED.exec(s);
    if (!m) return fail(n, 'key');
    return [text(m[1], n) as string, m[2] ?? ''];
  }
  const colon = s.indexOf(':');
  const head = s.slice(0, colon);
  if (colon < 1 || !LETTER.test(head) || /[#"]/.test(head) || (colon + 1 < s.length && s[colon + 1] !== ' ')) return fail(n, 'key');
  const name = tr(head); // a space before the colon is not the name's
  if (OTHER_NAME.test(name)) fail(n, 'quote');
  return [name, s.slice(colon + 1 + spaces(s.slice(colon + 1)))];
}

class Reader {
  private ids = new Set<string>(); // of every start and step, frames included
  lines: Lines = new Map();
  raws: string[];
  private at = 0;
  waiting: string[] = []; // remarks that wait for the entry after them
  notes: M = {};
  cur: Line | undefined;
  private laid: string[] = []; // the ids of the layout, in the order they are written

  constructor(raws: string[]) { this.raws = raws; }

  next(): void {
    while (this.at < this.raws.length) {
      const l = split(this.raws[this.at], this.at + 1);
      this.at++;
      if (l.text === '') {
        if (l.comment !== undefined) this.waiting.push(l.comment);
        continue;
      }
      this.cur = l;
      return;
    }
    this.cur = undefined;
  }

  private noteAt(path: string): M {
    let n = own(this.notes, path) as M | undefined;
    if (!n) put(this.notes, path, (n = {}));
    return n;
  }

  /** Puts the remarks that wait above the entry at path. */
  private above(path: string): void {
    if (!this.waiting.length) return;
    const n = this.noteAt(path);
    const a = (n.above as string[] | undefined) ?? [];
    for (const t of this.waiting) a.push(t);
    n.above = a;
    this.waiting = [];
  }

  /** Takes the line of an entry and its remarks: those above it and the one at its end. */
  private note(path: string, l: Line): void {
    if (!this.lines.has(path)) this.lines.set(path, l.n);
    this.above(path);
    if (l.comment !== undefined) this.noteAt(path).beside = l.comment;
  }

  /** Takes out each place of the layout whose step is gone; its remark goes to the layout. */
  dropPlaces(d: Definition): void {
    const l = own(d, 'layout') as M | undefined;
    if (!l) return;
    const there = new Set(stepIDs(d));
    for (const k of this.laid) {
      if (there.has(k)) continue;
      delete l[k];
      const path = `layout/${seg(k)}`;
      const lost = own(this.notes, path) as M | undefined;
      if (!lost) continue;
      delete this.notes[path];
      const to = this.noteAt('layout');
      const above = (to.above as string[] | undefined) ?? [];
      for (const t of (lost.above as string[] | undefined) ?? []) above.push(t);
      if (lost.beside !== undefined) above.push(lost.beside as string);
      to.above = above;
    }
  }

  /** The lines of a text written with "|", which stands deeper than its field's column. */
  private block(head: string, column: number, n: number): string {
    const m = HEADER.exec(head);
    if (!m) return fail(n, 'not-taken');
    const lines: string[] = [];
    let deep = m[1] ? column + Number(m[1]) : 0;
    while (this.at < this.raws.length) {
      const s = this.raws[this.at];
      const ind = spaces(s);
      if (/^[ \t]*$/.test(s) && s.includes('\t')) fail(this.at + 1, 'tab');
      if (ind === s.length && (deep === 0 || s.length <= deep)) {
        lines.push('');
        this.at++;
        continue;
      }
      if (deep === 0) {
        if (s[ind] === '\t') fail(this.at + 1, 'tab');
        if (ind <= column) break;
        deep = ind;
      }
      if (ind < deep) {
        if (ind > column) fail(this.at + 1, 'indent');
        break;
      }
      if (UNPRINTABLE.test(s)) fail(this.at + 1, 'text');
      lines.push(s.slice(deep));
      this.at++;
    }
    let tail = 0;
    while (lines.length && lines[lines.length - 1] === '') { lines.pop(); tail++; }
    if (this.at >= this.raws.length && tail > 0) tail--;
    let body = lines.join('\n');
    const chomp = m[2] ?? '';
    if (chomp === '-' || (chomp === '' && body === '')) return body;
    if (chomp === '+') {
      if (body !== '') body += '\n';
      return body + '\n'.repeat(tail);
    }
    return body + '\n';
  }

  /** The fields of a type that stand at column. */
  object(type: string, column: number, path: string): M {
    const out: M = {};
    while (this.cur && this.cur.indent === column && !this.cur.text.startsWith('- ') && this.cur.text !== '-') {
      const l: Line = this.cur;
      const [key, rest] = keyOf(l.n, l.text);
      const f = fieldsOf(type).find((x) => x.name === key);
      if (!f) fail(l.n, 'unknown-key');
      if (Object.hasOwn(out, key)) fail(l.n, 'twice');
      const here = join(path, key);
      this.note(here, l);
      out[key] = this.value(f!.how, rest, l, here);
    }
    if (this.cur && this.cur.indent > column) fail(this.cur.n, 'indent');
    return out;
  }

  /** What a field holds, written as its how says. */
  private value(how: string, rest: string, l: Line, path: string): unknown {
    switch (how.split(':', 1)[0]) {
      case 'scalar': {
        if (rest === '') fail(l.n, 'no-value');
        if (rest[0] === '|') {
          const v = this.block(rest, l.indent, l.n);
          this.next();
          return v;
        }
        if (rest[0] === '[') fail(l.n, 'one-value');
        const v = text(rest, l.n);
        this.next();
        return v;
      }
      case 'scalars':
        return this.scalars(rest, l, path);
      case 'object': {
        if (rest !== '') fail(l.n, 'not-taken');
        this.next();
        if (!this.cur || this.cur.indent <= l.indent) fail(l.n, 'no-value');
        return this.object(listOf(how).type, this.cur!.indent, path);
      }
      case 'map':
        return this.entries(false, rest, l, path);
      case 'layout':
        return this.entries(true, rest, l, path);
    }
    return this.list(how, rest, l, path);
  }

  /** A map: names and their values, and the places of the layout. */
  private entries(layout: boolean, rest: string, l: Line, path: string): M {
    if (rest === '{}') {
      this.next();
      return {};
    }
    if (rest !== '') fail(l.n, 'not-taken');
    this.next();
    if (!this.cur || this.cur.indent <= l.indent) fail(l.n, 'no-value');
    const out: M = {};
    const column = this.cur!.indent;
    while (this.cur && this.cur.indent === column) {
      const e: Line = this.cur;
      const [key, v] = keyOf(e.n, e.text);
      if (tooLong(key)) fail(e.n, 'name');
      if (Object.hasOwn(out, key)) fail(e.n, 'twice');
      const here = `${path}/${seg(key)}`;
      this.note(here, e);
      if (layout) {
        const at = this.scalars(v, e, here);
        if (at.length !== 2 && at.length !== 4) fail(e.n, 'position');
        if (!at.every((x) => Number.isInteger(x))) fail(e.n, 'position');
        put(out, key, at);
        this.laid.push(key);
      } else if (v === '' || v[0] === '[') put(out, key, this.scalars(v, e, here));
      else if (v[0] === '|') {
        put(out, key, this.block(v, e.indent, e.n));
        this.next();
      } else {
        put(out, key, text(v, e.n));
        this.next();
      }
    }
    if (this.cur && this.cur.indent > column) fail(this.cur.n, 'indent');
    return out;
  }

  /** A list of named entries, each beginning with its name. */
  private list(how: string, rest: string, l: Line, path: string): M[] {
    const { type, name, rule } = listOf(how);
    if (rest === '[]') {
      this.next();
      return [];
    }
    if (rest !== '') fail(l.n, 'not-taken');
    this.next();
    if (!this.cur || this.cur.indent < l.indent || !this.cur.text.startsWith('- ')) fail(l.n, 'no-value');
    const out: M[] = [];
    const seen = new Set<string>();
    const column = this.cur!.indent;
    while (this.cur && this.cur.indent === column && this.cur.text.startsWith('- ')) {
      const first: Line = this.cur;
      const inner = first.text.slice(2);
      const lead = inner.length - tr(inner).length;
      const [k, v] = keyOf(first.n, tr(inner));
      if (k !== name) fail(first.n, 'name-first');
      const id = text(v, first.n) as string;
      if (typeof id !== 'string' || tr(id) === '' || tooLong(id) || (rule !== '' && !ID.test(id))) fail(first.n, 'name');
      if (rule === 'id' && RESERVED.includes(id)) fail(first.n, 'reserved');
      if (seen.has(id) || (rule === 'id' && this.ids.has(id))) fail(first.n, 'twice');
      seen.add(id);
      if (rule === 'id') this.ids.add(id);
      const here = `${path}/${seg(id)}`;
      this.note(here, first);
      const inside = column + 2 + lead;
      this.next();
      let o: M = {};
      const cur = this.cur as Line | undefined;
      if (cur && cur.indent > column) {
        if (cur.indent !== inside) fail(cur.n, 'indent');
        o = this.object(type, inside, here);
        if (Object.hasOwn(o, name)) {
          const after = this.cur as Line | undefined;
          fail(after ? after.n : this.raws.length, 'twice');
        }
      }
      o[name] = id;
      out.push(o);
    }
    if (this.cur && this.cur.indent > l.indent) fail(this.cur.n, 'indent');
    return out;
  }

  /** A list of plain values, written as [a, b] or with a "-" each. */
  private scalars(rest: string, l: Line, path: string): unknown[] {
    if (rest.startsWith('[')) {
      const v = inline(rest, l.n);
      this.next();
      return v;
    }
    if (rest !== '') fail(l.n, 'list');
    this.next();
    const out: unknown[] = [];
    // Every dash stands in the first one's column: YAML reads a deeper one as
    // part of the value before it.
    let column = -1;
    while (this.cur && this.cur.indent >= l.indent && this.cur.text.startsWith('- ')) {
      if (column < 0) column = this.cur.indent;
      if (this.cur.indent !== column) break;
      // A remark on one value goes above the list.
      this.above(path);
      if (this.cur.comment !== undefined) {
        this.waiting = [this.cur.comment];
        this.above(path);
      }
      out.push(text(tr(this.cur.text.slice(2)), this.cur.n));
      this.next();
    }
    if (!out.length) fail(l.n, 'no-value');
    // A dash in another column stays where the fields around the list find it,
    // deeper than they stand, and is refused there.
    return out;
  }
}

/** A definition's code, with the line of each of its entries, or its first fault. */
export function parse(src: string): Read {
  try {
    // Before anything is built of it: what reading costs grows with the code.
    if (src.length > MOST_WRITTEN || bytes(src) > MOST_WRITTEN) fail(1, 'too-large');
    if (src.startsWith('\ufeff')) src = src.slice(1); // the mark some editors put first
    const r = new Reader(src.replace(/\r\n?/g, '\n').split('\n'));
    r.next();
    if (r.cur && r.cur.indent !== 0) fail(r.cur.n, 'indent');
    const d = r.object('flow', 0, '');
    if (r.cur) fail((r.cur as Line).n, 'key');
    if (d.flow !== 1) fail(Math.max(r.lines.get('flow') ?? 0, 1), 'version');
    r.dropPlaces(d);
    if (r.waiting.length) put(r.notes, 'end', { above: r.waiting });
    if (Object.keys(r.notes).length) d.notes = r.notes;
    return { definition: d, lines: r.lines };
  } catch (e) {
    if (e instanceof Stop) return { fault: e.fault };
    throw e;
  }
}
