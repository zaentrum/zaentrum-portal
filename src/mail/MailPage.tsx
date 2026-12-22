import { useCallback, useEffect, useRef, useState } from 'react';
import type { FormEvent } from 'react';
import { useAuth } from 'react-oidc-context';
import { Banner, Button, EmptyState, Field, Heading, Input, Modal, Select, Switch, Table, Text, Textarea, Toaster, toast } from '@nalet/design-system';
import type { TableColumn } from '@nalet/design-system';
import { ExternalLink } from 'lucide-react';
import { authority } from '../auth/oidc';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { QUIET_MS } from '../home/Loading';
import { usePortalApi } from '../lib/api';
import {
  ENCRYPTIONS,
  accountUrl,
  applying,
  bodyOf,
  changed,
  formOf,
  keptOver,
  mailChanged,
  mailWords as words,
  nobodyHasAnAddress,
  passwordNeeded,
  problemOf,
  problemsOf,
  recipientsOf,
  removedDoc,
  savedDoc,
  testAddress,
  withEncryption,
  type Encryption,
  type FieldName,
  type Form,
  type MailDoc,
  type Problem,
  type Problems,
  type Recipient,
} from '../lib/mail';
import './mail.css';

// How often the page asks again while the platform applies the settings.
export const APPLY_POLL_MS = 3000;

// What was edited and not saved, kept while the admin is on another page of
// the portal: coming back shows it again, as long as the saved settings are
// still the ones it was typed over. The password is never kept, a reload or a
// sign-out forgets all of it, and nobody else who signs in gets it.
let kept: { who: string; base: Form; form: Form } | null = null;

// While edits are kept the browser asks before a reload or a close, from
// whatever page of the portal it comes.
function askKept(e: BeforeUnloadEvent) {
  e.preventDefault();
  e.returnValue = '';
}

function keep(next: typeof kept) {
  kept = next;
  if (next) window.addEventListener('beforeunload', askKept);
  else window.removeEventListener('beforeunload', askKept);
}

// forgetOthersEdits drops what another user than who typed.
export function forgetOthersEdits(who: string | undefined) {
  if (kept && who !== undefined && kept.who !== who) keep(null);
}

// A save ends on whatever page is open by then, which may not be the one that
// sent it, nor the same user's. who sent it, sent is the form that went, base
// the settings saved now.
type Landed = (who: string, sent: Form, base: Form, mail: boolean) => Promise<void>;
const pages = new Set<Landed>();

async function landed(who: string, sent: Form, base: Form, mail: boolean) {
  // What is kept for later, over the settings as they are now: nothing, where
  // it is what was sent and all of it was saved.
  if (kept && kept.who === who) {
    const form = JSON.stringify(kept.form) === JSON.stringify({ ...sent, password: '' }) ? { ...sent, password: '' } : kept.form;
    keep(changed(base, form) ? { who, base, form } : null);
  }
  await Promise.all([...pages].map((page) => page(who, sent, base, mail)));
}

// The saved settings and the form over them.
interface Edit {
  base: Form;
  form: Form;
}

// MailPage is the mail page (R.C3): the server and the sender, what is sent,
// and who alerts go to, for admins. portal-api writes the settings into the
// platform's resource, which the operator then applies, starting portal-api
// again: until mail is ready the page asks again, and a request that fails
// meanwhile changes nothing on the page.
export function MailPage() {
  // Another user starts from an empty page: nothing typed carries over.
  const who = useAuth().user?.profile.sub ?? '';
  return <Mail key={who} who={who} />;
}

