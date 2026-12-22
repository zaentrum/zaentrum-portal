import { useEffect, useId, useRef, useState, type FormEvent } from 'react';
import { Banner, Button, EmptyState, Facts, Field, Heading, Input, MultiSelect, Select, Status, Switch, Tabs, toast } from '@nalet/design-system';
import { flushSync } from 'react-dom';
import { useAuth } from 'react-oidc-context';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { usePortalApi } from '../lib/api';
import type { Confirmation } from '../lib/confirm';
import {
  accountOf,
  accountSave,
  accountTrim,
  accountUnsaved,
  addressRefusal,
  carriedRights,
  deleteQuestion,
  draftAfterSave,
  emailProblem,
  errorText,
  inviteQuestion,
  lastAdmin,
  librariesOf,
  librariesShown,
  nameProblem,
  NO_LIMITS,
  offReason,
  ratingOf,
  refusalCode,
  rightsOf,
  rightsPatch,
  rightsSave,
  rightsTrim,
  rightsUnsaved,
  stillOver,
  switchOffQuestion,
  tokenMinutes,
  typedSince,
  under,
  type AccountDraft,
  type InviteLink,
  type Library,
  type LimitName,
  type Patch,
  type Person,
  type RightsDraft,
} from '../lib/people';
import { cellWords, emailWords, personWords, rightsWords, stateWords, toastWords } from '../lib/peopleWords';
import type { PeopleData } from './data';
import { dropLink, formsOf, linkAsked, setForms, useForms, type FormState } from './drafts';
import { useLeftOut } from './limits';
import { CouldntLoad, EnabledStatus, Loading, RoleBadges } from './parts';
import { SecurityTab } from './SecurityTab';
import { useFocusBack } from './useFocusBack';

// mailTo: the person's address, where the question offers to mail a link to it.
export type Ask = (confirmation: Confirmation, run: (send: boolean) => Promise<unknown>, mailTo?: string) => void;
export type ShowLink = (shown: { id: string; name: string; link: InviteLink }) => void;

type Tab = 'account' | 'rights' | 'security';
const TABS: Tab[] = ['account', 'rights', 'security'];

// The person's page: their name, what they are, the actions, and three tabs.
export function PersonPage({ data, id, ask, showLink, note }: { data: PeopleData; id: string; ask: Ask; showLink: ShowLink; note?: string }) {
  const navigate = useNavigate();
  const { doc, failure } = data;
  if (!doc) return <div className="ppl-person">{failure ? <CouldntLoad failure={failure} onTryAgain={() => void data.reload()} /> : <Loading shape="person" />}</div>;
  const person = doc.people.find((p) => p.id === id);
  if (!person) {
    return (
      <div className="ppl-person">
        <EmptyState illustration="unknown" title={stateWords.gone} headingLevel={2} actions={<Button onClick={() => navigate('/people')}>{stateWords.back}</Button>} />
      </div>
    );
  }
  return <Page data={data} p={person} ask={ask} showLink={showLink} note={note} />;
}

