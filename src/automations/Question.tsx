import { useCallback, useEffect, useRef, useState } from 'react';
import { Badge, Banner, Button, Checkbox, Facts, Heading, Input, Modal, Status } from '@nalet/design-system';
import { press, unanswered } from '../lib/automationRuns';
import {
  actionName,
  approval,
  changeLines,
  clipped,
  labelsOf,
  newestVersion,
  newIn,
  publication,
  wasPublished,
  parameterText,
  placeOf,
  refusalOf,
  saidOf,
  shown,
  sides,
  startsOf,
  waitingVersion,
  type Change,
  type Doc,
  type Line,
  type Question as Asked,
  type Said,
} from '../lib/automations';
import { problemWord, words } from '../lib/automationsWords';
import type { DraftDoc } from '../lib/draft';
import { entries, own, str } from '../lib/flow/form';
import { problemOf, type Problem } from '../lib/mail';
import { Comparison, draftSource, versionSource } from './Comparison';
import { Data, FullName, Loading, Rows, Seen, Value, useSend } from './parts';
import { wait } from './runParts';

interface Props {
  doc: Doc;
  // With it the draft is asked about and published (R.C46): the revision of the
  // draft the page shows. Without it the question is approve's.
  publish?: number;
  onClose: () => void;
  // The automation as it is now: approved, published, or as a refusal found it.
  onDoc: (doc: Doc) => void;
  // Nothing waits for an approval any more.
  onOutdated?: () => void;
}

// What the server takes of a note.
const NOTE_MOST = 120;

