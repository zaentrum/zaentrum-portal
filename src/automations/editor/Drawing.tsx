// The view drawing (R.C46): the flow's cards on the design system's canvas.
// The canvas keeps nothing: what a person does on it is a change to the
// definition (lib/drawn), and only a drag under way is held here.
import { useEffect, useMemo, useRef, useState, type ReactNode, type Ref } from 'react';
import { Button } from '@nalet/design-system';
import {
  Canvas,
  CanvasText,
  type CanvasCard,
  type CanvasChange,
  type CanvasDrop,
  type CanvasFrame,
  type CanvasHandle,
  type CanvasOpenEnd,
} from '@nalet/design-system/canvas';
import '@nalet/design-system/canvas.css';
import { CircleAlert, StickyNote, TriangleAlert } from 'lucide-react';
import { shown } from '../../lib/automations';
import { words } from '../../lib/automationsWords';
import { mayConnect, moved, removed } from '../../lib/drawn';
import { CARD_WIDTH, drawing, type Card, type Point } from '../../lib/flow/drawing';
import type { Definition } from '../../lib/flow/form';
import { connect, tidy } from '../../lib/flow/model';
import { allOf, listOf, remarksOf, type Mark } from '../../lib/flowList';
import { namer } from '../../lib/from';
import type { Palette } from '../../lib/palette';
import { ownWords, redExit, type Sight as RunSight } from '../../lib/runDrawing';
import { framesOf, loopsAround, type Choice } from '../../lib/runItems';
import { KindIcon, kindWord } from '../FlowList';
import { ItemField } from '../ItemField';
import { RunStatus } from '../runParts';
import { FrameHead } from './FrameHead';
import Reach, { type Sight } from './reach';

// One object for good: the canvas draws every card anew for other words.
const CANVAS_WORDS = { allInView: words.edit.all };

// Another one's words on one line, cut where the card ends; whole under the
// pointer.
const line = (text: string, whole = text) => <bdi title={shown(whole)}>{shown(text)}</bdi>;

export interface DrawingProps {
  definition: Definition;
  // For what a value from before and a decision point are called.
  palette: Palette | null;
  marks: Mark[];
  // In a comparison: the word at a start or a step that is new or changed.
  differs?: Map<string, string>;
  // One thing at most is selected: an entry or a connection.
  selected: string | null;
  connection: string | null;
  // The drawing takes no change; grey: it is the flow as the code last could be
  // read, not as it stands.
  readOnly: boolean;
  grey?: boolean;
  onChange: (change: (d: Definition) => Definition) => void;
  onSelect: (id: string) => void;
  onLetGo: (id: string) => void;
  onSelectConnection: (id: string) => void;
  onLetGoConnection: (id: string) => void;
  // A card opened by Enter or a double press.
  onOpen: (id: string) => void;
  onAdd: (after: string) => void;
  onDrop: (drop: CanvasDrop) => void;
  onOpenEnd: (end: CanvasOpenEnd) => void;
  // What brings a card into sight and gives it the focus.
  sight: Ref<Sight>;
  // What a flow without a start shows: the starts.
  empty?: ReactNode;
  // A run drawn on the flow, to read: what each card and connection shows of
  // it. It comes with readOnly.
  run?: RunSight;
  // Another item of one of the run's loops is asked for.
  onItem?: (frame: string, how: Choice) => void;
  // A field on a frame's head has the focus: brought into sight.
  onReach?: (field: HTMLElement) => void;
  // The card that stands in the middle where all in view would be too small.
  middle?: string | null;
}

