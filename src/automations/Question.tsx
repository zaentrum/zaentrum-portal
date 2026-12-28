import { useCallback, useEffect, useRef, useState } from 'react';
import { Banner, Button, Checkbox, Facts, Heading, Modal, Status } from '@nalet/design-system';
import { usePortalApi } from '../lib/api';
import {
  actionName,
  approval,
  lineOf,
  newOnes,
  parameterText,
  refusalOf,
  saidOf,
  sides,
  startsOf,
  titlesOf,
  valueText,
  waitingVersion,
  type Change,
  type Doc,
  type KeptCommand,
  type Line,
  type Question as Asked,
  type Said,
} from '../lib/automations';
import { words } from '../lib/automationsWords';
import { entries, own, str } from '../lib/flow/form';
import { problemOf, type Problem } from '../lib/mail';
import { FullName, Loading, Rows, Value } from './parts';

interface Props {
  doc: Doc;
  onClose: () => void;
  // The automation as it is now: approved, or as a refusal found it.
  onDoc: (doc: Doc) => void;
  // Nothing waits any more.
  onOutdated: () => void;
}

// Question is approve's question (R.C30): what the version may do and what
// changed, and a yes for exactly that.
export function Question({ doc, onClose, onDoc, onOutdated }: Props) {
  const api = usePortalApi();
  const latest = useRef(api);
  useEffect(() => {
    latest.current = api;
  }, [api]);
  const path = `/automations/${encodeURIComponent(doc.name)}`;
  const [asked, setAsked] = useState<Asked | null>(null);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [refused, setRefused] = useState<Said | null>(null);
  // The question changed under the reader: it is shown as it is now, and takes
  // no yes until it is opened again.
  const [outdated, setOutdated] = useState(false);
  const [person, setPerson] = useState(false);
  const [sending, setSending] = useState(false);
  const first = useRef(waitingVersion(doc));

  const read = useCallback(
    async (version: number) => {
      try {
        setAsked(await latest.current<Asked>(`${path}/changes?version=${version}`));
        setProblem(null);
      } catch (e) {
        setProblem(problemOf(e));
      }
    },
    [path],
  );
  useEffect(() => {
    if (first.current !== null) void read(first.current);
  }, [read]);

  async function approve() {
    if (!asked || sending) return;
    setSending(true);
    setRefused(null);
    try {
      onDoc(await api<Doc>(`${path}/approve`, { method: 'POST', body: JSON.stringify(approval(asked, person)) }));
      onClose();
    } catch (e) {
      const refusal = refusalOf(e);
      if (refusal?.code === 'changed-meanwhile' || refusal?.code === 'not-waiting') {
        try {
          const now = await api<Doc>(path);
          onDoc(now);
          const version = waitingVersion(now);
          if (version === null) return onOutdated();
          setAsked(null);
          setPerson(false);
          setOutdated(true);
          if (refusal.values.by) setRefused(saidOf(words.action.approve, refusal));
          await read(version);
        } catch (again) {
          setProblem(problemOf(again));
        }
      } else {
        setRefused(refusal ? saidOf(words.action.approve, refusal) : { message: `${words.action.approve}: ${words.runFailed}`, detail: problemOf(e).message });
      }
    } finally {
      setSending(false);
    }
  }

  const blocked =
    !asked || outdated || !!asked.fault || asked.problems.length > 0 || asked.noAnswer.length > 0 || (asked.person && !person);

  return (
    <Modal
      open
      sheet={false}
      width={880}
      className="automations__dialog"
      onClose={onClose}
      closeOnBackdrop={false}
      title={<span className="automations__data">{words.approve.title(doc.title)}</span>}
      footer={
        <>
          {asked?.person && (
            <Checkbox className="automations__person" label={words.approve.person} checked={person} onChange={(e) => setPerson(e.target.checked)} />
          )}
          <Button variant="ghost" onClick={onClose}>
            {words.action.cancel}
          </Button>
          <Button variant="primary" loading={sending} disabled={blocked} onClick={() => void approve()}>
            {words.action.approve}
          </Button>
        </>
      }
    >
      <div className="automations__body">
        {/* The full name is the first of the question's facts, under its title. */}
        <Facts items={[{ name: words.field.name, value: <FullName name={doc.name} /> }]} />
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
        {asked ? <Asks asked={asked} /> : !problem && <Loading blocks={[3, 4]} />}
      </div>
    </Modal>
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
const NewTag = () => <Status state="information">{words.approve.new}</Status>;

function Asks({ asked }: { asked: Asked }) {
  const may = asked.mayDo;
  const starts = startsOf(asked.definition);
  const titles = titlesOf(asked.definition);
  const parameters = entries(own(asked.definition, 'parameters'));
  const newCommands = newOnes(asked, 'command');
  const newPoints = newOnes(asked, 'point');
  const scripts = asked.changes.filter((c) => c.kind === 'script');
  const changes = asked.changes.filter((c) => c.kind !== 'script').map((c) => lineOf(c, titles));
  const found = [
    ...(asked.fault ? [`${words.reasonLine(asked.fault.line)}: ${words.fault[asked.fault.code] ?? asked.fault.code}`] : []),
    ...asked.problems.map((p) => `${words.reasonLine(p.line)}: ${words.problem[p.code] ?? p.code}`),
    ...asked.noAnswer.map((s) => words.service(s)),
  ];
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
      <Facts
        items={[
          { name: words.field.version, value: asked.version },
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
              { header: '', cell: (s) => <span className="automations__data">{s.held}</span> },
              { header: words.schedule.written, cell: (s) => (s.written ? <code className="automations__data">{s.written}</code> : '—') },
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
              { header: words.part.parameters, cell: (p) => <span className="automations__data">{str(own(p, 'label'))}</span> },
              { header: words.fieldOf.value, cell: (p) => <Value text={parameterText({ type: own(p, 'type') as 'text' }, own(p, 'value') ?? own(p, 'default'))} /> },
              { header: words.approve.defaults, cell: (p) => <Value text={parameterText({ type: own(p, 'type') as 'text' }, own(p, 'default'))} /> },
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
                    <span className="automations__data">{actionName(c)}</span> {newCommands.has(c.name) && <NewTag />}
                    {!c.offered && <Status state="error">{words.problem['not-offered']}</Status>}
                  </>
                ),
              },
              { header: words.approve.service, cell: (c) => <span className="automations__data">{c.service}</span> },
              { header: words.approve.changes, cell: (c) => yesNo(c.changes) },
              { header: words.approve.letsGo, cell: (c) => yesNo(c.letsGo) },
            ]}
          />
        </Part>
      )}
      {may && may.points.length > 0 && (
        <Part heading={words.approve.points}>
          <ul className="automations__list">
            {may.points.map((p) => (
              <li key={p}>
                <span className="automations__data">{p}</span> {newPoints.has(p) && <NewTag />}
              </li>
            ))}
          </ul>
        </Part>
      )}
      {may && may.facts.length > 0 && (
        <Part heading={words.approve.facts}>
          <Plain values={may.facts} />
        </Part>
      )}
      {may && may.automations.length > 0 && (
        <Part heading={words.approve.runs}>
          <Plain values={may.automations} />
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
            ]}
          />
        </Part>
      )}
      {changes.length > 0 && (
        <Part>
          <Rows<Line>
            label={words.approve.changes}
            rows={changes}
            rowKey={(l) => `${l.change.kind} ${l.path}`}
            columns={[
              { header: words.approve.changed, cell: (l) => <Where line={l} /> },
              { header: '', cell: (l) => <Field line={l} /> },
              { header: words.approve.old, cell: (l) => <Side change={l.change} side="old" /> },
              { header: words.approve.new, cell: (l) => <Side change={l.change} side="new" /> },
            ]}
          />
        </Part>
      )}
      {scripts.map((c) => (
        <Script key={c.path} change={c} title={lineOf(c, titles).of} />
      ))}
    </>
  );
}

