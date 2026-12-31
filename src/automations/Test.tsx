// test (R.C51): the press, the form that opens where there is something to fill
// in, and what a test is asked with.
import { useCallback, useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { Banner, Button, Facts, Field, Input, Modal, Select, Textarea } from '@nalet/design-system';
import { Link, useNavigate } from 'react-router-dom';
import { refusalOf, shown, type Parameter } from '../lib/automations';
import { press, stateWord, type RunFacts, type RunList, type RunPage, type StepRow } from '../lib/automationRuns';
import {
  BODY,
  FAILURE_FIELDS,
  answersToSend,
  bodyText,
  callTyped,
  droppedCount,
  fieldText,
  goneAnswers,
  jsonAnswer,
  parsedJSON,
  sameOf,
  slot,
  takeRead,
  takeText,
  testBody,
  testSaid,
  testStarts,
  testsAt,
  typedCalls,
  typedInput,
  untold,
  wrongAnswers,
  type Answerable,
  type HeldAnswer,
  type Target,
  type TestSaid,
  type TestStart,
} from '../lib/automationTest';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import { factOf, fieldsOfFact } from '../lib/factForm';
import { own, str, type Definition } from '../lib/flow/form';
import { problemOf } from '../lib/mail';
import type { Palette, PaletteFact } from '../lib/palette';
import { entryOfID } from '../lib/steps';
import { FactField } from './FactField';
import { Control } from './Parameters';
import { FullName, Loading, Seen, useLoad, useSend } from './parts';
import { wait } from './runParts';
import { Answer } from './TestAnswer';
import { answersKey, heldKey, heldOf, keep, sentInputs, sentScopes, useHeld, type HeldTest } from './testHeld';

// What a test is made of, as the page stands: the draft once it is saved, or a
// version, and what its answers are typed for.
export interface Ready {
  target: Target;
  definition: Definition | null;
  scope: string;
}

const titleOf = (definition: Definition | null, id: string) => {
  const entry = definition ? entryOfID(definition, id) : null;
  return shown((entry && str(own(entry.entry, 'title'))) || id);
};

const testPath = (name: string, id: string) => `/automations/${encodeURIComponent(name)}/tests/${encodeURIComponent(id)}`;

// Whether portal-api tests this automation: an older one has no test.
export function useTestOffered(name: string, ask: boolean): boolean {
  const send = useSend();
  const latest = useRef(send);
  latest.current = send;
  const [offered, setOffered] = useState(false);
  useEffect(() => {
    if (!ask) return;
    let left = false;
    latest.current(`/automations/${encodeURIComponent(name)}/test`).then(
      () => !left && setOffered(true),
      (e) => !left && setOffered(testsAt(e)),
    );
    return () => {
      left = true;
    };
  }, [name, ask]);
  return offered;
}

function useHere() {
  const here = useRef(true);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);
  return here;
}

// Asks for a test, which then opens its page; one whose answer comes after the
// page was left leads nowhere.
export function useAskTest() {
  const send = useSend();
  const navigate = useNavigate();
  const here = useHere();
  return useCallback(
    async (name: string, body: string, scope: string, input?: string) => {
      const run = await send<RunPage>(`/automations/${encodeURIComponent(name)}/test`, { method: 'POST', body });
      sentScopes.set(run.id, scope);
      if (input !== undefined) sentInputs.set(run.id, input);
      if (here.current) navigate(testPath(name, run.id), { state: { heading: true } });
    },
    [send, navigate, here],
  );
}

