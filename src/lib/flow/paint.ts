// What colours the lines of a flow's code (R.C46): the reader's own parts of a
// line, so that nothing is coloured as something it doesn't take. A line the
// reader refuses as a whole has no colour, and the lines of a text written with
// "|" are that text, whatever stands in them.
import { HEADER, inline, keyOf, split, text } from './read.ts';

export type Paint = 'key' | 'quoted' | 'comment';
export interface Span {
  from: number;
  to: number;
  as: Paint;
}

// A value written in quotes that the reader takes.
function quoted(value: string, at: number, out: Span[]): void {
  if (value[0] !== '"' && value[0] !== "'") return;
  try {
    text(value, 1);
  } catch {
    return;
  }
  out.push({ from: at, to: at + value.length, as: 'quoted' });
}

// The values of a list written as [a, b] that stand in quotes.
function listed(list: string, at: number, out: Span[]): void {
  try {
    inline(list, 1);
  } catch {
    return;
  }
  let from = -1;
  let quote = '';
  let begun = false;
  for (let i = 1; i < list.length - 1; i++) {
    const c = list[i];
    if (quote !== '') {
      if (quote === '"' && c === '\\') i++;
      else if (c === quote) {
        if (quote === "'" && list[i + 1] === "'") i++;
        else {
          out.push({ from: at + from, to: at + i + 1, as: 'quoted' });
          quote = '';
        }
      }
    } else if ((c === '"' || c === "'") && !begun) {
      quote = c;
      from = i;
      begun = true;
    } else if (c === ',') begun = false;
    else if (c !== ' ') begun = true;
  }
}

// One line that stands in no block of text: its spans, and where it opens a
// block, the column the block stands deeper than.
function line(raw: string): { spans: Span[]; block?: number } {
  const spans: Span[] = [];
  let l;
  try {
    l = split(raw, 1);
  } catch {
    return { spans };
  }
  if (l.comment !== undefined) spans.push({ from: l.at!, to: raw.length, as: 'comment' });
  if (l.text === '') return { spans };
  let at = l.indent;
  let said = l.text;
  // The dash of an entry: what it holds stands behind it.
  const dash = said.startsWith('- ');
  if (dash) {
    const after = said.slice(1).length - said.slice(1).replace(/^ +/, '').length;
    at += 1 + after;
    said = said.slice(1 + after);
  }
  let rest: string;
  try {
    rest = keyOf(1, said)[1];
  } catch {
    // A value of a list.
    if (dash) quoted(said, at, spans);
    return { spans };
  }
  const colon = said.lastIndexOf(':', said.length - rest.length - 1);
  spans.push({ from: at, to: at + colon, as: 'key' });
  if (rest === '') return { spans };
  const value = at + said.length - rest.length;
  if (rest[0] === '|') return HEADER.test(rest) ? { spans, block: l.indent } : { spans };
  if (rest[0] === '[') listed(rest, value, spans);
  else quoted(rest, value, spans);
  return { spans };
}

// A line reads the same wherever it stands: each is taken apart once, so that a
// key typed in a long code costs its own line.
const read = new Map<string, ReturnType<typeof line>>();
const MOST_READ = 5000;

function once(raw: string): ReturnType<typeof line> {
  let got = read.get(raw);
  if (!got) {
    got = line(raw);
    got.spans.sort((a, b) => a.from - b.from);
    if (read.size >= MOST_READ) read.clear();
    read.set(raw, got);
  }
  return got;
}

/** The coloured parts of each line of a code, in the order they stand. */
export function paint(lines: readonly string[]): Span[][] {
  // The column of the field whose text goes on, -1 outside of one.
  let block = -1;
  return lines.map((raw) => {
    if (block >= 0) {
      const indent = raw.length - raw.replace(/^ +/, '').length;
      if (indent === raw.length || indent > block) return [];
      block = -1;
    }
    const got = once(raw);
    if (got.block !== undefined) block = got.block;
    return got.spans;
  });
}
