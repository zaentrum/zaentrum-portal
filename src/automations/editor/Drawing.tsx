// The view drawing (R.C46): the flow's cards on the design system's canvas.
// The canvas keeps nothing: what a person does on it is a change to the
// definition (lib/drawn), and only a drag under way is held here.
import { useMemo, useState, type ReactNode, type Ref } from 'react';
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
import { drawn, mayConnect, moved, removed } from '../../lib/drawn';
import { CARD_WIDTH, type Card, type Point } from '../../lib/flow/drawing';
import type { Definition } from '../../lib/flow/form';
import { connect, tidy } from '../../lib/flow/model';
import { allOf, listOf, remarksOf, type Mark } from '../../lib/flowList';
import { KindIcon, kindWord } from '../FlowList';
import { Data } from '../parts';

// One object for good: the canvas draws every card anew for other words.
const CANVAS_WORDS = { allInView: words.edit.all };

export interface DrawingProps {
  definition: Definition;
  marks: Mark[];
  selected: string | null;
  // The flow as the code last could be read takes no change.
  readOnly: boolean;
  onChange: (change: (d: Definition) => Definition) => void;
  onSelect: (id: string | null) => void;
  // A card opened by Enter or a double press.
  onOpen: (id: string) => void;
  onAdd: (after: string) => void;
  onDrop: (drop: CanvasDrop) => void;
  onOpenEnd: (end: CanvasOpenEnd) => void;
  handle: Ref<CanvasHandle>;
  // What a flow without a start shows: the starts.
  empty?: ReactNode;
}

export default function Drawing({ definition, marks, selected, readOnly, onChange, onSelect, onOpen, onAdd, onDrop, onOpenEnd, handle, empty }: DrawingProps) {
  const shownAt = useMemo(() => drawn(definition), [definition]);
  const calls = useMemo(() => new Map(allOf(listOf(definition)).map((e) => [e.id, e.calls])), [definition]);
  const remarks = useMemo(() => remarksOf(definition), [definition]);
  const [dragged, setDragged] = useState<Record<string, Point>>({});
  const [connection, setConnection] = useState<string | null>(null);

  // A card's kind, then its title or id, then what it calls, and its marks.
  function item(card: Card) {
    const kind = kindWord(card.kind, card.start);
    const name = card.title ?? card.id;
    const errors = marks.filter((m) => m.id === card.id && !m.hint).length;
    const hint = marks.some((m) => m.id === card.id && m.hint);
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
      marks: [
        ...(errors ? [{ label: `${words.edit.problems} ${errors}`, tone: 'error' as const, icon: <CircleAlert aria-hidden size={12} />, text: String(errors) }] : []),
        ...(hint ? [{ label: words.edit.hint, tone: 'warning' as const, icon: <TriangleAlert aria-hidden size={12} /> }] : []),
        ...(remarks.has(card.id) ? [{ label: words.fieldOf.remark, icon: <StickyNote aria-hidden size={12} /> }] : []),
      ],
      selected: selected === card.id,
    };
  }

  // The canvas draws anew what is another object than before, so a card stays
  // the same one until something of it changes: a drag redraws what is dragged.
  const still = useMemo(() => {
    const cards: CanvasCard[] = shownAt.cards.map((card) => {
      const detail = calls.get(card.id)?.[0];
      return {
        ...item(card),
        width: CARD_WIDTH,
        // Where the flow begins.
        accent: card.start,
        content: (
          <CanvasText
            icon={<KindIcon kind={card.kind} start={card.start} />}
            kind={kindWord(card.kind, card.start)}
            title={<Data text={card.title ?? card.id} />}
            detail={detail === undefined ? undefined : <Data text={detail} />}
          />
        ),
      };
    });
    const frames: CanvasFrame[] = shownAt.frames.map((frame) => ({
      ...item(frame),
      size: frame.size,
      head: (
        <CanvasText
          inline
          icon={<KindIcon kind={frame.kind} start={false} />}
          kind={kindWord(frame.kind, false)}
          title={<Data text={frame.title ?? frame.id} />}
        />
      ),
      // Each branch is named above the first of its steps.
      captions: (frame.branches ?? []).flatMap((branch) => {
        const its = shownAt.cards.filter((c) => c.frame === frame.id && c.branch === branch);
        if (!its.length) return [];
        return [{ id: branch, text: shown(branch), position: { x: 8, y: Math.min(...its.map((c) => c.position.y)) - 18 } }];
      }),
    }));
    return { cards, frames };
  }, [shownAt, calls, marks, remarks, selected]);
  const cards = useMemo(() => still.cards.map((c) => (dragged[c.id] ? { ...c, position: dragged[c.id] } : c)), [still, dragged]);
  const frames = useMemo(() => still.frames.map((f) => (dragged[f.id] ? { ...f, position: dragged[f.id] } : f)), [still, dragged]);
  const connections = useMemo(
    () => shownAt.connections.map((c) => ({ ...c, tone: c.exit === 'failed' ? ('failed' as const) : ('plain' as const), selected: c.id === connection })),
    [shownAt, connection],
  );

  function change(changes: CanvasChange[]) {
    const moves: { id: string; position: Point }[] = [];
    const dragging: Record<string, Point> = {};
    for (const c of changes) {
      if (c.type === 'move') {
        if (c.dragging) dragging[c.id] = c.position;
        else moves.push({ id: c.id, position: c.position });
      } else if (c.type === 'select') {
        if (c.of === 'connection') setConnection((now) => (c.selected ? c.id : now === c.id ? null : now));
        else if (c.selected) onSelect(c.id);
        else if (selected === c.id) onSelect(null);
      } else if (c.type === 'remove') {
        setConnection(null);
        onChange((d) => removed(d, c.cards, c.connections));
      } else if (c.type === 'connect') onChange((d) => connect(d, c.from, c.exit, c.to));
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
      className={readOnly ? 'flow__drawing flow__drawing--grey' : 'flow__drawing'}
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
        readOnly ? undefined : (
          <Button size="sm" onClick={() => onChange(tidy)}>
            {words.edit.tidy}
          </Button>
        )
      }
      words={CANVAS_WORDS}
    />
  );
}
