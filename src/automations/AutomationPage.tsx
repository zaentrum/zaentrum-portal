import { useEffect, useRef, useState } from 'react';
import type { ReactNode } from 'react';
import { ActionMenu, Banner, Button, EmptyState, Facts, Heading, Status, Toaster, toast } from '@nalet/design-system';
import { handStarts, relativeText, type HandStart } from '../lib/automationRuns';
import { useNavigate, useParams } from 'react-router-dom';
import { useAuth } from 'react-oidc-context';
import {
  actionName,
  actionsOf,
  faultText,
  fromText,
  newestVersion,
  parameterText,
  refusalOf,
  startsOf,
  stepsOf,
  type CopyAsks,
  type Doc,
  type List,
  type Named,
  type Said,
  type Start,
} from '../lib/automations';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import { listOf, remarksOf } from '../lib/flowList';
import type { Palette } from '../lib/palette';
import { factLabel } from '../lib/questions';
import { Copy, CopyResume, NamedList, Refused, Remove, Withdraw, refused } from './Dialogs';
import { FlowList } from './FlowList';
import { useNarrow } from './useNarrow';
import { ParametersDialog } from './Parameters';
import { CompareOriginal, CompareVersions } from './CompareVersions';
import { FactAway } from './FactAway';
import { download } from './files';
import { ImportDraft } from './ImportDraft';
import { Question } from './Question';
import { Card, FullName, Loading, Paused, Rows, StateStatus, useHeadingFocus, useLoad, useSend } from './parts';
import { RunNow, RunQuestion } from './RunNow';
import { RunsCard } from './RunsCard';
import { TakeDraft } from './TakeDraft';
import { TestPress, useTestOffered } from './Test';
import { versionScope } from './testHeld';

export function AutomationPage() {
  const { name = '' } = useParams();
  // Another automation starts from an empty page: nothing of the one before.
  return <Automation key={name} name={name} />;
}

type Open = { of: 'approve' | 'withdraw' | 'copy' | 'remove' | 'parameters' | 'import' } | { of: 'resume'; asks: CopyAsks } | { of: 'run'; starts: HandStart[] } | null;

