// The loops and branches of a run (R.C52): which item of a loop is asked for and
// which answer still counts, what a frame's mark says, and in which item a row
// was. Pure, so npm test runs it under node.
import { shown } from './automations.ts';
import { words } from './automationsWords.ts';
import { countText, type Item, type RunMark } from './automationRuns.ts';
import { isFrame } from './flow/drawing.ts';
import { entries, isText, own, str, type Definition, type M } from './flow/form.ts';

// ─── the frames of a flow ────────────────────────────────────────────────────

export interface FrameInfo {
  kind: string;
  title?: string;
  // The frame it stands in.
  parent?: string;
  // The names of a side by side's branches.
  branches: string[];
}

export function framesOf(d: Definition | null | undefined): Map<string, FrameInfo> {
  const out = new Map<string, FrameInfo>();
  const level = (holder: unknown, parent: string | undefined) => {
    for (const s of entries(holder)) {
      if (!isFrame(s)) continue;
      const id = str(own(s, 'id'));
      const title = own(s, 'title');
      const branches = entries(own(s, 'branches'));
      out.set(id, {
        kind: str(own(s, 'kind')),
        ...(isText(title) ? { title } : null),
        ...(parent === undefined ? null : { parent }),
        branches: branches.map((b: M) => str(own(b, 'name'))),
      });
      level(own(s, 'steps'), id);
      for (const b of branches) level(own(b, 'steps'), id);
    }
  };
  level(d ? own(d, 'steps') : undefined, undefined);
  return out;
}

// The loops a frame stands in, from the inside out.
export function loopsAround(frames: Map<string, FrameInfo>, id: string): string[] {
  const out: string[] = [];
  for (let at = frames.get(id)?.parent; at !== undefined; at = frames.get(at)?.parent) {
    if (frames.get(at)?.kind === 'each') out.push(at);
  }
  return out;
}

// ─── which item ──────────────────────────────────────────────────────────────

// The items somebody chose, by the loop's id. A loop without one shows what the
// server does.
export type Chosen = ReadonlyMap<string, number>;

export const itemQuery = (chosen: Chosen): string => [...chosen].map(([frame, n]) => `&item=${encodeURIComponent(`${frame}:${n}`)}`).join('');

// What a press or a typed number asks for.
export type Choice = { by: number } | { to: number };

// One read of the marks, with what it was asked with.
export interface Ticket {
  seq: number;
  choice: number;
  items: Chosen;
}

const clamp = (n: number, total: number) => Math.min(total, Math.max(1, n));

// The choices of a run's page. Presses add up, the last one counts: an answer
// asked with what was chosen before is dropped, as is one that comes after a
// later one.
export class Items {
  private wanted = new Map<string, number>();
  // What the marks that are shown were asked with.
  private kept: Chosen = new Map();
  private choice = 0;
  private sent = 0;
  private taken = 0;

  chosen(): Chosen {
    return this.wanted;
  }

  // False where nothing else is asked for now.
  choose(frames: Map<string, FrameInfo>, frame: string, shownItem: number, total: number, how: Choice): boolean {
    const from = this.wanted.get(frame) ?? shownItem;
    const to = clamp('by' in how ? from + how.by : how.to, total);
    // A step past an end asks nothing; a number that is typed is chosen, the one
    // shown too.
    if ('by' in how ? to === from : to === this.wanted.get(frame)) return false;
    this.wanted.set(frame, to);
    // In a loop inside a loop the inner choice goes with the outer item.
    for (const inner of [...this.wanted.keys()]) if (loopsAround(frames, inner).includes(frame)) this.wanted.delete(inner);
    this.choice++;
    return true;
  }

  ask(): Ticket {
    return { seq: ++this.sent, choice: this.choice, items: new Map(this.wanted) };
  }

  // What becomes of the marks a read answered, beside those that are shown:
  // taken, dropped as older, or asked anew where an outer loop's item changed
  // under a choice inside it.
  answered(ticket: Ticket, frames: Map<string, FrameInfo>, before: RunMark[], after: RunMark[]): 'take' | 'drop' | 'again' {
    if (ticket.choice !== this.choice || ticket.seq < this.taken) return 'drop';
    const itemOf = (marks: RunMark[], frame: string) => {
      const m = marks.find((x) => x.step === frame);
      return m && `${m.path} ${m.shown ?? 0}`;
    };
    const stale = [...this.wanted.keys()].filter((inner) =>
      loopsAround(frames, inner).some((outer) => {
        const was = itemOf(before, outer);
        return was !== undefined && was !== itemOf(after, outer);
      }),
    );
    if (stale.length) {
      for (const inner of stale) this.wanted.delete(inner);
      this.choice++;
      return 'again';
    }
    this.taken = ticket.seq;
    // What is shown is what is held: a loop that came back with fewer items
    // shows another number than was asked for.
    const held = new Map(ticket.items);
    for (const frame of held.keys()) {
      const n = after.find((m) => m.step === frame)?.shown;
      if (n) held.set(frame, n);
    }
    this.kept = held;
    this.wanted = new Map(held);
    return 'take';
  }

  // The read a choice asked for failed: what is shown stays chosen. False where
  // another choice was made since, whose read says how it is.
  failed(ticket: Ticket): boolean {
    if (ticket.choice !== this.choice) return false;
    this.wanted = new Map(this.kept);
    this.choice++;
    return true;
  }
}

// The number that is typed into a loop's field, within its ends; null where
// there is none.
export function typedItem(text: string, total: number): number | null {
  const found = /-?\d+/.exec(text.replace(/(\d)[,'\u2019](?=\d{3})/g, '$1'));
  return found ? clamp(Number(found[0]), total) : null;
}

// ─── what a frame and a row say ──────────────────────────────────────────────

// “19 done · 1 failed”, and “20 done” where none failed.
export function countsText(of: { done: number; failed: number }): string {
  const done = `${countText(of.done)} ${words.run.state.done}`;
  return of.failed > 0 ? `${done} · ${countText(of.failed)} ${words.run.state.failed}` : done;
}

export interface ItemLine {
  // The loop's title or id, where a row is in a loop inside a loop.
  of?: string;
  // “item 15 of 20”, or a branch's name.
  text: string;
  name?: boolean;
}

// The frames as the items of a question name them, for where no flow is read.
export function framesNamed(items: Item[] | undefined): Map<string, FrameInfo> {
  return new Map(
    (items ?? []).map((i) => {
      const branches: string[] = [];
      if (i.branch !== undefined && i.n !== undefined) branches[i.n - 1] = i.branch;
      return [i.frame, { kind: i.branch === undefined ? 'each' : 'parallel', title: i.title, branches }];
    }),
  );
}

// In which items and branches a row was, a line each, from the outside in. What
// the flow can't say, as it can't be read, is left out.
export function itemLines(items: Item[] | undefined, frames: Map<string, FrameInfo>): ItemLine[] {
  const branch = (i: Item) => frames.get(i.frame)?.kind === 'parallel';
  const loops = (items ?? []).filter((i) => !branch(i) && i.n !== undefined).length;
  return (items ?? []).flatMap((i): ItemLine[] => {
    if (i.n === undefined) return [];
    if (branch(i)) {
      const name = frames.get(i.frame)!.branches[i.n - 1];
      return name === undefined ? [] : [{ text: shown(name), name: true }];
    }
    const text = words.run.item(countText(i.n), countText(i.of));
    return [loops > 1 ? { of: shown(frames.get(i.frame)?.title ?? i.frame), text } : { text }];
  });
}
