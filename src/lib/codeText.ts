// What the view code (R.C46) does with a flow's code as a text: the lines a
// change of another view writes into it, the start or step a line belongs to,
// the lines of the places that are folded, and the signs that can't be seen.
// Pure, so npm test runs it under node.
import { hiddenRanges } from './flow/form.ts';
import { paint } from './flow/paint.ts';
import { parse, type Lines } from './flow/read.ts';
import { entryOf } from './flowList.ts';

// The title a file's code says, on one line; '' where the code has a fault or
// says none.
export function titleOfCode(code: string): string {
  const title = parse(code).definition?.title;
  return typeof title === 'string' ? title.replace(/\n+/g, ' ').trim() : '';
}

// The text as the field holds it: every line ends with one line feed.
export const normalized = (code: string): string => code.replace(/\r\n?/g, '\n');

export interface Splice {
  from: number;
  to: number;
  insert: string;
}

// Past this many lines gone and come the middle is written as one.
const MOST_EDITS = 1500;

// The lines of a text, each with its line feed.
const linesOf = (s: string): string[] => s.split(/(?<=\n)/);

// Myers' walk over two lists of lines: the runs that differ, as [from, to) of
// the old and of the new. Null where there are more than MOST_EDITS.
function differing(a: string[], b: string[]): [number, number, number, number][] | null {
  const n = a.length;
  const m = b.length;
  const most = Math.min(n + m, MOST_EDITS);
  const off = most + 1;
  const v = new Int32Array(2 * off + 1);
  const trace: Int32Array[] = [];
  let found = -1;
  for (let d = 0; d <= most && found < 0; d++) {
    trace.push(v.slice(off - d - 1, off + d + 2));
    for (let k = -d; k <= d; k += 2) {
      let x = k === -d || (k !== d && v[off + k - 1] < v[off + k + 1]) ? v[off + k + 1] : v[off + k - 1] + 1;
      let y = x - k;
      while (x < n && y < m && a[x] === b[y]) {
        x++;
        y++;
      }
      v[off + k] = x;
      if (x >= n && y >= m) {
        found = d;
        break;
      }
    }
  }
  if (found < 0) return null;
  // Back along the way: each step is one line gone or come.
  const edits: [number, number, number, number][] = [];
  let x = n;
  let y = m;
  for (let d = found; d > 0; d--) {
    const before = trace[d];
    const at = (k: number) => before[k + d + 1];
    const k = x - y;
    const down = k === -d || (k !== d && at(k - 1) < at(k + 1));
    const px = at(down ? k + 1 : k - 1);
    const py = px - (down ? k + 1 : k - 1);
    edits.push(down ? [px, px, py, py + 1] : [px, px + 1, py, py]);
    x = px;
    y = py;
  }
  edits.reverse();
  // Neighbours are one run.
  const runs: [number, number, number, number][] = [];
  for (const e of edits) {
    const last = runs[runs.length - 1];
    if (last && e[0] <= last[1] && e[2] <= last[3]) {
      last[1] = Math.max(last[1], e[1]);
      last[3] = Math.max(last[3], e[3]);
    } else runs.push([...e]);
  }
  return runs;
}

// changesBetween are the splices that make one text of another, in the places of
// the old one: only the lines that differ, and of each run only what differs
// at its ends, so that the cursor and what is folded stay where they are.
export function changesBetween(old: string, next: string): Splice[] {
  if (old === next) return [];
  const a = linesOf(old);
  const b = linesOf(next);
  let head = 0;
  while (head < a.length && head < b.length && a[head] === b[head]) head++;
  let tail = 0;
  while (tail < a.length - head && tail < b.length - head && a[a.length - 1 - tail] === b[b.length - 1 - tail]) tail++;
  const am = a.slice(head, a.length - tail);
  const bm = b.slice(head, b.length - tail);
  const runs = differing(am, bm) ?? [[0, am.length, 0, bm.length]];
  const starts = [0];
  for (const l of a) starts.push(starts[starts.length - 1] + l.length);
  return runs.flatMap(([from, to, bFrom, bTo]) => {
    const was = am.slice(from, to).join('');
    const is = bm.slice(bFrom, bTo).join('');
    let p = 0;
    while (p < was.length && p < is.length && was[p] === is[p]) p++;
    let s = 0;
    while (s < was.length - p && s < is.length - p && was[was.length - 1 - s] === is[is.length - 1 - s]) s++;
    if (was.length === p + s && is.length === p + s) return [];
    const at = starts[head + from];
    return [{ from: at + p, to: at + was.length - s, insert: is.slice(p, is.length - s) }];
  });
}

// The start or the step a line of the code belongs to, "" for none. A line with
// a remark alone belongs to what stands after it, an empty one to what stands
// before. Lines are counted from 1.
export function entryAt(code: string, lines: Lines, line: number): string {
  const all = normalized(code).split('\n');
  const spans = paint(all);
  const remark = (i: number) => spans[i]?.length === 1 && spans[i][0].as === 'comment' && all[i].slice(0, spans[i][0].from).trim() === '';
  const empty = (i: number) => all[i]?.trim() === '';
  let at = Math.min(line, all.length) - 1;
  while (at > 0 && empty(at)) at--;
  while (at < all.length && (remark(at) || empty(at))) at++;
  if (at >= all.length) return '';
  let best = '';
  let found = 0;
  for (const [path, n] of lines) {
    if (n <= at + 1 && n >= found) {
      best = path;
      found = n;
    }
  }
  return entryOf(best);
}

// The line a start or a step is first written on, 0 where it is on none.
export function lineOfEntry(lines: Lines, id: string): number {
  let at = 0;
  for (const [path, n] of lines) if (entryOf(path) === id && (at === 0 || n < at)) at = n;
  return at;
}

// The lines under "layout:", as places in the text: from behind the colon to the
// end of the last of them. Null where there is nothing to fold.
export function layoutFold(code: string): { from: number; to: number; first: number; last: number } | null {
  const all = code.split('\n');
  const head = all.findIndex((l) => /^layout:\s*(#.*)?$/.test(l));
  if (head < 0) return null;
  let last = head;
  for (let i = head + 1; i < all.length; i++) {
    if (all[i].trim() === '') continue;
    if (!all[i].startsWith(' ')) break;
    last = i;
  }
  if (last === head) return null;
  let at = 0;
  for (let i = 0; i < head; i++) at += all[i].length + 1;
  const from = at + 'layout:'.length;
  let to = at + all[head].length;
  for (let i = head + 1; i <= last; i++) to += all[i].length + 1;
  return { from, to, first: head + 1, last: last + 1 };
}

// What the field shows as its code, as every page does: control and format
// characters, separators and every space but the plain one, and the platform's
// signs that are not seen. The line break and the tab are left.
export const unseen = (): RegExp =>
  new RegExp(
    `(?![ \\n\\t])[\\p{Cc}\\p{Cf}\\p{Zl}\\p{Zp}\\p{Zs}${hiddenRanges.map(([a, b]) => `\\u{${a.toString(16)}}-\\u{${b.toString(16)}}`).join('')}]`,
    'gu',
  );