function Automation({ name }: { name: string }) {
  const send = useSend();
  const navigate = useNavigate();
  const narrow = useNarrow();
  const path = `/automations/${encodeURIComponent(name)}`;
  const { data: doc, problem, reading, load, set } = useLoad<Doc>(path);
  // For the titles of those that paused it, and for whether automations run.
  const list = useLoad<List>('/automations');
  const [open, setOpen] = useState<Open>(null);
  const [busy, setBusy] = useState<'pause' | 'resume' | null>(null);
  const [said, setSaid] = useState<Said | null>(null);
  const [outdated, setOutdated] = useState(false);
  // What stays paused by the original after a copy's first resume.
  const [kept, setKept] = useState<Named[]>([]);
  // How often something was done here: the runs are read again after each.
  const [acted, setActed] = useState(0);
  const pageRef = useHeadingFocus(!!doc && !open);
  const landing = useRef(false);
  // An answer that comes after the page was left leads nowhere.
  const here = useRef(true);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);

  // The focus is not left on the page's body once a button that had it is gone.
  useEffect(() => {
    if (!landing.current || open || busy) return;
    landing.current = false;
    if (!document.activeElement || document.activeElement === document.body) pageRef.current?.querySelector('h1')?.focus();
  });

  function changed(next: Doc) {
    landing.current = true;
    setOutdated(false);
    setSaid(null);
    set(next);
    setActed((n) => n + 1);
    void list.load();
    if (next.pausedByOriginal) setKept(next.pausedByOriginal);
  }

  // export (R.C53): the version that runs, or the one that waits where none
  // does; the draft of one that was never published.
  async function exportCode(of: Doc) {
    setSaid(null);
    try {
      const { code } = await send<{ code: string | null }>(of.version === null ? `${path}/draft` : `${path}/versions/${of.version}`);
      download(of.name, code ?? '');
    } catch (e) {
      setSaid(refused(words.action.export, e));
    }
  }

  // Refused: the automation may not be as the page shows it, nor its runs.
  function refusedHere() {
    void load();
    setActed((n) => n + 1);
  }

  function ask(next: Open) {
    landing.current = true;
    setSaid(null);
    setOpen(next);
  }

  async function act(action: 'pause' | 'resume') {
    if (busy || !doc) return;
    setBusy(action);
    setSaid(null);
    setOutdated(false);
    try {
      changed(await send<Doc>(`${path}/${action}`, { method: 'POST' }));
    } catch (e) {
      const refusal = refusalOf(e);
      if (refusal?.code === 'copy-asks') ask({ of: 'resume', asks: refusal.values as unknown as CopyAsks });
      else {
        setSaid(refused(words.action[action], e));
        refusedHere();
      }
    } finally {
      setBusy(null);
    }
  }

  // test of the version this page shows (R.C51), where portal-api has one.
  const who = useAuth().user?.profile.sub ?? '';
  const testable = useTestOffered(name, !!doc && doc.version !== null && doc.state !== 'removed');

  if (!doc) {
    return (
      <div className="automations">
        {problem ? (
          <EmptyState
            illustration="error"
            title={words.failedOne}
            actions={
              <Button loading={reading} onClick={() => void load()}>
                {words.tryAgain}
              </Button>
            }
            details={`${problem.message}\n${problem.detail ?? ''}`.trim()}
          />
        ) : (
          <Loading blocks={[1, 5, 4]} />
        )}
      </div>
    );
  }

  const can = actionsOf(doc);
  // run now stands where there is an approved version with a start by hand:
  // on and paused are the states of a standing approval.
  const runs = (doc.state === 'on' || doc.state === 'paused') && handStarts(doc.definition).length > 0;
  const editing = `/automations/${encodeURIComponent(doc.name)}/edit`;
  const menu = [
    ...(can.copy ? [{ id: 'copy', label: words.action.copy, onSelect: () => ask({ of: 'copy' }) }] : []),
    // Of one that is removed there is its page and its runs, and no action.
    ...(doc.state !== 'removed' ? [{ id: 'export', label: words.action.export, onSelect: () => void exportCode(doc) }] : []),
    // The editor, where an import leads, doesn't open on a phone.
    ...(doc.from === 'own' && doc.state !== 'removed' && !narrow ? [{ id: 'import', label: words.action.import, onSelect: () => ask({ of: 'import' }) }] : []),
    ...(can.withdraw ? [{ id: 'withdraw', label: words.action.withdraw, onSelect: () => ask({ of: 'withdraw' }) }] : []),
    ...(can.remove ? [{ id: 'remove', label: words.action.remove, danger: true, onSelect: () => ask({ of: 'remove' }) }] : []),
  ];
  const close = () => setOpen(null);

  return (
    <div className="automations" ref={pageRef}>
      <header className="automations__head">
        <div className="automations__heading">
          <Heading level={1} chevron tabIndex={-1}>
            <span className="automations__data">{doc.title}</span>
          </Heading>
          <StateStatus state={doc.state} />
        </div>
        <div className="automations__actions">
          {can.approve && <Button variant="primary" onClick={() => ask({ of: 'approve' })}>{words.action.approve}</Button>}
          {doc.from === 'own' && doc.state !== 'removed' && !narrow && (
            <Button variant="default" onClick={() => navigate(editing)}>
              {words.action.edit}
            </Button>
          )}
          {runs && <RunNow doc={doc} onSaid={setSaid} onRefused={refusedHere} onAsk={(starts) => ask({ of: 'run', starts })} />}
          {testable && doc.version !== null && (
            <TestPress
              name={doc.name}
              title={doc.title}
              who={who}
              off={!doc.definition}
              prepare={async () => ({ target: { version: doc.version! }, definition: doc.definition, scope: versionScope(doc.version!) })}
              onRefused={refusedHere}
            />
          )}
          {can.pause && (
            <Button variant="default" loading={busy === 'pause'} onClick={() => void act('pause')}>
              {words.action.pause}
            </Button>
          )}
          {can.resume && (
            <Button variant="default" loading={busy === 'resume'} onClick={() => void act('resume')}>
              {words.action.resume}
            </Button>
          )}
          {menu.length > 0 && <ActionMenu label={`${words.field.automation}: ${doc.title}`} items={menu} />}
        </div>
      </header>

      {list.data && !list.data.enabled && <Banner state="information">{words.off}</Banner>}
      {outdated && <Banner state="warning">{words.approve.outdated}</Banner>}
      <Refused said={said} />
      {problem && <Banner state="error" details={problem.detail}>{problem.message}</Banner>}
      {kept.length > 0 && (
        <Banner state="information">
          <NamedList heading={words.resume.paused} of={kept} />
        </Banner>
      )}

      {/* Two columns where there is room: what it is on the left, what it may
          do on the right. */}
      <div className="automations__columns">
      <div className="automations__column">
      <About doc={doc} list={list.data} />
      {doc.parameters.length > 0 && (
        <Card
          name="parameters"
          heading={words.part.parameters}
          action={
            doc.state !== 'removed' && (
              <Button variant="ghost" size="sm" onClick={() => ask({ of: 'parameters' })}>
                {words.action.change}
              </Button>
            )
          }
        >
          <Facts
            items={doc.parameters.map((p) => ({
              id: p.name,
              name: <span className="automations__data">{p.label}</span>,
              value: (
                <span className="automations__titled">
                  <span className="automations__data">{parameterText(p, p.value)}</span>
                  {String(p.value) !== String(p.default) && <span className="automations__label">{words.settings.default(parameterText(p, p.default))}</span>}
                  {doc.backToDefault.includes(p.name) && <Status state="warning">{words.settings.back}</Status>}
                </span>
              ),
            }))}
          />
        </Card>
      )}
      {doc.definition && (
        <Card
          name="flow"
          heading={words.part.flow}
          action={
            !narrow && (
              <Button variant="ghost" size="sm" onClick={() => navigate(editing)}>
                {words.action.open}
              </Button>
            )
          }
        >
          <Facts items={[{ name: words.part.steps, value: stepsOf(doc.definition) }]} />
          {narrow && <FlowList list={listOf(doc.definition)} remarks={remarksOf(doc.definition)} />}
        </Card>
      )}
      </div>
      <div className="automations__column">
      <MayDoCards doc={doc} />
      {doc.versions.length > 0 && (
        <Card name="versions" heading={words.part.versions} action={<CompareVersions doc={doc} onSaid={setSaid} />}>
          <Facts
            items={doc.versions.map((v) => ({
              id: String(v.number),
              name: v.number,
              value: (
                <span className="automations__titled">
                  <span>{dateText(v.at)}</span>
                  {data(v.by)}
                  {v.note && data(v.note)}
                  {v.fault && <Status state="error">{faultText(v.fault)}</Status>}
                  {/* An older one comes back, where the editor opens. */}
                  {doc.from === 'own' && doc.state !== 'removed' && !narrow && v.number < newestVersion(doc) && (
                    <TakeDraft doc={doc} version={v.number} onSaid={setSaid} />
                  )}
                </span>
              ),
            }))}
          />
        </Card>
      )}
      </div>
      </div>
      {doc.version !== null && <RunsCard doc={doc} acted={acted} onEnded={() => void load()} />}

      {open?.of === 'approve' && (
        <Question
          doc={doc}
          onClose={close}
          onDoc={changed}
          onOutdated={() => {
            close();
            setOutdated(true);
          }}
        />
      )}
      {open?.of === 'run' && <RunQuestion doc={doc} starts={open.starts} onClose={close} onRefused={refusedHere} />}
      {open?.of === 'withdraw' && <Withdraw doc={doc} onClose={close} onDoc={changed} onRefused={refusedHere} />}
      {open?.of === 'resume' && <CopyResume doc={doc} asks={open.asks} onClose={close} onDoc={changed} onRefused={refusedHere} />}
      {open?.of === 'copy' && (
        <Copy
          doc={doc}
          onClose={close}
          onCopied={(copy) => {
            if (!here.current) return;
            close();
            navigate(`/automations/${encodeURIComponent(copy.name)}`, { state: { heading: true } });
          }}
        />
      )}
      {open?.of === 'import' && <ImportDraft doc={doc} onClose={close} />}
      {open?.of === 'remove' && <Remove doc={doc} onClose={close} onRemoved={() => here.current && navigate('/automations', { state: { heading: true } })} />}
      {open?.of === 'parameters' && (
        <ParametersDialog
          doc={doc}
          onClose={close}
          onSaved={(next) => {
            changed(next);
            toast(words.saved, { state: 'success' });
          }}
        />
      )}
      <Toaster />
    </div>
  );
}