function Page({ data, p, ask, showLink, note }: { data: PeopleData; p: Person; ask: Ask; showLink: ShowLink; note?: string }) {
  const api = usePortalApi();
  const navigate = useNavigate();
  const [params, setParams] = useSearchParams();
  const tab: Tab = TABS.find((t) => t === params.get('tab')) ?? 'account';
  const who = useAuth().user?.profile.sub ?? '';
  // An action that was refused.
  const [refused, setRefused] = useState<string | null>(null);
  const [switching, setSwitching] = useState(false);
  const ids = useId();

  const doc = data.doc!;
  const inviteDays = doc.inviteDays || 7;
  const managed = p.managed === 'keycloak';
  const path = `/people/${encodeURIComponent(p.id)}`;
  const last = lastAdmin(doc.people, p);

  const patch = (body: Patch) => api<Person>(path, { method: 'PATCH', body: JSON.stringify(body) });
  const save = async (body: Patch) => {
    const next = await patch(body);
    data.put(next);
    return next;
  };
  // Both forms are held here, whichever tab is open.
  const account = useForm(who, p, 'account', save, data.reload);
  const rights = useForm(who, p, 'rights', save, data.reload);

  // What is kept may have changed: the drafts keep their differences from it,
  // where they were typed over values that still stand.
  const back = useRef(true);
  useEffect(() => {
    account.settle(back.current);
    rights.settle(back.current);
    back.current = false;
  }, [p]);

  // Another person's page: their name takes the focus.
  const page = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (document.querySelector('[role="dialog"]')) return;
    const heading = page.current?.querySelector('h1');
    heading?.setAttribute('tabindex', '-1');
    heading?.focus();
  }, []);

  // switch: off asks first, on runs at once.
  async function setEnabled(enabled: boolean) {
    setRefused(null);
    try {
      data.put(await patch({ enabled }));
    } catch (e) {
      // What stands now, whatever was not done.
      await data.reload();
      throw e;
    }
    toast(enabled ? toastWords.switchedOn(p.displayName) : toastWords.switchedOff(p.displayName), { id: 'people' });
  }

  const switchButton = useRef<HTMLButtonElement>(null);
  useFocusBack(switching, switchButton);
  function onSwitch() {
    if (p.enabled) {
      ask(switchOffQuestion(p, last), () => setEnabled(false));
      return;
    }
    setSwitching(true);
    setEnabled(true)
      .catch((e) => setRefused(errorText(e)))
      .finally(() => setSwitching(false));
  }

  // Whether this page is still the one shown: an answer that comes after it was
  // left moves the admin nowhere.
  const here = useRef(true);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);

  function onDelete() {
    ask(deleteQuestion(p, doc.deletesData, last), async () => {
      try {
        await api(path, { method: 'DELETE' });
      } catch (e) {
        await data.reload();
        throw e;
      }
      if (here.current) navigate('/people');
      data.drop(p.id);
      // A link that waited for them opens nothing any more.
      dropLink(who, p.id);
      toast(toastWords.deleted(p.displayName), { id: 'people' });
    });
  }

  function onInvite() {
    ask(
      inviteQuestion(p, inviteDays),
      async (send) => {
        const stillTheirs = linkAsked(who);
        const link = await api<InviteLink>(`${path}/invite`, { method: 'POST', ...(send ? { body: JSON.stringify({ send }) } : {}) });
        if (stillTheirs(p.id)) showLink({ id: p.id, name: p.displayName, link });
        void data.reload();
      },
      p.email,
    );
  }

  const reasons = {
    invite: offReason(p, 'invite'),
    switch: offReason(p, 'switch'),
    delete: offReason(p, 'delete'),
  };
  const bannerId = `${ids}-identity`;
  const reasonId = (action: 'invite' | 'switch' | 'delete') => `${ids}-off-${action}`;
  // What describes a button that is off: the banner for an account of the
  // identity provider's, else the reason under the actions.
  const describedBy = (action: 'invite' | 'switch' | 'delete') => (!reasons[action] ? undefined : managed ? bannerId : reasonId(action));
  const switchLabel = p.enabled ? personWords.switchOff : personWords.switchOn;
  const off = !managed
    ? (
        [
          ['invite', personWords.newInvite],
          ['switch', switchLabel],
          ['delete', personWords.delete],
        ] as const
      ).filter(([action]) => reasons[action])
    : [];

  const invite = (
    <Button disabled={!!reasons.invite} aria-describedby={describedBy('invite')} onClick={onInvite}>
      {personWords.newInvite}
    </Button>
  );

  return (
    <div className="ppl-person" ref={page}>
      <header className="ppl-head">
        <Heading level={1} className="ppl-head__name">
          {p.displayName}
        </Heading>
        <div className="ppl-head__facts">
          <span className="ppl-mono">{p.username}</span>
          <RoleBadges p={p} />
          <EnabledStatus p={p} />
        </div>
        <div className="ppl-head__actions">
          {invite}
          <Button ref={switchButton} disabled={!!reasons.switch} loading={switching} aria-describedby={describedBy('switch')} onClick={onSwitch}>
            {switchLabel}
          </Button>
          <Button variant="danger" disabled={!!reasons.delete} aria-describedby={describedBy('delete')} onClick={onDelete}>
            {personWords.delete}
          </Button>
        </div>
        {off.length > 0 && (
          <Facts
            className="ppl-off"
            items={off.map(([action, name]) => ({ id: action, name, value: <span id={reasonId(action)}>{reasons[action]}</span> }))}
          />
        )}
      </header>

      {managed && (
        <Banner state="information" id={bannerId}>
          {stateWords.identityAdmin}
        </Banner>
      )}
      {note && <Banner state="warning">{note}</Banner>}
      {refused && <Banner state="error">{refused}</Banner>}

      <Tabs
        className="ppl-tabs"
        items={TABS.map((t) => ({ value: t, label: personWords[t] }))}
        value={tab}
        onChange={(t) => setParams(t === 'account' ? {} : { tab: t }, { replace: true })}
      />
      <div role="tabpanel" aria-label={personWords[tab]} className="ppl-panel">
        {/* Choosing admin empties the rights at once. */}
        {/* Each form is told of a save of the other that is under way. */}
        {tab === 'account' && <AccountForm p={p} form={account} busy={!!rights.sent} onAdmin={rights.clear} />}
        {tab === 'rights' && (
          <RightsForm p={p} libraries={doc.libraries} askAgain={data.reload} form={rights} busy={!!account.sent} choosingAdmin={p.role !== 'admin' && account.draft.role === 'admin'} />
        )}
        {tab === 'security' && <SecurityTab p={p} path={path} reload={data.reload} ask={ask} invite={invite} />}
      </div>
    </div>
  );
}

