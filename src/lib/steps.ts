// The palette and what it adds (R.C46): the kinds of start, the flow's own
// kinds and each service's commands, as the palette's answer names them. No
// list of kinds or commands is the page's own; the flow's own kinds stand in
// the order of figure 6. Pure, so npm test runs it under node.
import { actionName } from './automations.ts';
import { words } from './automationsWords.ts';
import { CAPTION, drawing, exitsOf, sizeOf, type Card, type Point } from './flow/drawing.ts';
import { entries, own, str, type Definition, type M } from './flow/form.ts';
import { factGroups } from './factForm.ts';
import { addAfter, addStart, addStep, connect, freeID, moveAll, onwardOf, placeOf, setFirst } from './flow/model.ts';
import { offered, type Palette, type PaletteAutomation, type PaletteCommand, type PaletteFact, type PaletteService } from './palette.ts';

export type Item =
  // fact: the one it starts by, or waits for.
  | { of: 'start'; kind: string; fact?: PaletteFact }
  | { of: 'step'; kind: string; fact?: PaletteFact }
  | { of: 'command'; command: PaletteCommand }
  // Another automation, run as a step.
  | { of: 'automation'; automation: PaletteAutomation };

export interface Listed {
  // key: one for each item of the palette.
  key: string;
  item: Item;
  label: string;
  summary?: string;
  // Tells a fact's start from its wait, which stand under one label.
  word?: string;
  // An automation's full name, under its title.
  name?: string;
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
// listed by its command, and a flow, listed by the automation it runs. The page
// orders them and leaves none out: a kind the figure doesn't have comes after
// those it has, in the answer's order.
const flowKinds = (palette: Palette) => palette.steps.filter((k) => k !== 'action' && k !== 'flow').sort((a, b) => placeOfKind(a) - placeOfKind(b));

// The kind of start or of step an item adds.
export const kindOfItem = (item: Item): string => (item.of === 'command' ? 'action' : item.of === 'automation' ? 'flow' : item.kind);

const serviceTitle = (s: PaletteService) => s.title || s.service;

// Each fact on offer gives a start and a wait, where the platform runs them.
function factItems(facts: PaletteFact[]): Listed[] {
  return facts.flatMap((fact) => [
    { key: `fact-start:${fact.name}`, item: { of: 'start' as const, kind: 'fact', fact }, label: fact.label || fact.name, word: words.edit.start },
    { key: `fact-wait:${fact.name}`, item: { of: 'step' as const, kind: 'wait', fact }, label: fact.label || fact.name, word: words.kindOf.wait },
  ]);
}

// self: the automation that is edited.
function all(palette: Palette, self: string): Group[] {
  const facted = palette.starts.includes('fact') ? factGroups(palette) : [];
  const commandsOf = (s: PaletteService): Listed[] =>
    s.commands.map((command) => ({
      key: `command:${command.name}`,
      item: { of: 'command' as const, command },
      label: actionName({ name: command.name, service: s.service }),
      summary: command.summary || undefined,
    }));
  const facts = (service: string) => factItems(facted.find((g) => g.service === service)?.facts ?? []);
  return [
    {
      key: 'start',
      title: words.edit.start,
      // A start by a fact is listed by its fact.
      items: palette.starts.filter((kind) => kind !== 'fact').map((kind) => ({ key: `start:${kind}`, item: { of: 'start' as const, kind }, label: words.start[kind] ?? kind })),
    },
    {
      key: 'flow',
      title: words.part.flow,
      items: flowKinds(palette).map((kind) => ({ key: `step:${kind}`, item: { of: 'step' as const, kind }, label: words.kindOf[kind] ?? kind })),
    },
    {
      key: 'automations',
      title: words.title,
      items: offered(palette, self).map((automation) => ({
        key: `automation:${automation.name}`,
        item: { of: 'automation' as const, automation },
        label: automation.title || automation.name,
        name: automation.name,
      })),
    },
    ...palette.services.map((s) => ({ key: `service:${s.service}`, title: serviceTitle(s), items: [...commandsOf(s), ...facts(s.service)] })),
    ...facted.filter((g) => !palette.services.some((s) => s.service === g.service)).map((g) => ({ key: `service:${g.service}`, title: g.title, items: factItems(g.facts) })),
  ];
}

// groupsOf are the palette's groups with what the search finds: each of its
// words in an item's name, its command, its summary or its service's title; an
// automation's title and full name. A group with nothing found is not there.
export function groupsOf(palette: Palette, search = '', self = ''): Group[] {
  const sought = search.toLowerCase().split(/\s+/).filter(Boolean);
  return all(palette, self)
    .map((group) => ({
      ...group,
      items: group.items.filter((listed) => {
        const fact = listed.item.of === 'start' || listed.item.of === 'step' ? listed.item.fact : undefined;
        const command = listed.item.of === 'command' ? listed.item.command.name : (fact?.name ?? listed.name ?? '');
        const service = listed.item.of === 'command' || listed.item.of === 'automation' || fact ? group.title : '';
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
  if (item.of === 'automation') {
    const { name } = item.automation;
    return { id: freeID(d, name.slice(name.indexOf('.') + 1)), kind: 'flow', flow: name };
  }
  const id = freeID(d, item.kind);
  // A loop begins empty, a side by side with two empty branches.
  if (item.fact) return { id, kind: item.kind, fact: item.fact.name };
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

// Where a step chosen with the frame goes into it: a loop without a step, a side
// by side whose branches are all empty, into the first. Null for all else.
function room(entry: M): { branch?: string } | null {
  if (own(entry, 'kind') === 'each') return entries(own(entry, 'steps')).length ? null : {};
  if (own(entry, 'kind') !== 'parallel') return null;
  const branches = entries(own(entry, 'branches'));
  if (!branches.length || branches.some((b) => entries(own(b, 'steps')).length)) return null;
  return { branch: str(own(branches[0], 'name')) };
}

// The step a loop, or a branch of a side by side, begins with.
function firstIn(d: Definition, frame: string, branch?: string): string | undefined {
  const entry = entryOfID(d, frame)!.entry;
  const holder = branch === undefined ? entry : entries(own(entry, 'branches')).find((b) => own(b, 'name') === branch);
  const first = own(holder, 'first');
  return entries(own(holder, 'steps')).some((s) => own(s, 'id') === first) ? str(first) : undefined;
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

// A new card, or a frame grown by it, that reaches into the row of the branch
// below: what was placed by hand in the rows below moves down by as much.
export function spaced(d: Definition, id: string): Definition {
  let out = d;
  for (let at: string | undefined = id; at !== undefined; ) {
    const { cards, frames } = drawing(out);
    const all: Card[] = [...cards, ...frames];
    const card: Card = all.find((c) => c.id === at)!;
    const frame = frames.find((f) => f.id === card.frame);
    const row = frame?.rows?.find((r) => r.name === card.branch);
    if (frame && row) {
      const lower = frame.rows!.filter((r) => r.top > row.top).map((r) => r.name);
      const below = all.filter((c) => c.frame === frame.id && lower.includes(c.branch!) && own(own(out, 'layout') as M | undefined, c.id) !== undefined);
      const over = card.position.y + sizeOf(card).height - Math.min(...below.map((c) => c.position.y - CAPTION));
      if (below.length && over > 0) out = moveAll(out, below.map((c) => ({ id: c.id, position: { x: c.position.x, y: c.position.y + over } })));
    }
    at = card.frame;
  }
  return out;
}

// added is the definition with the item in it, and the id of what was added. A
// start stands by itself. A step goes after the one named, between it and where
// its exit led; with none named, or one with no way on, it stands by itself
// on the same level. A frame named without an exit takes it in while it is
// empty; asked into a frame, it stands before what was first there. What was
// reached before is reached after every one of these.
export function added(d: Definition, item: Item, after: After | null): { definition: Definition; id: string } {
  const made = put(d, item, after);
  return { definition: spaced(made.definition, made.id), id: made.id };
}

function put(d: Definition, item: Item, after: After | null): { definition: Definition; id: string } {
  const entry = entryFor(d, item);
  const id = str(entry.id);
  if (item.of === 'start') return { definition: addStart(d, entry), id };
  const from = after ? entryOfID(d, after.id) : null;
  const into = after && from && !from.start && after.exit === undefined ? (after.inside ?? room(from.entry)) : null;
  if (after && into) {
    const first = firstIn(d, after.id, into.branch);
    const onward = onwardOf(entry.kind);
    let out = addStep(d, entry, { frame: after.id, branch: into.branch });
    // An answer or an end leads to nothing: what was first stays first.
    if (first !== undefined && !onward) return { definition: out, id };
    if (first !== undefined) out = connect(out, id, onward!, first);
    return { definition: setFirst(out, after.id, id, into.branch), id };
  }
  if (!after || !from) return { definition: addStep(d, entry, { at: after?.at }), id };
  if (exitsOf(from.entry, from.start).length === 0) return { definition: addStep(d, entry, { ...placeOf(d, after.id), at: after.at }), id };
  return { definition: addAfter(d, after.id, entry, { exit: after.exit, at: after.at }), id };
}