// The answers as they are sent, and what is to be said first: a typed call that
// can't be sent is said at its field before anything is sent without it.
export function useSendAnswers() {
  const send = useSend();
  return useCallback(
    async (key: string, definition: Definition | null, past: string | undefined) => {
      // The rows of one time a step began, the newest first; none of a run that
      // is gone, or didn't come there.
      const read = (run: string, path: string) =>
        send<RunPage>(`/automation-runs/${encodeURIComponent(run)}?step=${encodeURIComponent(path)}`).then(
          (page) => page.steps,
          (e: unknown): StepRow[] => {
            if ((e as { status?: number }).status === 404) return [];
            throw e;
          },
        );
      const answers = heldOf(key).answers;
      const { sent, unsent } = await answersToSend(answers, definition, past, read);
      const news = untold(answers, unsent, past);
      keep(key, (now) => ({
        answers: Object.fromEntries(
          Object.entries(now.answers).map(([id, a]) => [id, a.of.kind === 'script' ? { ...a, unsent: unsent[id] && { past: past ?? '', calls: unsent[id] } } : a]),
        ),
      }));
      const said: TestSaid | null = news.length ? { message: `${titleOf(definition, news[0])}: ${words.test.unsent}` } : null;
      return { sent, said };
    },
    [send],
  );
}

// Stops a test; one that is over by now is stopped.
export function useStopTest() {
  const send = useSend();
  return useCallback(
    async (id: string) => {
      try {
        await press((key) => send(`/automation-runs/${encodeURIComponent(id)}/stop`, { method: 'POST', headers: { 'Idempotency-Key': key } }), wait);
      } catch (e) {
        const code = refusalOf(e)?.code;
        if (code !== 'run-ended' && code !== 'no-run') throw e;
      }
    },
    [send],
  );
}

// The start, the past run and the input as the form shows them.
function chosenOf(held: HeldTest, starts: TestStart[], runs: RunFacts[]) {
  const past = held.from === 'past' && runs.length > 0 ? (runs.find((r) => r.id === held.past) ?? runs[0]) : null;
  const start = starts.find((s) => s.id === held.start) ?? starts.find((s) => s.id === past?.start) ?? starts[0];
  return { past, start };
}

// Drops what was typed for steps the flow doesn't have any more, and says how
// many of them held something.
function prune(key: string, definition: Definition | null): number {
  const gone = goneAnswers(heldOf(key).answers, definition);
  const dropped = droppedCount(heldOf(key).answers, gone);
  if (gone.length) keep(key, (now) => ({ answers: Object.fromEntries(Object.entries(now.answers).filter(([id]) => !gone.includes(id))) }));
  return dropped;
}

// Whether a start asks for nothing to be typed.
const nothingToType = (start: TestStart | undefined) => !start || start.kind === 'schedule' || ((start.kind === 'hand' || start.kind === 'flow') && start.takes.length === 0);

interface Open extends Ready {
  runs: RunFacts[];
  dropped: number;
  said: TestSaid | null;
}

interface Props {
  name: string;
  title: string;
  who: string;
  off?: boolean;
  // The button is left out where the page is only read; an open form stays.
  button?: boolean;
  // null where there is nothing to test, and the page says why.
  prepare: () => Promise<Ready | null>;
  onRefused?: () => void;
}