export default function Drawing(props: DrawingProps) {
  const { definition, palette, marks, selected, connection, readOnly, onChange, onSelect, onLetGo, onSelectConnection, onLetGoConnection } = props;
  const { onOpen, onAdd, onDrop, onOpenEnd, sight, empty, grey, run, middle, differs } = props;
  // The newest of the callbacks, for the fields that are kept with their cards.
  const asks = useRef(props);
  asks.current = props;
  // In a run a card stays the same object while nothing of it changes: the
  // marks are read anew every 5 seconds.
  const kept = useRef(new WeakMap<Card, { as: string; drawn: unknown }>());
  function once<T>(card: Card, make: () => T): T {
    if (!run) return make();
    const as = JSON.stringify([calls.get(card.id), over(card.id)?.props.title, selected === card.id, run.cards.get(card.id), run.items.get(card.id)]);
    const held = kept.current.get(card);
    if (held?.as === as) return held.drawn as T;
    const drawn = make();
    kept.current.set(card, { as, drawn });
    return drawn;
  }

  // What a card shows of the run: the canvas's own mark, or the sign with the
  // word and its value as a note, which is read out by its label alone.
  function seenOn(id: string) {
    const seen = run?.cards.get(id);
    if (!seen) return { notes: [] };
    const own = ownWords(seen);
    if (!own) return { notes: [], mark: seen.state as 'done' | 'failed' | 'running' | 'waiting' | 'unreached', markText: seen.value };
    return { notes: [{ label: own.heard, icon: <RunStatus state={seen.state} appearance="text" text={own.shown} className="nc-canvas__mark" /> }] };
  }
  const handle = useRef<CanvasHandle>(null);
  const shownAt = useMemo(() => drawing(definition), [definition]);
  const calls = useMemo(() => new Map(allOf(listOf(definition, namer(definition, palette))).map((e) => [e.id, e.calls])), [definition, palette]);
  const remarks = useMemo(() => remarksOf(definition), [definition]);
  const [dragged, setDragged] = useState<Record<string, Point>>({});

  // What is gone from the flow is forgotten: a card that comes back stands where
  // the code says, and a connection unselected.
  useEffect(() => {
    const there = new Set([...shownAt.cards, ...shownAt.frames].map((c) => c.id));
    setDragged((now) => (Object.keys(now).every((id) => there.has(id)) ? now : Object.fromEntries(Object.entries(now).filter(([id]) => there.has(id)))));
    if (connection !== null && !shownAt.connections.some((c) => c.id === connection)) onLetGoConnection(connection);
  }, [shownAt, connection]);

  // A card's kind, then its title or id, then what it calls, and its marks.
  function item(card: Card) {
    const kind = kindWord(card.kind, card.start);
    const name = card.title ?? card.id;
    const errors = marks.filter((m) => m.id === card.id && !m.hint).length;
    const hint = marks.some((m) => m.id === card.id && m.hint);
    const { notes, mark, markText } = seenOn(card.id);
    return {
      id: card.id,
      position: card.position,
      ...(card.frame === undefined ? null : { frame: card.frame }),
      label: [kind, name, ...(calls.get(card.id) ?? [])].map(shown).join(' '),
      exits: card.exits.map((e) => {
        const label = e.id.startsWith('case:') ? shown(e.name) : (words.exit[e.name] ?? e.name);
        return {
          id: e.id,
          ...(e.head ? { name: label } : { label }),
          tone: e.id === 'failed' ? ('failed' as const) : ('plain' as const),
        };
      }),
      entry: !card.start,
      ...(mark ? { mark, markText } : null),
      marks: [
        ...notes,
        ...(differs?.has(card.id) ? [{ label: differs.get(card.id)!, tone: 'information' as const }] : []),
        ...(errors ? [{ label: `${words.edit.problems} ${errors}`, tone: 'error' as const, icon: <CircleAlert aria-hidden size={12} />, text: String(errors) }] : []),
        ...(hint ? [{ label: words.edit.hint, tone: 'warning' as const, icon: <TriangleAlert aria-hidden size={12} /> }] : []),
        ...(remarks.has(card.id) ? [{ label: words.fieldOf.remark, icon: <StickyNote aria-hidden size={12} /> }] : []),
      ],
      selected: selected === card.id,
    };
  }

  // Under a card's title: what it calls or asks; of an answer and an end the
  // outcome and the reason.
  function under(card: Card): string | undefined {
    const lines = calls.get(card.id) ?? [];
    if (!card.start && (card.kind === 'answer' || card.kind === 'end')) return lines.join(' · ') || undefined;
    return lines[0];
  }

  // At a frame's head: its list, by the step that leaves it.
  function over(id: string) {
    const list = calls.get(id)?.[0];
    if (list === undefined) return undefined;
    const from = list.split('.')[0];
    return line(calls.has(from) ? from : list, list);
  }

  // A frame's head: in a run it gives way where the frame is narrow.
  function headOf(frame: Card) {
    const parts = {
      icon: <KindIcon kind={frame.kind} start={false} />,
      kind: kindWord(frame.kind, false),
      title: line(frame.title ?? frame.id),
      detail: over(frame.id),
    };
    return run ? <FrameHead {...parts} /> : <CanvasText inline {...parts} />;
  }

  // The number field of a loop the run came to.
  function fieldOf(frame: Card) {
    const item = run?.items.get(frame.id);
    if (!item) return undefined;
    return (
      <ItemField
        n={item.n}
        total={item.total}
        name={shown(frame.title ?? frame.id)}
        onChoose={(how) => asks.current.onItem?.(frame.id, how)}
        onReach={(field) => asks.current.onReach?.(field)}
        onGone={(within) => {
          const at = (id: string) => within.querySelector<HTMLElement>(`[data-nc-card="${CSS.escape(id)}"]`);
          // The next loop further out that has a field, else the loop's frame.
          const outer = loopsAround(framesOf(asks.current.definition), frame.id).map((id) => at(id)?.querySelector<HTMLElement>('.item-field__number'));
          (outer.find(Boolean) ?? at(frame.id) ?? within).focus({ preventScroll: true });
        }}
      />
    );
  }

  // The canvas draws anew what is another object than before, so a card stays
  // the same one until something of it changes: a drag redraws what is dragged.
  const still = useMemo(() => {
    const cards: CanvasCard[] = shownAt.cards.map((card) => once(card, () => {
      const detail = under(card);
      return {
        ...item(card),
        width: CARD_WIDTH,
        // Where the flow begins.
        accent: card.start,
        content: (
          <CanvasText
            icon={<KindIcon kind={card.kind} start={card.start} />}
            kind={kindWord(card.kind, card.start)}
            title={line(card.title ?? card.id)}
            detail={detail === undefined ? undefined : line(detail)}
          />
        ),
      };
    }));
    const frames: CanvasFrame[] = shownAt.frames.map((frame) => once(frame, () => ({
      ...item(frame),
      size: frame.size,
      head: headOf(frame),
      tools: fieldOf(frame),
      // Each branch is named above the first of what stands in it.
      captions: (frame.branches ?? []).flatMap((branch) => {
        const its = [...shownAt.cards, ...shownAt.frames].filter((c) => c.frame === frame.id && c.branch === branch);
        if (!its.length) return [];
        return [{ id: branch, text: shown(branch), position: { x: 8, y: Math.min(...its.map((c) => c.position.y)) - 18 } }];
      }),
    })));
    return { cards, frames };
  }, [shownAt, calls, marks, differs, remarks, selected, run]);
  // Own keys only: constructor is a step's id too.
  const cards = useMemo(() => still.cards.map((c) => (Object.hasOwn(dragged, c.id) ? { ...c, position: dragged[c.id] } : c)), [still, dragged]);
  const frames = useMemo(() => still.frames.map((f) => (Object.hasOwn(dragged, f.id) ? { ...f, position: dragged[f.id] } : f)), [still, dragged]);
  const went = run && [...run.taken].join(' ');
  // In a run a connection taken is bright, and red by failed or late; the
  // others are grey.
  const connections = useMemo(
    () =>
      shownAt.connections.map((c) => {
        const taken = run?.taken.has(c.id);
        const red = run ? taken && redExit(c.exit) : c.exit === 'failed';
        return { ...c, tone: red ? ('failed' as const) : ('plain' as const), selected: c.id === connection, ...(run ? { taken, dimmed: !taken } : null) };
      }),
    [shownAt, connection, went],
  );

  function change(changes: CanvasChange[]) {
    const moves: { id: string; position: Point }[] = [];
    const dragging: Record<string, Point> = {};
    for (const c of changes) {
      if (c.type === 'move') {
        if (c.dragging) dragging[c.id] = c.position;
        else moves.push({ id: c.id, position: c.position });
      } else if (c.type === 'select') {
        if (c.of === 'card') (c.selected ? onSelect : onLetGo)(c.id);
        else if (!c.selected) onLetGoConnection(c.id);
        else {
          onSelectConnection(c.id);
          // A card with the focus hands it to the drawing: Delete is the
          // connection's.
          const on = document.activeElement as HTMLElement | null;
          if (on?.dataset.ncCard !== undefined) on.closest<HTMLElement>('.nc-canvas')?.focus({ preventScroll: true });
        }
      } else if (c.type === 'remove') onChange((d) => removed(d, c.cards, c.connections));
      else if (c.type === 'connect') onChange((d) => connect(d, c.from, c.exit, c.to));
    }
    if (Object.keys(dragging).length) setDragged((now) => ({ ...now, ...dragging }));
    // A whole drag is one step back.
    if (moves.length) {
      setDragged({});
      onChange((d) => moved(d, moves));
    }
  }

  return (
    <Canvas
      ref={handle}
      className={grey && !run ? 'flow__drawing flow__drawing--grey' : 'flow__drawing'}
      empty={empty}
      label={words.part.flow}
      cards={cards}
      frames={frames}
      connections={connections}
      readOnly={readOnly}
      onChange={change}
      onOpen={onOpen}
      onAdd={onAdd}
      onDrop={onDrop}
      onOpenEnd={onOpenEnd}
      canConnect={(a) => mayConnect(definition, a.from, a.exit, a.to)}
      tools={
        <>
          {!readOnly && (
            <Button variant="ghost" size="sm" onClick={() => onChange(tidy)}>
              {words.edit.tidy}
            </Button>
          )}
          <Reach sight={sight} handle={handle} ids={[...shownAt.cards, ...shownAt.frames].map((c) => c.id)} middle={middle} />
        </>
      }
      words={CANVAS_WORDS}
    />
  );
}
