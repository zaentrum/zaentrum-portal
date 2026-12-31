// run again, on a failed run's page (R.C50, figure 12): the button, why it is
// off, and the form that opens over the page. The form shows what the server
// says a run again comes to, always of what is chosen now, and presses with what
// it showed.
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import type { ComponentProps, ReactNode } from 'react';
import { Banner, Button, Checkbox, Facts, Field, Modal, Select, Spinner } from '@nalet/design-system';
import { Link, useNavigate } from 'react-router-dom';
import { refusalOf, saidOf, shown, type Doc, type Refusal, type Said } from '../lib/automations';
import { countText, stepTime, type RunFacts, type RunPage } from '../lib/automationRuns';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import type { Definition } from '../lib/flow/form';
import {
  againPath,
  callGroups,
  choiceKey,
  clearedOf,
  currentOf,
  defaultVersion,
  itemsOfPath,
  lookPath,
  mayPress,
  needsTick,
  pressBody,
  stepOfPath,
  takenOf,
  type AgainVersion,
  type CallGroup,
  type Choice,
  type Look,
  type Missing,
  type Off,
  type Repeated,
  type Taken,
} from '../lib/runAgain';
import { refused } from './Dialogs';
import { FullName, Loading, Rows, useLoad, useSend } from './parts';
import { RunStatus } from './runParts';
import { stepTitle } from './useRunAgain';

const docPath = (name: string) => `/automations/${encodeURIComponent(name)}`;
const runPath = (name: string, id: string) => `/automations/${encodeURIComponent(name)}/runs/${encodeURIComponent(id)}`;

// The run that took another's place: when it began, as a link to it, and how it
// stands.
function TakenRun({ name, of }: { name: string; of: Taken }) {
  return (
    <span className="automations__inside">
      <Link to={runPath(name, of.id)} state={{ heading: true }} aria-label={`${words.run.run}: ${of.at ? dateText(of.at) : of.id}`}>
        {of.at ? dateText(of.at) : of.id}
      </Link>
      {of.state && <RunStatus state={of.state} />}
    </span>
  );
}

// The button, and under it why it is off. Off it keeps the focus it is given, so
// that its reason is heard.
export function AgainButton({ name, off, onOpen }: { name: string; off: Off | null; onOpen: () => void }) {
  const why = useId();
  const reason = off && ('run' in off ? { name: words.run.run, value: <TakenRun name={name} of={off.run} /> } : 'log' in off ? { name: words.run.again.log, value: words.run.again.cleared } : { name: words.field.state, value: words.state[off.state] });
  return (
    <div className="automations__again">
      <Button variant="default" size="sm" aria-disabled={off ? true : undefined} aria-describedby={off ? why : undefined} onClick={() => !off && onOpen()}>
        {words.run.again.again}
      </Button>
      {reason && (
        <div id={why} className="automations__why">
          <span className="automations__label">{reason.name}</span> <span className="automations__word">{reason.value}</span>
        </div>
      )}
    </div>
  );
}

// A refusal in the table's words; a code it has none for is the action that
// failed, with the code under details.
function againSaid(refusal: Refusal): Said {
  const said = saidOf(words.run.again.again, refusal);
  switch (refusal.code) {
    // What was told is another by now.
    case 'changed':
    case 'not-told':
      return { ...said, message: `${words.run.again.again}: ${words.approve.changed}` };
    case 'log-gone':
      return { ...said, message: `${words.run.again.log}: ${words.run.again.cleared}` };
    case 'no-step':
      return { ...said, message: words.problem['no-step'] };
    case 'over-limit':
      return { ...said, message: words.reason['over-limit'] };
    default:
      return said;
  }
}

interface Answered {
  key: string;
  look?: Look;
  // Why there is none: refused, or the call failed and may be made again.
  said?: Said;
  taken?: Taken;
  trouble?: boolean;
}

interface Props {
  id: string;
  run: RunPage;
  // The flow this run runs, which names its steps.
  definition: Definition | null | undefined;
  onClose: () => void;
  // A refusal can mean the run is not as the page shows it.
  onRefused: () => void;
}