export function TestPress({ name, title, who, off, button = true, prepare, onRefused }: Props) {
  const send = useSend();
  const ask = useAskTest();
  const sendAnswers = useSendAnswers();
  const here = useHere();
  const [busy, setBusy] = useState(false);
  const [open, setOpen] = useState<Open | null>(null);
  const pressing = useRef(false);
  // The button is off while it is asked, and the focus leaves it: it comes back
  // where nothing else took it.
  const opener = useRef<HTMLButtonElement>(null);
  const away = useRef(false);
  useEffect(() => {
    if (busy || open) {
      away.current = true;
    } else if (away.current) {
      away.current = false;
      if (document.activeElement === document.body) opener.current?.focus();
    }
  }, [busy, open]);

  async function pressed() {
    if (pressing.current) return;
    pressing.current = true;
    setBusy(true);
    try {
      const ready = await prepare();
      if (!ready || !here.current) return;
      const key = answersKey(who, name, ready.scope);
      const dropped = prune(key, ready.definition);
      let runs: RunFacts[] = [];
      let said: TestSaid | null = null;
      try {
        runs = (await send<RunList>(`/automations/${encodeURIComponent(name)}/runs?limit=50&offset=0`)).runs;
      } catch (e) {
        const problem = problemOf(e);
        said = { message: words.run.runsFailed, detail: `${problem.message}\n${problem.detail ?? ''}`.trim() };
      }
      if (!here.current) return;
      const starts = testStarts(ready.definition);
      // Nothing to fill in, and nothing typed to be said first: one press asks.
      if (!said && !dropped && runs.length === 0 && starts.length <= 1 && nothingToType(starts[0]) && wrongAnswers(heldOf(key).answers, ready.definition).length === 0) {
        try {
          const input = starts[0] ? (typedInput(starts[0], undefined, {}) ?? undefined) : undefined;
          const answers = await sendAnswers(key, ready.definition, undefined);
          if (!here.current) return;
          if (answers.said) said = answers.said;
          else {
            await ask(name, testBody({ target: ready.target, input, answers: answers.sent }), ready.scope, input);
            return;
          }
        } catch (e) {
          if (!here.current) return;
          said = testSaid(e, ready.definition);
          onRefused?.();
        }
      }
      setOpen({ ...ready, runs, dropped, said });
    } finally {
      pressing.current = false;
      if (here.current) setBusy(false);
    }
  }

  return (
    <>
      {button && (
        <Button ref={opener} variant="default" loading={busy} disabled={off} onClick={() => void pressed()}>
          {words.test.test}
        </Button>
      )}
      {open && <TestForm name={name} title={title} who={who} open={open} prepare={prepare} onRefused={onRefused} onClose={() => setOpen(null)} />}
    </>
  );
}

interface Fault {
  step: string;
  what: Answerable;
}

// The fields of the answers that have a fault, to be put right in the form: the
// test is off while one stands.
function faultsOf(answers: Record<string, HeldAnswer>, definition: Definition | null): Fault[] {
  return wrongAnswers(answers, definition).flatMap((step): Fault[] => {
    const a = answers[step];
    const of = sameOf(entryOfID(definition!, step)!.entry);
    if (of.kind === 'script') {
      return typedCalls(a.typed)
        .filter((i) => !callTyped(a.typed, i).exit && jsonAnswer(of, { text: callTyped(a.typed, i).text }).wrong)
        .map((index) => ({ step, what: { form: 'call', of, index } }));
    }
    return [{ step, what: of.kind === 'wait' ? { form: 'fact', of, given: '' } : { form: 'json', of } }];
  });
}

const faultKey = (f: Fault) => JSON.stringify([f.step, f.what.form === 'call' ? f.what.index : null]);

interface FormProps {
  name: string;
  title: string;
  who: string;
  open: Open;
  prepare: () => Promise<Ready | null>;
  onRefused?: () => void;
  onClose: () => void;
}

