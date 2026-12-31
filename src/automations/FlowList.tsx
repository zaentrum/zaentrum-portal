import { useId, type KeyboardEvent, type ReactNode } from 'react';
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
import { stateWord } from '../lib/automationRuns';
import { words } from '../lib/automationsWords';
import { allOf, type Entry, type Mark } from '../lib/flowList';
import type { Came } from '../lib/runDrawing';
import { Data } from './parts';
import { RunStatus } from './runParts';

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
  run?: ListedRun;
}

// A run on the flow (R.C52), to read: each row with what the run came to there
// and the exits it took. A step the run came to is pressed to open what stands
// of it under its row; one it didn't come to is grey.
export interface ListedRun {
  came: (entry: Entry) => Came;
  open: string | null;
  onOpen: (id: string | null) => void;
  under: ReactNode;
  // The number field of a loop the run came to, under its row.
  field: (entry: Entry) => ReactNode;
  // Whether what the entry calls stands under its row, so the row leaves it out.
  below?: (entry: Entry) => boolean;
}

// The view list (R.C46): each start and step with its number, its kind, its
// title, what it calls, its problems and where each exit leads.
export function FlowList({ list, marks, remarks, selected, onSelect, onRemove, onAdd, grey, run }: FlowListProps) {
  const entriesById = new Map(allOf(list).map((e) => [e.id, { number: e.number, title: e.title ?? e.id }]));
  const under = useId();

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

  // Where one leads, or where a frame begins: the step with its number.
  const way = (key: string, label: ReactNode, id: string | undefined, named = 'flow-list__field') => {
    const to = id === undefined ? undefined : entriesById.get(id);
    return (
      <span key={key} className="flow-list__exit">
        <span className={named}>{label}</span>
        <ArrowRight aria-hidden size={12} />
        <span className="flow-list__to">
          {to?.number !== undefined && `${to.number} `}
          {id === undefined ? '—' : <Data text={to?.title ?? id} />}
        </span>
      </span>
    );
  };

  const inside = (e: Entry, came?: Came): ReactNode => (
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
        {came && (
          <span className="flow-list__seen">
            {came.state === 'unreached' ? (
              <Status state="neutral" appearance="text">
                {words.problem['not-reached']}
              </Status>
            ) : came.counted ? (
              // A loop's sign with its counts; the word is read out.
              <RunStatus state={came.state} appearance="text" text={came.value} heard={came.state === 'done' ? undefined : stateWord(came.state)} />
            ) : (
              <RunStatus state={came.state} appearance="text" />
            )}
            {came.value !== undefined && !came.counted && <bdi dir="ltr">{came.value}</bdi>}
            {came.times !== undefined && <span className="flow-list__field">{`${words.fieldOf.times} ${came.times}`}</span>}
          </span>
        )}
        {!run?.below?.(e) && e.calls.map((line, i) => (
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
        {e.steps && way('first', words.fieldOf.first, e.first)}
        {(came ? came.exits : e.exits).map((x) =>
          x.id.startsWith('case:') ? way(x.id, <Data text={x.name} />, x.to, 'flow-list__case') : way(x.id, words.exit[x.name] ?? x.name, x.to),
        )}
      </span>
    </>
  );

  // A row of a run: a button where the run came to the step, its reading under
  // it while it is open.
  const ofRun = (e: Entry, of: ListedRun): ReactNode => {
    const came = of.came(e);
    const open = of.open === e.id;
    if (e.start || came.state === 'unreached') {
      return (
        <div className={came.state === 'unreached' ? 'flow-list__row flow-list__row--unreached' : 'flow-list__row'} data-flow-id={e.id}>
          {inside(e, came)}
        </div>
      );
    }
    const field = of.field(e);
    return (
      <>
        <button
          type="button"
          className="flow-list__row"
          data-flow-id={e.id}
          aria-expanded={open}
          aria-controls={open ? under : undefined}
          onClick={() => of.onOpen(open ? null : e.id)}
        >
          {inside(e, came)}
        </button>
        {field && <div className="flow-list__items">{field}</div>}
        {open && (
          <div id={under} className="flow-list__under" role="region" aria-label={e.title ?? e.id}>
            {of.under}
          </div>
        )}
      </>
    );
  };

  const level = (entries: Entry[], label?: string) => (
    <ol className="flow-list__level" aria-label={label}>
      {entries.map((e) => (
        <li key={e.id} className="flow-list__item">
          {run ? (
            ofRun(e, run)
          ) : onSelect ? (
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
              {way('first', words.fieldOf.first, b.first)}
              {b.steps.length > 0 && level(b.steps, b.name)}
            </div>
          ))}
        </li>
      ))}
    </ol>
  );

  if (list.length === 0) return null;
  return <div className={grey ? 'flow-list flow-list--grey' : 'flow-list'}>{level(list, words.part.flow)}</div>;
}