const data = (v: ReactNode) => <span className="automations__data">{v}</span>;

// A start by a fact nobody sends, by the fact's label.
function AwayStart({ start }: { start: Start }) {
  const palette = useLoad<Palette>('/automation-steps');
  return (
    <span className="automations__titled">
      <FactAway label={factLabel(palette.data, start.fact!)} />
      {start.where && <span>{start.where}</span>}
    </span>
  );
}

// What the automation is.
function About({ doc, list }: { doc: Doc; list: List | null }) {
  const starts = startsOf(doc.definition);
  const copied = doc.copiedFrom;
  const version = (
    <span className="automations__titled">
      <span>{doc.version ?? '—'}</span>
      {doc.newer !== null && <span>{`${words.approve.new} ${doc.newer}`}</span>}
      {doc.draft && doc.version !== null && <span>{words.field.draft}</span>}
    </span>
  );
  const items = [
    { name: words.field.name, value: <FullName name={doc.name} /> },
    { name: words.field.from, value: data(fromText(doc)) },
    { name: words.field.version, value: version },
    ...(doc.release ? [{ name: words.field.release, value: data(doc.release) }] : []),
    ...(doc.fault
      ? [{ name: words.reasonLine(doc.fault.line), value: <Status state="error">{words.fault[doc.fault.code] ?? doc.fault.code}</Status> }]
      : []),
    ...(starts.length > 0
      ? [
          {
            name: words.field.starts,
            value: (
              <ul className="automations__list">
                {starts.map((s) => (
                  <li key={s.id} className="automations__data">
                    {s.fact && list?.factsAway?.includes(s.fact) ? <AwayStart start={s} /> : s.held || s.kind}
                  </li>
                ))}
              </ul>
            ),
          },
        ]
      : []),
    // Neither is there from a portal-api before runs.
    ...(doc.lastRun !== undefined && doc.version !== null ? [{ name: words.run.lastRun, value: doc.lastRun ? dateText(doc.lastRun.began) : '—' }] : []),
    ...(doc.nextRun ? [{ name: words.run.nextRun, value: relativeText(doc.nextRun, Date.now()) }] : []),
    ...(doc.approvedBy ? [{ name: words.field.approvedBy, value: data(doc.approvedBy) }] : []),
    ...(doc.approvedOn ? [{ name: words.field.approvedOn, value: dateText(doc.approvedOn) }] : []),
    ...(copied
      ? [
          {
            name: words.field.copiedFrom,
            value: (
              <span className="automations__titled">
                {data(copied.title)}
                <FullName name={copied.name} />
                <span>{`${words.field.version} ${copied.version}`}</span>
              </span>
            ),
          },
        ]
      : []),
    // Said only while the original is there, with the version copied from.
    ...(copied && copied.originalNow !== null && copied.originalNow > copied.version
      ? [
          {
            name: words.field.originalNow,
            value: (
              <span className="automations__actions">
                <span>{copied.originalNow}</span>
                <CompareOriginal of={{ ...copied, originalNow: copied.originalNow }} />
              </span>
            ),
          },
        ]
      : []),
    ...(doc.pausedBy.length > 0 ? [{ name: words.field.pausedBy, value: <Paused by={doc.pausedBy} rows={list?.automations ?? []} /> }] : []),
  ];
  return (
    <Card name="automation" heading={words.field.automation}>
      <Facts items={items} />
    </Card>
  );
}