function TestForm({ name, title, who, open, prepare, onRefused, onClose }: FormProps) {
  const ask = useAskTest();
  const sendAnswers = useSendAnswers();
  const here = useHere();
  const key = heldKey(who, name);
  const answersAt = answersKey(who, name, open.scope);
  const held = useHeld(key);
  const { answers } = useHeld(answersAt);
  const palette = useLoad<Palette>('/automation-steps');
  const [definition, setDefinition] = useState(open.definition);
  const [dropped, setDropped] = useState(open.dropped);
  const [said, setSaid] = useState<TestSaid | null>(open.said);
  const [busy, setBusy] = useState(false);
  const sending = useRef(false);
  const submitter = useRef<HTMLButtonElement>(null);

  const starts = testStarts(definition);
  const { past, start } = chosenOf(held, starts, open.runs);
  const fact = start?.kind === 'fact' ? factOf(palette.data, start.fact) : undefined;
  // A fact's fields come with the palette.
  const unread = !past && start?.kind === 'fact' && !palette.data && !palette.problem;
  const faulty = faultsOf(answers, definition);
  const off = faulty.length > 0 || (!past && !!start && (unread || typedInput(start, fact, held.input) === null));
  // A field that had a fault stays once it is right: it is being typed in.
  const [faults, setFaults] = useState<Fault[]>(faulty);
  const fresh = faulty.filter((f) => !faults.some((g) => faultKey(g) === faultKey(f)));
  if (fresh.length) setFaults([...faults, ...fresh]);
  const unsent = Object.keys(answers).filter((id) => answers[id].unsent && !goneAnswers(answers, definition).includes(id));

  async function submit(e: FormEvent) {
    e.preventDefault();
    if (sending.current || off) return;
    sending.current = true;
    setBusy(true);
    setSaid(null);
    let flow = definition;
    try {
      const ready = await prepare();
      if (!here.current) return;
      // The page says why nothing can be tested.
      if (!ready) return onClose();
      flow = ready.definition;
      setDefinition(flow);
      // What is gone is said before anything is sent without it.
      const answersKept = answersKey(who, name, ready.scope);
      const now = prune(answersKept, flow);
      setDropped(now);
      if (now > 0) return;
      const held = heldOf(key);
      const at = testStarts(flow);
      const { past, start } = chosenOf(held, at, open.runs);
      const input = past || !start ? undefined : typedInput(start, start.kind === 'fact' ? factOf(palette.data, start.fact) : undefined, held.input);
      // The flow is another by now: the form shows what it takes.
      if (input === null || wrongAnswers(heldOf(answersKept).answers, flow).length) return;
      const typed = await sendAnswers(answersKept, flow, past?.id);
      if (!here.current) return;
      if (typed.said) return setSaid(typed.said);
      await ask(
        name,
        testBody({
          target: ready.target,
          start: at.length > 1 ? start?.id : undefined,
          run: past?.id,
          input,
          answers: typed.sent,
        }),
        ready.scope,
        input,
      );
    } catch (failure) {
      if (!here.current) return;
      setSaid(testSaid(failure, flow));
      onRefused?.();
    } finally {
      sending.current = false;
      if (here.current) setBusy(false);
    }
  }

  return (
    <Modal
      open
      width={720}
      className="automations__dialog"
      // What is being sent is waited for: nothing closes the form.
      onClose={busy ? () => {} : onClose}
      closeOnBackdrop={false}
      title={<span className="automations__data">{words.test.of(title)}</span>}
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {words.action.cancel}
          </Button>
          <Button ref={submitter} type="submit" variant="primary" form="automations-test" loading={busy} disabled={off}>
            {words.test.test}
          </Button>
        </>
      }
    >
      <form id="automations-test" className="automations__body" noValidate onSubmit={(e) => void submit(e)}>
        <FullName name={name} />
        <TestRefused
          name={name}
          said={said}
          definition={definition}
          onSaid={(next) => {
            setSaid(next);
            if (!next) submitter.current?.focus();
          }}
          onOpen={onClose}
        />

        {(dropped > 0 || unsent.length > 0) && (
          <Facts
            items={[
              ...(dropped > 0 ? [{ id: 'dropped', name: words.test.dropped, value: dropped }] : []),
              ...unsent.map((id) => ({ id: `unsent ${id}`, name: titleOf(definition, id), value: words.test.unsent })),
            ]}
          />
        )}
        {faults.map((f) => (
          <fieldset key={faultKey(f)} className="automations__factanswer">
            <legend className="automations__label">{titleOf(definition, f.step)}</legend>
            <Answer test={{ held: answersAt, definition, palette: palette.data ?? null, run: '' }} step={f.step} path="" what={f.what} />
          </fieldset>
        ))}
        {starts.length > 1 && (
          <Field label={words.run.start}>
            <Select value={start?.id ?? ''} options={starts.map((s) => ({ value: s.id, label: shown(s.title) }))} onChange={(e) => keep(key, () => ({ start: e.target.value }))} />
          </Field>
        )}
        {open.runs.length > 0 && (
          <Field label={words.test.input}>
            <Select
              value={past ? 'past' : 'typed'}
              options={[
                { value: 'typed', label: words.test.typed },
                { value: 'past', label: words.test.past },
              ]}
              // A past run brings its start with it, until another is chosen.
              onChange={(e) => keep(key, () => (e.target.value === 'past' ? { from: 'past' as const, start: '' } : { from: 'typed' as const, start: start?.id ?? '' }))}
            />
          </Field>
        )}
        {past && (
          <Field label={words.test.past}>
            <Select
              value={past.id}
              options={open.runs.map((r) => ({
                value: r.id,
                label: `${dateText(r.began)}, ${shown(starts.find((s) => s.id === r.start)?.title ?? r.start)}, ${stateWord(r.state)}`,
              }))}
              onChange={(e) => keep(key, () => ({ past: e.target.value, start: '' }))}
            />
          </Field>
        )}
        {!past && start && (unread ? <Loading blocks={[3]} /> : <Typed start={start} fact={fact} input={held.input} onTyped={(name, text) => keep(key, (now) => ({ input: { ...now.input, [slot(start, name)]: text } }))} />)}
      </form>
    </Modal>
  );
}