// Question is approve's question (R.C30), and publishing's: what the version may
// do and what changed, and a yes for exactly that.
export function Question({ doc, publish, onClose, onDoc, onOutdated }: Props) {
  const publishing = publish !== undefined;
  const send = useSend();
  const latest = useRef(send);
  useEffect(() => {
    latest.current = send;
  }, [send]);
  const path = `/automations/${encodeURIComponent(doc.name)}`;
  const [asked, setAsked] = useState<Asked | null>(null);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [refused, setRefused] = useState<Said | null>(null);
  // The question changed under the reader: it is read again and shown as it is
  // now, under a banner that says so.
  const [outdated, setOutdated] = useState(false);
  const [person, setPerson] = useState(false);
  const [sending, setSending] = useState(false);
  const [note, setNote] = useState('');
  // The draft is gone: there is nothing left to ask.
  const [gone, setGone] = useState(false);
  const first = useRef(waitingVersion(doc));
  const shownAt = useRef(publish);
  // A publishing got no answer.
  const lost = useRef(false);
  // The whole flow is compared, in the question's place, from the script that
  // was asked about. Back, its button has the focus again.
  // code: the draft's, as it was asked about; null for a version's question.
  const [compared, setCompared] = useState<{ code: string | null } | null>(null);
  const [from, setFrom] = useState<string | null>(null);
  const compareButton = useRef<HTMLButtonElement>(null);
  const opening = useRef(false);
  useEffect(() => {
    if (!compared) compareButton.current?.focus();
  }, [compared]);

  // The question of a version, or with null of the draft, with the number that
  // publishing would give it.
  const read = useCallback(
    async (version: number | null) => {
      try {
        let next = await latest.current<Asked>(`${path}/changes${version === null ? '' : `?version=${version}`}`);
        if (version === null) next = { ...next, version: newestVersion(await latest.current<Doc>(path)) + 1 };
        // Another saved after the draft the page shows.
        if (shownAt.current !== undefined && next.revision !== shownAt.current) setOutdated(true);
        shownAt.current = undefined;
        setAsked(next);
        setProblem(null);
      } catch (e) {
        if (refusalOf(e)?.code === 'no-draft') {
          setOutdated(true);
          setGone(true);
        } else setProblem(problemOf(e));
      }
    },
    [path],
  );
  useEffect(() => {
    if (publishing) void read(null);
    else if (first.current !== null) void read(first.current);
  }, [read]);

  const failed = (action: string, e: unknown): Said => {
    const refusal = refusalOf(e);
    return refusal ? saidOf(action, refusal) : { message: `${action}: ${words.runFailed}`, detail: problemOf(e).message };
  };

  // One key for a press: what got no answer is sent once more under it. A
  // second one never makes a second version: the draft it names is gone by then.
  async function publishDraft() {
    if (!asked || sending) return;
    setSending(true);
    setRefused(null);
    const sent = { version: asked.version!, hash: asked.hash, note: note.trim() };
    const body = JSON.stringify(publication(asked, person, sent.note));
    try {
      const done = await press(
        (key) =>
          latest.current<Doc>(`${path}/publish`, { method: 'POST', headers: { 'Idempotency-Key': key }, body }).catch((e: unknown) => {
            if (unanswered(e)) lost.current = true;
            throw e;
          }),
        wait,
      );
      onDoc(done);
    } catch (e) {
      const refusal = refusalOf(e);
      const moved = refusal?.code === 'changed-meanwhile' || refusal?.code === 'no-draft';
      // A call whose answer was lost or said nothing of it may have done it, and
      // a draft that is another one or gone may be its trace.
      if (lost.current || moved) {
        const now = await latest.current<Doc>(path).catch(() => null);
        if (now && wasPublished(now, sent)) return onDoc(now);
      }
      if (moved) {
        setAsked(null);
        setPerson(false);
        setOutdated(true);
        if (refusal!.values.by) setRefused(failed(words.publish.publish, e));
        await read(null);
      } else setRefused(failed(words.publish.publish, e));
    } finally {
      setSending(false);
    }
  }

  async function approve() {
    if (!asked || sending) return;
    setSending(true);
    setRefused(null);
    try {
      onDoc(await send<Doc>(`${path}/approve`, { method: 'POST', body: JSON.stringify(approval(asked, person)) }));
      onClose();
    } catch (e) {
      const refusal = refusalOf(e);
      if (refusal?.code === 'changed-meanwhile' || refusal?.code === 'not-waiting') {
        setAsked(null);
        setPerson(false);
        try {
          const now = await send<Doc>(path);
          onDoc(now);
          const version = waitingVersion(now);
          if (version === null) return onOutdated?.();
          setOutdated(true);
          if (refusal.values.by) setRefused(saidOf(words.action.approve, refusal));
          await read(version);
        } catch (again) {
          setProblem(problemOf(again));
        }
      } else {
        setRefused(failed(words.action.approve, e));
      }
    } finally {
      setSending(false);
    }
  }

  // While it is sent, and read again, there is nothing to say yes to.
  const blocked =
    !asked || sending || !!asked.fault || asked.problems.length > 0 || asked.noAnswer.length > 0 || (asked.person && !person);

  // What is compared: the approved version, and what is asked about. Where the
  // server's draft is another one by now, or gone, it is not shown as that: the
  // question is asked anew, as publishing does it.
  async function openCompare(script: string) {
    if (!asked || sending || opening.current) return;
    setRefused(null);
    let code: string | null = null;
    if (publishing) {
      opening.current = true;
      try {
        const draft = await send<DraftDoc>(`${path}/draft`);
        if (draft.code === null || draft.revision !== asked.revision) {
          setAsked(null);
          setPerson(false);
          setOutdated(true);
          return await read(null);
        }
        code = draft.code;
      } catch (e) {
        return setRefused(failed(words.action.compare, e));
      } finally {
        opening.current = false;
      }
    }
    setFrom(script);
    setCompared({ code });
  }
  const against = asked?.against ?? null;
  const later =
    !asked || against === null || !compared
      ? null
      : compared.code === null
        ? versionSource(send, path, asked.version!)
        : { ...draftSource(send, path), load: () => Promise.resolve(compared.code!) };
  const compare =
    against !== null
      ? (script: string) => (
          <Button ref={script === from ? compareButton : undefined} variant="ghost" size="sm" onClick={() => void openCompare(script)}>
            {words.action.compare}
          </Button>
        )
      : undefined;

  return (
    <>
    {later && (
      <Comparison title={doc.title} name={doc.name} sources={[versionSource(send, path, against!), later]} older={String(against)} later={later.id} onClose={() => setCompared(null)} />
    )}
    <Modal
      // One dialog at a time: what was asked and ticked stays meanwhile.
      open={!compared}
      sheet={false}
      width={880}
      className="automations__dialog"
      onClose={sending ? () => {} : onClose}
      closeOnBackdrop={false}
      title={<Data text={publishing ? words.publish.title(doc.title) : words.approve.title(doc.title)} />}
      footer={
        <>
          {asked?.person && (
            <Checkbox className="automations__person" label={words.approve.person} checked={person} onChange={(e) => setPerson(e.target.checked)} />
          )}
          <Button variant="ghost" disabled={sending} onClick={onClose}>
            {words.action.cancel}
          </Button>
          <Button variant="primary" loading={sending} disabled={blocked} onClick={() => void (publishing ? publishDraft() : approve())}>
            {publishing ? words.publish.publish : words.action.approve}
          </Button>
        </>
      }
    >
      <div className="automations__body">
        {(outdated || refused || problem) && (
          <Seen of={refused ?? problem ?? outdated}>
            {outdated && <Banner state="warning">{words.approve.outdated}</Banner>}
            {refused && (
              <Banner state="error" details={refused.detail}>
                {refused.message}
              </Banner>
            )}
            {problem && (
              <Banner state="error" details={problem.detail}>
                {problem.message}
              </Banner>
            )}
          </Seen>
        )}
        {asked ? (
          <Asks asked={asked} compare={compare} note={publishing ? <Input aria-label={words.publish.note} value={note} autoComplete="off" onChange={(e) => setNote(clipped(e.target.value, note, NOTE_MOST))} /> : undefined} />
        ) : (
          !problem && !gone && <Loading blocks={[3, 4]} />
        )}
      </div>
    </Modal>
    </>
  );
}