export function RunAgainForm({ id, run, definition, onClose, onRefused }: Props) {
  const send = useSend();
  const navigate = useNavigate();
  const latest = useRef(send);
  latest.current = send;
  const doc = useLoad<Doc>(docPath(run.automation));
  const [step, setStep] = useState<string | null>(null);
  const [picked, setPicked] = useState<AgainVersion | null>(null);
  const [answer, setAnswer] = useState<Answered | null>(null);
  const [ticked, setTicked] = useState(false);
  const [sending, setSending] = useState(false);
  // What the press was refused with, and the run that was first.
  const [said, setSaid] = useState<Said | null>(null);
  const [first, setFirst] = useState<Taken | null>(null);
  // The steps to choose from and the server's own, of the last look there was;
  // and the version that runs now, as a look by it said.
  const [known, setKnown] = useState<{ steps: string[]; step: string } | null>(null);
  const [now, setNow] = useState<number | null>(null);
  const asked = useRef(0);
  // An answer that comes after the form was left leads nowhere.
  const here = useRef(true);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);

  const current = now ?? currentOf(doc.data);
  // The default is set once the automation is read.
  const version: AgainVersion | null = picked ?? (doc.data ? defaultVersion(run.version, currentOf(doc.data)) : doc.problem ? 'its-own' : null);

  // What a look says of a choice.
  const holds = useCallback((choice: Choice, look: Look) => {
    setAnswer({ key: choiceKey(choice), look });
    setKnown((held) => ({ steps: look.steps, step: choice.step === null ? look.step : (held?.step ?? look.step) }));
    if (choice.version === 'now') setNow(look.version);
  }, []);

  // Only the answer to the newest ask is taken: an older one that comes later
  // is of what is no longer chosen.
  const ask = useCallback(
    async (choice: Choice) => {
      const nth = ++asked.current;
      const key = choiceKey(choice);
      setAnswer(null);
      try {
        const look = await latest.current<Look>(lookPath(id, choice));
        if (nth === asked.current) holds(choice, look);
      } catch (e) {
        if (nth !== asked.current) return;
        const refusal = refusalOf(e);
        const taken = takenOf(refusal);
        if (taken) setAnswer({ key, taken });
        else setAnswer({ key, said: refusal ? againSaid(refusal) : refused(words.run.again.again, e), trouble: !refusal });
      }
    },
    [id, holds],
  );

  useEffect(() => {
    if (version !== null) void ask({ step, version });
  }, [ask, step, version]);

  const choice: Choice | null = version === null ? null : { step, version };
  // What is shown is the answer to what is chosen, or nothing.
  const answered = choice && answer?.key === choiceKey(choice) ? answer : null;
  const look = answered?.look;
  const taken = first ?? answered?.taken ?? null;
  const may = mayPress({ look, ticked, sending, taken: !!taken });

  // Another choice: nothing of the one before is said or ticked.
  function choose(change: () => void) {
    if (sending) return;
    setTicked(false);
    setSaid(null);
    change();
  }

  async function press() {
    if (!may || !look || !choice) return;
    setSending(true);
    setSaid(null);
    try {
      const next = await latest.current<RunPage>(againPath(id), { method: 'POST', body: JSON.stringify(pressBody(choice, look)) });
      if (here.current) navigate(runPath(run.automation, next.id), { state: { heading: true } });
    } catch (e) {
      if (!here.current) return;
      const refusal = refusalOf(e);
      const other = takenOf(refusal);
      if (other) {
        setFirst(other);
        onRefused();
      } else if (refusal?.code === 'changed' || refusal?.code === 'not-told') {
        // What holds now takes the place of what was shown, and is ticked anew.
        setTicked(false);
        setSaid(againSaid(refusal));
        const look = refusal.values.now as Look | undefined;
        if (look) holds(choice, look);
        else void ask(choice);
      } else {
        setSaid(refusal ? againSaid(refusal) : refused(words.run.again.again, e));
        // It may have arrived: the page says so.
        onRefused();
      }
    } finally {
      if (here.current) setSending(false);
    }
  }

  const steps = known?.steps ?? [];
  const titles = steps.map((s) => stepTitle(definition, s));
  const trouble = said ?? answered?.said;
  return (
    <Modal
      open
      width={720}
      className="automations__dialog automations__againform"
      // What is being sent is waited for: nothing closes the form.
      onClose={sending ? () => {} : onClose}
      closeOnBackdrop={false}
      title={words.run.again.again}
      footer={
        <>
          <Button variant="ghost" disabled={sending} onClick={onClose}>
            {words.action.cancel}
          </Button>
          {/* Not disabled outright: the focus stays on it. */}
          <Button variant="primary" leading={sending ? <Spinner size={14} /> : undefined} aria-busy={sending || undefined} aria-disabled={!may || undefined} onClick={() => void press()}>
            {words.run.again.again}
          </Button>
        </>
      }
    >
      <div className="automations__body">
        <FullName name={run.automation} />
        {trouble && (
          <Banner
            state="error"
            details={trouble.detail}
            actions={
              !said && answered?.trouble && choice ? (
                <Button size="sm" onClick={() => void ask(choice)}>
                  {words.tryAgain}
                </Button>
              ) : undefined
            }
          >
            {trouble.message}
          </Banner>
        )}
        {/* There before it says anything, so that it is heard. */}
        <div role="status">
          {taken && (
            <Facts
              items={[
                { name: words.run.run, value: <TakenRun name={run.automation} of={{ id: taken.id, at: taken.at }} /> },
                ...(taken.state ? [{ name: words.field.state, value: <RunStatus state={taken.state} /> }] : []),
              ]}
            />
          )}
        </div>
        {known && (
          <Field label={words.run.step}>
            <Select
              value={step ?? look?.step ?? known.step}
              disabled={sending}
              options={steps.map((s, i) => ({ value: s, label: titles.indexOf(titles[i]) === titles.lastIndexOf(titles[i]) ? titles[i] : s }))}
              onChange={(e) => {
                const value = e.target.value;
                choose(() => setStep(value));
              }}
            />
          </Field>
        )}
        {version !== null && (
          <Field label={words.run.again.version}>
            <Select
              value={version}
              disabled={sending}
              options={[
                { value: 'its-own', label: words.run.again.itsOwn(String(run.version)) },
                ...(current !== null ? [{ value: 'now', label: words.run.again.now(String(current)) }] : []),
              ]}
              onChange={(e) => {
                const value = e.target.value as AgainVersion;
                choose(() => setPicked(value));
              }}
            />
          </Field>
        )}
        {look ? (
          <Told run={run} definition={definition} look={look} key={`${choiceKey(choice!)} ${look.told}`}>
            {needsTick(look) && <Checkbox label={words.run.again.call} checked={ticked} disabled={sending} onChange={(e) => setTicked(e.target.checked)} />}
          </Told>
        ) : (
          !answered && !first && <Loading blocks={[3]} />
        )}
      </div>
    </Modal>
  );
}

