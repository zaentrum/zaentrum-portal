// The editor (R.C46), /portal/automations/<name>/edit: the draft of one of the
// installation's own automations, changed and saved as it goes. Any other
// automation is shown as it runs. Narrower than 768 pixels the same draft, as it
// stands here, is a list to read.
import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { PointerEvent, ReactNode } from 'react';
import { ActionMenu, Banner, Button, EmptyState, Heading, IconButton, Status, Tabs } from '@nalet/design-system';
import type { CanvasDrop } from '@nalet/design-system/canvas';
import { useParams } from 'react-router-dom';
import { Plus, Redo2, Undo2, X } from 'lucide-react';
import { mayPublish, shown, type Doc, type Said } from '../../lib/automations';
import { words } from '../../lib/automationsWords';
import { dateText } from '../../lib/date';
import { entryAt, lineOfEntry, normalized } from '../../lib/codeText';
import { testOff } from '../../lib/automationTest';
import { unsavedOf } from '../../lib/draft';
import { seenBy, Session } from '../../lib/editing';
import { entries, own, str, type Definition } from '../../lib/flow/form';
import { Refused as NotTaken, removeStep, setField } from '../../lib/flow/model';
import { parse } from '../../lib/flow/read';
import { allOf, listOf, marksOf, remarksOf, type Mark } from '../../lib/flowList';
import { namer } from '../../lib/from';
import { problemOf, type Problem as Failure } from '../../lib/mail';
import { problemsOf, type Palette as Steps } from '../../lib/palette';
import { factGroups } from '../../lib/factForm';
import { scriptOf } from '../../lib/tryScript';
import { entryOfID, groupsOf, type After, type Item } from '../../lib/steps';
import { addedAt, dropped } from '../../lib/drawn';
import { CompareTheirs } from '../CompareTheirs';
import { DropDraft, Refused, refused } from '../Dialogs';
import { FlowList, KindIcon, kindWord } from '../FlowList';
import { Data, Loading, useHeadingFocus, useLoad } from '../parts';
import { useNarrow, useWide } from '../useNarrow';
import { CodeView, type CodeHandlers } from './code';
import { CodePane, FoundList, noteOf, Told, type Found } from './CodePane';
import Drawing from './Drawing';
import { FlowForm } from './FlowForm';
import { formOf, refusal, type Editor as Forms } from './form';
import { ReadAlone, Untaken } from './fields';
import { aloneDraft, drafts, pathOf, readSession, useSignedIn } from './held';
import { FormBody } from './landing';
import { neededBy, WithLastRun } from './lastRun';
import { Palette } from './Palette';
import { Publish } from './Publish';
import type { Sight } from './reach';
import { StepForm } from './StepForm';
import { keptTexts } from '../keptTexts';
import { TestPress, useTestOffered, type Ready } from '../Test';
import { DRAFT } from '../testHeld';
import { TryDialog } from '../TryDialog';
import './editor.css';

// A run's page tries a script step with these files.
export { default as RunTry } from '../RunTry';

// A second admin's save shows within this long.
const POLL_MS = 5000;

// What a press means something on: a press anywhere else is one beside.
const PRESSABLE =
  'button, a, input, select, textarea, label, summary, [role="tab"], [role="menu"], [role="dialog"], [data-nc-card], [data-nc-connection], .flow__steps, .flow__form, .nc-canvas__bar, .react-flow__minimap';

const VIEWS = ['drawing', 'list', 'code', 'both'] as const;
type View = (typeof VIEWS)[number];
type Alone = Exclude<View, 'both'>;

export default function EditorPage() {
  const { name = '' } = useParams();
  // Another automation starts from an empty page: nothing of the one before.
  return <Page key={name} name={name} />;
}

function Page({ name }: { name: string }) {
  const { data: doc, problem, reading, load } = useLoad<Doc>(pathOf(name));
  const who = useSignedIn();
  if (!doc) return <NotThere problem={problem} busy={reading} onAgain={() => void load()} />;
  if (doc.from !== 'own' || doc.state === 'removed') return <Looking key={who} doc={doc} who={who} />;
  return <Drafting key={who} doc={doc} who={who} />;
}

function NotThere({ problem, busy, onAgain }: { problem: Failure | null; busy: boolean; onAgain: () => void }) {
  return (
    <div className="automations">
      {problem ? (
        <EmptyState
          illustration="error"
          title={words.failedOne}
          actions={
            <Button loading={busy} onClick={onAgain}>
              {words.tryAgain}
            </Button>
          }
          details={`${problem.message}\n${problem.detail ?? ''}`.trim()}
        />
      ) : (
        // The shape of the palette and of the flow.
        <Loading blocks={[6, 4]} />
      )}
    </div>
  );
}

