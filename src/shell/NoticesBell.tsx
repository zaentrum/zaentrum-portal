import { Button, IconButton, Spinner } from '@nalet/design-system';
import { CheckCheck, X } from 'lucide-react';
import { Suspense, lazy, useCallback, useEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import { useNavigate } from 'react-router-dom';
import { alertsWords, bellTitle, changedAt, type Alert } from '../lib/alerts';
import { ApiError, usePortalApi } from '../lib/api';
import { byTime, type Told } from '../lib/automationNotices';
import { automationsCode } from '../lib/automationsLoad';
import {
  READ_LIMIT_MS,
  ageText,
  fromText,
  markAllRead,
  markRead,
  noticeHref,
  noticeListOf,
  removeNotice,
  shellRoute,
  type Notice,
  type NoticeList,
} from '../lib/notices';
import { useBellAlerts, usePolled } from './useBellAlerts';
import { useBellTold } from './useBellTold';
import { LoadBoundary } from './LoadBoundary';
import './notices.css';

// What an automation told, and what it asks, loaded when there is one.
const ToldEntry = lazy(() => automationsCode().then((m) => ({ default: m.ToldEntry })));
const QuestionEntry = lazy(() => automationsCode().then((m) => ({ default: m.QuestionEntry })));
const QuestionsMore = lazy(() => automationsCode().then((m) => ({ default: m.QuestionsMore })));

// What the shell needs for the bell: the top bar draws the bell and its count
// and reports a press, and the shell draws the panel under the bar.
export interface NoticesBell {
  // absent: a portal-api without notices, so the bar gets no bell.
  absent: boolean;
  unread: number;
  open: boolean;
  toggle: () => void;
  close: () => void;
  // root: the element that holds the bar and the panel. A press outside it
  // closes the panel.
  root: RefObject<HTMLDivElement>;
  // panel: the open panel; nothing while it is closed.
  panel: ReactNode;
}

// The bell in the shell's top bar: what addons told the signed-in person —
// an unread count, the list, read one or all, delete one. The portal is
// where people land, so it is on every page of the shell. A notice is the
// addon's plain text and is shown as text; its link is followed only while
// it stays on this instance. An admin's bell shows the platform's alerts above
// the notices (R.C9), and counts those they have not seen since they last
// changed. What automations told stands among an admin's own notices by its
// time (R.C38).
//
// Best effort: a portal-api without notices (404) shows no bell at all, one
// that does not answer keeps the last list and says so in the panel.
export function useNoticesBell(isAdmin: boolean): NoticesBell {
  const api = usePortalApi();
  const navigate = useNavigate();
  const [list, setList] = useState<NoticeList | null>(null);
  const [absent, setAbsent] = useState(false);
  const [failed, setFailed] = useState(false);
  // What an automation told can't be drawn: its code couldn't be loaded.
  const [lost, setLost] = useState(false);
  const [open, setOpen] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const root = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  // What had the focus when the panel opened: the bell.
  const opener = useRef<HTMLElement | null>(null);

  const load = useCallback(async () => {
    try {
      setList(noticeListOf(await api<unknown>('/me/notices', { signal: AbortSignal.timeout(READ_LIMIT_MS) })));
      setFailed(false);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) setAbsent(true);
      else setFailed(true);
    }
    setNow(Date.now());
  }, [api]);

  usePolled(load);
  const alerts = useBellAlerts(isAdmin);
  const told = useBellTold(isAdmin);

  // The panel closes on a click outside it and on Escape. The avatar stands
  // between the bell and the panel, so the focus goes into the panel as it
  // opens, and Escape gives it back to the bell if the panel still has it.
  useEffect(() => {
    if (!open) return;
    panel.current?.focus();
    const onDown = (e: MouseEvent) => {
      if (root.current && !root.current.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      // The focus is in the panel, or nowhere: a notice that was deleted took
      // its button with it, and a press with a mouse focuses no button in
      // every browser. The bell is the one button of the bar that is open.
      const at = document.activeElement;
      if (!at || at === document.body || panel.current?.contains(at)) {
        (opener.current ?? root.current?.querySelector<HTMLElement>('button[aria-expanded="true"]'))?.focus();
      }
      setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => {
      document.removeEventListener('mousedown', onDown);
      document.removeEventListener('keydown', onKey);
    };
  }, [open]);

  // A question counts until it is answered; it isn't read.
  const toRead = (list?.unread ?? 0) + alerts.unseen + told.unseen;
  const unread = toRead + told.questionsTotal;
  const rows = byTime(list?.notices ?? [], told.list);
  const any = rows.length > 0 || told.questions.length > 0;
  const more = told.questionsTotal - told.questions.length;
  const stamp = () => new Date().toISOString();

  // Each change shows at once and is sent; one portal-api refuses reloads
  // the list as it is.
  const send = (path: string, init: RequestInit) => api<unknown>(path, init).catch(() => load());

  const read = (n: Notice) => {
    if (n.readAt !== null) return;
    setList((l) => (l ? markRead(l, n.id, stamp()) : l));
    void send(`/me/notices/${encodeURIComponent(n.id)}/read`, { method: 'POST' });
  };
  const readAll = () => {
    if (list?.unread) {
      setList((l) => (l ? markAllRead(l, stamp()) : l));
      void send('/me/notices/read-all', { method: 'POST' });
    }
    if (alerts.unseen) alerts.seeAll();
    if (told.unseen) told.seeAll();
  };
  const remove = (n: Notice) => {
    setList((l) => (l ? removeNotice(l, n.id) : l));
    void send(`/me/notices/${encodeURIComponent(n.id)}`, { method: 'DELETE' });
  };
  // Opening a notice or an alert reads it, and follows its link — inside the
  // shell as a route, elsewhere on this instance as a page.
  const follow = (n: Notice) => {
    read(n);
    go(n.link);
  };
  const followAlert = (a: Alert) => {
    alerts.see(a);
    go(a.link);
  };
  const openRoute = (route: string) => {
    setOpen(false);
    navigate(route);
  };
  const followTold = (n: Told, route: string) => {
    told.see(n);
    openRoute(route);
  };
  const go = (link: string) => {
    const href = noticeHref(link, window.location.href);
    if (!href) return;
    setOpen(false);
    const route = shellRoute(href, window.location.href);
    if (route) navigate(route);
    else window.location.assign(href);
  };

  const toggle = () => {
    if (!open) {
      void load();
      void alerts.load();
      void told.load();
      const at = document.activeElement;
      opener.current = at instanceof HTMLElement && at !== document.body ? at : null;
    }
    setOpen(!open);
  };

  return {
    absent,
    unread,
    open,
    toggle,
    close: () => setOpen(false),
    root,
    panel: open && (
      <div className="nb__panel" role="dialog" aria-label="Notices" tabIndex={-1} ref={panel}>
        <div className="nb__head">
          {/* The first list's name: the notices have their own once alerts stand above them. */}
          <span className="nb__title">{alerts.list.length > 0 ? alertsWords.title : 'Notices'}</span>
          {toRead > 0 && (
            <Button variant="ghost" size="sm" leading={<CheckCheck size={14} />} onClick={readAll}>
              Mark All Read
            </Button>
          )}
        </div>
        <div className="nb__scroll">
          {alerts.failed && <p className="nb__note">{alertsWords.couldntLoad}</p>}
          {alerts.list.length > 0 && (
            <ul className="nb__list" aria-label={alertsWords.title}>
              {alerts.list.map((a) => (
                <li key={a.id} className={a.seen ? 'nb__row' : 'nb__row nb__row--unread'}>
                  <button type="button" className="nb__item" onClick={() => followAlert(a)}>
                    <span className="nb__meta">
                      <span className="nb__ntitle">{bellTitle(a)}</span>
                      <span className="nb__age">{ageText(changedAt(a), now)}</span>
                    </span>
                    <span className="nb__body">{a.text}</span>
                    <span className="nb__open">{alertsWords.bell.open}</span>
                  </button>
                </li>
              ))}
            </ul>
          )}
          {alerts.list.length > 0 && any && (
            <div className="nb__head nb__head--second">
              <span className="nb__title">{alertsWords.bell.notices}</span>
            </div>
          )}
          {(failed || lost) && <p className="nb__note">Notices could not be loaded just now.</p>}
          {list === null && !failed && (
            <div className="nb__note">
              <Spinner />
            </div>
          )}
          {!any ? (
            list !== null && alerts.list.length === 0 && <p className="nb__note">No notices. An addon you use can tell you something here.</p>
          ) : (
            <ul className="nb__list" aria-label={alertsWords.bell.notices}>
              {told.questions.map((q) => (
                <LoadBoundary key={`asks ${q.run} ${q.path}`} instead={null} onFail={() => setLost(true)}>
                  <Suspense fallback={null}>
                    <QuestionEntry question={q} age={ageText(q.since, now)} onOpen={openRoute} />
                  </Suspense>
                </LoadBoundary>
              ))}
              {more > 0 && (
                <LoadBoundary instead={null} onFail={() => setLost(true)}>
                  <Suspense fallback={null}>
                    <QuestionsMore count={more} />
                  </Suspense>
                </LoadBoundary>
              )}
              {rows.map((row) => {
                if ('told' in row) {
                  return (
                    <LoadBoundary key={`told ${row.told.id}`} instead={null} onFail={() => setLost(true)}>
                      <Suspense fallback={null}>
                        <ToldEntry told={row.told} age={ageText(row.told.at, now)} onOpen={followTold} />
                      </Suspense>
                    </LoadBoundary>
                  );
                }
                const n = row.own;
                const href = noticeHref(n.link, window.location.href);
                return (
                  <li key={n.id} className={n.readAt === null ? 'nb__row nb__row--unread' : 'nb__row'}>
                    <button type="button" className="nb__item" onClick={() => follow(n)}>
                      <span className="nb__meta">
                        <span className="nb__from">{fromText(n)}</span>
                        <span className="nb__age">{ageText(n.createdAt, now)}</span>
                      </span>
                      <span className="nb__ntitle">{n.title}</span>
                      <span className="nb__body">{n.body}</span>
                      {href && <span className="nb__open">Open</span>}
                    </button>
                    <IconButton label={`Delete notice: ${n.title}`} variant="ghost" size="sm" onClick={() => remove(n)}>
                      <X size={14} />
                    </IconButton>
                  </li>
                );
              })}
            </ul>
          )}
        </div>
      </div>
    ),
  };
}