// What a run again is told: the run that goes on beside it, the calls made once
// more, the values that are missing; children is the tick.
function Told({ run, definition, look, children }: { run: RunFacts; definition: Definition | null | undefined; look: Look; children: ReactNode }) {
  const groups = callGroups(look.repeated);
  const cleared = clearedOf(look.repeated);
  const calls = groups.reduce((sum, g) => sum + g.calls.length, 0);
  // Only of this automation's flow are the titles known.
  const titleOf = (automation: string, step: string) => (automation === look.automation ? stepTitle(definition, step) : shown(step));
  return (
    <>
      {look.inside && look.inside.length > 0 && <Inside paths={look.inside} title={(step) => stepTitle(definition, step)} />}
      {look.beside && (
        <section className="automations__part" data-again="beside">
          <Facts
            items={[
              { name: words.run.again.beside, value: <TakenRun name={look.automation} of={{ id: look.beside.id, at: look.beside.at }} /> },
              { name: words.field.state, value: <RunStatus state={look.beside.state} /> },
            ]}
          />
        </section>
      )}
      {groups.length > 0 && (
        <section className="automations__part" data-again="calls">
          {groups.length > 1 && <Facts items={[{ name: words.run.again.calls, value: countText(calls) }]} />}
          {groups.map((g) => (
            <Group key={g.key} group={g} title={titleOf(g.automation, g.step)} other={g.automation !== look.automation} began={run.began} />
          ))}
        </section>
      )}
      {cleared.map((c: Repeated) => (
        <section className="automations__part" data-again="cleared" key={`${c.run} ${c.path}`}>
          <Facts
            items={[
              { name: words.run.run, value: <FullName name={c.automation} /> },
              // Of the step it was inside, in the flow around it.
              { name: words.run.step, value: stepTitle(definition, c.path.slice(c.path.lastIndexOf('/') + 1).split(':')[0]) },
              { name: words.run.again.log, value: words.run.again.cleared },
              { name: words.run.again.result, value: words.run.again.unknown },
            ]}
          />
        </section>
      ))}
      {look.missing.length > 0 && (
        <section className="automations__part" data-again="missing">
          <Rows<Missing>
            label={words.run.again.value}
            rows={look.missing}
            rowKey={(m) => `${m.run} ${m.step} ${m.value}`}
            columns={[
              {
                header: words.run.step,
                cell: (m) => (
                  <span className="automations__titled">
                    <span className="automations__data">{titleOf(m.automation, m.step)}</span>
                    {m.automation !== look.automation && <FullName name={m.automation} />}
                  </span>
                ),
              },
              { header: words.field.name, cell: (m) => <bdi className="automations__data">{shown(m.value)}</bdi> },
              { header: words.run.again.value, cell: () => <span className="automations__word">{words.run.again.missing}</span> },
            ]}
          />
        </section>
      )}
      {children}
    </>
  );
}

