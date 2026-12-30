// The palette and what it adds (R.C46): the kinds of start, the flow's own
// kinds and each service's commands, as the palette's answer names them. No
// list of kinds or commands is the page's own; the flow's own kinds stand in
// the order of figure 6. Pure, so npm test runs it under node.
import { actionName } from './automations.ts';
import { words } from './automationsWords.ts';
import { exitsOf, type Point } from './flow/drawing.ts';
import { entries, own, str, type Definition, type M } from './flow/form.ts';
import { addAfter, addStart, addStep, freeID, setFirst } from './flow/model.ts';
import type { Palette, PaletteCommand, PaletteService } from './palette.ts';

export type Item =
  | { of: 'start'; kind: string }
  | { of: 'step'; kind: string }
  | { of: 'command'; command: PaletteCommand };

export interface Listed {
  // key: one for each item of the palette.
  key: string;
  item: Item;
  label: string;
  summary?: string;
}

export interface Group {
  key: string;
  title: string;
  items: Listed[];
}

// The order of the flow's own kinds on the palette, as figure 6 has them.
const FLOW_ORDER = ['choose', 'each', 'parallel', 'wait', 'ask', 'tell', 'script', 'flow', 'model', 'answer', 'end'];
const placeOfKind = (kind: string) => {
  const at = FLOW_ORDER.indexOf(kind);
  return at < 0 ? FLOW_ORDER.length : at;
};

// The flow's own kinds are those the answer names beside an action, which is
// listed by its command. The page orders them and leaves none out: a kind the
// figure doesn't have comes after those it has, in the answer's order.
const flowKinds = (palette: Palette) => palette.steps.filter((k) => k !== 'action').sort((a, b) => placeOfKind(a) - placeOfKind(b));

const serviceTitle = (s: PaletteService) => s.title || s.service;

function all(palette: Palette): Group[] {
  return [
    {
      key: 'start',
      title: words.edit.start,
      items: palette.starts.map((kind) => ({ key: `start:${kind}`, item: { of: 'start' as const, kind }, label: words.start[kind] ?? kind })),
    },
    {
      key: 'flow',
      title: words.part.flow,
      items: flowKinds(palette).map((kind) => ({ key: `step:${kind}`, item: { of: 'step' as const, kind }, label: words.kindOf[kind] ?? kind })),
    },
    ...palette.services.map((s) => ({
      key: `service:${s.service}`,
      title: serviceTitle(s),
      items: s.commands.map((command) => ({
        key: `command:${command.name}`,
        item: { of: 'command' as const, command },
        label: actionName({ name: command.name, service: s.service }),
        summary: command.summary || undefined,
      })),
    })),
  ];
}

// groupsOf are the palette's groups with what the search finds: each of its
// words in an item's name, its command, its summary or its service's title. A
// group with nothing found is not there.
export function groupsOf(palette: Palette, search = ''): Group[] {
  const sought = search.toLowerCase().split(/\s+/).filter(Boolean);
  return all(palette)
    .map((group) => ({
      ...group,
      items: group.items.filter((listed) => {
        const command = listed.item.of === 'command' ? listed.item.command.name : '';
        const service = listed.item.of === 'command' ? group.title : '';
        const text = [listed.label, command, listed.summary ?? '', service].join('\n').toLowerCase();
        return sought.every((word) => text.includes(word));
      }),
    }))
    .filter((group) => group.items.length > 0);
}

// The entry a palette item is, with an id no other has.
export function entryFor(d: Definition, item: Item): M {
  if (item.of === 'command') {
    const { name } = item.command;
    const service = name.split(' ', 1)[0];
    return { id: freeID(d, actionName({ name, service })), kind: 'action', command: name };
  }
  const id = freeID(d, item.kind);
  // A loop begins empty, a side by side with two empty branches.
  if (item.kind === 'each') return { id, kind: item.kind, steps: [] };
  if (item.kind === 'parallel') return { id, kind: item.kind, branches: [newBranch([]), newBranch([BRANCH])] };
  return { id, kind: item.kind };
}

const BRANCH = 'branch';

// An empty branch, named as a new case of a choice is: branch, branch-2 and on.
export function newBranch(taken: string[]): M {
  let name = BRANCH;
  for (let n = 2; taken.includes(name); n++) name = `${BRANCH}-${n}`;
  return { name, steps: [] };
}

// Where a new step goes: after a start or a step, on the exit named or on the
// first that leads nowhere; into a frame that has nothing in it.
export interface After {
  id: string;
  exit?: string;
  // Where it stands on the drawing.
  at?: Point;
  // Into the frame, or its branch, as what it begins with.
  inside?: { branch?: string };
}

// Where a step chosen with the frame goes into it: the loop without a step, the
// first branch of a side by side that has none. Null for all else.
function room(entry: M): { branch?: string } | null {
  if (own(entry, 'kind') === 'each') return entries(own(entry, 'steps')).length ? null : {};
  if (own(entry, 'kind') !== 'parallel') return null;
  const empty = entries(own(entry, 'branches')).find((b) => !entries(own(b, 'steps')).length);
  return empty ? { branch: str(own(empty, 'name')) } : null;
}

// The start or the step of an id, wherever it stands.
export function entryOfID(d: Definition, id: string): { entry: M; start: boolean } | null {
  const start = entries(own(d, 'starts')).find((s) => own(s, 'id') === id);
  if (start) return { entry: start, start: true };
  const walk = (v: unknown): M | null => {
    for (const s of entries(v)) {
      if (own(s, 'id') === id) return s;
      const within = walk(own(s, 'steps')) ?? entries(own(s, 'branches')).map((b) => walk(own(b, 'steps'))).find(Boolean);
      if (within) return within;
    }
    return null;
  };
  const step = walk(own(d, 'steps'));
  return step ? { entry: step, start: false } : null;
}

// added is the definition with the item in it, and the id of what was added. A
// start stands by itself. A step goes after the one named, between it and where
// its exit led; with none named, or one with no way on, it stands by itself. A
// frame named without an exit takes it in while it has room for a first step.
export function added(d: Definition, item: Item, after: After | null): { definition: Definition; id: string } {
  const entry = entryFor(d, item);
  const id = str(entry.id);
  if (item.of === 'start') return { definition: addStart(d, entry), id };
  const from = after ? entryOfID(d, after.id) : null;
  const into = after && from && !from.start && after.exit === undefined ? (after.inside ?? room(from.entry)) : null;
  if (after && into) {
    const out = addStep(d, entry, { frame: after.id, branch: into.branch });
    return { definition: setFirst(out, after.id, id, into.branch), id };
  }
  if (!after || !from || exitsOf(from.entry, from.start).length === 0) return { definition: addStep(d, entry, { at: after?.at }), id };
  return { definition: addAfter(d, after.id, entry, { exit: after.exit, at: after.at }), id };
}
