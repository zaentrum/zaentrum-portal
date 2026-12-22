import { useId, useState, type FormEvent } from 'react';
import { Banner, Button, EmptyState, Facts, Field, Heading, Input, MultiSelect, Select, Switch, Tabs, toast } from '@nalet/design-system';
import { useAuth } from 'react-oidc-context';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { usePortalApi } from '../lib/api';
import type { Confirmation } from '../lib/confirm';
import {
  accountOf,
  accountPatch,
  deleteQuestion,
  errorText,
  inviteQuestion,
  lastAdmin,
  nameProblem,
  offReason,
  ratingOf,
  rightsOf,
  rightsPatch,
  switchOffQuestion,
  tokenMinutes,
  type AccountDraft,
  type InviteLink,
  type Library,
  type LimitName,
  type Patch,
  type Person,
  type RightsDraft,
} from '../lib/people';
import { cellWords, personWords, rightsWords, securityWords, stateWords, toastWords } from '../lib/peopleWords';
import type { PeopleData } from './data';
import { useLeftOut } from './limits';
import { CouldntLoad, EnabledStatus, Loading, RoleBadges } from './parts';

export type Ask = (confirmation: Confirmation, run: () => Promise<unknown>) => void;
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
  // What was typed and not yet kept; a field not in it follows what is kept.
  const [account, setAccount] = useState<Partial<AccountDraft>>({});
  const [rights, setRights] = useState<Partial<RightsDraft>>({});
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

  function onDelete() {
    ask(deleteQuestion(p, doc.deletesData, last), async () => {
      try {
        await api(path, { method: 'DELETE' });
      } catch (e) {
        await data.reload();
        throw e;
      }
      navigate('/people');
      data.drop(p.id);
      toast(toastWords.deleted(p.displayName), { id: 'people' });
    });
  }

  function onInvite() {
    ask(inviteQuestion(p, inviteDays), async () => {
      const link = await api<InviteLink>(`${path}/invite`, { method: 'POST' });
      showLink({ id: p.id, name: p.displayName, link });
      void data.reload();
    });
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
    <div className="ppl-person">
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
          <Button disabled={!!reasons.switch} loading={switching} aria-describedby={describedBy('switch')} onClick={onSwitch}>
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
        {tab === 'account' && (
          <AccountForm
            p={p}
            draft={account}
            onDraft={setAccount}
            save={async (body) => {
              data.put(await patch(body));
              setAccount({});
              // Choosing admin empties the rights: what was typed there too.
              if (body.role === 'admin') setRights({});
            }}
            reload={data.reload}
          />
        )}
        {tab === 'rights' && (
          <RightsForm
            p={p}
            libraries={doc.libraries}
            draft={rights}
            onDraft={setRights}
            save={async (body) => {
              data.put(await patch(body));
              setRights({});
            }}
            reload={data.reload}
          />
        )}
        {tab === 'security' && (
          <section aria-labelledby={`${ids}-password`} className="ppl-section">
            <h2 id={`${ids}-password`} className="ppl-section__title">
              {securityWords.password}
            </h2>
            <p className="ppl-text">{securityWords.passwordText(p.displayName)}</p>
            <div>{invite}</div>
          </section>
        )}
      </div>
    </div>
  );
}

// useSave is a form's footer: a save asks nothing, and says after it what was
// done; a refused one keeps what was typed, under why.
function useSave(reload: () => Promise<void>) {
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string | null>(null);
  async function run(body: Patch, save: (body: Patch) => Promise<void>) {
    if (saving) return;
    setError(null);
    if (Object.keys(body).length === 0) {
      toast(toastWords.nothing, { id: 'people' });
      return;
    }
    setSaving(true);
    try {
      await save(body);
      toast(toastWords.saved, { id: 'people' });
    } catch (e) {
      setError(errorText(e));
      // A change may have stopped part way: show what stands now.
      await reload();
    } finally {
      setSaving(false);
    }
  }
  return { saving, error, setError, run };
}

function Footer({ unsaved, saving, onCancel }: { unsaved: boolean; saving: boolean; onCancel: () => void }) {
  return (
    <div className="ppl-footer">
      <span className="ppl-footer__unsaved" role="status">
        {unsaved ? personWords.unsaved : ''}
      </span>
      <Button type="button" variant="ghost" onClick={onCancel}>
        {personWords.cancel}
      </Button>
      <Button type="submit" variant="primary" loading={saving}>
        {personWords.save}
      </Button>
    </div>
  );
}