// A part of the question. A table needs no heading: its first column says what
// it lists.
function Part({ heading, children }: { heading?: string; children: React.ReactNode }) {
  return (
    <section className="automations__part">
      {heading && <Heading level={2}>{heading}</Heading>}
      {children}
    </section>
  );
}

const yesNo = (v: boolean) => (v ? words.approve.yes : words.approve.no);
const NewTag = () => <Badge tone="amber">{words.approve.new}</Badge>;

// The column of the tag, at the end of the row, where a row has one.
function tagged<R>(rows: R[], isNew: (row: R) => boolean) {
  return rows.some(isNew) ? [{ header: '', cell: (row: R) => (isNew(row) ? <NewTag /> : null) }] : [];
}

// note: publishing's field, which stands beside the version. compare: the
// button at a script that changed, where there is a version to compare with.
function Asks({ asked, note, compare }: { asked: Asked; note?: React.ReactNode; compare?: (script: string) => React.ReactNode }) {
  // What publishing asks where the meaning is the approved one's (R.C46).
  const same = note !== undefined && asked.against !== null && asked.changes.length === 0;
  const [sameName, sameValue] = words.publish.same.split(': ');
  const may = asked.mayDo;
  const came = newIn(asked);
  const starts = startsOf(asked.definition);
  const labels = labelsOf(asked.definition);
  const parameters = entries(own(asked.definition, 'parameters'));
  const scripts = asked.changes.filter((c) => c.kind === 'script');
  const changes = changeLines(asked.changes, labels);
  const found = [
    ...(asked.fault ? [`${words.reasonLine(asked.fault.line)}: ${words.fault[asked.fault.code] ?? asked.fault.code}`] : []),
    ...asked.problems.map((p) => `${words.reasonLine(p.line)}: ${problemWord(p.code, p.path)}`),
    ...asked.noAnswer.map((s) => words.service(s)),
  ];
  const typed = (p: unknown, v: unknown) => shown(parameterText({ type: own(p as never, 'type') as 'text' }, v));
  return (
    <>
      {found.length > 0 && (
        <Banner state="error">
          <ul className="automations__list">
            {found.map((line, i) => (
              <li key={i}>{line}</li>
            ))}
          </ul>
        </Banner>
      )}
      {/* The full name is the first of the question's facts, under its title. */}
      <Facts
        items={[
          { name: words.field.name, value: <FullName name={asked.name} /> },
          { name: words.field.version, value: asked.version },
          ...(note === undefined ? [] : [{ name: words.publish.note, value: note }]),
          ...(asked.against === null ? [] : [{ name: words.field.approved, value: asked.against }]),
          ...(may ? [{ name: words.approve.fills, value: yesNo(may.fills) }] : []),
        ]}
      />
      {starts.length > 0 && (
        <Part>
          <Rows
            label={words.approve.starts}
            rows={starts}
            rowKey={(s) => s.id}
            columns={[
              { header: words.approve.starts, cell: (s) => s.kind },
              { header: '', cell: (s) => <Data text={s.held} /> },
              { header: words.schedule.written, cell: (s) => (s.written ? <code><Data text={s.written} /></code> : '—') },
            ]}
          />
        </Part>
      )}
      {parameters.length > 0 && (
        <Part>
          <Rows
            label={words.part.parameters}
            rows={parameters}
            rowKey={(p) => str(own(p, 'name'))}
            columns={[
              { header: words.part.parameters, cell: (p) => <Data text={str(own(p, 'label'))} /> },
              { header: words.fieldOf.value, cell: (p) => <Value text={typed(p, asked.values[str(own(p, 'name'))] ?? own(p, 'default'))} /> },
              { header: words.approve.defaults, cell: (p) => <Value text={typed(p, own(p, 'default'))} /> },
            ]}
          />
        </Part>
      )}
      {may && may.commands.length > 0 && (
        <Part>
          <Rows
            label={words.approve.actions}
            rows={may.commands}
            rowKey={(c) => c.name}
            columns={[
              {
                header: words.approve.actions,
                cell: (c) => (
                  <>
                    <Data text={actionName(c)} />
                    {!c.offered && <Status state="error">{words.problem['not-offered']}</Status>}
                  </>
                ),
              },
              { header: words.approve.service, cell: (c) => <Data text={c.service} /> },
              { header: words.approve.changes, cell: (c) => yesNo(c.changes) },
              { header: words.approve.letsGo, cell: (c) => yesNo(c.letsGo) },
              ...tagged(may.commands, (c) => came.commands.has(c.name)),
            ]}
          />
        </Part>
      )}
      {may && may.points.length > 0 && (
        <Part heading={words.approve.points}>
          <Plain values={may.points} came={came.points} />
        </Part>
      )}
      {may && may.facts.length > 0 && (
        <Part heading={words.approve.facts}>
          <Plain values={may.facts} came={came.facts} />
        </Part>
      )}
      {may && may.automations.length > 0 && (
        <Part heading={words.approve.runs}>
          <Plain values={may.automations} came={came.automations} />
        </Part>
      )}
      {may && may.sends.length > 0 && (
        <Part>
          <Rows
            label={words.approve.sent}
            rows={may.sends}
            rowKey={(k) => k}
            columns={[
              { header: words.approve.sent, cell: (k) => words.kind[k] ?? k },
              { header: words.approve.where, cell: () => (asked.outside ? words.approve.outside : words.approve.inside) },
              ...tagged(may.sends, (k) => came.sends.has(k)),
            ]}
          />
        </Part>
      )}
      {changes.length > 0 && (
        <Part>
          <Rows<Line>
            label={words.approve.changes}
            rows={changes}
            rowKey={(l) => l.key}
            columns={[
              { header: words.approve.changed, cell: (l) => <Where line={l} /> },
              { header: '', cell: (l) => <Field line={l} /> },
              { header: words.approve.old, cell: (l) => <Value text={l.old} /> },
              { header: words.approve.new, cell: (l) => <Value text={l.now} /> },
            ]}
          />
        </Part>
      )}
      {scripts.map((c) => (
        <Script key={c.path} change={c} step={placeOf(c.path, labels).of} action={compare?.(c.path)} />
      ))}
      {same && <Facts items={[{ name: sameName, value: sameValue }]} />}
    </>
  );
}

