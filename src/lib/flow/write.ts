// The writer: a definition to its one text, the same bytes as the server's
// (server/internal/flow/write.go).
import {
  type Definition, type M, fieldsOf, hasHidden, hidden, join, listOf, own, seg, sorted, stepIDs, trim,
} from './form.ts';
import { PLAIN_WORDS } from './unicode.ts';

// A text that reads back as itself without quotes: words (PLAIN_WORDS), the
// five parts of a schedule, a duration.
const SCHEDULE_OR_DURATION = /^[0-9]+( [0-9*,/-]+){4}$|^[1-9][0-9]*[smhd]$/;
// What some YAML reader takes for something else than a text. With "u" the
// folding is Unicode's, as the server's: "ſ" is an "s" to it.
const OTHER = /^(y|n|yes|no|on|off|true|false|null|~|\.inf|\.nan|-?\.inf)$/iu;
const KEY = /^[A-Za-z][A-Za-z0-9_.-]*$/;
const SPACED = /(^|\n)[ \t]+(\n|$)/;
// An indicator of depth says where a text begins that begins with a space, a tab
// or an empty line.
const DEEPER = /^[ \t]|^\n/;

export function quoted(v: string): string {
  let out = '"';
  for (const ch of v) {
    const c = ch.codePointAt(0)!;
    if (ch === '"' || ch === '\\') out += '\\' + ch;
    else if (ch === '\n') out += '\\n';
    else if (ch === '\t') out += '\\t';
    // Controls, and what turns or hides the text around it.
    else if (c > 0xffff && hidden(c)) out += '\\U' + c.toString(16).padStart(8, '0');
    else if (c < 0x20 || hidden(c)) out += '\\u' + c.toString(16).padStart(4, '0');
    else out += ch;
  }
  return out + '"';
}

/** The shortest form of a number without an exponent. */
export function decimal(v: number): string {
  if (Object.is(v, -0)) return '-0';
  const s = String(v);
  const m = /^(-?)(\d)(?:\.(\d+))?e([-+]\d+)$/.exec(s);
  if (!m) return s;
  const [, sign, first, rest = '', exp] = m;
  const digits = first + rest;
  const at = 1 + Number(exp); // the digits in front of the point
  return sign + (at <= 0 ? '0.' + '0'.repeat(-at) + digits : digits + '0'.repeat(Math.max(at - digits.length, 0)));
}

export function scalar(v: unknown): string {
  if (v === null) return 'null';
  if (typeof v === 'boolean') return String(v);
  if (typeof v === 'number') return decimal(v);
  if (typeof v !== 'string') throw new TypeError('no value of a line');
  // A letter may be one that is not seen.
  if ((PLAIN_WORDS.test(v) || SCHEDULE_OR_DURATION.test(v)) && !OTHER.test(v) && v[0] !== ' ' && !v.endsWith(' ') && !hasHidden(v)) return v;
  return quoted(v);
}

/** A text is written with "|": it has more than one line, every one reads back, and none holds a sign not seen. */
function blocky(v: unknown): v is string {
  return typeof v === 'string' && v.includes('\n') && !/\p{Surrogate}/u.test(v) && !hasHidden(v) && trim(v) !== ''
    && trim(v, '\n') !== '' && !SPACED.test(v) && !v.endsWith('\n\n');
}

/** A list of plain values on one line. */
const inlined = (l: unknown[]) => `[${l.map((x) => (typeof x === 'string' && x.includes(',') ? quoted(x) : scalar(x))).join(', ')}]`;
const key = (k: string) => (KEY.test(k) && !OTHER.test(k) ? k : quoted(k));
const comment = (t: string) => (t === '' ? '#' : '# ' + t);

class Writer {
  out: string[] = [];
  private def: Definition;
  private notes: M;

  constructor(def: Definition) {
    this.def = def;
    this.notes = (own(def, 'notes') as M | undefined) ?? {};
  }

  /** The remark at the end of an entry's line. */
  private beside(path: string): string {
    const t = own(own(this.notes, path), 'beside');
    return typeof t === 'string' ? ' ' + comment(t) : '';
  }

  /** The remarks that stand above an entry. */
  above(path: string, pad: string): void {
    for (const t of (own(own(this.notes, path), 'above') as string[] | undefined) ?? []) this.out.push(pad + comment(t));
  }

  /** A name and its value: lead stands before the name, pad under it. */
  private put(lead: string, name: string, v: unknown, pad: string, path: string): void {
    if (!blocky(v)) {
      this.out.push(`${lead}${name}: ${scalar(v)}${this.beside(path)}`);
      return;
    }
    const body = v.endsWith('\n') ? v.slice(0, -1) : v;
    const indicator = '|' + (DEEPER.test(body) ? '2' : '') + (body === v ? '-' : '');
    this.out.push(`${lead}${name}: ${indicator}${this.beside(path)}`);
    for (const l of body.split('\n')) this.out.push(l === '' ? '' : `${pad}  ${l}`);
  }

  /** The fields of a type in the order of the table; skip is the name of an entry of a list, written already. */
  fields(type: string, o: M, pad: string, path: string, skip: string): void {
    for (const f of fieldsOf(type)) {
      if (!Object.hasOwn(o, f.name) || f.name === skip) continue;
      const v = o[f.name];
      const here = join(path, f.name);
      const what = f.how.split(':', 1)[0];
      if (type === 'flow' && (what === 'list' || what === 'layout') && this.out.length) this.out.push('');
      this.above(here, pad);
      switch (what) {
        case 'scalar':
          this.put(pad, key(f.name), v, pad, here); // "yes" and "no" are exits
          break;
        case 'scalars':
          this.out.push(`${pad}${f.name}: ${inlined(v as unknown[])}${this.beside(here)}`);
          break;
        case 'object':
          this.out.push(`${pad}${f.name}:${this.beside(here)}`);
          this.fields(listOf(f.how).type, v as M, pad + '  ', here, '');
          break;
        case 'map':
        case 'layout': {
          const m = v as M;
          this.out.push(`${pad}${f.name}:${Object.keys(m).length ? '' : ' {}'}${this.beside(here)}`);
          // The places of the layout as their starts and steps are written, another map by name.
          const names = what === 'layout' ? stepIDs(this.def).filter((id) => Object.hasOwn(m, id)) : sorted(m);
          for (const k of names) {
            const p = `${here}/${seg(k)}`;
            this.above(p, pad + '  ');
            const x = m[k];
            if (Array.isArray(x)) this.out.push(`${pad}  ${key(k)}: ${inlined(x)}${this.beside(p)}`);
            else this.put(pad + '  ', key(k), x, pad + '  ', p);
          }
          break;
        }
        case 'list': {
          const l = v as M[];
          const { type: of, name } = listOf(f.how);
          this.out.push(`${pad}${f.name}:${l.length ? '' : ' []'}${this.beside(here)}`);
          l.forEach((e, i) => {
            if (type === 'flow' && f.name === 'steps' && i > 0) this.out.push('');
            const p = `${here}/${seg(e[name] as string)}`;
            this.above(p, pad + '  ');
            // The name of an entry is one line, whatever it holds.
            this.out.push(`${pad}  - ${name}: ${scalar(e[name])}${this.beside(p)}`);
            this.fields(of, e, pad + '    ', p, name);
          });
          break;
        }
      }
    }
  }
}

/**
 * A definition as code, in the one form. It takes what parse or a change of the
 * model gave: a definition of another shape throws.
 */
export function write(d: Definition): string {
  const w = new Writer(d);
  w.fields('flow', d, '', '', '');
  w.above('end', '');
  return w.out.join('\n') + '\n';
}