// A refusal of a test, brought into view; of the test of one's own that goes
// on, with the way to it and its stop.
export function TestRefused({ name, said, definition, onSaid, onOpen }: { name: string; said: TestSaid | null; definition: Definition | null; onSaid: (said: TestSaid | null) => void; onOpen?: () => void }) {
  const stop = useStopTest();
  const here = useHere();
  const [stopping, setStopping] = useState(false);
  if (!said) return null;
  const { going } = said;

  async function stopIt(id: string) {
    if (stopping) return;
    setStopping(true);
    try {
      await stop(id);
      if (here.current) onSaid(null);
    } catch (failure) {
      if (here.current) onSaid({ ...testSaid(failure, definition), going: id });
    } finally {
      if (here.current) setStopping(false);
    }
  }

  return (
    <Seen of={said}>
      <Banner
        state="error"
        details={said.detail}
        actions={
          going && (
            <div className="automations__going">
              <Link to={testPath(name, going)} state={{ heading: true }} onClick={onOpen}>
                {words.action.open}
              </Link>
              <Button size="sm" variant="default" loading={stopping} onClick={() => void stopIt(going)}>
                {words.run.stop}
              </Button>
            </div>
          )
        }
      >
        {said.message}
      </Banner>
    </Seen>
  );
}

const FAILURE_WORDS = {
  run: words.run.run,
  automation: words.field.automation,
  reason: words.run.reason,
  step: words.run.step,
  ended: words.run.ended,
};

interface TypedProps {
  start: TestStart;
  fact: PaletteFact | undefined;
  input: Record<string, string>;
  onTyped: (name: string, text: string) => void;
}

// The start's own form: what it takes, the fields of its fact, or what a
// failure says. A schedule gives nothing.
function Typed({ start, fact, input, onTyped }: TypedProps) {
  const of = (name: string) => input[slot(start, name)];
  if (start.kind === 'schedule') return null;
  if (start.kind === 'hand' || start.kind === 'flow') {
    return start.takes.map((t) => {
      const value = of(t.name) ?? takeText(t);
      return (
        <Control
          key={slot(start, t.name)}
          p={{ ...t, value: t.default, values: t.type === 'choice' && t.default === undefined ? ['', ...(t.values ?? [])] : t.values } as Parameter}
          typed={value}
          wrong={value !== '' && takeRead(t, value) === null}
          onTyped={(v) => onTyped(t.name, v)}
        />
      );
    });
  }
  if (start.kind === 'failed') {
    return FAILURE_FIELDS.map((name) => (
      <Field key={slot(start, name)} label={FAILURE_WORDS[name]}>
        <Input value={of(name) ?? ''} onChange={(e) => onTyped(name, e.target.value)} />
      </Field>
    ));
  }
  const fields = fieldsOfFact(fact);
  if (fields.length === 0) {
    const text = of(BODY) ?? bodyText(fact);
    const read = parsedJSON(text)?.v;
    return (
      <Field label={words.test.input} error={typeof read === 'object' && read !== null && !Array.isArray(read) ? undefined : words.problem.form}>
        <Textarea rows={6} value={text} spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={(e) => onTyped(BODY, e.target.value)} />
      </Field>
    );
  }
  return fields.map((field) => <FactField key={slot(start, field.path)} field={field} value={of(field.path) ?? fieldText(field, fact?.example)} onTyped={(v) => onTyped(field.path, v)} />);
}
