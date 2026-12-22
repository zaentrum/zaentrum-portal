import { useEffect, useRef, useState } from 'react';
import { AppLayout, Icon, toast, Toaster } from '@nalet/design-system';
import { Users } from 'lucide-react';
import { useHref, useMatch, useNavigate } from 'react-router-dom';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { usePortalApi } from '../lib/api';
import type { Confirmation } from '../lib/confirm';
import { consoleViews, errorText, type createBody, type Filters, type InviteLink, type Person } from '../lib/people';
import { addWords, consoleWords, toastWords } from '../lib/peopleWords';
import { windowTitle } from '../lib/spaces';
import { PRODUCT } from '../lib/topBar';
import { AddPerson } from './AddPerson';
import { usePeopleData } from './data';
import { InviteLinkDialog } from './InviteLinkDialog';
import { PeopleList, personPath } from './PeopleList';
import { PersonPage, type ShowLink } from './PersonPage';
import './people.css';

// A question waiting for its answer.
type Pending = { confirmation: Confirmation; run: () => Promise<unknown> };

// The people console: the view people, a list of everyone with a filter bar,
// and each person's page. It runs inside the shell at /people; portal-api
// keeps the rules, whatever the console offers.
export function PeopleConsole() {
  const api = usePortalApi();
  const navigate = useNavigate();
  const data = usePeopleData();
  const [filters, setFilters] = useState<Filters>({ search: '', role: '', status: '' });
  const [adding, setAdding] = useState(false);
  const [pending, setPending] = useState<Pending | null>(null);
  const [shown, setShown] = useState<{ id: string; name: string; link: InviteLink } | null>(null);
  // Someone added for whom no invite link could be made.
  const [unsent, setUnsent] = useState<string | null>(null);

  const list = consoleViews[0];
  const href = useHref(list.path);
  const match = useMatch('/people/:id');
  // Only a list the portal keeps has pages for its people.
  const id = !data.doc || data.doc.mode === 'bundled' ? (match?.params.id ?? null) : null;
  const person = id ? data.doc?.people.find((p) => p.id === id) : undefined;

  const name = person?.displayName;
  useEffect(() => {
    // A person's name keeps its case.
    document.title = name ? `${name} · ${PRODUCT}` : windowTitle(PRODUCT, consoleWords.app);
    return () => {
      document.title = PRODUCT;
    };
  }, [name]);

  // Back on the list: what others changed meanwhile.
  const left = useRef(false);
  const { reload } = data;
  useEffect(() => {
    if (id) {
      left.current = true;
    } else if (left.current) {
      left.current = false;
      void reload();
    }
  }, [id, reload]);

  // A dialog that closes over a page that has changed under it (someone added,
  // someone deleted) has nowhere to give the focus back to: the page's heading
  // takes it.
  const content = useRef<HTMLDivElement>(null);
  const dialogUp = adding || !!pending || !!shown;
  const wasUp = useRef(false);
  useEffect(() => {
    const closed = wasUp.current && !dialogUp;
    wasUp.current = dialogUp;
    if (!closed || document.activeElement !== document.body) return;
    const heading = content.current?.querySelector('h1');
    heading?.setAttribute('tabindex', '-1');
    heading?.focus();
  }, [dialogUp]);

  // A refused question stays open, under portal-api's sentence.
  const ask = (confirmation: Confirmation, run: () => Promise<unknown>) =>
    setPending({
      confirmation,
      run: () =>
        run().catch((e) => {
          throw new Error(errorText(e));
        }),
    });

  const showLink: ShowLink = (link) => {
    setUnsent(null);
    setShown(link);
  };

  async function add(body: ReturnType<typeof createBody>) {
    const res = await api<{ person: Person; invite: InviteLink | null; note?: string }>('/people', {
      method: 'POST',
      body: JSON.stringify(body),
    });
    setAdding(false);
    data.put(res.person);
    navigate(personPath(res.person.id));
    toast(toastWords.added(res.person.displayName), { id: 'people' });
    if (res.invite) showLink({ id: res.person.id, name: res.person.displayName, link: res.invite });
    else setUnsent(res.person.id);
  }

  return (
    <div className="ppl">
      <AppLayout
        app={consoleWords.app}
        groups={[{ name: consoleWords.group, views: [{ href, name: list.name, icon: <Icon icon={Users} /> }] }]}
        current={href}
        inside={!!id}
        onNavigate={(e) => {
          e.preventDefault();
          navigate(list.path);
        }}
      >
        <div className="ppl-content" ref={content}>
          {id ? (
            <PersonPage key={id} data={data} id={id} ask={ask} showLink={showLink} note={unsent === id ? addWords.noInvite : undefined} />
          ) : (
            <PeopleList data={data} filters={filters} onFilters={setFilters} onAdd={() => setAdding(true)} />
          )}
        </div>
      </AppLayout>

      {adding && <AddPerson onClose={() => setAdding(false)} onAdd={add} />}
      {pending && <ConfirmDialog confirmation={pending.confirmation} onConfirm={pending.run} onClose={() => setPending(null)} />}
      {/* After a question has closed, so that the focus stays in this one. */}
      {shown && !pending && <InviteLinkDialog name={shown.name} link={shown.link} now={Date.now()} onClose={() => setShown(null)} />}
      <Toaster />
    </div>
  );
}
