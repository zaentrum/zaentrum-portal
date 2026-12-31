import { Suspense, createContext, lazy, useContext, useEffect, useMemo, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { Banner, Button, DataTable, EmptyState, Facts, Heading, ProgressBar, Status, Tabs } from '@nalet/design-system';
import type { DataTableColumn } from '@nalet/design-system';
import { Link, useParams } from 'react-router-dom';
import { Play } from 'lucide-react';
import { refusalOf, shown, type Doc } from '../lib/automations';
import {
  asText,
  failedRows,
  fuller,
  isOver,
  keyed,
  kindWordOf,
  labelled,
  logSize,
  mayStop,
  otherRunOf,
  press,
  progressOf,
  reasonOf,
  reasonWord,
  stepTime,
  toldParts,
  tookText,
  tryWord,
  visitsOf,
  waitsWord,
  type InnerRun,
  type Keyed,
  type RunMark,
  type RunPage as Answer,
  type ShownText,
  type StepRow,
  type Try,
  type Visit,
} from '../lib/automationRuns';
import { problemWord, words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import { drawing } from '../lib/flow/drawing';
import { listOf } from '../lib/flowList';
import { namer } from '../lib/from';
import { loadedAnew } from '../lib/loadedAnew';
import { answeredOf, factLabel, factsWaited } from '../lib/questions';
import type { Palette, PaletteCommand } from '../lib/palette';
import { cameOf, openingStep, sightOf } from '../lib/runDrawing';
import { framesOf, itemLines, loopsAround, type FrameInfo } from '../lib/runItems';
import { LoadBoundary } from '../shell/LoadBoundary';
import { Dialog } from './Dialogs';
import { FlowList } from './FlowList';
import { Questions, Said } from './Questions';
import { ItemField } from './ItemField';
import { AgainButton, RunAgainForm } from './RunAgain';
import { Card, FullName, Loading, Rows, useHeadingFocus, useLoad, useSend } from './parts';
import { RunStatus, Shown, StartedBy, Under, wait } from './runParts';
import { KeptPlace } from './useKeptPlace';
import { stepTitle, useRunAgain } from './useRunAgain';
import { useNarrow } from './useNarrow';
import { useRun, useStep, useWhole } from './useRuns';
import { TestAnswer, TestOf } from './TestAnswer';
import { PastRun, TestActions, useTestKey } from './TestRun';
import { useHeld } from './testHeld';
import { holdsAnswer } from '../lib/automationTest';

// The canvas is loaded with the view drawing alone.
const RunDrawing = lazy(() => loadedAnew(import('./RunDrawing')));
// try comes with the editor's files, which hold the script's field: files of its
// own would split what the first page loads into more of them.
const RunTry = lazy(() => loadedAnew(import('./editor/EditorPage')).then((m) => ({ default: m.RunTry })));

// Asked for try on a script step's row: that row.
const Trying = createContext<(row: StepRow) => void>(() => {});

// The rows with more of their texts, as far as they were read.
type WholeOf = ReturnType<typeof useWhole>['wholeOf'];
// The run on its flow, drawn or listed, or its steps as they came.
type View = 'flow' | 'steps';

export function RunPage() {
  const { id = '' } = useParams();
  // Another run starts from an empty page: nothing of the one before.
  return <Run key={id} id={id} />;
}

// One run with its steps, and stop (R.C38, R.C33).
function Run({ id }: { id: string }) {
  const send = useSend();
  const box = useRef<HTMLDivElement>(null);
  // Below 768 pixels the flow is listed, not drawn, and nothing loads the
  // canvas.
  const narrow = useNarrow();
  const { data, problem, gone, reading, read, more, choose } = useRun(id);
  // For the paths each command names of its answer, and their labels.
  const palette = useLoad<Palette>('/automation-steps');
  const [stopping, setStopping] = useState(false);
  const [trying, setTrying] = useState<StepRow | null>(null);
  const [asked, setAsked] = useState(false);
  const [open, setOpen] = useState<Set<string>>(new Set());
  // run again, of a failed run.
  const [again, setAgain] = useState(false);
  const [refusals, setRefusals] = useState(0);
  // A test (R.C51) is drawn as a run is; it is no run.
  const testing = data?.facts.test === true;
  const testKey = useTestKey(data?.facts.automation ?? '', data?.facts.id ?? '', data?.facts.version);
  const offered = useRunAgain(id, testing ? undefined : data?.facts, refusals);
  const pageRef = useHeadingFocus(!!data && !stopping && !again);
  const landing = useRef(false);
  const stateRef = useRef<HTMLSpanElement>(null);

  const commands = useMemo(
    () => new Map<string, PaletteCommand>((palette.data?.services ?? []).flatMap((s) => s.commands.map((c) => [c.name, c]))),
    [palette.data],
  );
  const rows = useMemo(() => keyed(data?.visits ?? []), [data]);
  const { wholeOf, retry } = useWhole(id, rows, open);

  // The flow with the run's marks, where it can be read.
  const definition = data?.definition ?? null;
  const drawn = !narrow && definition !== null;
  const listed = narrow && definition !== null;
  const [view, setView] = useState<View>('flow');
  const shape = useMemo(() => (definition ? drawing(definition) : null), [definition]);
  // The loops and branches of the flow, which the rows of the steps name.
  const frames = useMemo(() => framesOf(definition), [definition]);
  // An elapsed time counts from when the step began to the newest read.
  const sight = useMemo(
    () => (shape && data ? sightOf(shape, data.marks ?? [], { start: data.facts.start, began: data.facts.began }, Date.now()) : null),
    [shape, data],
  );
  const entries = useMemo(() => (listed ? listOf(definition!, namer(definition!, palette.data ?? null)) : []), [listed, definition, palette.data]);
  const opening = useRef<string | null>(null);
  if (drawn && shape && data && opening.current === null) opening.current = openingStep(data.facts.state, rows, shape, data.marks);
  const [chosen, setChosen] = useState<string | null>(null);
  // Of a test, the step a path ended at for want of an answer.
  const uncalledAt = testing ? data?.marks?.find((m) => m.state === 'not-called' && shape?.cards.concat(shape.frames).some((c) => c.id === m.step))?.step : undefined;
  const selected = chosen ?? uncalledAt ?? opening.current;
  // In the list one step is open under its row, at first the one that failed
  // where the run had by then; undefined until a press.
  const failedThen = useRef<string | null | undefined>(undefined);
  if (shape && data && failedThen.current === undefined) {
    const at = data.facts.state === 'failed' ? openingStep('failed', rows, shape, data.marks) : null;
    failedThen.current = data.marks?.some((m) => m.step === at && m.state === 'failed') ? at : null;
  }
  const [pressed, setPressed] = useState<string | null>();
  const opened = pressed === undefined ? (uncalledAt ?? failedThen.current ?? null) : pressed;
  // The step whose texts are read: below the drawing, or under its row.
  const shownStep = drawn ? selected : listed ? opened : null;
  const mark = data?.marks?.find((m) => m.step === shownStep);
  const step = useStep(id, mark);

  // The step that failed is open when the page opens, and of a test each that
  // wasn't called, once it is over.
  const first = useRef(true);
  useEffect(() => {
    if (!data || !first.current || (data.facts.test && !isOver(data.facts.state))) return;
    first.current = false;
    const failed = data.facts.state === 'failed' ? failedRows(rows) : [];
    const uncalled = data.facts.test ? rows.filter((r) => r.row.state === 'not-called' && says(r.row, true)) : [];
    if (failed.length + uncalled.length) setOpen(new Set([...failed, ...uncalled].map((r) => r.key)));
  }, [data, rows]);

  // The focus is not left on the page's body once stop is gone.
  useEffect(() => {
    if (!landing.current || stopping || !data || mayStop(data.facts)) return;
    landing.current = false;
    if (!document.activeElement || document.activeElement === document.body) pageRef.current?.querySelector('h1')?.focus();
  });

  if (!data) {
    return (
      <div className="automations">
        {gone ? (
          <EmptyState illustration="search" title={words.run.gone} />
        ) : problem ? (
          <EmptyState
            illustration="error"
            title={words.run.failed}
            actions={
              <Button loading={reading} onClick={() => void read()}>
                {words.tryAgain}
              </Button>
            }
            details={`${problem.message}\n${problem.detail ?? ''}`.trim()}
          />
        ) : (
          <Loading blocks={[1, 6, 6]} />
        )}
      </div>
    );
  }

  const run: Answer = data.facts;
  // What a fact's label adds to what started the run and to what it waits for,
  // the run this one came from, and the one it goes on for.
  // Where a problem of the draft stopped a test's step, the editor's word for it.
  const atProblem = rows.find((r) => r.row.problem)?.row.problem;
  const cause: Cause = {
    problem: atProblem && problemWord(atProblem),
    other: otherRunOf(data.facts),
    fact: run.fact && factLabel(palette.data, run.fact.name),
    waits: run.waitsFor === 'fact' ? factsWaited(definition, data.marks, data.visits.flatMap((v) => v.rows)).map((f) => shown(factLabel(palette.data, f))) : [],
    againOf: data.facts.againOf && {
      id: data.facts.againOf.id,
      name: data.facts.againOf.automation || data.facts.automation,
      there: !!data.facts.againOf.automation,
      step: stepTitle(definition, data.facts.againOf.step ?? ''),
    },
  };
  // run again stands at the step that failed (figure 12): beside the card below
  // the drawing, under its row of the flow's list, or in its opened row of the
  // steps; beside the heading where the run has no such step.
  const failedRow = failedRows(rows)[0];
  const failedAt = run.state === 'failed' && shape ? openingStep('failed', rows, shape, data.marks) : null;
  const atStep = data.marks?.some((m) => m.step === failedAt && m.state === 'failed') ? failedAt : null;
  const flowView = definition !== null && view === 'flow';
  const place = flowView ? (atStep ? (drawn ? 'drawing' : 'list') : 'head') : failedRow ? 'steps' : 'head';
  const control = offered && <AgainButton name={data.facts.automation} off={offered.off} onOpen={() => setAgain(true)} />;
  const title = run.title || run.automation;
  // All that began is here: the footer counts the rows, else how often a step
  // began, which is what the server counts.
  const all = data.next === null;

  async function loadMore() {
    setAsked(true);
    await more();
    setAsked(false);
  }

  return (
    <Trying.Provider value={setTrying}>
    <TestOf.Provider value={testing ? { held: testKey, definition, palette: palette.data ?? null, run: id } : null}>
    <div className={drawn && view === 'flow' ? 'automations automations__run automations__run--wide' : 'automations automations__run'} ref={pageRef}>
      <KeptPlace box={box} />
      <header className="automations__head">
        <div className="automations__heading">
          <Heading level={1} chevron tabIndex={-1}>
            <span className="automations__data">{title}</span>
          </Heading>
          <span ref={stateRef} tabIndex={-1} className="automations__state">
            <RunStatus state={run.state} />
          </span>
          {testing && <Status state="neutral">{words.test.test}</Status>}
        </div>
        {testing ? (
          <TestActions run={data.facts} definition={definition} onRead={read} onStopped={() => stateRef.current?.focus()} />
        ) : (
          <div className="automations__actions">
            {mayStop(run) && (
              <Button
                variant="default"
                onClick={() => {
                  landing.current = true;
                  setStopping(true);
                }}
              >
                {words.run.stop}
              </Button>
            )}
            {place === 'head' && control}
          </div>
        )}
      </header>

      {problem && (
        <Banner state="error" details={problem.detail}>
          {problem.message}
        </Banner>
      )}

      {!testing && <Questions id={id} run={run} frames={frames} onRead={read} onAnswered={() => stateRef.current?.focus()} />}

      {definition !== null && view === 'flow' && <Strip run={run} cause={cause} />}
      {definition !== null && (
        <Tabs
          items={[
            { value: 'flow', label: narrow ? words.edit.list : words.edit.drawing },
            { value: 'steps', label: words.run.steps },
          ]}
          value={view}
          onChange={(value) => setView(value as View)}
        />
      )}

      {listed && view === 'flow' && (
        <FlowList
          list={entries}
          run={{
            came: (entry) => cameOf(entry, sight!, data.marks ?? [], { start: run.start, began: run.began }),
            // Where the run inside stands under the row, it names the automation.
            below: (entry) => !!data.marks?.find((m) => m.step === entry.id)?.inner,
            open: opened,
            onOpen: setPressed,
            field: (entry) => {
              const item = sight!.items.get(entry.id);
              // The run inside the step, while it is closed: open, it stands there.
              // The mark has it however old the step's row is.
              const inner = opened === entry.id ? undefined : data.marks?.find((m) => m.step === entry.id)?.inner;
              if (!item && !inner) return undefined;
              return (
                <>
                  {item && (
                    <ItemField
                      n={item.n}
                      total={item.total}
                      name={shown(entry.title ?? entry.id)}
                      onChoose={(how) => choose(entry.id, how)}
                      onGone={(within) => {
                        const row = (id: string) => within.querySelector<HTMLElement>(`[data-flow-id="${CSS.escape(id)}"]`);
                        // The next loop further out that has a field, else the
                        // loop's row, which is no button where it wasn't reached.
                        const outer = loopsAround(frames, entry.id).map((id) => row(id)?.parentElement?.querySelector<HTMLElement>(':scope > .flow-list__items .item-field__number'));
                        const own = row(entry.id);
                        if (own && own.tagName !== 'BUTTON') own.tabIndex = -1;
                        (outer.find(Boolean) ?? own)?.focus();
                      }}
                    />
                  )}
                  {inner && <InsideLine inner={inner} />}
                </>
              );
            },
            under: mark && (
              <>
                {place === 'list' && opened === atStep && control}
                <StepTexts listed={data.visits.filter((v) => v.path === mark.path)} read={step.rows} problem={step.problem} began={run.began} onRetry={step.retry} />
              </>
            ),
          }}
        />
      )}

      {drawn && view === 'flow' && (
        <>
          {/* Without its code the steps, the step selected and stop stay. */}
          <LoadBoundary
            instead={
              <Banner
                state="error"
                actions={
                  <Button size="sm" variant="ghost" onClick={() => window.location.reload()}>
                    {words.tryAgain}
                  </Button>
                }
              >
                {words.failed}
              </Banner>
            }
          >
            <Suspense fallback={<Loading blocks={[6]} />}>
              <RunDrawing definition={definition!} palette={palette.data ?? null} run={sight!} selected={selected} middle={selected} onSelect={setChosen} onItem={choose} />
            </Suspense>
          </LoadBoundary>
          {selected !== null && (
            <Step
              card={[...shape!.cards, ...shape!.frames].find((c) => c.id === selected)}
              id={selected}
              mark={mark}
              listed={data.visits.filter((v) => v.path === mark?.path)}
              read={step.rows}
              problem={step.problem}
              began={run.began}
              onRetry={step.retry}
              again={place === 'drawing' && selected === atStep ? control : null}
            />
          )}
        </>
      )}

      {(definition === null || view === 'steps') && (
        <>
          <div className={run.progress ? 'automations__columns' : 'automations__column'}>
            <RunCard run={run} cause={cause} />
            {run.progress && <Progress progress={run.progress} state={run.state} />}
          </div>

          <Card name="steps" heading={words.run.steps}>
            {rows.length === 0 ? (
              <EmptyState size="sm" headingLevel={3} illustration="empty" title={words.run.noSteps} />
            ) : (
              <div ref={box} className="automations__steps">
                <DataTable
                  className="automations__worklist"
                  aria-label={words.run.steps}
                  columns={columnsOf(commands, run.began, wholeOf, frames)}
                  rows={rows}
                  rowKey={(r) => r.key}
                  rowLabel={(r) => r.row.title || r.row.name}
                  stickyHeader={false}
                  rowDetails={(r) => (
                    <Opened
                      row={r.row}
                      began={run.began}
                      whole={wholeOf(r)}
                      onRetry={() => retry(r.row.path)}
                      again={place === 'steps' && r.key === failedRow?.key ? control : null}
                      field={testing && <RowAnswer rows={rows} of={r} wholeOf={wholeOf} />}
                    />
                  )}
                  hasRowDetails={(r) => says(r.row, testing)}
                  openRows={open}
                  onOpenRowsChange={setOpen}
                  onRowPress={(r) => {
                    if (!says(r.row, testing)) return;
                    const next = new Set(open);
                    if (!next.delete(r.key)) next.add(r.key);
                    setOpen(next);
                  }}
                />
                <Shown shown={all ? rows.length : data.next!} total={all ? rows.length : data.total} busy={asked} onMore={() => void loadMore()} />
              </div>
            )}
          </Card>
        </>
      )}

      {stopping && (
        <Dialog
          title={words.run.stopTitle}
          name={run.automation}
          action={words.run.stop}
          danger
          onClose={() => setStopping(false)}
          onRefused={() => void read()}
          onDo={async () => {
            try {
              await press((key) => send<Answer>(`/automation-runs/${encodeURIComponent(id)}/stop`, { method: 'POST', headers: { 'Idempotency-Key': key } }), wait);
            } catch (e) {
              // It ended, or went, before it could be stopped: the page says so.
              const code = refusalOf(e)?.code;
              if (code !== 'run-ended' && code !== 'no-run') throw e;
            }
            await read();
            setStopping(false);
          }}
        >
          <Facts
            items={words.run.stopLines.map((line) => {
              const [name, value] = line.split(': ');
              return { id: name, name, value };
            })}
          />
        </Dialog>
      )}
      {again && (
        <RunAgainForm
          id={id}
          run={data.facts}
          definition={definition}
          marks={data.marks}
          onClose={() => setAgain(false)}
          onRefused={() => {
            setRefusals((n) => n + 1);
            void read();
          }}
        />
      )}
      {trying && (
        <LoadBoundary instead={<Banner state="error">{words.failed}</Banner>}>
          <Suspense fallback={null}>
            <RunTry
              name={run.automation}
              run={{ id, began: run.began }}
              step={{ id: trying.step, path: trying.path, title: trying.title || trying.name }}
              onClose={() => setTrying(null)}
            />
          </Suspense>
        </LoadBoundary>
      )}
    </div>
    </TestOf.Provider>
    </Trying.Provider>
  );
}

interface Cause {
  // The draft's problem that stopped a test's step.
  problem?: string;
  fact?: string;
  waits: string[];
  other: ReturnType<typeof otherRunOf>;
  // Of a run again: the failed run, and the step it goes on from.
  againOf?: NonNullable<ReturnType<typeof otherRunOf>> & { step: string };
}

const againFacts = ({ againOf }: Cause) =>
  againOf
    ? [
        { name: words.run.run, value: <OtherRun id={againOf.id} name={againOf.name} there={againOf.there} /> },
        { name: words.run.step, value: <span className="automations__data">{againOf.step}</span> },
      ]
    : [];

// Another run, by the full name of its automation: a link to its page while it
// has one.
function OtherRun({ id, name, there }: NonNullable<Cause['other']>) {
  const full = <FullName name={name} />;
  return there ? (
    <Link to={`/automations/${encodeURIComponent(name)}/runs/${encodeURIComponent(id)}`} state={{ heading: true }} aria-label={`${words.run.run}: ${name}`}>
      {full}
    </Link>
  ) : (
    full
  );
}

// The run inside a step as it is now: its automation, how it stands and what it
// waits for.
function Inside({ inner }: { inner: InnerRun }) {
  return (
    <span className="automations__titled">
      <OtherRun id={inner.id} name={inner.automation} there={!!inner.state} />
      {inner.state && <RunStatus state={inner.state} />}
      {inner.state === 'waiting' && inner.waitsFor && (
        <span>
          <span className="automations__label">{words.run.waitsFor}</span> <span className="automations__word">{waitsWord(inner.waitsFor)}</span>
        </span>
      )}
    </span>
  );
}

// The same as a line under a step's row, under its name: run.
function InsideLine({ inner }: { inner: InnerRun }) {
  return (
    <div className="automations__inside">
      {/* A link says the word itself. */}
      <span className="automations__label" aria-hidden={!!inner.state || undefined}>
        {words.run.run}
      </span>
      <Inside inner={inner} />
    </div>
  );
}

// How many paths of a test ended as not called, once it is over, and the past
// run whose input it had.
const testFacts = (run: Answer) =>
  run.test
    ? [
        ...(isOver(run.state) ? [{ name: words.test.notCalled, value: run.notCalled ?? 0 }] : []),
        ...(run.fromRun ? [{ name: words.test.past, value: <PastRun name={run.automation} id={run.fromRun} /> }] : []),
      ]
    : [];

// A test of the draft is of no version.
const versionOf = (run: Answer) => (run.test && !run.version ? words.field.draft : run.version);

const whyOf = (run: Answer, cause: Cause) => (cause.problem ? { word: cause.problem, person: undefined } : reasonOf(run));

const startedBy = (run: Answer, cause: Cause) => <StartedBy run={run} fact={cause.fact} other={cause.other ? <OtherRun {...cause.other} /> : null} />;

const waitsFor = (run: Answer, cause: Cause) =>
  run.state === 'waiting' && run.waitsFor ? [{ name: words.run.waitsFor, value: <Under value={waitsWord(run.waitsFor)} under={cause.waits} /> }] : [];

function RunCard({ run, cause }: { run: Answer; cause: Cause }) {
  const why = whyOf(run, cause);
  return (
    <Card name="run" heading={run.test ? words.test.test : words.run.run}>
      <Facts
        items={[
          ...(why ? [{ name: words.run.reason, value: <Under value={why.word} under={why.person} /> }] : []),
          { name: words.field.automation, value: <AutomationName name={run.automation} /> },
          { name: words.field.version, value: versionOf(run) },
          { name: words.run.started, value: dateText(run.began) },
          { name: words.run.startedBy, value: startedBy(run, cause) },
          ...testFacts(run),
          ...againFacts(cause),
          ...waitsFor(run, cause),
          ...(run.until ? [{ name: words.run.until, value: dateText(run.until) }] : []),
          ...(run.ended ? [{ name: words.run.ended, value: dateText(run.ended) }] : []),
        ]}
      />
    </Card>
  );
}

// Above the drawing, what the run is, side by side (figure 12).
function Strip({ run, cause }: { run: Answer; cause: Cause }) {
  const why = whyOf(run, cause);
  const took = tookText(run.began, run.ended);
  return (
    <Facts
      className="automations__strip"
      layout="above"
      items={[
        { name: words.field.automation, value: <AutomationName name={run.automation} /> },
        ...(why ? [{ name: words.run.reason, value: <Under value={why.word} under={why.person} /> }] : []),
        { name: words.field.version, value: versionOf(run) },
        { name: words.run.started, value: dateText(run.began) },
        { name: words.run.startedBy, value: startedBy(run, cause) },
        ...againFacts(cause),
        ...(took ? [{ name: words.run.took, value: took }] : []),
        ...testFacts(run),
        ...waitsFor(run, cause),
        ...(run.until ? [{ name: words.run.until, value: dateText(run.until) }] : []),
        ...(run.progress ? [{ name: words.run.progress, value: progressOf(run.progress).text }] : []),
      ]}
    />
  );
}

interface StepTextsProps {
  // The rows of the step's last time as the run's page holds them.
  listed: Visit[];
  read: StepRow[] | undefined;
  problem: ReturnType<typeof useStep>['problem'];
  began: string;
  onRetry: () => void;
}

// The step selected below the drawing: what an opened row of steps holds, a
// plan before its call. One that wasn't come to has its title alone.
function Step({ card, id, mark, again, ...texts }: StepTextsProps & { card: { title?: string } | undefined; id: string; mark: RunMark | undefined; again: ReactNode }) {
  const action = mark && <RunStatus state={mark.state} />;
  return (
    <Card
      name="step"
      heading={shown(card?.title ?? id)}
      action={
        again ? (
          <div className="automations__cardacts">
            {action}
            {again}
          </div>
        ) : (
          action
        )
      }
    >
      {mark && <StepTexts {...texts} />}
    </Card>
  );
}

// What a step was given and what it answered, below the drawing and under its
// row of the flow's list. As in steps, a row is the list's, which is read anew
// while the run goes on, and its own read has the whole of its texts; a step
// older than what the list holds is its own read's alone.
function StepTexts({ listed, read, problem, began, onRetry }: StepTextsProps) {
  const own = keyed(visitsOf(read ?? []));
  const held = keyed(visitsOf(listed.flatMap((v) => v.rows)));
  const whole = new Map(own.map((k) => [k.key, k.row]));
  // The list's page may end inside a step: its own read then holds more of it.
  const inTurn = [...(held.length && held.length >= own.length ? held : own)].reverse();
  if (inTurn.length === 0) return problem ? <Trouble problem={problem} onRetry={onRetry} /> : <Loading blocks={[3]} />;
  // The newest first, each with the whole of its texts, for a test's fields.
  const newest = [...inTurn].reverse().map((k) => ({ ...k.row, given: fuller(k.row.given, whole.get(k.key)?.given), answer: fuller(k.row.answer, whole.get(k.key)?.answer) }));
  return inTurn.map(({ key, row }, i) => (
    <div key={key} className="automations__box">
      {inTurn.length > 1 && <span className="automations__label">{kindWordOf(row.kind)}</span>}
      <Opened
        below
        row={row}
        began={began}
        whole={{ row: whole.get(key), problem: i === 0 ? problem : undefined }}
        onRetry={onRetry}
        field={<TestAnswer rows={newest} place={inTurn.length - 1 - i} />}
      />
    </div>
  ));
}

// The same field in an opened row of the steps.
function RowAnswer({ rows, of, wholeOf }: { rows: Keyed[]; of: Keyed; wholeOf: WholeOf }) {
  const time = rows.filter((r) => r.row.path === of.row.path);
  return <TestAnswer rows={time.map((r) => ({ ...r.row, given: fuller(r.row.given, wholeOf(r).row?.given), answer: fuller(r.row.answer, wholeOf(r).row?.answer) }))} place={time.findIndex((r) => r.key === of.key)} />;
}

function Trouble({ problem, onRetry }: { problem: NonNullable<ReturnType<WholeOf>['problem']>; onRetry: () => void }) {
  return (
    <Banner
      state="error"
      details={`${problem.message}\n${problem.detail ?? ''}`.trim()}
      actions={
        <Button variant="default" size="sm" onClick={onRetry}>
          {words.tryAgain}
        </Button>
      }
    >
      {words.run.failed}
    </Banner>
  );
}

// The automation's full name, a link to its page while it has one.
function AutomationName({ name }: { name: string }) {
  const { data } = useLoad<Doc>(`/automations/${encodeURIComponent(name)}`);
  const full = <FullName name={name} />;
  return data && data.state !== 'removed' ? <Link to={`/automations/${encodeURIComponent(name)}`}>{full}</Link> : full;
}

function Progress({ progress, state }: { progress: NonNullable<Answer['progress']>; state: string }) {
  const { text, bar } = progressOf(progress);
  return (
    <Card name="progress" heading={words.run.progress}>
      {bar && (
        <ProgressBar quiet aria-label={words.run.progress} value={bar.value} max={bar.max} state={state === 'paused' || state === 'failed' ? state : 'running'} />
      )}
      <span className="automations__data">{text}</span>
    </Card>
  );
}

// A step's name, and under it in which items and branches it was, and the run
// inside it. A step of another automation that has no title is named by its id:
// its automation stands under it.
function StepName({ row, frames }: { row: StepRow; frames: Map<string, FrameInfo> }) {
  const lines = itemLines(row.items, frames);
  const name = <span className="automations__data">{row.title || (row.inner ? row.step : row.name)}</span>;
  if (lines.length === 0 && !row.inner) return name;
  return (
    <span className="automations__titled">
      {name}
      {lines.map((line, i) => (
        <span key={i} className="automations__label">
          {line.of !== undefined && <bdi className="automations__data">{line.of}</bdi>} {line.name ? <bdi className="automations__data">{line.text}</bdi> : line.text}
        </span>
      ))}
      {row.inner && <InsideLine inner={row.inner} />}
    </span>
  );
}

function columnsOf(commands: Map<string, PaletteCommand>, began: string, wholeOf: WholeOf, frames: Map<string, FrameInfo>): DataTableColumn<Keyed>[] {
  return [
    {
      id: 'time',
      header: words.run.time,
      importance: 'high',
      width: '5rem',
      cell: ({ row }) => (
        <time dateTime={row.began} title={dateText(row.began)}>
          {stepTime(row.began, began)}
        </time>
      ),
    },
    { id: 'step', header: words.run.step, importance: 'high', rowHeader: true, cell: ({ row }) => <StepName row={row} frames={frames} /> },
    { id: 'kind', header: words.run.kind, importance: 'low', cell: ({ row }) => <span className="automations__word">{kindWordOf(row.kind)}</span> },
    { id: 'state', header: words.field.state, importance: 'medium', cell: ({ row }) => <RunStatus state={row.state} /> },
    {
      id: 'answer',
      header: words.run.answer,
      importance: 'low',
      cell: (r) => {
        const { row } = r;
        const verdict = answeredOf(wholeOf(r).row ?? row);
        if (verdict) return <Said of={verdict} />;
        // A plan's answer has the paths of the plan.
        const command = row.command ? commands.get(row.command) : undefined;
        const answer = fuller(row.answer, wholeOf(r).row?.answer);
        // An answer that is cut can't be read: its size.
        if (answer?.cut) return <span className="automations__word">{words.run.cut(logSize(answer.size))}</span>;
        const said = labelled(answer, (row.kind === 'plan' ? command?.planOutputs : command?.outputs) ?? []);
        if (said.length === 0) return '—';
        return (
          <span className="automations__answers">
            {said.map((a) => (
              <span key={a.path}>
                <span className="automations__label">{a.label}</span> <bdi className="automations__data">{a.value}</bdi>
              </span>
            ))}
          </span>
        );
      },
    },
  ];
}

// The service's own sentence, else the code where the reason's word is not it.
const detailsOf = (row: StepRow) => row.details || (row.code && row.code !== row.reason ? row.code : undefined);
const triesOf = (row: StepRow) => (row.tries && row.tries.length > 1 ? row.tries : []);
// What the run inside a step answered, its id and how it ended, stands as that
// run itself, and not once more as text.
const answerOf = (row: StepRow) => (row.inner ? undefined : row.answer);
// Of a test, a row that wasn't called opens where there is something in it: a
// script's own row has nothing, what it asked for has rows of their own.
const uncalledSays = (row: StepRow) => row.state === 'not-called' && !!(row.command || row.automation || row.kind === 'ask' || row.kind === 'wait' || row.kind === 'model');
const says = (row: StepRow, testing?: boolean) =>
  !!(answeredOf(row) || row.reason || detailsOf(row) || row.given || answerOf(row) || row.followed || triesOf(row).length || (testing && (uncalledSays(row) || row.answerFrom)));

// What a step's row opens: why, its tries, what it was given, what it answered
// and what its wait brought. The texts are the whole ones once they are read.
// Below the drawing there is no row beside it: the command, why and when it
// started stand at the left (figure 12), the rest at the right.
function Opened({ row, began, whole, onRetry, below, again, field }: { row: StepRow; began: string; whole: ReturnType<WholeOf>; onRetry: () => void; below?: boolean; again?: ReactNode; field?: ReactNode }) {
  const onTry = useContext(Trying);
  const tested = useContext(TestOf);
  const testing = tested !== null;
  const uncalled = testing && row.state === 'not-called';
  const held = useHeld(tested?.held ?? '').answers[row.step];
  // A script step's own row, not the plans and calls it asked for. try goes by
  // a run's answers, which a test is none of.
  const script = !testing && row.kind === 'script' && !row.asked && (
    <div className="automations__try">
      <Button size="sm" variant="default" leading={<Play aria-hidden size={14} />} onClick={() => onTry(row)}>
        {words.script.try}
      </Button>
    </div>
  );
  const details = detailsOf(row);
  const tries = triesOf(row);
  const given = fuller(row.given, whole.row?.given);
  const got = fuller(answerOf(row), whole.row?.answer);
  // Where the field below holds the very answer that was typed, it stands there
  // alone.
  const inField = testing && holdsAnswer(held, { ...row, answer: got });
  const answer = inField ? undefined : got;
  const followed = fuller(row.followed, whole.row?.followed);
  // The whole can't be read: said above the beginnings, and below a text that
  // was read before and stays.
  const trouble = whole.problem && <Trouble problem={whole.problem} onRetry={onRetry} />;
  const why = row.reason && { name: words.run.reason, value: <Under value={row.problem ? problemWord(row.problem) : reasonWord(row.reason)} under={row.field ?? (row.line ? words.reasonLine(row.line) : undefined)} /> };
  const verdict = inField ? null : answeredOf({ ...row, answer });
  const facts = [
    ...(verdict ? [{ name: words.run.answer, value: <Said of={verdict} /> }] : []),
    ...((below || uncalled) && row.command ? [{ name: words.fieldOf.command, value: row.command }] : []),
    // A step that runs another automation and wasn't called: which.
    ...(uncalled && row.automation ? [{ name: words.field.automation, value: <FullName name={row.automation} /> }] : []),
    // Where an answer was taken from, and that a past one is only partly kept.
    ...(row.answerFrom ? [{ name: words.field.from, value: row.answerFrom === 'run' ? words.test.past : words.test.typed }] : []),
    ...(row.cut ? [{ name: words.script.then, value: words.test.cut }] : []),
    // Under its row of the steps the run inside stands already.
    ...(below && row.inner ? [{ name: words.run.run, value: <Inside inner={row.inner} /> }] : []),
    ...(why ? [why] : []),
    ...(below ? [{ name: words.run.started, value: <time dateTime={row.began}>{dateText(row.began)}</time> }] : []),
  ];
  const tried = tries.length > 0 && (
    <div className="automations__box">
      <span className="automations__label">{words.run.tries}</span>
      <Rows<Try>
        label={words.run.tries}
        rows={tries}
        rowKey={(t) => t.at}
        columns={[
          { header: words.run.time, cell: (t) => <time dateTime={t.at}>{stepTime(t.at, began)}</time> },
          { header: words.field.state, cell: (t) => <span className="automations__word">{tryWord(t)}</span> },
          ...(tries.some((t) => t.details) ? [{ header: words.details, cell: (t: Try) => <span className="automations__data">{t.details ?? '—'}</span> }] : []),
        ]}
      />
    </div>
  );
  const sentence = details && <Box heading={words.details} text={details} />;
  const passed = (
    <>
      {given && <Text heading={words.run.given} of={given} told={row.kind === 'tell'} />}
      {answer && !verdict && <Text heading={words.run.answer} of={answer} />}
    </>
  );
  const until = followed && <Text heading={words.run.untilDone} of={followed} />;
  // Below the drawing what went in and came out stands first (figure 12).
  const rest = (
    <>
      {below ? (
        <>
          {passed}
          {field}
          {sentence}
          {tried}
        </>
      ) : (
        <>
          {tried}
          {sentence}
          {!whole.row && trouble}
          {passed}
          {field}
        </>
      )}
      {until}
      {(below || whole.row) && trouble}
    </>
  );
  const said = facts.length > 0 && <Facts items={facts} />;
  return below ? (
    <div className="automations__stepcols">
      <div>
        {said}
        {script}
      </div>
      <div className="automations__opened">{rest}</div>
    </div>
  ) : (
    <div className="automations__opened">
      {said}
      {script}
      {again}
      {rest}
    </div>
  );
}

function Box({ heading, text, after }: { heading: string; text: ReactNode; after?: string }) {
  return (
    <div className="automations__box">
      <span className="automations__label">{heading}</span>
      <pre tabIndex={0} aria-label={heading}>
        <bdi>{text}</bdi>
      </pre>
      {after && <span className="automations__label">{after}</span>}
    </div>
  );
}

// told: what a tell step shows, whose times are drawn as dates.
function Text({ heading, of, told }: { heading: string; of: ShownText; told?: boolean }) {
  const text = told
    ? toldParts(of).map((part, i) =>
        typeof part === 'string' ? (
          part
        ) : (
          <time key={i} dateTime={part.at}>
            {dateText(part.at)}
          </time>
        ),
      )
    : asText(of);
  return <Box heading={heading} text={text} after={of.cut ? words.run.cut(logSize(of.size)) : undefined} />;
}