function Mail({ who }: { who: string }) {
  const api = usePortalApi();
  const auth = useAuth();
  const [doc, setDoc] = useState<MailDoc | null>(null);
  const [edit, setEdit] = useState<Edit | null>(null);
  const [loadProblem, setLoadProblem] = useState<Problem | null>(null);
  const [problems, setProblems] = useState<Problems>({});
  const [problem, setProblem] = useState<Problem | null>(null);
  const [busy, setBusy] = useState(false);
  const [testTo, setTestTo] = useState<string | null>(null);
  const [removing, setRemoving] = useState(false);
  const formRef = useRef<HTMLFormElement>(null);
  const problemRef = useRef<HTMLDivElement>(null);
  const tried = useRef(false);
  // How many saves and removals portal-api has answered, and of the reads the
  // one asked last and the newest one taken.
  const writes = useRef(0);
  const reads = useRef(0);
  const taken = useRef(0);
  // Where the focus goes once a save or a removal is over, its button gone
  // dead under it.
  const landing = useRef<'state' | 'save' | null>(null);
  const pageRef = useRef<HTMLDivElement>(null);
  const stateRef = useRef<HTMLParagraphElement>(null);

  const dirty = !!edit && changed(edit.base, edit.form);

  // show takes an answer: the settings saved, and the form over them, which
  // keeps what was edited and not saved. A form that stands over these very
  // settings stays as it is, spaces and empty lines too.
  const show = useCallback(
    (next: MailDoc) => {
      const base = formOf(next);
      setDoc(next);
      setEdit((cur) => {
        if (cur && (changed(cur.base, cur.form) || JSON.stringify(cur.base) === JSON.stringify(base))) return cur;
        const back = kept && kept.who === who ? keptOver(kept.base, kept.form, base) : null;
        return { base, form: back ?? base };
      });
    },
    [who],
  );

  // ask reads the settings. An answer asked for before a save or a removal
  // that has been answered since may tell of the settings from before, and one
  // that comes after a later read's is older than what the page has: both are
  // none.
  const ask = useCallback(async () => {
    const asked = writes.current;
    const nth = ++reads.current;
    const next = await api<MailDoc>('/mail');
    if (asked !== writes.current || nth < taken.current) return null;
    taken.current = nth;
    return next;
  }, [api]);

  const load = useCallback(async () => {
    setLoadProblem(null);
    try {
      const next = await ask();
      if (next) show(next);
    } catch (e) {
      setLoadProblem(problemOf(e));
    }
  }, [ask, show]);

  useEffect(() => {
    void load();
  }, [load]);

  // What a save leaves on this page: the settings saved, the password field
  // empty, what was typed while the save was on its way still there — but the
  // password that went with it — and the settings read again. Of another
  // user's save the page takes nothing: it drops the reads under way, which
  // may tell of the settings from before, and reads again.
  useEffect(() => {
    const take: Landed = async (by, sent, base, mail) => {
      writes.current++;
      if (by === who) {
        const form = { ...sent, password: '' };
        setEdit(
          (cur) =>
            cur && {
              base,
              form:
                cur.form === sent || JSON.stringify(cur.form) === JSON.stringify(form)
                  ? form
                  : { ...cur.form, password: cur.form.password === sent.password ? '' : cur.form.password },
            },
        );
        setDoc((cur) => cur && (mail ? savedDoc(cur, sent) : cur));
      }
      // While portal-api starts again it may not answer: the page asks until
      // it does.
      await load();
    };
    pages.add(take);
    return () => void pages.delete(take);
  }, [load, who]);

  // Ask again until mail is ready. While portal-api starts again it may not
  // answer: what the page shows stays.
  const isApplying = !!doc && applying(doc);
  useEffect(() => {
    if (!isApplying) return;
    let live = true;
    const timer = window.setInterval(() => {
      void ask()
        .then((next) => live && next && show(next))
        .catch(() => {});
    }, APPLY_POLL_MS);
    return () => {
      live = false;
      window.clearInterval(timer);
    };
  }, [ask, show, isApplying]);

  useEffect(() => {
    if (!edit) return;
    const form = { ...edit.form, password: '' };
    keep(changed(edit.base, form) ? { who, base: edit.base, form } : null);
  }, [edit, who]);

  // The browser asks before a reload or a close loses what isn't saved, a
  // password typed too, which isn't kept.
  useEffect(() => {
    if (!dirty) return;
    const askDirty = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = '';
    };
    window.addEventListener('beforeunload', askDirty);
    return () => window.removeEventListener('beforeunload', askDirty);
  }, [dirty]);

  // After a save or a removal the focus is not left on the page's body: a
  // refused save gives it back to save, and else it goes to the line under the
  // form, or to the heading where that says nothing.
  useEffect(() => {
    const to = landing.current;
    if (!to || busy || removing) return;
    landing.current = null;
    const at = document.activeElement;
    if (at && at !== document.body && !(at as HTMLButtonElement).disabled) return;
    const line = stateRef.current;
    const next =
      to === 'save' ? formRef.current?.querySelector<HTMLElement>('button[type="submit"]') : line?.textContent ? line : pageRef.current?.querySelector<HTMLElement>('h1');
    next?.focus();
  });

  // A save that the page refused puts the focus on the first such field.
  useEffect(() => {
    if (!tried.current) return;
    tried.current = false;
    formRef.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus();
  }, [problems]);

  useEffect(() => {
    if (problem) problemRef.current?.scrollIntoView({ block: 'nearest' });
  }, [problem]);

  if (!doc || !edit) {
    return (
      <div className="mail">
        <Heading level={1} chevron>
          {words.title}
        </Heading>
        {loadProblem ? (
          <EmptyState
            illustration="error"
            title={words.couldntLoad}
            description={loadProblem.message}
            actions={<Button onClick={() => void load()}>{words.tryAgain}</Button>}
            details={loadProblem.detail}
          />
        ) : (
          <MailLoading />
        )}
      </div>
    );
  }

  const { form } = edit;
  const readOnly = !doc.runByOperator;
  const external = doc.identity === 'external';
  const passwordKept = doc.passwordSet && !doc.secretMissing;

  const set = (patch: Partial<Form>, ...fields: FieldName[]) => {
    setEdit((cur) => cur && { base: cur.base, form: { ...cur.form, ...patch } });
    if (fields.some((f) => problems[f])) {
      setProblems((cur) => {
        const next = { ...cur };
        for (const f of fields) delete next[f];
        return next;
      });
    }
  };

  async function save(e: FormEvent) {
    e.preventDefault();
    if (!edit || !dirty || busy || readOnly) return;
    const sent = edit.form;
    const mail = mailChanged(edit.base, sent);
    const alerts = sent.alerts !== edit.base.alerts;
    const found = mail ? problemsOf(sent, passwordKept, edit.base) : {};
    tried.current = true;
    setProblems(found);
    setProblem(null);
    if (Object.keys(found).length) return;
    setBusy(true);
    let mailSaved = false;
    let failed = false;
    try {
      if (mail) {
        await api('/mail', { method: 'PUT', body: JSON.stringify(bodyOf(sent)) });
        mailSaved = true;
      }
      if (alerts) await api('/alerts/settings', { method: 'PATCH', body: JSON.stringify({ mail: sent.alerts }) });
    } catch (err) {
      setProblem(problemOf(err));
      if (!mailSaved) {
        writes.current++;
        landing.current = 'save';
        setBusy(false);
        return;
      }
      // The settings were taken and the switch wasn't: the switch alone is
      // still to be saved.
      failed = true;
    }
    if (!failed) toast(words.saved, { state: 'success' });
    // What was sent is what is saved.
    const form = { ...sent, password: '' };
    await landed(who, sent, failed ? { ...form, alerts: edit.base.alerts } : form, mail);
    landing.current = 'state';
    setBusy(false);
  }

  async function sendTest(to: string) {
    setBusy(true);
    setProblem(null);
    try {
      const res = await api<{ to: string }>('/mail/test', { method: 'POST', body: JSON.stringify({ to }) });
      toast(words.test.sent(res.to), { state: 'success' });
    } catch (e) {
      setProblem(problemOf(e));
    }
    setTestTo(null);
    setBusy(false);
  }

  async function remove() {
    setProblem(null);
    setProblems({});
    try {
      await api('/mail', { method: 'DELETE' });
    } catch (e) {
      setProblem(problemOf(e));
      return;
    }
    writes.current++;
    landing.current = 'state';
    keep(null);
    const gone = removedDoc(doc!);
    setDoc(gone);
    setEdit({ base: formOf(gone), form: formOf(gone) });
    try {
      const next = await ask();
      if (next) show(next);
    } catch {
      // portal-api is starting again: the form stands empty, as removed.
    }
  }

  return (
    <div className="mail" ref={pageRef}>
      <Heading level={1} chevron tabIndex={-1}>
        {words.title}
      </Heading>

      {readOnly && <Banner state="warning">{words.notByOperator}</Banner>}
      {!doc.setUp && <Banner state="information">{external ? words.notSetUpExternal : words.notSetUp}</Banner>}
      {doc.secretMissing && <Banner state="error">{words.secretMissing}</Banner>}

      <form className="mail__form" ref={formRef} onSubmit={(e) => void save(e)} noValidate>
        <section className="mail__part" aria-labelledby="mail-server">
          <Heading level={2} id="mail-server">
            {words.server}
          </Heading>
          <Field label={words.fields.host} hint={words.under.host} error={problems.host}>
            <Input value={form.host} readOnly={readOnly} spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={(e) => set({ host: e.target.value }, 'host', 'password')} />
          </Field>
          <Field label={words.fields.port} error={problems.port} className="mail__port">
            <Input value={form.port} readOnly={readOnly} inputMode="numeric" autoComplete="off" onChange={(e) => set({ port: e.target.value }, 'port', 'password')} />
          </Field>
          <Field label={words.fields.encryption} hint={form.encryption === 'starttls' && !external ? words.underStartTls : undefined}>
            <Select
              value={form.encryption}
              disabled={readOnly}
              onChange={(e) => set(withEncryption(form, e.target.value as Encryption), 'port', 'password')}
              options={ENCRYPTIONS.map((value) => ({ value, label: words.encryption[value] }))}
            />
          </Field>
          {form.encryption === 'none' && <Banner state="warning">{words.noEncryption}</Banner>}
          <Field label={words.fields.user} hint={words.under.user}>
            <Input value={form.user} readOnly={readOnly} spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={(e) => set({ user: e.target.value }, 'password')} />
          </Field>
          <Field
            label={words.fields.password}
            hint={readOnly ? undefined : !passwordKept ? words.under.password : passwordNeeded(edit.base, form, passwordKept) ? words.under.newServer : words.under.passwordKept}
            error={problems.password}
          >
            {/* new-password: a browser must not put the admin's own password
                here. Where nothing can be typed, the field says whether one
                is kept. */}
            <Input
              type="password"
              value={form.password}
              readOnly={readOnly}
              placeholder={readOnly && passwordKept ? words.kept : undefined}
              autoComplete="new-password"
              onChange={(e) => set({ password: e.target.value }, 'password')}
            />
          </Field>
        </section>

        <section className="mail__part" aria-labelledby="mail-sender">
          <Heading level={2} id="mail-sender">
            {words.sender}
          </Heading>
          <Field label={words.fields.from} error={problems.from}>
            <Input type="email" value={form.from} readOnly={readOnly} spellCheck={false} autoComplete="off" onChange={(e) => set({ from: e.target.value }, 'from')} />
          </Field>
          <Field label={words.fields.fromName} error={problems.fromName}>
            <Input value={form.fromName} readOnly={readOnly} autoComplete="off" onChange={(e) => set({ fromName: e.target.value }, 'fromName')} />
          </Field>
        </section>

        <section className="mail__part" aria-labelledby="mail-sent">
          <Heading level={2} id="mail-sent">
            {words.sent}
          </Heading>
          <dl className="mail__sent">
            <div className="mail__kind">
              <dt>{words.invites.name}</dt>
              <dd>{words.invites.text}</dd>
            </div>
            <div className="mail__kind">
              <dt>{words.resets.name}</dt>
              <dd>{external ? words.resets.external : words.resets.text}</dd>
            </div>
            <div className="mail__kind">
              <dt>{words.alerts.name}</dt>
              <dd>
                <span>{words.alerts.text}</span>
                <Switch label={words.mailAlerts} checked={form.alerts} disabled={readOnly} onChange={(e) => set({ alerts: e.target.checked })} />
              </dd>
            </div>
          </dl>
        </section>

        <section className="mail__part mail__part--wide" aria-labelledby="mail-alerts">
          <Heading level={2} id="mail-alerts">
            {words.alertsGoTo}
          </Heading>
          {nobodyHasAnAddress(doc) && <Banner state="warning">{words.nobody}</Banner>}
          {external && <Text as="p" variant="muted">{words.external}</Text>}
          <Recipients rows={recipientsOf(doc)} />
          {!external && (
            <a className="mail__link" href={accountUrl(authority)} target="_blank" rel="noreferrer">
              {words.changeAddress} <ExternalLink size={12} aria-hidden />
            </a>
          )}
          <Field label={words.fields.further} hint={readOnly ? undefined : words.under.further} error={problems.further}>
            <Textarea rows={3} value={form.further} readOnly={readOnly} spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={(e) => set({ further: e.target.value }, 'further')} />
          </Field>
        </section>

        <div className="mail__foot">
          <p className="mail__state" role="status" ref={stateRef} tabIndex={-1}>
            {isApplying ? words.applying : doc.setUp && doc.ready ? words.ready : ''}
          </p>
          {problem && (
            <div ref={problemRef}>
              <Banner state="error" details={problem.detail}>
                {problem.message}
              </Banner>
            </div>
          )}
          <div className="mail__buttons">
            <Button type="submit" variant="primary" loading={busy && testTo === null} disabled={readOnly || !dirty || busy}>
              {words.save}
            </Button>
            {/* The test mail goes with the saved settings, so none goes while others stand in the form. */}
            <Button type="button" disabled={!doc.setUp || !doc.ready || dirty || busy} onClick={() => setTestTo(testAddress(auth.user?.profile.email))}>
              {words.sendTest}
            </Button>
            <Button type="button" variant="ghost" disabled={readOnly || busy || !(doc.setUp || doc.host || doc.passwordSet)} onClick={() => setRemoving(true)}>
              {words.remove}
            </Button>
            {dirty && <span className="mail__unsaved">{words.unsaved}</span>}
          </div>
        </div>
      </form>

      {testTo !== null && <TestDialog to={testTo} busy={busy} onChange={setTestTo} onClose={() => setTestTo(null)} onSend={(to) => void sendTest(to)} />}
      {removing && (
        <ConfirmDialog
          confirmation={{ title: words.removing.title, lines: [words.removing.text], confirm: words.removing.confirm, danger: true }}
          onConfirm={remove}
          onClose={() => setRemoving(false)}
        />
      )}
      <Toaster />
    </div>
  );
}