function AccountForm({
  p,
  draft,
  onDraft,
  save,
  reload,
}: {
  p: Person;
  draft: Partial<AccountDraft>;
  onDraft: (d: Partial<AccountDraft>) => void;
  save: (body: Patch) => Promise<void>;
  reload: () => Promise<void>;
}) {
  const form = useSave(reload);
  const [tried, setTried] = useState(false);
  const off = p.managed === 'keycloak';
  const values = { ...accountOf(p), ...draft };
  const problem = tried ? nameProblem(values.displayName) : null;

  function submit(e: FormEvent) {
    e.preventDefault();
    setTried(true);
    if (!off && nameProblem(values.displayName)) return;
    void form.run(off ? {} : accountPatch(p, draft), save);
  }
  function cancel() {
    onDraft({});
    setTried(false);
    form.setError(null);
  }

  return (
    <form className="ppl-form" onSubmit={submit} noValidate>
      {form.error && <Banner state="error">{form.error}</Banner>}
      <Field label={personWords.name} error={problem ?? undefined}>
        <Input value={values.displayName} disabled={off} onChange={(e) => onDraft({ ...draft, displayName: e.target.value })} />
      </Field>
      <Field label={personWords.username}>
        <Input value={p.username} readOnly disabled={off} spellCheck={false} />
      </Field>
      <Field label={personWords.role} hint={p.self && !off ? offReason(p, 'role') : undefined}>
        <Select
          value={values.role}
          disabled={!!offReason(p, 'role')}
          onChange={(e) => onDraft({ ...draft, role: e.target.value as AccountDraft['role'] })}
          options={[
            { value: 'user', label: personWords.roleUser },
            { value: 'admin', label: personWords.roleAdmin },
          ]}
        />
      </Field>
      <Footer unsaved={Object.keys(accountPatch(p, draft)).length > 0} saving={form.saving} onCancel={cancel} />
    </form>
  );
}

const HEIGHTS = [2160, 1080, 720, 480];
const STREAMS = [1, 2, 3, 4, 5, 6, 7, 8, 9, 10];

function RightsForm({
  p,
  libraries,
  draft,
  onDraft,
  save,
  reload,
}: {
  p: Person;
  libraries: Library[] | null;
  draft: Partial<RightsDraft>;
  onDraft: (d: Partial<RightsDraft>) => void;
  save: (body: Patch) => Promise<void>;
  reload: () => Promise<void>;
}) {
  const form = useSave(reload);
  const [tried, setTried] = useState(false);
  const ids = useId();
  const auth = useAuth();
  // A limit nothing holds a person to has no field, so it is never drafted and
  // a save leaves what the account has of it as it is.
  const leftOut = useLeftOut();
  const offered = (limit: LimitName) => !leftOut.includes(limit);
  const admin = p.role === 'admin';
  const off = admin || p.managed === 'keycloak';
  // Fields that are off show what is kept, not what was typed before.
  const values = off ? rightsOf(p) : { ...rightsOf(p), ...draft };
  const problem = tried && !off ? ratingOf(values.maxRating).problem : null;
  const set = (d: Partial<RightsDraft>) => onDraft({ ...draft, ...d });

  // A library the account names and the catalog no longer does can still be
  // taken out.
  const known = libraries ?? [];
  const options = [
    ...known.map((l) => ({ value: l.id, label: l.name })),
    ...values.libraries.filter((id) => !known.some((l) => l.id === id)).map((id) => ({ value: id, label: id })),
  ];

  function submit(e: FormEvent) {
    e.preventDefault();
    setTried(true);
    if (!off && ratingOf(values.maxRating).problem) return;
    void form.run(off ? {} : rightsPatch(p, draft), save);
  }
  function cancel() {
    onDraft({});
    setTried(false);
    form.setError(null);
  }

  return (
    <form className="ppl-form" onSubmit={submit} noValidate>
      {form.error && <Banner state="error">{form.error}</Banner>}
      {admin && <Banner state="information">{stateWords.adminNoLimits}</Banner>}
      {offered('libraries') && known.length > 1 && (
        <div className="ppl-libraries" role="group" aria-label={rightsWords.libraries} aria-describedby={`${ids}-libraries`}>
          <MultiSelect
            label={rightsWords.libraries}
            emptyText={rightsWords.everyLibrary}
            options={options}
            value={values.libraries}
            disabled={off}
            onChange={(next) => set({ libraries: next })}
          />
          <p className="ppl-hinttext" id={`${ids}-libraries`}>
            {rightsWords.librariesHint}
          </p>
        </div>
      )}
      {offered('maxRating') && (
        <Field label={rightsWords.rating} hint={rightsWords.ratingHint} error={problem ?? undefined}>
          <Input inputMode="numeric" value={values.maxRating} disabled={off} onChange={(e) => set({ maxRating: e.target.value })} />
        </Field>
      )}
      {offered('downloads') && (
        <Field label={rightsWords.downloads} hint={rightsWords.downloadsHint}>
          <Switch checked={values.downloads} disabled={off} onChange={(e) => set({ downloads: e.target.checked })} />
        </Field>
      )}
      {offered('maxHeight') && (
        <Field label={rightsWords.quality} hint={rightsWords.qualityHint}>
          <Select
            value={values.maxHeight}
            disabled={off}
            onChange={(e) => set({ maxHeight: e.target.value })}
            options={[{ value: '', label: rightsWords.noLimit }, ...HEIGHTS.map((h) => ({ value: String(h), label: cellWords.quality[h] }))]}
          />
        </Field>
      )}
      {offered('maxStreams') && (
        <Field label={rightsWords.streams} hint={rightsWords.streamsHint}>
          <Select
            value={values.maxStreams}
            disabled={off}
            onChange={(e) => set({ maxStreams: e.target.value })}
            options={[{ value: '', label: rightsWords.noLimit }, ...STREAMS.map((n) => ({ value: String(n), label: String(n) }))]}
          />
        </Field>
      )}
      <p className="ppl-hinttext">{rightsWords.change(tokenMinutes(auth.user?.access_token))}</p>
      {/* A cap that is not an age is typed and not kept, too. */}
      <Footer unsaved={!off && (Object.keys(rightsPatch(p, draft)).length > 0 || !!ratingOf(values.maxRating).problem)} saving={form.saving} onCancel={cancel} />
    </form>
  );
}
