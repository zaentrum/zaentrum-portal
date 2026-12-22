import { useEffect, useRef, useState } from 'react';
import { AppLayout, Icon, toast, Toaster } from '@nalet/design-system';
import { Users } from 'lucide-react';
import { useAuth } from 'react-oidc-context';
import { useHref, useMatch, useNavigate } from 'react-router-dom';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { usePortalApi } from '../lib/api';
import type { Confirmation } from '../lib/confirm';
import { consoleViews, errorText, linkMail, offersMail, type createBody, type Filters, type InviteLink, type InviteMail, type Person } from '../lib/people';
import { addWords, consoleWords, linkWords, toastWords } from '../lib/peopleWords';
import { windowTitle } from '../lib/spaces';
import { PRODUCT } from '../lib/topBar';
import { AddPerson } from './AddPerson';
import { usePeopleData } from './data';
import { dropLink, forget, keepLink, linkAsked, useLink } from './drafts';
import { InviteLinkDialog } from './InviteLinkDialog';
import { PeopleList, personPath } from './PeopleList';
import { PersonPage, type Ask, type ShowLink } from './PersonPage';
import { useMailReach } from './useMailReach';
import './people.css';

// A question waiting for its answer. mailTo: the address the person has, where
// the question is one for a link that could be mailed to it.
type Pending = { confirmation: Confirmation; run: (send: boolean) => Promise<unknown>; mailTo?: string };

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

  const list = consoleViews[0];
  const href = useHref(list.path);
  const match = useMatch('/people/:id');
  // Only a list the portal keeps has pages for its people.
  const id = !data.doc || data.doc.mode === 'bundled' ? (match?.params.id ?? null) : null;
  const person = id ? data.doc?.people.find((p) => p.id === id) : undefined;

  // Another page, by a link or by back and forward: a dialog belongs to the
  // page it was opened on. The link add person leads to is on its own page.
  const open = useRef(id);
  open.current = id;
  useEffect(() => {
    setAdding(false);
    setPending(null);
    setShown((cur) => (cur?.id === id ? cur : null));
  }, [id]);

  // What was typed for someone who is gone, or by someone else, is let go, and
  // so is a link that waited for them. Only a list the portal keeps says who is
  // there: any other comes empty.
  const who = useAuth().user?.profile.sub ?? '';
  useEffect(() => {
    if (data.doc?.mode === 'bundled') forget(who, data.doc.people.map((p) => p.id));
  }, [who, data.doc]);

  // Another user signed in without a reload: the console's dialogs were the
  // one before's, and so is what they still wait for.
  const signedIn = useRef(who);
  useEffect(() => {
    if (!who) return;
    if (signedIn.current && signedIn.current !== who) {
      setAdding(false);
      setPending(null);
      setShown(null);
    }
    signedIn.current = who;
  }, [who]);

  // A link that waited for this person to be opened, or the word that none
  // could be made. It stays until done closes it.
  const waiting = useLink(who, person ? id : null);
  const offered = shown ?? (person && waiting ? { id: person.id, name: person.displayName, link: waiting } : null);

  // Whether the console is still there to take an answer in, and which add
  // dialog is the open one: what it asked is answered to whoever stayed.
  const here = useRef(true);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);
  const visit = useRef(0);
  useEffect(
    () => () => {
      visit.current++;
    },
    [adding],
  );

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
  const dialogUp = adding || !!pending || !!offered;
  const wasUp = useRef(false);
  useEffect(() => {
    const closed = wasUp.current && !dialogUp;
    wasUp.current = dialogUp;
    if (!closed || document.activeElement !== document.body) return;
    const heading = content.current?.querySelector('h1');
    heading?.setAttribute('tabindex', '-1');
    heading?.focus();
  }, [dialogUp]);

  const reach = useMailReach(adding || !!pending);

  // A refused question stays open, under portal-api's sentence.
  const ask: Ask = (confirmation, run, mailTo) =>
    setPending({
      confirmation,
      mailTo,
      run: (send) =>
        run(send).catch((e) => {
          throw new Error(errorText(e));
        }),
    });

  // A link that arrives after its page was left waits for it.
  const showLink: ShowLink = (link) => {
    if (!here.current || who !== signedIn.current || open.current !== link.id) return keepLink(who, link.id, link.link);
    dropLink(who, link.id);
    setShown(link);
  };

  async function add(body: ReturnType<typeof createBody>) {
    const mine = visit.current;
    const stillTheirs = linkAsked(who);
    const res = await api<{ person: Person; invite: InviteLink | null; note?: string } & InviteMail>('/people', {
      method: 'POST',
      body: JSON.stringify(body),
    });
    const { id: added, displayName, email } = res.person;
    // The link with what became of its mail, so that both wait together.
    const invite = res.invite && { ...res.invite, mail: res.mail, mailError: res.mailError, email };
    const stayed = mine === visit.current;
    data.put(res.person);
    toast(toastWords.added(displayName), { id: 'people' });
    // A link made for them meanwhile has replaced the one this answered with.
    const current = stillTheirs(added);
    if (current && (!stayed || !invite)) keepLink(who, added, invite);
    if (!stayed) return;
    setAdding(false);
    navigate(personPath(added));
    if (current && invite) setShown({ id: added, name: displayName, link: invite });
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
            <PersonPage key={id} data={data} id={id} ask={ask} showLink={showLink} note={waiting === null ? addWords.noInvite : undefined} />
          ) : (
            <PeopleList data={data} filters={filters} onFilters={setFilters} onAdd={() => setAdding(true)} />
          )}
        </div>
      </AppLayout>

      {adding && <AddPerson reach={reach} onClose={() => setAdding(false)} onAdd={add} />}
      {pending && (
        // An answer that comes after its question was left closes no other one.
        <ConfirmDialog
          confirmation={pending.confirmation}
          option={offersMail(reach, pending.mailTo) ? linkWords.byMail : undefined}
          onConfirm={pending.run}
          onClose={() => setPending((cur) => (cur === pending ? null : cur))}
        />
      )}
      {/* After a question has closed, so that the focus stays in this one. */}
      {offered && !pending && (
        <InviteLinkDialog
          key={offered.id}
          name={offered.name}
          link={offered.link}
          mail={linkMail(offered.link, offered.name, data.doc?.people.find((p) => p.id === offered.id)?.email, reach)}
          now={Date.now()}
          // The link is shown only now: it waits for the admin to come back.
          onSetUp={() => keepLink(who, offered.id, offered.link)}
          onClose={() => {
            dropLink(who, offered.id);
            setShown(null);
          }}
        />
      )}
      <Toaster />
    </div>
  );
}