function Plain({ values, came }: { values: string[]; came: Set<string> }) {
  return (
    <ul className="automations__list">
      {values.map((v) => (
        <li key={v}>
          <Data text={v} /> {came.has(v) && <NewTag />}
        </li>
      ))}
    </ul>
  );
}

// Where a change is, and under it the path where another line reads the same.
function Where({ line }: { line: Line }) {
  return (
    <span className="automations__titled">
      {line.of && <Data text={line.of} />}
      {line.path !== null && (
        <code className="automations__name">
          <Data text={line.path} />
        </code>
      )}
    </span>
  );
}

function Field({ line }: { line: Line }) {
  return (
    <span className="automations__titled">
      {line.field.map((f, i) => (
        <Data key={i} text={f} />
      ))}
    </span>
  );
}

// A script's changed lines, the old beside the new.
function Script({ change, step, action }: { change: Change; step: string; action?: React.ReactNode }) {
  const [old, now] = sides(change.lines ?? []);
  return (
    <section className="automations__part">
      <div className="automations__cardhead">
        <Heading level={2}>
          {words.approve.script} <Data text={step} />
        </Heading>
        {action}
      </div>
      <div className="automations__sides">
        {[old, now].map((lines, i) => (
          <div key={i}>
            <span className="automations__label">{i === 0 ? words.approve.old : words.approve.new}</span>
            <ol className="automations__code" tabIndex={0} aria-label={i === 0 ? words.approve.old : words.approve.new}>
              {lines.map((l) => (
                <li key={l.n} data-mark={l.mark ?? undefined}>
                  <span aria-hidden="true">{l.mark === 'went' ? '−' : l.mark === 'came' ? '+' : ' '}</span>
                  {/* By ear: which went and which came. */}
                  {l.mark && <span className="automations__hidden">{l.mark === 'went' ? words.approve.gone : words.approve.new}</span>}
                  <code>
                    <bdi>{shown(l.text)}</bdi>
                  </code>
                </li>
              ))}
            </ol>
          </div>
        ))}
      </div>
    </section>
  );
}