function Plain({ values }: { values: string[] }) {
  return (
    <ul className="automations__list">
      {values.map((v) => (
        <li key={v} className="automations__data">
          {v}
        </li>
      ))}
    </ul>
  );
}

// Where a change is: the step's title and the field's word, with the path
// itself under them.
function Where({ line }: { line: Line }) {
  return (
    <span className="automations__titled">
      {line.of && <span className="automations__data">{line.of}</span>}
      {line.change.kind !== 'command' && <code className="automations__name">{line.path}</code>}
    </span>
  );
}

function Field({ line }: { line: Line }) {
  const { kind } = line.change;
  const tag = kind === 'new' ? words.approve.new : kind === 'gone' ? words.approve.gone : null;
  return (
    <span className="automations__titled">
      {line.field.map((f, i) => (
        <span key={i} className="automations__data">
          {f}
        </span>
      ))}
      {tag && <Status state="information">{tag}</Status>}
    </span>
  );
}

function Side({ change, side }: { change: Change; side: 'old' | 'new' }) {
  const value = change[side];
  if (value === undefined) return <>—</>;
  if (change.kind === 'command') {
    const c = value as KeptCommand;
    return (
      <span className="automations__titled">
        <Facts
          layout="above"
          items={[
            { name: words.field.from, value: c.service },
            { name: words.approve.changes, value: yesNo(c.changes) },
            { name: words.approve.letsGo, value: yesNo(c.letsGo) },
          ]}
        />
        {/* The kinds of data it is handed: their words stand without a label. */}
        <span>{c.data.length === 0 ? words.approve.none : c.data.map((k) => words.kind[k] ?? k).join(', ')}</span>
      </span>
    );
  }
  return <Value text={valueText(value)} />;
}

// A script's changed lines, the old beside the new.
function Script({ change, title }: { change: Change; title: string }) {
  const [old, now] = sides(change.lines ?? []);
  return (
    <section className="automations__part">
      <Heading level={2}>{words.approve.script}</Heading>
      {title && <span className="automations__data">{title}</span>}
      <code className="automations__name">{change.path}</code>
      <div className="automations__sides">
        {[old, now].map((lines, i) => (
          <div key={i}>
            <span className="automations__label">{i === 0 ? words.approve.old : words.approve.new}</span>
            <ol className="automations__code" tabIndex={0} aria-label={i === 0 ? words.approve.old : words.approve.new}>
              {lines.map((l) => (
                <li key={l.n} data-mark={l.mark ?? undefined}>
                  <span aria-hidden="true">{l.mark === 'went' ? '−' : l.mark === 'came' ? '+' : ' '}</span>
                  <code>{l.text}</code>
                </li>
              ))}
            </ol>
          </div>
        ))}
      </div>
    </section>
  );
}
