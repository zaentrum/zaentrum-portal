// The editor (R.C46), /portal/automations/<name>/edit: the draft of one of the
// installation's own automations, changed and saved as it goes. Any other
// automation, and every one on a narrow screen, is shown to read.
import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { ReactNode } from 'react';
import { ActionMenu, Banner, Button, EmptyState, Heading, IconButton, Status } from '@nalet/design-system';
import { useAuth } from 'react-oidc-context';
import { useParams } from 'react-router-dom';
import { Redo2, Undo2 } from 'lucide-react';
import { usePortalApi } from '../../lib/api';
import { refusalOf, type Doc, type Said } from '../../lib/automations';
import { words } from '../../lib/automationsWords';
import { dateText } from '../../lib/date';
import { Draft, type DraftDoc, type DraftIo, type Kept } from '../../lib/draft';
import { Session } from '../../lib/editing';
import { entries, own, str, type Definition } from '../../lib/flow/form';
import { addStart, freeID, removeStep } from '../../lib/flow/model';
import { parse } from '../../lib/flow/read';
import { write } from '../../lib/flow/write';
import { allOf, listOf, marksOf, remarksOf, type Mark } from '../../lib/flowList';
import { problemOf, type Problem as Failure } from '../../lib/mail';
import { problemsOf, type Palette } from '../../lib/palette';
import { DropDraft, Refused, refused } from '../Dialogs';
import { FlowList, KindIcon, kindWord } from '../FlowList';
import { Data, Loading, useHeadingFocus, useLoad, useSend } from '../parts';
import { useNarrow } from '../useNarrow';
import './editor.css';

// A second admin's save shows within this long.
const POLL_MS = 5000;

export default function EditorPage() {
  const { name = '' } = useParams();
  // Another automation starts from an empty page: nothing of the one before.
  return <Page key={name} name={name} />;
}

const pathOf = (name: string) => `/automations/${encodeURIComponent(name)}`;

