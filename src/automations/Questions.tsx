// What a run asks (R.C49), above everything else on its page: a card for each
// open question, the oldest first, with no and yes. The card is the question: a
// press is the answer.
import { useEffect, useRef, useState } from 'react';
import { Banner, Button, Facts, Heading } from '@nalet/design-system';
import { refusalOf, shown } from '../lib/automations';
import { logSize, type Keyed, type RunPage, type StepRow } from '../lib/automationRuns';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import type { Problem } from '../lib/mail';
import { answeredOf, cardOf, openQuestions, type Answered, type AskedOf, type QuestionCard } from '../lib/questions';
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
  asked: AskedOf | undefined;
  rows: Keyed[];
  frames: Map<string, FrameInfo>;
  onRead: () => Promise<unknown>;
  // The answer is in: the focus goes to the run's state.
  onAnswered: () => void;
}

// A question somebody else answered first: its card as it was, and the answer.
interface Taken {
  card: QuestionCard;
  since: string;
  said: Answered;
}

export function Questions({ id, run, asked, rows, frames, onRead, onAnswered }: Props) {
  const send = useSend();
  const latest = useRef(send);
  latest.current = send;
  // Questions that are gone for this page: answered here, or no longer asked.
  const [gone, setGone] = useState<ReadonlySet<string>>(new Set());
  const [taken, setTaken] = useState<ReadonlyMap<string, Taken>>(new Map());
  const [sending, setSending] = useState<ReadonlySet<string>>(new Set());
  const [problems, setProblems] = useState<ReadonlyMap<string, Problem>>(new Map());
  const [heard, setHeard] = useState('');
  // The rows read for questions whose step the page doesn't hold.
  const [read, setRead] = useState<ReadonlyMap<string, StepRow>>(new Map());
  const wanted = useRef(new Set<string>());

  const open = openQuestions(run.state, asked, rows.map((r) => r.row)).filter((q) => !gone.has(q.path) && !taken.has(q.path));
  const rowOf = (path: string) => rows.find((r) => r.row.path === path && r.row.kind === 'ask')?.row ?? read.get(path);
  const stepRow = async (path: string) =>
    (await latest.current<RunPage>(`/automation-runs/${encodeURIComponent(id)}?step=${encodeURIComponent(path)}`)).steps.find((r) => r.kind === 'ask');

  const missing = open.filter((q) => !rowOf(q.path)).map((q) => q.path);
  useEffect(() => {
    for (const path of missing) {
      if (wanted.current.has(path)) continue;
      wanted.current.add(path);
      void stepRow(path).then(
        (row) => row && setRead((now) => new Map(now).set(path, row)),
        () => wanted.current.delete(path),
      );
    }
  });

  const cards = [
    ...open.flatMap((q) => {
      const card = cardOf(q.path, asked, rowOf(q.path));
      return card ? [{ card, since: q.since, said: undefined as Answered | undefined }] : [];
    }),
    ...taken.values(),
  ].sort((a, b) => Date.parse(a.since) - Date.parse(b.since));

  const without = <T,>(of: ReadonlyMap<string, T>, path: string) => {
    const next = new Map(of);
    next.delete(path);
    return next;
  };

  async function answer(card: QuestionCard, since: string, yes: boolean) {
    const { path } = card;
    setSending((now) => new Set(now).add(path));
    setProblems((now) => without(now, path));
    try {
      await latest.current(`/automation-runs/${encodeURIComponent(id)}/answer`, { method: 'POST', body: JSON.stringify({ step: path, yes }) });
      setGone((now) => new Set(now).add(path));
      setHeard(`${shown(card.title)} ${yes ? words.exit.yes : words.exit.no}`);
      await onRead();
      onAnswered();
    } catch (e) {
      const refusal = refusalOf(e);
      if (refusal?.code === 'answered') {
        const values = refusal.values as { by?: string; answer?: string };
        // The refusal says who and what; when stands in the step's row.
        const row = await stepRow(path).catch(() => undefined);
        const said: Answered = answeredOf(row) ?? { answer: values.answer === 'yes' ? 'yes' : 'no', by: values.by };
        setTaken((now) => new Map(now).set(path, { card, since, said }));
        setHeard(`${shown(card.title)} ${words.exit[said.answer]}`);
        await onRead();
      } else if (refusal?.code === 'run-ended' || refusal?.code === 'not-asked') {
        setGone((now) => new Set(now).add(path));
        await onRead();
        onAnswered();
      } else {
        setProblems((now) => new Map(now).set(path, refused(words.run.answer, e)));
        // It may have arrived: the page says so.
        await onRead();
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
  const labels = (card: QuestionCard) => {
    const id = `question-${card.path.replace(/[^a-z0-9-]/g, '-')}`;
    return [id, ...itemLines(card.items, frames).map((_, i) => `${id}-${i}`)];
  };

  return (
    <>
      <span className="automations__heard" role="status">
        {heard}
      </span>
      {cards.map(({ card, since, said }) => (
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
              {shown(card.title)}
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
                <Button variant="default" disabled={sending.has(card.path)} onClick={() => void answer(card, since, false)}>
                  {words.exit.no}
                </Button>
                <Button variant="primary" disabled={sending.has(card.path)} onClick={() => void answer(card, since, true)}>
                  {words.exit.yes}
                </Button>
              </div>
            )}
          </section>
        </div>
      ))}
    </>
  );
}