type Drafts = { account: AccountDraft; rights: RightsDraft };
const KINDS: { [N in keyof Drafts]: { kept: (p: Person) => Drafts[N]; trim: (p: Person, d: Partial<Drafts[N]>) => Partial<Drafts[N]> } } = {
  account: { kept: accountOf, trim: accountTrim },
  rights: { kept: rightsOf, trim: rightsTrim },
};

// useForm is one of the two forms: its draft, and its saving. A save asks
// nothing, and says after it what was done; a refused one keeps what was
// typed, under why.
function useForm<N extends keyof Drafts>(who: string, p: Person, name: N, save: (body: Patch) => Promise<Person>, reload: PeopleData['reload']) {
  type D = Drafts[N];
  const state = useForms(who, p.id)[name] as FormState<D>;
  const { kept, trim } = KINDS[name];
  const now = () => formsOf(who, p.id)[name] as FormState<D>;
  const set = (change: Partial<FormState<D>>, person?: Person) =>
    setForms(who, p.id, { ...(person ? { person } : {}), [name]: { ...now(), ...change } });
  // The person as the page shows them now, for what runs after a save.
  const latest = useRef(p);
  latest.current = p;
  // The draft beside what is kept: its differences and, while a save is under
  // way, what that carries, so that typing it back counts as a change.
  const beside = (person: Person, draft: Partial<D>, sent: Partial<D> | null) => {
    const next: Partial<D> = { ...trim(person, draft), ...(sent ? under<Partial<D>>(draft, sent) : {}) };
    return { draft: next, over: under(kept(person), next) };
  };

  return {
    ...state,
    type(d: Partial<D>) {
      set(beside(p, { ...now().draft, ...d }, now().sent), p);
    },
    clear() {
      set({ draft: {}, over: {}, error: null, tried: false, refused: null }, p);
    },
    press() {
      set({ tried: true }, p);
    },
    settle(back: boolean) {
      const cur = now();
      // A value typed over one that has since been read anew is let go, unless a
      // save of the form is under way.
      const draft = cur.sent ? cur.draft : stillOver(kept(p), cur.draft, cur.over);
      const next = beside(p, draft, cur.sent);
      set({ ...next, ...(back && Object.keys(next.draft).length === 0 ? { error: null, tried: false, refused: null } : {}) }, p);
    },
    // carried: what of the draft body was made from, where not all of it was;
    // the rest stays typed.
    async run(body: Patch, carried?: Partial<D>) {
      if (now().sent) return;
      set({ error: null, refused: null });
      if (Object.keys(body).length === 0) {
        toast(toastWords.nothing, { id: 'people' });
        return;
      }
      const sent = carried ?? now().draft;
      set({ sent });
      try {
        const saved = await save(body);
        // What was typed while it ran stays, and what was held back: not the
        // libraries, where their list is another than the one typed over.
        const left = typedSince(now().draft, sent);
        set({ ...beside(saved, 'libraries' in sent ? left : draftAfterSave<D>(left, p, saved), null), sent: null, tried: false }, saved);
        toast(toastWords.saved, { id: 'people' });
      } catch (e) {
        // A refused address is its field's error, anything else the form's.
        const why = body.email ? addressRefusal(e) : null;
        set(why ? { refused: { email: body.email!, why } } : { error: errorText(e) });
        // A change may have stopped part way: show what stands now.
        const stands = (await reload())?.people.find((o) => o.id === p.id) ?? latest.current;
        // A role left to send was chosen for the one they had. Where they have
        // another by now, and not the chosen one, it is let go.
        const draft: Partial<D> & Partial<AccountDraft> = { ...draftAfterSave<D>(now().draft, p, stands, refusalCode(e)) };
        if (stands.role !== p.role && draft.role !== stands.role) delete draft.role;
        set({ ...beside(stands, draft, null), sent: null }, stands);
      }
    },
  };
}