// How many rows of a list stand at first.
const FIRST = 5;

// A list by what counts it, its first rows shown and the rest one press away.
function Listed<R>({ name, facts, label, rows, columns }: { name: string; facts: ComponentProps<typeof Facts>['items']; label: string; rows: R[]; columns: ComponentProps<typeof Rows<R>>['columns'] }) {
  const [all, setAll] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  // The button goes with the press: the focus stays with what it opened.
  useEffect(() => {
    if (all) box.current?.focus({ preventScroll: true });
  }, [all]);
  const numbered = new Map(rows.map((row, n) => [row, n]));
  return (
    <div className="automations__box" ref={box} tabIndex={-1} role="group" aria-label={name}>
      <Facts items={facts} />
      <Rows<R> label={label} rows={all ? rows : rows.slice(0, FIRST)} rowKey={(row) => String(numbered.get(row))} columns={columns} />
      {!all && rows.length > FIRST && (
        <div className="automations__shown">
          <Button variant="default" size="sm" onClick={() => setAll(true)}>
            {words.action.more}
          </Button>
        </div>
      )}
    </div>
  );
}

// Where in a frame it goes on: the step each item and branch goes on at.
function Inside({ paths, title }: { paths: string[]; title: (step: string) => string }) {
  const rows = paths.map((path) => ({ step: stepOfPath(path), items: itemsOfPath(path) }));
  return (
    <section className="automations__part" data-again="inside">
      <Listed
        name={words.run.again.inside}
        facts={[{ name: words.run.again.inside, value: countText(rows.length) }]}
        label={words.run.again.inside}
        rows={rows}
        columns={[
          { header: words.run.step, cell: (r) => <span className="automations__data">{title(r.step)}</span> },
          // Of a frame inside a frame a number each, from the outside in.
          { header: words.run.again.item, cell: (r) => <span className="automations__titled">{r.items.length ? r.items.map((n, i) => <span key={i}>{countText(n)}</span>) : '—'}</span> },
        ]}
      />
    </section>
  );
}

function Group({ group, title, other, began }: { group: CallGroup; title: string; other: boolean; began: string }) {
  return (
    <Listed
      name={`${words.run.step}: ${title}`}
      facts={[
        { name: words.run.step, value: <span className="automations__data">{title}</span> },
        ...(other ? [{ name: words.field.automation, value: <FullName name={group.automation} /> }] : []),
        { name: words.run.again.calls, value: countText(group.calls.length) },
      ]}
      label={`${words.run.again.calls}: ${title}`}
      rows={group.calls}
      columns={[
        { header: words.fieldOf.command, cell: (call) => <span className="automations__data">{call.command ? shown(call.command) : '—'}</span> },
        { header: words.run.time, cell: (call) => <time dateTime={call.at}>{stepTime(call.at, began)}</time> },
        { header: words.run.again.result, cell: (call) => <span className="automations__word">{call.result === 'done' ? words.run.state.done : words.run.again.unknown}</span> },
      ]}
    />
  );
}