function Page({ name }: { name: string }) {
  const { data: doc, problem, reading, load } = useLoad<Doc>(pathOf(name));
  const narrow = useNarrow();
  if (!doc) return <NotThere problem={problem} busy={reading} onAgain={() => void load()} />;
  if (doc.from !== 'own' || doc.state === 'removed') return <Reading title={doc.title} definition={doc.definition} />;
  return narrow ? <ReadingDraft doc={doc} /> : <Drafting doc={doc} />;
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

function Title({ text, children }: { text: string; children?: ReactNode }) {
  return (
    <div className="flow__heading">
      <Heading level={1} chevron tabIndex={-1}>
        <Data text={text} />
      </Heading>
      {children}
    </div>
  );
}

function Reading({ title, definition }: { title: string; definition: Definition | null }) {
  const page = useHeadingFocus(true);
  return (
    <div className="automations flow" ref={page}>
      <header className="flow__head">
        <Title text={title} />
      </header>
      {definition && <FlowList list={listOf(definition)} remarks={remarksOf(definition)} />}
    </div>
  );
}

// On a narrow screen the draft is read, not changed.
function ReadingDraft({ doc }: { doc: Doc }) {
  const { data, problem, reading, load } = useLoad<DraftDoc>(`${pathOf(doc.name)}/draft`);
  if (!data) return <NotThere problem={problem} busy={reading} onAgain={() => void load()} />;
  const read = data.code === null ? null : parse(data.code);
  const definition = read && !read.fault ? read.definition : doc.definition;
  return <Reading title={str(own(definition, 'title')) || doc.title} definition={definition} />;
}

// What a change not saved is kept under in this tab, for a page loaded anew.
const keptKey = (name: string) => `portal.flow.${name}`;

function keptOf(name: string, who: string): Kept | null {
  try {
    const kept = JSON.parse(sessionStorage.getItem(keptKey(name)) ?? 'null') as (Kept & { who: string }) | null;
    return kept && kept.who === who && typeof kept.code === 'string' ? kept : null;
  } catch {
    return null;
  }
}

function useDraftIo(doc: Doc, who: string): DraftIo {
  const api = usePortalApi();
  const send = useSend();
  // Every request goes with the newest of the sign-in's tokens.
  const latest = useRef(api);
  const sent = useRef(send);
  useEffect(() => {
    latest.current = api;
    sent.current = send;
  }, [api, send]);
  return useMemo(() => {
    const path = pathOf(doc.name);
    return {
      get: () => latest.current<DraftDoc>(`${path}/draft`),
      put: (code, revision, signal) => latest.current<DraftDoc>(`${path}/draft`, { method: 'PUT', body: JSON.stringify({ code, revision }), signal }),
      // A save has its end in the draft; anything else that is sent, here.
      drop: (revision) => sent.current<DraftDoc>(`${path}/draft?revision=${revision}`, { method: 'DELETE' }),
      base: async () => {
        const now = await latest.current<Doc>(path);
        if (now.version === null) return write({ flow: 1, title: now.title, starts: [], steps: [] });
        return (await latest.current<{ code: string }>(`${path}/versions/${now.version}`)).code;
      },
      refusal: refusalOf,
      keep: (kept) => {
        try {
          if (kept) sessionStorage.setItem(keptKey(doc.name), JSON.stringify({ ...kept, who }));
          else sessionStorage.removeItem(keptKey(doc.name));
        } catch {
          // A tab that keeps nothing saves all the same.
        }
      },
      after: (ms, f) => {
        const timer = window.setTimeout(f, ms);
        return () => window.clearTimeout(timer);
      },
    };
  }, [doc.name, who]);
}

function Drafting({ doc }: { doc: Doc }) {
  const who = useAuth().user?.profile.sub ?? '';
  const io = useDraftIo(doc, who);
  const [session, setSession] = useState<Session | null>(null);
  const [problem, setProblem] = useState<Failure | null>(null);
  const [attempt, setAttempt] = useState(0);

  useEffect(() => {
    let gone = false;
    setProblem(null);
    (async () => {
      const draft = await io.get();
      const base = draft.code === null ? await io.base() : '';
      if (!gone) setSession(new Session(new Draft(io, draft, base, keptOf(doc.name, who)), Date.now));
    })().catch((e: unknown) => {
      if (!gone) setProblem(problemOf(e));
    });
    return () => {
      gone = true;
    };
  }, [io, attempt]);

  if (!session) return <NotThere problem={problem} busy={false} onAgain={() => setAttempt((n) => n + 1)} />;
  return <Editor doc={doc} session={session} />;
}

const timeText = (at: string) => new Date(at).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' });

function Editor({ doc, session }: { doc: Doc; session: Session }) {
  const { draft, editing } = useSyncExternalStore(session.subscribe, session.get);
  const palette = useLoad<Palette>('/automation-steps');
  const code = editing.history.now;
  const read = useMemo(() => parse(code), [code]);
  const unsaved = draft.code !== draft.saved;
  const answer = draft.answer?.code === code ? draft.answer : null;

  // The flow as the code last could be read.
  const last = useRef<Definition | null>(doc.definition);
  if (!read.fault) last.current = read.definition;
  const definition = read.fault ? last.current : read.definition;
  const fault = read.fault ?? answer?.fault ?? null;

  // The check's problems at each change; the server's take their place once
  // the save has answered.
  const problems = useMemo(() => {
    if (read.fault) return [];
    return answer ? answer.problems : problemsOf(read.definition, read.lines, palette.data);
  }, [read, answer, palette.data]);
  const marks = useMemo(() => (definition && !fault ? marksOf(definition, problems) : []), [definition, fault, problems]);
  const list = useMemo(() => (definition ? listOf(definition) : []), [definition]);
  const count = marks.filter((m) => !m.hint).length;
  // The palette says what did not answer; without one, the save's answer does.
  const silent = (palette.data ?? draft.answer)?.noAnswer ?? [];

  const [selected, setSelected] = useState<string | null>(null);
  const [opened, setOpened] = useState(false);
  const [dropping, setDropping] = useState(false);
  const [said, setSaid] = useState<Said | null>(null);
  // Opened by an action that took away what had the focus: it goes to the title.
  const pageRef = useHeadingFocus(true);
  // The row the focus moves to once the one that had it is gone.
  const landing = useRef<string | null>(null);

  const rowOf = (id: string) => pageRef.current?.querySelector<HTMLElement>(`[data-flow-id="${CSS.escape(id)}"]`);
  useEffect(() => {
    if (landing.current === null) return;
    (rowOf(landing.current) ?? pageRef.current?.querySelector<HTMLElement>('h1'))?.focus();
    landing.current = null;
  });

  // The page leaving sends what is open at once.
  useEffect(() => {
    session.draft.open();
    return () => session.draft.leave();
  }, [session]);

  // What another admin saved is taken while the page is seen.
  useEffect(() => {
    const look = () => {
      if (document.visibilityState === 'visible') void session.draft.poll().catch(() => {});
    };
    const timer = window.setInterval(look, POLL_MS);
    document.addEventListener('visibilitychange', look);
    return () => {
      window.clearInterval(timer);
      document.removeEventListener('visibilitychange', look);
    };
  }, [session]);

  // Closing the tab over a change not saved lets the browser ask.
  useEffect(() => {
    if (!unsaved) return;
    const ask = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = '';
    };
    window.addEventListener('beforeunload', ask);
    return () => window.removeEventListener('beforeunload', ask);
  }, [unsaved]);

  // Ctrl or ⌘ with Z. In a text field and in a dialog the keys are theirs.
  useEffect(() => {
    const keys = (event: KeyboardEvent) => {
      if (!(event.ctrlKey || event.metaKey) || event.altKey || event.key.toLowerCase() !== 'z') return;
      if ((event.target as HTMLElement).closest?.('input, textarea, [contenteditable], [role="dialog"]')) return;
      event.preventDefault();
      if (event.shiftKey) session.redo();
      else session.undo();
    };
    document.addEventListener('keydown', keys);
    return () => document.removeEventListener('keydown', keys);
  }, [session]);

  function remove(id: string) {
    if (fault) return;
    const order = allOf(list).map((e) => e.id);
    const at = order.indexOf(id);
    session.change((d) => removeStep(d, id));
    // To the next that is still there, else the one before, else the title.
    const now = parse(session.get().editing.history.now);
    const after = new Set(now.fault ? [] : allOf(listOf(now.definition)).map((e) => e.id));
    landing.current = order.slice(at + 1).find((x) => after.has(x)) ?? order.slice(0, at).reverse().find((x) => after.has(x)) ?? '';
  }

  function start(kind: string) {
    session.change((d) => addStart(d, { id: freeID(d, kind), kind }));
  }

  const settle = (action: string, run: () => Promise<void>) => {
    setSaid(null);
    run().catch((e: unknown) => setSaid(refused(action, e)));
  };

  const title = str(own(definition, 'title')) || doc.title;
  const droppable = doc.version !== null && (draft.drafted || unsaved);
  const state = fault ? (
    <Status state="error" appearance="text">
      {words.edit.fault}
    </Status>
  ) : unsaved ? (
    <Status state="neutral" appearance="text">
      {words.edit.unsaved}
    </Status>
  ) : count > 0 ? (
    <Button variant="ghost" size="sm" className="flow__count" aria-expanded={opened} aria-controls="flow-problems" onClick={() => setOpened(!opened)}>
      <Status state="error" appearance="text">{`${words.edit.problems} ${count}`}</Status>
    </Button>
  ) : draft.drafted && draft.savedAt ? (
    <Status state="success" appearance="text">{`${words.edit.saved} ${timeText(draft.savedAt)}`}</Status>
  ) : null;

  return (
    <div className="automations flow" ref={pageRef}>
      <header className="flow__head">
        <Title text={title}>{state}</Title>
        <div className="automations__actions">
          <IconButton label={words.edit.undo} disabled={editing.history.past.length === 0} onClick={() => session.undo()}>
            <Undo2 aria-hidden size={18} />
          </IconButton>
          <IconButton label={words.edit.redo} disabled={editing.history.future.length === 0} onClick={() => session.redo()}>
            <Redo2 aria-hidden size={18} />
          </IconButton>
          {droppable && (
            <ActionMenu
              label={`${words.field.automation}: ${title}`}
              items={[{ id: 'drop', label: words.edit.drop, danger: true, onSelect: () => setDropping(true) }]}
            />
          )}
        </div>
      </header>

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
              <Button size="sm" onClick={() => settle(words.edit.theirs, () => session.draft.takeTheirs())}>
                {words.edit.theirs}
              </Button>
              <Button size="sm" onClick={() => settle(words.edit.mine, () => session.draft.keepMine())}>
                {words.edit.mine}
              </Button>
            </>
          }
        >
          {words.edit.by} <Data text={draft.conflict.by} />, {dateText(draft.conflict.at)}
        </Banner>
      )}
      <Refused said={said} />
      {fault && (
        <Banner state="error">{`${words.reasonLine(fault.line)}: ${words.fault[fault.code] ?? fault.code}`}</Banner>
      )}
      {palette.problem && !palette.data && (
        <Banner
          state="warning"
          details={palette.problem.detail}
          actions={<Button size="sm" loading={palette.reading} onClick={() => void palette.load()}>{words.tryAgain}</Button>}
        >
          {`${words.part.steps}: ${words.runFailed}`}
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

      {opened && count > 0 && <Problems marks={marks} onGo={(id) => {
        setSelected(id);
        rowOf(id)?.focus();
      }} />}

      {!read.fault && entries(own(definition, 'starts')).length === 0 && palette.data && (
        <section className="flow__starts" aria-labelledby="flow-starts">
          <Heading level={2} id="flow-starts">
            {words.edit.start}
          </Heading>
          <div className="flow__kinds">
            {palette.data.starts.map((kind) => (
              <Button key={kind} onClick={() => start(kind)}>
                <KindIcon kind={kind} start /> {kindWord(kind, true)}
              </Button>
            ))}
          </div>
        </section>
      )}

      <FlowList
        list={list}
        marks={marks}
        remarks={definition ? remarksOf(definition) : undefined}
        selected={selected}
        onSelect={fault ? undefined : setSelected}
        onRemove={remove}
        grey={!!fault}
      />

      {dropping && <DropDraft name={doc.name} title={title} onClose={() => setDropping(false)} onDrop={() => session.draft.drop()} />}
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