type Form<N extends keyof Drafts> = ReturnType<typeof useForm<N>>;

function Footer({ unsaved, saving, onCancel }: { unsaved: boolean; saving: boolean; onCancel: () => void }) {
  const submit = useRef<HTMLButtonElement>(null);
  useFocusBack(saving, submit);
  return (
    <div className="ppl-footer">
      <span className="ppl-footer__unsaved" role="status">
        {unsaved ? personWords.unsaved : ''}
      </span>
      <Button type="button" variant="ghost" onClick={onCancel}>
        {personWords.cancel}
      </Button>
      <Button ref={submit} type="submit" variant="primary" loading={saving}>
        {personWords.save}
      </Button>
    </div>
  );
}

function AccountForm({ p, form, busy, onAdmin }: { p: Person; form: Form<'account'>; busy: boolean; onAdmin: () => void }) {
  const off = p.managed === 'keycloak';
  const leftOut = useLeftOut();
  const body = () => (off ? {} : accountSave(p, form.draft, busy, leftOut));
  // Nothing to send until the other tab's save is answered: the button waits.
  const held = body() === null;
  const values = { ...accountOf(p), ...form.draft };
  const problem = form.tried ? nameProblem(values.displayName) : null;
  // An address is checked where it was changed: one kept that the page would
  // not take, set at the identity provider, holds up no other change.
  const address = values.email.trim();
  const addressTyped = !off && address !== (p.email ?? '');
  const addressWrong = addressTyped ? emailProblem(address) : null;
  const refusedWhy = addressTyped && form.refused?.email === address ? form.refused.why : null;
  const name = useRef<HTMLInputElement>(null);
  const email = useRef<HTMLInputElement>(null);
  // A save that was answered with a refusal of the address: its field takes
  // the focus, and is read with why.
  const refusal = useRef(form.refused);
  useEffect(() => {
    if (form.refused && form.refused !== refusal.current) email.current?.focus();
    refusal.current = form.refused;
  }, [form.refused]);

  function submit(e: FormEvent) {
    e.preventDefault();
    // Drawn first, so that the field is read with why it is not taken.
    flushSync(form.press);
    const first = !off && nameProblem(values.displayName) ? name : addressWrong ? email : null;
    if (first) {
      first.current?.focus();
      return;
    }
    const sends = body();
    if (sends) void form.run(sends);
  }

  return (
    <form className="ppl-form" onSubmit={submit} noValidate>
      {form.error && <Banner state="error">{form.error}</Banner>}
      <Field label={personWords.name} error={problem ?? undefined}>
        <Input
          ref={name}
          value={values.displayName}
          disabled={off}
          onChange={(e) => form.type({ displayName: e.target.value })}
          // Spaces around the kept name are no change.
          onBlur={() => values.displayName.trim() === p.displayName && form.type({ displayName: p.displayName })}
        />
      </Field>
      <Field label={personWords.username}>
        <Input value={p.username} readOnly disabled={off} spellCheck={false} />
      </Field>
      <Field label={emailWords.label} hint={emailWords.hint} error={(form.tried ? addressWrong : null) ?? refusedWhy ?? undefined}>
        <Input
          ref={email}
          value={values.email}
          disabled={off}
          inputMode="email"
          spellCheck={false}
          autoCapitalize="none"
          autoComplete="off"
          onChange={(e) => form.type({ email: e.target.value })}
          // Spaces around the kept address are no change.
          onBlur={() => address === (p.email ?? '') && form.type({ email: p.email ?? '' })}
        />
      </Field>
      <Field label={personWords.role} hint={p.self && !off ? offReason(p, 'role') : undefined}>
        <Select
          value={values.role}
          disabled={!!offReason(p, 'role')}
          onChange={(e) => {
            const role = e.target.value as AccountDraft['role'];
            form.type({ role });
            if (role === 'admin' && p.role !== 'admin') onAdmin();
          }}
          options={[
            { value: 'user', label: personWords.roleUser },
            { value: 'admin', label: personWords.roleAdmin },
          ]}
        />
      </Field>
      <Footer unsaved={accountUnsaved(p, form.draft)} saving={!!form.sent || held} onCancel={form.clear} />
    </form>
  );
}