function MayDoCards({ doc }: { doc: Doc }) {
  const may = doc.mayDo;
  if (!may) return null;
  return (
    <>
      {may.commands.length > 0 && (
        <Card name="maydo" heading={words.part.mayDo}>
        <Rows
          label={words.part.mayDo}
          rows={may.commands}
          rowKey={(c) => c.name}
          columns={[
            {
              header: words.approve.action,
              cell: (c) => (
                <>
                  {data(actionName(c))} {!c.offered && <Status state="error">{words.problem['not-offered']}</Status>}
                </>
              ),
            },
            { header: words.approve.service, cell: (c) => data(c.service === doc.from && doc.fromTitle ? doc.fromTitle : c.service) },
            { header: words.approve.changes, cell: (c) => (c.changes ? words.approve.yes : words.approve.no) },
          ]}
        />
        </Card>
      )}
      {may.points.length > 0 && (
        <Card name="points" heading={words.approve.points}>
          <ul className="automations__list">
            {may.points.map((p) => (
              <li key={p}>{data(p)}</li>
            ))}
          </ul>
        </Card>
      )}
      <Card name="sent" heading={words.approve.sent}>
        <ul className="automations__list">
          {(may.sends.length === 0 ? [words.approve.none] : may.sends.map((k) => words.kind[k] ?? k)).map((k) => (
            <li key={k}>{k}</li>
          ))}
        </ul>
      </Card>
    </>
  );
}
