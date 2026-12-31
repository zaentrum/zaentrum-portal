// What a run asks (R.C49), above everything else on its page: a card for each
// open question, the oldest first, with no and yes. The card is the question: a
// press is the answer.
import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { Banner, Button, Facts, Heading } from '@nalet/design-system';
import { refusalOf, shown } from '../lib/automations';
import { countText, logSize, type RunPage, type RunQuestion } from '../lib/automationRuns';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import type { Problem } from '../lib/mail';
import { moved, type Answered } from '../lib/questions';
import { itemLines, type FrameInfo } from '../lib/runItems';
import { valueOf } from '../shell/toldValue';
import { refused } from './Dialogs';
import { Seen, useSend } from './parts';
import { Under } from './runParts';

// The answer given, by whom and when.
export function Said({ of }: { of: Answered }) {
  return (
    <Under
      value={words.exit[of.answer]}
      under={[
        of.by && shown(of.by),
        of.at && (
          <time key="at" dateTime={of.at}>
            {dateText(of.at)}
          </time>
        ),
      ]}
    />
  );
}

interface Props {
  id: string;
  run: RunPage;
  frames: Map<string, FrameInfo>;
  onRead: () => Promise<unknown>;
  // The answer is in: the focus goes to the run's state.
  onAnswered: () => void;
}

// A question somebody else answered first: its card as it was, and the answer.
interface Taken {
  card: RunQuestion;
  said: Answered;
}

// How long no answer is taken after the cards have moved.
const HOLD_MS = 600;

export function Questions({ id, run, frames, onRead, onAnswered }: Props) {
  const send = useSend();
  const latest = useRef(send);
  latest.current = send;
  // Questions that are gone for this page: answered here, or no longer asked.
  const [gone, setGone] = useState<ReadonlySet<string>>(new Set());
  const [taken, setTaken] = useState<ReadonlyMap<string, Taken>>(new Map());
  const [sending, setSending] = useState<ReadonlySet<string>>(new Set());
  const [problems, setProblems] = useState<ReadonlyMap<string, Problem>>(new Map());
  const [heard, setHeard] = useState('');
  const cards = [
    ...(run.questions ?? []).filter((c) => !gone.has(c.path) && !taken.has(c.path)).map((card) => ({ card, said: undefined as Answered | undefined })),
    ...taken.values(),
  ].sort((a, b) => Date.parse(a.card.since) - Date.parse(b.card.since));
  const more = (run.questionsTotal ?? 0) - (run.questions?.length ?? 0);

  // A card that left, or a list in another order, puts another question's
  // buttons where a finger may be: none takes a press for a moment. The ref
  // says it to a press before the page has drawn it.
  const answerable = cards.filter((c) => !c.said).map((c) => c.card.path);
  const order = JSON.stringify(answerable);
  const before = useRef<string[]>(answerable);
  const holding = useRef(false);
  const timer = useRef<number | undefined>(undefined);
  const [held, setHeld] = useState(false);
  useLayoutEffect(() => {
    const now = JSON.parse(order) as string[];
    const was = before.current;
    before.current = now;
    if (!moved(was, now)) return;
    holding.current = true;
    setHeld(true);
    window.clearTimeout(timer.current);
    timer.current = window.setTimeout(() => {
      holding.current = false;
      setHeld(false);
    }, HOLD_MS);
  }, [order]);
  useEffect(() => () => window.clearTimeout(timer.current), []);

  const without = <T,>(of: ReadonlyMap<string, T>, path: string) => {
    const next = new Map(of);
    next.delete(path);
    return next;
  };

  async function answer(card: RunQuestion, yes: boolean) {
    const { path } = card;
    if (holding.current) return;
    setSending((now) => new Set(now).add(path));
    setProblems((now) => without(now, path));
    try {
      await latest.current(`/automation-runs/${encodeURIComponent(id)}/answer`, { method: 'POST', body: JSON.stringify({ step: path, yes }) });
      setGone((now) => new Set(now).add(path));
      setHeard(`${shown(card.step)} ${yes ? words.exit.yes : words.exit.no}`);
      await onRead();
      onAnswered();
    } catch (e) {
      const refusal = refusalOf(e);
      if (refusal?.code === 'answered') {
        // The refusal says who, what and when: a paused run's rows don't yet.
        const values = refusal.values as { by?: string; answer?: string; at?: string };
        const said: Answered = { answer: values.answer === 'yes' ? 'yes' : 'no', by: values.by, at: values.at };
        setTaken((now) => new Map(now).set(path, { card, said }));
        setHeard(`${shown(card.step)} ${words.exit[said.answer]}`);
        await onRead();
      } else if (refusal?.code === 'run-ended' || refusal?.code === 'not-asked') {
        setGone((now) => new Set(now).add(path));
        await onRead();
        onAnswered();
      } else {
        setProblems((now) => new Map(now).set(path, refused(words.run.answer, e)));
        // It may have arrived: the page says so. The buttons don't wait for that.
        void onRead();
      }
    } finally {
      setSending((now) => {
        const next = new Set(now);
        next.delete(path);
        return next;
      });
    }
  }

  // The ids of a card's heading and of its item lines.
  const labels = (card: RunQuestion) => {
    const id = `question-${card.path.replace(/[^a-z0-9-]/g, '-')}`;
    return [id, ...itemLines(card.items, frames).map((_, i) => `${id}-${i}`)];
  };

  return (
    <>
      <span className="automations__heard" role="status">
        {heard}
      </span>
      {cards.map(({ card, said }) => (
        <div className="automations__question" key={card.path} data-question={card.path}>
          {problems.has(card.path) && (
            <Seen of={problems.get(card.path)}>
              <Banner state="error" details={problems.get(card.path)!.detail}>
                {problems.get(card.path)!.message}
              </Banner>
            </Seen>
          )}
          {/* Named by its heading and its item: two of one step are two. */}
          <section className="automations__card" aria-labelledby={labels(card).join(' ')}>
            <Heading level={2} id={labels(card)[0]}>
              {shown(card.step)}
            </Heading>
            {itemLines(card.items, frames).map((line, i) => (
              <span key={i} id={labels(card)[i + 1]} className="automations__label">
                {line.of !== undefined && <bdi className="automations__data">{line.of}</bdi>} {line.name ? <bdi className="automations__data">{line.text}</bdi> : line.text}
              </span>
            ))}
            <Facts
              items={[
                ...card.shows.map((v, i) => ({
                  id: `show ${i}`,
                  name: shown(v.name),
                  value: (
                    <>
                      {v.cut && <span className="automations__label">{words.run.cut(logSize(v.size ?? 0))} </span>}
                      <bdi className="automations__data">{valueOf(v)}</bdi>
                    </>
                  ),
                })),
                ...(said
                  ? [{ id: 'answer', name: words.run.answer, value: <Said of={said} /> }]
                  : card.until
                    ? [{ id: 'until', name: words.run.until, value: <time dateTime={card.until}>{dateText(card.until)}</time> }]
                    : []),
              ]}
            />
            {!said && (
              <div className="automations__answer">
                <Button variant="default" disabled={sending.has(card.path)} aria-disabled={held || undefined} onClick={() => void answer(card, false)}>
                  {words.exit.no}
                </Button>
                <Button variant="primary" disabled={sending.has(card.path)} aria-disabled={held || undefined} onClick={() => void answer(card, true)}>
                  {words.exit.yes}
                </Button>
              </div>
            )}
          </section>
        </div>
      ))}
      {more > 0 && (
        <p className="automations__label">
          {words.told.moreQuestions} <span className="automations__data">{countText(more)}</span>
        </p>
      )}
    </>
  );
}