const HEIGHTS = [2160, 1080, 720, 480];
const STREAMS = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10];

function RightsForm({
  p,
  libraries,
  askAgain,
  form,
  busy,
  choosingAdmin,
}: {
  p: Person;
  libraries: Library[] | null;
  askAgain: PeopleData['reload'];
  form: Form<'rights'>;
  busy: boolean;
  choosingAdmin: boolean;
}) {
  const ids = useId();
  const auth = useAuth();
  // A limit nothing holds a person to has no field, so it is never drafted and
  // a save leaves what the account has of it as it is.
  const leftOut = useLeftOut();
  const offered = (limit: LimitName) => !leftOut.includes(limit);
  const admin = p.role === 'admin' || choosingAdmin;
  const off = admin || p.managed === 'keycloak';
  // Fields that are off show what is kept, not what was typed before: for an
  // admin, what the account still holds. An admin being made has none of it.
  const values = choosingAdmin ? NO_LIMITS : off ? rightsOf(p) : { ...rightsOf(p), ...form.draft };
  // A catalog that did not say its libraries: the field is off, what was typed
  // into it stays, and a save carries the rest.
  const listed = libraries !== null;
  const carried = () => carriedRights(p, form.draft, listed);
  const body = () => rightsSave(p, carried(), off, busy, leftOut);
  // Nothing to send until the other tab's save is answered: the button waits.
  const held = body() === null;
  const problem = form.tried && !off ? ratingOf(values.maxRating).problem : null;
  const rating = useRef<HTMLInputElement>(null);

  const { options, unknown } = librariesOf(libraries, p.libraries, values.libraries);
  // A list typed and not kept. Every library is sent without the catalog.
  const unsavedLibraries = !off && !!rightsPatch(p, form.draft).libraries;
  // try again, and the focus to the field once the catalog answered.
  const librariesGroup = useRef<HTMLDivElement>(null);
  const [asking, setAsking] = useState(false);
  const askButton = useRef<HTMLButtonElement>(null);
  useFocusBack(asking, askButton);
  // Set by an answer with a list. The field is on only once the page has that
  // list, so the focus moves after it is drawn.
  const [answered, setAnswered] = useState(false);
  useEffect(() => {
    if (!answered) return;
    setAnswered(false);
    if (document.activeElement === document.body) librariesGroup.current?.querySelector('button')?.focus();
  }, [answered]);
  async function onAskAgain() {
    setAsking(true);
    const doc = await askAgain();
    setAsking(false);
    if (doc?.libraries) setAnswered(true);
  }

  function submit(e: FormEvent) {
    e.preventDefault();
    flushSync(form.press);
    if (!off && ratingOf(values.maxRating).problem) {
      rating.current?.focus();
      return;
    }
    const sends = body();
    if (sends) void form.run(sends, carried());
  }
  // A cap typed another way, "06" for 6, is no change.
  function leftRating() {
    const { cap, problem } = ratingOf(values.maxRating);
    if (!off && !problem && cap === p.maxRating) form.type({ maxRating: rightsOf(p).maxRating });
  }

  return (
    <form className="ppl-form" onSubmit={submit} noValidate>
      {form.error && <Banner state="error">{form.error}</Banner>}
      {admin && <Banner state="information">{stateWords.adminNoLimits}</Banner>}
      {offered('libraries') && librariesShown(p, form.draft.libraries, libraries) && (
        <div ref={librariesGroup} className="nc-field ppl-libraries" role="group" aria-labelledby={`${ids}-libraries-label`} aria-describedby={`${ids}-libraries`}>
          <span className="nc-field__label" id={`${ids}-libraries-label`}>
            {rightsWords.libraries}
          </span>
          <MultiSelect
            label={rightsWords.libraries}
            emptyText={rightsWords.everyLibrary}
            options={options}
            value={values.libraries}
            disabled={off || !listed}
            onChange={(next) => form.type({ libraries: next })}
          />
          {!listed && (
            <div className="ppl-silent">
              <span role="status">
                <Status state="warning" text={unsavedLibraries ? rightsWords.librariesNotSaved : rightsWords.catalogSilent} />
              </span>
              <Button ref={askButton} type="button" variant="ghost" loading={asking} onClick={() => void onAskAgain()}>
                {stateWords.tryAgain}
              </Button>
            </div>
          )}
          {unknown.length > 0 && <Facts className="ppl-unknown" items={[{ id: 'unknown', name: rightsWords.notInCatalog, value: <span className="ppl-mono">{unknown.join(', ')}</span> }]} />}
          <p className="ppl-hinttext" id={`${ids}-libraries`}>
            {rightsWords.librariesHint}
          </p>
        </div>
      )}
      {offered('maxRating') && (
        <Field label={rightsWords.rating} error={problem ?? undefined}>
          <Input ref={rating} inputMode="numeric" value={values.maxRating} disabled={off} onChange={(e) => form.type({ maxRating: e.target.value })} onBlur={leftRating} />
        </Field>
      )}
      {offered('downloads') && (
        <Field label={rightsWords.downloads} hint={rightsWords.downloadsHint}>
          <Switch checked={values.downloads} disabled={off} onChange={(e) => form.type({ downloads: e.target.checked })} />
        </Field>
      )}
      {offered('maxHeight') && (
        <Field label={rightsWords.quality} hint={rightsWords.qualityHint}>
          <Select
            value={values.maxHeight}
            disabled={off}
            onChange={(e) => form.type({ maxHeight: e.target.value })}
            options={[{ value: '', label: rightsWords.noLimit }, ...HEIGHTS.map((h) => ({ value: String(h), label: cellWords.quality[h] }))]}
          />
        </Field>
      )}
      {offered('maxStreams') && (
        <Field label={rightsWords.streams} hint={rightsWords.streamsHint}>
          <Select
            value={values.maxStreams}
            disabled={off}
            onChange={(e) => form.type({ maxStreams: e.target.value })}
            options={[{ value: '', label: rightsWords.noLimit }, ...STREAMS.map((n) => ({ value: String(n), label: String(n) }))]}
          />
        </Field>
      )}
      <p className="ppl-hinttext">{rightsWords.change(tokenMinutes(auth.user?.access_token))}</p>
      <Footer unsaved={!off && rightsUnsaved(p, form.draft)} saving={!!form.sent || held} onCancel={form.clear} />
    </form>
  );
}