function Recipients({ rows }: { rows: Recipient[] }) {
  const columns: TableColumn<Recipient>[] = [
    { key: 'who', header: words.who },
    { key: 'address', header: words.address, render: (r) => r.address || <Text variant="dim">{r.address === null ? words.adminsUnread : words.noAddress}</Text> },
  ];
  if (!rows.length) return null;
  return (
    <div className="mail__table">
      <Table columns={columns} rows={rows} rowKey={(r) => r.key} />
    </div>
  );
}

function TestDialog({ to, busy, onChange, onClose, onSend }: { to: string; busy: boolean; onChange: (to: string) => void; onClose: () => void; onSend: (to: string) => void }) {
  // The dialog's own effect puts the focus on its first button. This one runs
  // after it and takes it to the field; autoFocus would come before it, and
  // the dialog would then give the focus back to the field that is gone.
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => {
    input.current?.focus();
  }, []);
  const send = () => {
    if (to.trim() && !busy) onSend(to.trim());
  };
  return (
    <Modal
      open
      width={480}
      onClose={() => !busy && onClose()}
      title={words.test.title}
      footer={
        <>
          <Button variant="ghost" size="sm" disabled={busy} onClick={onClose}>
            {words.test.cancel}
          </Button>
          <Button size="sm" variant="primary" loading={busy} disabled={!to.trim()} onClick={send}>
            {words.test.send}
          </Button>
        </>
      }
    >
      <form
        noValidate
        onSubmit={(e) => {
          e.preventDefault();
          send();
        }}
      >
        <Field label={words.test.to}>
          <Input ref={input} type="email" value={to} spellCheck={false} autoComplete="off" onChange={(e) => onChange(e.target.value)} />
        </Field>
        {/* Enter sends, as the button does. */}
        <button type="submit" hidden />
      </form>
    </Modal>
  );
}

// Nothing for 0.4 seconds, then grey blocks in the shape of the form.
function MailLoading() {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setShown(true), QUIET_MS);
    return () => window.clearTimeout(timer);
  }, []);
  return (
    <div className="mail__loading">
      <span className="nc-sr-only" role="status">
        {shown ? words.loading : ''}
      </span>
      {shown && (
        <div aria-hidden="true">
          {[0, 1, 2, 3, 4].map((i) => (
            <div key={i} className="mail__block">
              <div />
              <div />
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