// With onOpen the title is pressed: the flow's own form opens at it. In the
// editor's row, which has no place for the heading's mark, it is one line: the
// whole of it as the tooltip.
function Title({ text, open, onOpen, row, children }: { text: string; open?: boolean; onOpen?: () => void; row?: boolean; children?: ReactNode }) {
  const whole = row ? shown(text) : undefined;
  return (
    <div className="flow__heading">
      <Heading level={1} chevron={!row} tabIndex={-1}>
        {onOpen ? (
          <button type="button" className="flow__title" title={whole} aria-expanded={open} onClick={onOpen}>
            <Data text={text} />
          </button>
        ) : (
          <span className={row ? 'flow__title' : undefined} title={whole}>
            <Data text={text} />
          </span>
        )}
      </Heading>
      {children}
    </div>
  );
}

// An automation that isn't the installation's own, to be read alone: the version
// that runs, or the one that waits where none does, in the editor's views.
function Looking({ doc, who }: { doc: Doc; who: string }) {
  const { data, problem, reading, load } = useLoad<{ code: string }>(`${pathOf(doc.name)}/versions/${doc.version}`);
  const session = useMemo(() => data && new Session(aloneDraft(doc.name, data.code), Date.now), [data]);
  if (!session) return <NotThere problem={problem} busy={reading} onAgain={() => void load()} />;
  return <Editor doc={doc} who={who} session={session} toRead />;
}

// The draft held for this automation, with its undo, or one read anew.
function Drafting({ doc, who }: { doc: Doc; who: string }) {
  const [session, setSession] = useState<Session | null>(() => drafts.get(who, doc.name) ?? null);
  const [problem, setProblem] = useState<Failure | null>(null);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    if (session) return;
    let gone = false;
    setProblem(null);
    readSession(doc.name, who).then(
      (read) => {
        if (!gone) setSession(read);
      },
      (e: unknown) => {
        if (!gone) setProblem(problemOf(e));
      },
    );
    return () => {
      gone = true;
    };
  }, [session, doc.name, who, attempt]);

  if (!session) return <NotThere problem={problem} busy={false} onAgain={() => setAttempt((n) => n + 1)} />;
  return <Editor doc={doc} who={who} session={session} />;
}

const timeText = (at: string) => new Date(at).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' });

