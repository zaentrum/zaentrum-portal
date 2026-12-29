import type { KeyboardEvent, ReactNode } from 'react';
import { Status } from '@nalet/design-system';
import {
  ArrowRight,
  Bell,
  Boxes,
  CalendarClock,
  Check,
  CircleAlert,
  CircleHelp,
  Gauge,
  Hourglass,
  MessageSquare,
  Play,
  Radio,
  RefreshCw,
  Rows3,
  ScrollText,
  Send,
  Share2,
  Sparkles,
  Square,
  StickyNote,
} from 'lucide-react';
import { words } from '../lib/automationsWords';
import { allOf, type Entry, type Mark } from '../lib/flowList';
import { Data } from './parts';

const STARTS = { fact: Radio, schedule: CalendarClock, point: CircleHelp, measured: Gauge, hand: Play, flow: Boxes, failed: CircleAlert };
const STEPS = {
  action: Send,
  choose: Share2,
  each: RefreshCw,
  parallel: Rows3,
  wait: Hourglass,
  ask: MessageSquare,
  tell: Bell,
  script: ScrollText,
  flow: Boxes,
  model: Sparkles,
  answer: Check,
  end: Square,
};

export function KindIcon({ kind, start }: { kind: string; start: boolean }) {
  const icons: Record<string, typeof Play> = start ? STARTS : STEPS;
  const Icon = Object.hasOwn(icons, kind) ? icons[kind] : Square;
  return <Icon aria-hidden size={14} />;
}

export const kindWord = (kind: string, start: boolean): string => {
  const of = start ? words.start : words.kindOf;
  return Object.hasOwn(of, kind) ? of[kind] : kind;
};

export interface FlowListProps {
  list: Entry[];
  marks?: Mark[];
  remarks?: Set<string>;
  // With onSelect the rows are buttons and take the list's keys; without it
  // the list is to read.
  selected?: string | null;
  onSelect?: (id: string) => void;
  onRemove?: (id: string) => void;
  // A, on a row: a new step after it.
  onAdd?: (id: string) => void;
  // The flow as the code last could be read, which takes no change.
  grey?: boolean;
}

// The view list (R.C46): each start and step with its number, its kind, its
// title, what it calls, its problems and where each exit leads.
export function FlowList({ list, marks, remarks, selected, onSelect, onRemove, onAdd, grey }: FlowListProps) {
  const entriesById = new Map(allOf(list).map((e) => [e.id, { number: e.number, title: e.title ?? e.id }]));

  const keys = (id: string) => (event: KeyboardEvent) => {
    if (event.ctrlKey || event.metaKey || event.altKey) return;
    if (event.key === 'Delete' || event.key === 'Backspace') {
      event.preventDefault();
      onRemove?.(id);
    } else if (event.key.toLowerCase() === 'a') {
      event.preventDefault();
      onAdd?.(id);
    }
  };

  const inside = (e: Entry): ReactNode => (
    <>
      <span className="flow-list__number">{e.number}</span>
      <span className="flow-list__body">
        <span className="flow-list__kind">
          <KindIcon kind={e.kind} start={e.start} /> {kindWord(e.kind, e.start)}
          {remarks?.has(e.id) && (
            <span className="flow-list__remark">
              <StickyNote aria-hidden size={14} />
              <span className="flow-list__unseen">{words.fieldOf.remark}</span>
            </span>
          )}
        </span>
        <span className="flow-list__title">
          <Data text={e.title ?? e.id} />
        </span>
        {e.calls.map((line, i) => (
          <span key={i} className="flow-list__calls">
            <Data text={line} />
          </span>
        ))}
        {marks
          ?.filter((m) => m.id === e.id)
          .map((m, i) => (
            <span key={i} className="flow-list__mark">
              {m.field && <span className="flow-list__field">{m.field}</span>}
              <Status state={m.hint ? 'warning' : 'error'}>{m.word}</Status>
            </span>
          ))}
        {e.exits.map((x) => {
          const to = x.to === undefined ? undefined : entriesById.get(x.to);
          return (
            <span key={x.id} className="flow-list__exit">
              <span className={x.id.startsWith('case:') ? 'flow-list__case' : 'flow-list__field'}>
                {x.id.startsWith('case:') ? <Data text={x.name} /> : (words.exit[x.name] ?? x.name)}
              </span>
              <ArrowRight aria-hidden size={12} />
              <span className="flow-list__to">
                {to?.number !== undefined && `${to.number} `}
                {x.to === undefined ? '—' : <Data text={to?.title ?? x.to} />}
              </span>
            </span>
          );
        })}
      </span>
    </>
  );

  const level = (entries: Entry[], label?: string) => (
    <ol className="flow-list__level" aria-label={label}>
      {entries.map((e) => (
        <li key={e.id} className="flow-list__item">
          {onSelect ? (
            <button
              type="button"
              className="flow-list__row"
              data-flow-id={e.id}
              aria-current={selected === e.id ? 'true' : undefined}
              onClick={() => onSelect(e.id)}
              onKeyDown={keys(e.id)}
            >
              {inside(e)}
            </button>
          ) : (
            <div className="flow-list__row" data-flow-id={e.id}>
              {inside(e)}
            </div>
          )}
          {e.steps && e.steps.length > 0 && level(e.steps)}
          {e.branches?.map((b) => (
            <div key={b.name} className="flow-list__branch">
              <span className="flow-list__case">
                <Data text={b.name} />
              </span>
              {level(b.steps, b.name)}
            </div>
          ))}
        </li>
      ))}
    </ol>
  );

  if (list.length === 0) return null;
  return <div className={grey ? 'flow-list flow-list--grey' : 'flow-list'}>{level(list, words.part.flow)}</div>;
}