// toRead: the flow is read alone and nothing of it can be changed: no palette,
// no undo, no saving, no publishing, and the forms' values stand as text.
function Editor({ doc, who, session, toRead = false }: { doc: Doc; who: string; session: Session; toRead?: boolean }) {
  const seen = useMemo(() => seenBy(session), [session]);
  const draft = useSyncExternalStore(session.subscribe, seen);
  const narrow = useNarrow();
  const wide = useWide();
  const palette = useLoad<Steps>('/automation-steps');
  // What was typed in the view code is here once the keys rest.
  const code = draft.read;
  const read = useMemo(() => parse(code), [code]);
  const unsaved = draft.unsaved;
  const answer = draft.answer?.code === code ? draft.answer : null;

  // The flow as the code last could be read. A draft opened with a fault has
  // none of its own: until it reads, the automation's definition stands for it,
  // where it has one.
  const last = useRef<Definition | null>(doc.definition);
  if (!read.fault) last.current = read.definition;
  const definition = read.fault ? last.current : read.definition;
  const fault = read.fault ?? answer?.fault ?? null;
  // A try dialog's text goes with its step.
  useEffect(() => {
    if (!toRead && !read.fault) keptTexts.prune(who, doc.name, (id) => !!entryOfID(read.definition!, id));
  }, [toRead, who, doc.name, read]);
  // A flow with neither a start nor a step is new, not wrong.
  const blank = entries(own(definition, 'starts')).length === 0 && entries(own(definition, 'steps')).length === 0;

  // The check's problems at each change; the server's take their place once
  // the save has answered.
  const problems = useMemo(() => {
    if (read.fault) return [];
    return answer ? answer.problems : problemsOf(read.definition, read.lines, palette.data);
  }, [read, answer, palette.data]);
  const marks = useMemo(() => (definition && !fault && !blank ? marksOf(definition, problems) : []), [definition, fault, blank, problems]);
  // A value from before and a decision point as the drawing says them.
  const list = useMemo(() => (definition ? listOf(definition, namer(definition, palette.data ?? null)) : []), [definition, palette.data]);
  const count = marks.filter((m) => !m.hint).length;
  // The palette says what did not answer; without one, the save's answer does.
  const silent = (palette.data ?? draft.answer)?.noAnswer ?? [];

  // A draft that can't be read opens in the code, the cursor at its fault.
  const [openedAt] = useState(fault);
  const [view, setView] = useState<View>(openedAt ? 'code' : 'drawing');
  // The view last shown alone, or worked in where both are shown: a window too
  // narrow for both shows it.
  const alone = useRef<Alone>(openedAt ? 'code' : 'drawing');
  const shownView: View = narrow ? 'list' : view === 'both' && !wide ? alone.current : view;
  const withCode = shownView === 'code' || shownView === 'both';
  const drawn = shownView === 'drawing' || shownView === 'both';
  // Nothing of the flow could be read: what is wrong stands where it would, so
  // that it doesn't look lost.
  const lost = !definition && !!fault;
  const sight = useRef<Sight>(null);
  // What is selected stays selected from view to view. One thing is: an entry,
  // or in the drawing a connection.
  const [selected, setSelected] = useState<string | null>(null);
  // Selected by the line the cursor stands in: no form opens beside the drawing
  // for it, until its card or row is pressed.
  const [byCursor, setByCursor] = useState(false);
  const [connection, setConnection] = useState<string | null>(null);
  const [flowOpen, setFlowOpen] = useState(false);
  // One more for each entry opened: a form starts with nothing half typed.
  const [opening, setOpening] = useState(0);
  // Where the next step of the palette goes, when something asked for one.
  // None of this shows on the narrow page; wide again, it stands as it was.
  const [pending, setPending] = useState<After | null>(null);
  // Where the palette is folded into its button.
  const [unfolded, setUnfolded] = useState(false);
  const search = useRef<HTMLInputElement>(null);
  const seek = useRef(false);
  const [opened, setOpened] = useState(false);
  const [dropping, setDropping] = useState(false);
  // The fields of the open form that hold what the flow didn't take.
  const [untaken, setUntaken] = useState(0);
  const countUntaken = useCallback((by: number) => setUntaken((n) => n + by), []);
  const [said, setSaid] = useState<Said | null>(null);
  // Opened by an action that took away what had the focus: it goes to the title.
  const pageRef = useHeadingFocus(true);
  // The row the focus moves to once it stands, or once the one that had it is
  // gone; still: after a form is closed, where nothing moves.
  const landing = useRef<string | null>(null);
  const still = useRef(false);

  const rowOf = (id: string) => pageRef.current?.querySelector<HTMLElement>(`[data-flow-id="${CSS.escape(id)}"]`);
  useEffect(() => {
    if (seek.current && search.current) {
      seek.current = false;
      search.current.focus();
    }
    const to = landing.current;
    if (to === null) return;
    landing.current = null;
    focusOn(to, still.current);
    still.current = false;
  });

  // The field of the view code, made when it is first shown and kept from then
  // on, with its cursor and what is folded in it.
  const codeRef = useRef<CodeView | null>(null);
  const onCode = useRef<CodeHandlers>(null!);
  const codeView = () => (codeRef.current ??= new CodeView(session.get().editing.history.now, words.edit.code, () => onCode.current, toRead));
  const field = withCode ? codeView() : null;
  // Every change to the code is written into the field, whichever view made it.
  useEffect(() => session.subscribe(() => codeRef.current?.sync(session.get().editing.history.now)), [session]);
  // A step back or forward: in the code the cursor goes to what it changed.
  function travel(to: () => void) {
    const before = session.get().editing.history.now;
    to();
    if (session.get().editing.history.now !== before) codeRef.current?.toChange();
  }
  const undo = () => travel(() => session.undo());
  const redo = () => travel(() => session.redo());

  // The line the cursor stands in selects its step. While what is typed is not
  // read yet, and in a code with a fault, the selection stays.
  function cursorMoved() {
    const view = codeRef.current;
    if (!view || read.fault || view.text() !== normalized(code)) return;
    const id = entryAt(view.text(), read.lines, view.line()) || null;
    if (!flowOpen && id === selected) return;
    setPending(null);
    setConnection(null);
    setFlowOpen(false);
    setSelected(id);
    setByCursor(true);
  }
  onCode.current = {
    typed: (text) => session.type(text),
    moved: cursorMoved,
    left: () => {
      session.leftField();
      session.readNow();
    },
    undo,
    redo,
  };
  useEffect(() => {
    if (openedAt) codeRef.current?.go(openedAt.line, true);
  }, []);
  // Once what was typed is read.
  useEffect(() => {
    if (codeRef.current?.focused) cursorMoved();
  }, [code]);
  // Selected in another view, or the code just shown: the cursor goes to the
  // step's line, unless it stands in the step already.
  useEffect(() => {
    const view = codeRef.current;
    if (!withCode || !view || byCursor || selected === null || read.fault || view.text() !== normalized(code)) return;
    const at = lineOfEntry(read.lines, selected);
    if (at && entryAt(view.text(), read.lines, view.line()) !== selected) view.go(at, false);
  }, [selected, opening, shownView]);

  // A step whose form opens is in sight: where the form or the palette would
  // cover its card or it stands outside, the drawing moves to it.
  const show = (id: string) => sight.current?.show(id);
  useEffect(() => {
    if (!flowOpen && selected !== null && drawn) show(selected);
  }, [opening, shownView, unfolded, byCursor ? selected : null]);

  // The entry's card, row or line; the title where there is none. A card is
  // brought into sight first, unless nothing may move.
  function focusOn(id: string, unmoved = false) {
    const h1 = () => pageRef.current?.querySelector<HTMLElement>('h1')?.focus();
    if (id === '') h1();
    else if (shownView === 'code') {
      const view = codeRef.current;
      if (!view) return;
      // Where the cursor stands in it already, it stays at its place.
      const at = read.fault || entryAt(view.text(), read.lines, view.line()) === id ? 0 : lineOfEntry(read.lines, id);
      if (at) view.go(at, true);
      else view.focus();
    }
    // The drawing gives a card its focus once it is drawn.
    else if (drawn) sight.current?.focus(id, !unmoved);
    else {
      const row = rowOf(id);
      if (row) row.focus();
      else h1();
    }
  }

  // What was asked for is forgotten once something else is done: something is
  // selected, a form opens or closes, the view is another one, the flow is
  // another one, the palette is folded, Escape, or a press beside.
  function select(id: string) {
    if (id !== selected || flowOpen) setOpening((n) => n + 1);
    setPending(null);
    setConnection(null);
    setSelected(id);
    setByCursor(false);
    setFlowOpen(false);
  }

  function selectConnection(id: string) {
    setPending(null);
    setSelected(null);
    setFlowOpen(false);
    setConnection(id);
  }

  function openFlow() {
    setOpening((n) => n + 1);
    setPending(null);
    setConnection(null);
    setFlowOpen(true);
  }

  // Closed, the focus goes back to what was open, and nothing moves.
  function close() {
    // Closed by Escape out of the code, the focus stays there.
    landing.current = codeRef.current?.focused ? null : flowOpen ? '' : selected;
    still.current = true;
    setPending(null);
    setFlowOpen(false);
    setSelected(null);
  }

  // A new step is asked for: the palette's search has the focus, and what is
  // chosen there stands after the entry named.
  function ask(after: After) {
    setPending(after);
    setUnfolded(true);
    seek.current = true;
  }

  // Every change made outside a form goes through here: one the flow can't take
  // is said, and the flow stays as it was.
  function attempt(change: (d: Definition) => Definition): boolean {
    setSaid(null);
    try {
      session.change(change);
      return true;
    } catch (e) {
      if (!(e instanceof NotTaken)) throw e;
      setSaid({ message: words.fault[e.code] ?? `${words.part.steps}: ${words.runFailed}`, detail: e.code });
      return false;
    }
  }

  // What was added is selected, has the focus and has its form open.
  function put(make: (d: Definition) => { definition: Definition; id: string } | null) {
    let id = '';
    const taken = attempt((d) => {
      const made = make(d);
      if (!made) return d;
      id = made.id;
      return made.definition;
    });
    if (!taken || !id) return;
    setPending(null);
    setUnfolded(false);
    select(id);
    landing.current = id;
  }

  function add(item: Item) {
    const after = pending ?? (selected !== null && !flowOpen ? { id: selected } : null);
    put((d) => addedAt(d, item, after));
  }

  // What was dragged from the palette, where it was let go.
  function drop(it: CanvasDrop) {
    const item = palette.data && groupsOf(palette.data, '', doc.name).flatMap((g) => g.items).find((l) => l.key === it.data)?.item;
    if (item) put((d) => dropped(d, item, it));
  }

  // The script step that is being tried. The dialog stays where the window
  // narrows under it.
  const [trying, setTrying] = useState<string | null>(null);

  // take: the dialog's text into the draft, and nothing else; one step back.
  function take(id: string, text: string): Said | null {
    try {
      session.change((d) => setField(d, id, 'code', text));
      return null;
    } catch (e) {
      if (!(e instanceof NotTaken)) throw e;
      return { message: refusal(e.code, text), detail: e.code };
    }
  }

  // A form opens for the flow itself wherever it is asked for, for a step in the
  // drawing and the list, and beside the code only once the step was pressed.
  const openForm = !narrow && (flowOpen || (selected !== null && shownView !== 'code' && !(shownView === 'both' && byCursor)));
  // Escape closes the form; in a dialog and where something else took it, not.
  useEffect(() => {
    if (!openForm || trying !== null) return;
    const keys = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented) return;
      if ((event.target as HTMLElement).closest?.('[role="dialog"], [role="menu"]')) return;
      event.preventDefault();
      close();
    };
    document.addEventListener('keydown', keys);
    return () => document.removeEventListener('keydown', keys);
  });

  // The draft outlives the page: what is open when it goes is sent at once.
  // What is read alone is no draft, and nobody saves it.
  useEffect(() => (toRead ? undefined : drafts.show(who, doc.name, session)), [toRead, who, doc.name, session]);

  // What another admin saved is taken while the page is seen.
  useEffect(() => {
    if (toRead) return;
    const look = () => {
      if (document.visibilityState === 'visible') void session.draft.poll().catch(() => {});
    };
    const timer = window.setInterval(look, POLL_MS);
    document.addEventListener('visibilitychange', look);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', look);
    };
  }, [session, toRead]);

  // Ctrl or ⌘ with Z. In a text field and in a dialog the keys are theirs.
  useEffect(() => {
    if (narrow || trying !== null) return;
    const keys = (event: KeyboardEvent) => {
      if (!(event.ctrlKey || event.metaKey) || event.altKey || event.key.toLowerCase() !== 'z') return;
      if ((event.target as HTMLElement).closest?.('input, textarea, [contenteditable], [role="dialog"]')) return;
      event.preventDefault();
      if (event.shiftKey) redo();
      else undo();
    };
    document.addEventListener('keydown', keys);
    return () => document.removeEventListener('keydown', keys);
  }, [session, narrow, trying]);

  // What was asked for ends with any change to the flow: one made here, a step
  // back or forward, another admin's draft taken.
  useEffect(() => setPending(null), [code]);
  // And with Escape; in the palette the key is the search's first.
  useEffect(() => {
    if (!pending) return;
    const keys = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setPending(null);
    };
    document.addEventListener('keydown', keys);
    return () => document.removeEventListener('keydown', keys);
  }, [pending]);

  // A press beside: on no card, connection or control, and not a drag. It ends
  // what was asked for, and in the drawing it closes the flow's own form as it
  // closes a step's.
  const press = useRef<{ x: number; y: number; on: Element } | null>(null);
  function pressed(event: PointerEvent<HTMLDivElement>) {
    const from = press.current;
    press.current = null;
    if (!from || Math.abs(event.clientX - from.x) > 3 || Math.abs(event.clientY - from.y) > 3) return;
    // A press on a card ends it too: on the selected one nothing else changes.
    if (from.on.closest('[data-nc-card]')) setPending(null);
    // In the try dialog nothing is beside, its backdrop neither.
    if (from.on.closest(PRESSABLE) || trying !== null) return;
    setPending(null);
    if (flowOpen && drawn && from.on.closest('.flow__list')) {
      setFlowOpen(false);
      setSelected(null);
    }
  }

  function remove(id: string) {
    const order = allOf(list).map((e) => e.id);
    const at = order.indexOf(id);
    if (!attempt((d) => removeStep(d, id))) return;
    // To the next that is still there, else the one before, else the title.
    const now = parse(session.get().editing.history.now);
    const after = new Set(now.fault ? [] : allOf(listOf(now.definition)).map((e) => e.id));
    landing.current = order.slice(at + 1).find((x) => after.has(x)) ?? order.slice(0, at).reverse().find((x) => after.has(x)) ?? '';
  }

  // A problem's press goes to its row; on the narrow page there is no form.
  function go(id: string) {
    if (narrow) return rowOf(id)?.scrollIntoView({ block: 'nearest' });
    // A problem of the flow itself stands in no row.
    if (id === '') return openFlow();
    select(id);
    focusOn(id);
  }

  function showView(value: View) {
    setPending(null);
    if (value !== 'both') alone.current = value;
    setView(value);
  }

  // The line of a fault or a problem, pressed: the cursor goes there, and its
  // step is selected.
  function goLine(line: number) {
    const view = codeView();
    view.go(line, true);
    if (read.fault || view.text() !== normalized(code)) return;
    const id = entryAt(view.text(), read.lines, line) || null;
    if (id !== selected || flowOpen) {
      setPending(null);
      setConnection(null);
      setFlowOpen(false);
      setSelected(id);
      setByCursor(true);
    }
  }

  // "fault", where the draft's state stands, opens its line.
  function openFault(line: number) {
    if (!withCode) showView('code');
    codeView().go(line, true);
  }

  // test (R.C51): what is tested is what is seen. A draft that isn't saved is
  // saved first, and the test is of the revision the page then shows. null where
  // there is none to test, and the page says why.
  const testOffered = useTestOffered(doc.name, !toRead);
  async function prepareTest(): Promise<Ready | null> {
    setSaid(null);
    session.leftField();
    session.readNow();
    // A save already under way may be of what stood before: then the next.
    for (let n = 0; n < 3 && unsavedOf(session.draft.get()) && !session.draft.get().conflict; n++) await session.draft.retry();
    const now = session.draft.get();
    // Changed elsewhere: the page asks whose draft stays.
    if (now.conflict) return null;
    if (unsavedOf(now)) {
      setSaid({ message: words.edit.saveFailed });
      return null;
    }
    const flow = parse(now.code);
    if (flow.fault) return null;
    // Without a draft it is the version whose code the page shows, which may be
    // another by now than the page was loaded with.
    const version = now.drafted ? null : session.draft.versionShown();
    const target = version === null ? { revision: now.revision } : { version };
    return { target, definition: flow.definition, scope: DRAFT };
  }

  const settle = (action: string, run: () => Promise<void>) => {
    setSaid(null);
    run().catch((e: unknown) => setSaid(refused(action, e)));
  };

  const title = str(own(definition, 'title')) || doc.title;
  const droppable = doc.version !== null && (draft.drafted || unsaved);
  // What stands against the code, each at its line: a fault alone, else the
  // problems.
  const found = useMemo<Found[]>(() => {
    if (fault) return [{ key: `fault:${fault.code}`, line: fault.line, of: '', field: '', word: words.fault[fault.code] ?? fault.code, tone: 'fault' }];
    return marks.map((m, i) => {
      const { line, path, code: what } = problems[i];
      // A field written on the line needs no name there.
      const written = !read.fault && read.lines.get(path) === line;
      return { key: `${what}:${path}`, line, of: m.of, field: written ? '' : m.field, word: m.word, tone: m.hint ? ('hint' as const) : ('problem' as const) };
    });
  }, [fault, marks, problems, read]);
  // While what stands in the field is not what was read, what stands behind its
  // lines stays at its place in the text.
  const notes = useMemo(() => found.map(noteOf), [found]);
  const current = field !== null && field.text() === normalized(code);

  // In the code the problems are listed under the field: the count goes there.
  const inCode = () => pageRef.current?.querySelector<HTMLElement>('.flow-found button')?.focus();
  const state = fault ? (
    narrow ? (
      <Status state="error" appearance="text">
        {words.edit.fault}
      </Status>
    ) : (
      <Button variant="ghost" size="sm" className="flow__count" onClick={() => openFault(fault.line)}>
        <Status state="error" appearance="text">
          {words.edit.fault}
        </Status>
      </Button>
    )
  ) : unsaved ? (
    <Status state="neutral" appearance="text">
      {words.edit.unsaved}
    </Status>
  ) : count > 0 ? (
    <Button
      variant="ghost"
      size="sm"
      className="flow__count"
      aria-expanded={withCode ? undefined : opened}
      aria-controls={withCode ? undefined : 'flow-problems'}
      onClick={() => (withCode ? inCode() : setOpened(!opened))}
    >
      <Status state="error" appearance="text">{`${words.edit.problems} ${count}`}</Status>
    </Button>
  ) : draft.drafted && draft.savedAt ? (
    <Status state="success" appearance="text">{`${words.edit.saved} ${timeText(draft.savedAt)}`}</Status>
  ) : null;

  // The form beside the flow: the flow's own, or the selected entry's.
  const forms: Forms | null =
    narrow || fault || !definition
      ? null
      : {
          self: doc.name,
          definition,
          palette: palette.data,
          silent,
          unread: Boolean(palette.problem && !palette.data),
          asking: palette.reading,
          askAgain: () => void palette.load(),
          problems,
          next: unsaved || untaken > 0 ? undefined : answer?.next,
          taken: draft.theirs,
          change: (change, group) => {
            try {
              session.change(change, group);
              return undefined;
            } catch (e) {
              if (!(e instanceof NotTaken)) throw e;
              return e.code;
            }
          },
          leftField: () => session.leftField(),
          undo,
          redo,
          onTry: setTrying,
          onRenamed: (to) => setSelected(to),
          onNewStep: (exit) => selected !== null && ask({ id: selected, exit }),
          onNewInside: (branch) => selected !== null && ask({ id: selected, inside: { branch } }),
        };
  const entry = forms && openForm && !flowOpen && selected !== null ? entryOfID(forms.definition, selected) : null;
  const kind = entry ? str(own(entry.entry, 'kind')) : '';
  const starts =
    !narrow && !toRead && !read.fault && entries(own(definition, 'starts')).length === 0 && palette.data ? (
      <section className="flow__starts" aria-labelledby="flow-starts">
        <Heading level={2} id="flow-starts">
          {words.edit.start}
        </Heading>
        <div className="flow__kinds">
          {/* A start by a fact where one is on offer. */}
          {palette.data.starts.filter((of) => of !== 'fact' || factGroups(palette.data).length > 0).map((of) => (
            <Button key={of} variant="ghost" leading={<KindIcon kind={of} start />} onClick={() => add({ of: 'start', kind: of })}>
              {kindWord(of, true)}
            </Button>
          ))}
        </div>
      </section>
    ) : undefined;

  return (
    // The editor fills the window; the list to read is a page like the others.
    <div
      className={narrow ? 'automations flow' : 'automations flow flow--fill'}
      ref={pageRef}
      onPointerDownCapture={(event) => {
        press.current = event.button === 0 ? { x: event.clientX, y: event.clientY, on: event.target as Element } : null;
      }}
      onPointerUpCapture={pressed}
    >
      <header className="flow__head">
        <Title text={title} open={flowOpen} onOpen={narrow || fault ? undefined : openFlow} row={!narrow}>
          {state}
        </Title>
        {!narrow && (
          <Tabs
            className="flow__views"
            // Read alone there are drawing, list and code, at every width.
            items={(wide && !toRead ? VIEWS : VIEWS.filter((v) => v !== 'both')).map((value) => ({ value, label: words.edit[value] }))}
            value={shownView}
            onChange={(value) => showView(value as View)}
          />
        )}
        {!toRead && (
          // Narrow, only what is pressed goes: an open question and what was
          // sent stay.
          <div className={narrow ? undefined : 'automations__actions flow__do'} hidden={narrow}>
            {!narrow && (
              <>
                <IconButton variant="ghost" label={words.edit.undo} disabled={!draft.canUndo} onClick={undo}>
                  <Undo2 aria-hidden size={18} />
                </IconButton>
                <IconButton variant="ghost" label={words.edit.redo} disabled={!draft.canRedo} onClick={redo}>
                  <Redo2 aria-hidden size={18} />
                </IconButton>
              </>
            )}
            {testOffered && (
              <TestPress
                name={doc.name}
                title={title}
                who={who}
                button={!narrow}
                off={testOff({ fault: !!fault, blank, untaken })}
                prepare={prepareTest}
                // Changed elsewhere meanwhile: what the server holds is read.
                onRefused={() => void session.draft.poll().catch(() => {})}
              />
            )}
            <Publish
              doc={{ ...doc, title }}
              button={!narrow}
              off={untaken > 0 || !mayPublish({ fault: !!fault, unsaved, problems: count, drafted: draft.drafted, same: !!answer?.same, definition })}
              revision={() => session.get().draft.revision}
            />
            {!narrow && droppable && (
              <ActionMenu
                label={`${words.field.automation}: ${title}`}
                items={[{ id: 'drop', label: words.edit.drop, danger: true, onSelect: () => setDropping(true) }]}
              />
            )}
          </div>
        )}
      </header>

      {/* What is said of the flow takes its room above the three. */}
      <div className="flow__said">
        {draft.late && (
          <Banner state="error" actions={<Button size="sm" onClick={() => void session.draft.retry()}>{words.tryAgain}</Button>}>
            {words.edit.saveFailed}
          </Banner>
        )}
        {draft.conflict && (
          <Banner
            state="warning"
            actions={
              <>
                <CompareTheirs name={doc.name} title={title} by={draft.conflict.by} code={() => session.get().editing.history.now} />
                <Button size="sm" onClick={() => settle(words.edit.theirs, () => session.draft.takeTheirs())}>
                  {words.edit.theirs}
                </Button>
                <Button size="sm" onClick={() => settle(words.edit.mine, () => session.draft.keepMine())}>
                  {words.edit.mine}
                </Button>
              </>
            }
          >
            {draft.conflict.by ? (
              <>
                {words.edit.by} <Data text={draft.conflict.by} />, {dateText(draft.conflict.at)}
              </>
            ) : (
              words.edit.changed
            )}
          </Banner>
        )}
        <Refused said={said} />
        {/* Where the code is shown, the fault stands at its line; with nothing
            read, in the flow's place. */}
        {fault && !withCode && !lost && (
          <Banner state="error">{`${words.reasonLine(fault.line)}: ${words.fault[fault.code] ?? fault.code}`}</Banner>
        )}
        {palette.problem && !palette.data && (
          <Banner
            state="warning"
            details={palette.problem.detail}
            actions={<Button size="sm" loading={palette.reading} onClick={() => void palette.load()}>{words.tryAgain}</Button>}
          >
            {`${words.part.steps}: ${words.problem['no-answer']}`}
          </Banner>
        )}
        {silent.map((service) => (
          <Banner
            key={service}
            state="warning"
            actions={<Button size="sm" loading={palette.reading} onClick={() => void palette.load()}>{words.tryAgain}</Button>}
          >
            <Data text={service} />: {words.problem['no-answer']}
          </Banner>
        ))}
      </div>

      {opened && count > 0 && !withCode && <Problems marks={marks} onGo={go} />}
      {!narrow && <Told found={found} quiet={!withCode && !lost} />}

      <div className="flow__frame">
        <div className={`flow__work flow__work--${shownView}`}>
          {/* The palette's room is kept while it is read: the drawing is brought
              into view once, at the width it has. In the code alone it stays
              while the text has a fault, so that the lines don't jump. */}
          {!narrow && !toRead && definition && (shownView === 'code' || !fault) && (palette.data || !palette.problem) && (
            <fieldset className={unfolded ? 'flow__steps flow__steps--open' : 'flow__steps'} disabled={!!fault}>
              {palette.data ? (
                <>
                  <Button
                    className="flow__fold"
                    size="sm"
                    aria-expanded={unfolded}
                    onClick={() => {
                      setPending(null);
                      setUnfolded(!unfolded);
                      seek.current = !unfolded;
                    }}
                  >
                    <Plus aria-hidden size={14} /> {words.edit.steps}
                  </Button>
                  <Palette
                    palette={palette.data}
                    self={doc.name}
                    asked={pending !== null}
                    onAdd={add}
                    onBack={() => {
                      setPending(null);
                      setUnfolded(false);
                      // Back to where the step was asked from. It stands on the page
                      // already: nothing may be drawn anew to take the focus there.
                      focusOn(pending?.id ?? selected ?? '');
                    }}
                    searchRef={search}
                  />
                </>
              ) : (
                <Loading blocks={[6]} />
              )}
            </fieldset>
          )}

          {field && (
            <CodePane code={field} notes={current ? notes : null} found={found} fault={!!fault} onGo={goLine} onWork={() => (alone.current = 'code')} />
          )}

          {shownView === 'code' ? null : shownView === 'list' ? (
            // A press beside a step closes the form.
            <div
              className="flow__list"
              onClick={(event) => {
                if (openForm && !(event.target as HTMLElement).closest('button, a, input, select, textarea, label')) close();
              }}
            >
              {starts}
              {lost ? (
                <FoundList found={found} fault onGo={narrow ? undefined : openFault} />
              ) : (
                <FlowList
                  list={list}
                  marks={marks}
                  remarks={definition ? remarksOf(definition) : undefined}
                  selected={narrow || flowOpen ? null : selected}
                  onSelect={narrow || fault ? undefined : select}
                  onRemove={toRead ? undefined : remove}
                  onAdd={toRead ? undefined : (id) => ask({ id })}
                  grey={!!fault}
                />
              )}
            </div>
          ) : (
            // A press on a card, not the end of a drag, opens its form.
            <div
              className="flow__list flow__list--drawing"
              // One thing is selected: a card that gets the focus lets go of a
              // connection, by Tab as by a press.
              onFocus={(event) => {
                alone.current = 'drawing';
                if ((event.target as HTMLElement).dataset.ncCard !== undefined) setConnection(null);
              }}
              onPointerDown={() => (alone.current = 'drawing')}
              onClick={(event) => {
                const id = (event.target as HTMLElement).closest<HTMLElement>('[data-nc-card]')?.dataset.ncCard;
                if (id === undefined) return;
                // Pressed, the card of the cursor's step opens its form too.
                setByCursor(false);
                show(id);
              }}
            >
              {definition && (
                <Drawing
                  sight={sight}
                  definition={definition}
                  palette={palette.data ?? null}
                  marks={marks}
                  selected={flowOpen ? null : selected}
                  connection={connection}
                  readOnly={toRead || !!fault}
                  grey={!!fault}
                  onChange={attempt}
                  onSelect={select}
                  // What the drawing lets go of, unless something else is
                  // selected by now.
                  onLetGo={(id) => setSelected((now) => (now === id ? null : now))}
                  onSelectConnection={selectConnection}
                  onLetGoConnection={(id) => setConnection((now) => (now === id ? null : now))}
                  onOpen={(id) => {
                    select(id);
                    show(id);
                  }}
                  onAdd={(id) => ask({ id })}
                  onDrop={drop}
                  onOpenEnd={(end) => ask({ id: end.from, exit: end.exit, at: end.position })}
                  empty={starts}
                />
              )}
              {/* Beside the code the fault stands under it already. */}
              {lost && !withCode && <FoundList found={found} fault onGo={openFault} />}
            </div>
          )}

          {forms && (flowOpen || entry) && (
            <aside className="flow__form" aria-label={entry ? kindWord(kind, entry.start) : words.part.flow}>
              <IconButton className="flow__close" label={words.edit.close} size="sm" onClick={close}>
                <X aria-hidden size={16} />
              </IconButton>
              <ReadAlone.Provider value={toRead}>
                <Untaken.Provider value={countUntaken}>
                  <FormBody key={opening}>
                    {entry && selected !== null ? (
                      <WithLastRun name={doc.name} needs={neededBy(forms.definition, selected, forms.palette)}>
                        {(answers) => <StepForm {...formOf({ ...forms, answers }, selected, entry.entry, entry.start)} />}
                      </WithLastRun>
                    ) : (
                      <>
                        <p className="flow-form__kind">{words.part.flow}</p>
                        <FlowForm {...forms} />
                      </>
                    )}
                  </FormBody>
                </Untaken.Provider>
              </ReadAlone.Provider>
            </aside>
          )}
        </div>
      </div>

      {trying !== null && (
        <TryDialog
          name={doc.name}
          title={str(own(definition && entryOfID(definition, trying)?.entry, 'title')) || trying}
          step={trying}
          id={trying}
          who={who}
          draft={scriptOf(definition, trying)}
          writable={!toRead}
          why={fault ? `${words.field.draft}: ${words.edit.fault}` : scriptOf(definition, trying) === null ? words.problem['no-step'] : undefined}
          theirs={
            draft.conflict
              ? { take: () => settle(words.edit.theirs, () => session.draft.takeTheirs()), keep: () => settle(words.edit.mine, () => session.draft.keepMine()) }
              : undefined
          }
          onTake={(text) => take(trying, text)}
          onClose={() => setTrying(null)}
        />
      )}
      {!narrow && dropping && <DropDraft name={doc.name} title={title} onClose={() => setDropping(false)} onDrop={() => session.draft.drop()} />}
    </div>
  );
}

// The problems by the step and the field each stands at; a press goes there.
function Problems({ marks, onGo }: { marks: Mark[]; onGo: (id: string) => void }) {
  return (
    <ul id="flow-problems" className="flow__problems" aria-label={words.edit.problems}>
      {marks.map((m, i) => (
        <li key={i}>
          <button type="button" onClick={() => onGo(m.id)}>
            {m.of && <Data text={m.of} />}
            <span className="automations__label">{m.field}</span>
            <Status state={m.hint ? 'warning' : 'error'}>{m.word}</Status>
          </button>
        </li>
      ))}
    </ul>
  );
}
