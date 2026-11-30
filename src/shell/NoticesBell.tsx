import { Button, IconButton, Spinner } from '@nalet/design-system';
import { CheckCheck, X } from 'lucide-react';
import { useCallback, useEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import { useNavigate } from 'react-router-dom';
import { ApiError, usePortalApi } from '../lib/api';
import {
  NOTICE_POLL_MS,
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
import './notices.css';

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
// it stays on this instance.
//
// Best effort: a portal-api without notices (404) shows no bell at all, one
// that does not answer keeps the last list and says so in the panel.
export function useNoticesBell(): NoticesBell {
  const api = usePortalApi();
  const navigate = useNavigate();
  const [list, setList] = useState<NoticeList | null>(null);
  const [absent, setAbsent] = useState(false);
  const [failed, setFailed] = useState(false);
  const [open, setOpen] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const root = useRef<HTMLDivElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  // What had the focus when the panel opened: the bell.
  const opener = useRef<HTMLElement | null>(null);

  const load = useCallback(async () => {
    try {
      setList(noticeListOf(await api<unknown>('/me/notices')));
      setFailed(false);
    } catch (e) {
      if (e instanceof ApiError && e.status === 404) setAbsent(true);
      else setFailed(true);
    }
    setNow(Date.now());
  }, [api]);

  // Now, every minute while the page is shown, and when it is shown again.
  useEffect(() => {
    void load();
    const shown = () => document.visibilityState === 'visible';
    const t = window.setInterval(() => shown() && void load(), NOTICE_POLL_MS);
    const onShow = () => shown() && void load();
    document.addEventListener('visibilitychange', onShow);
    return () => {
      window.clearInterval(t);
      document.removeEventListener('visibilitychange', onShow);
    };
  }, [load]);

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

  const unread = list?.unread ?? 0;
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
    setList((l) => (l ? markAllRead(l, stamp()) : l));
    void send('/me/notices/read-all', { method: 'POST' });
  };
  const remove = (n: Notice) => {
    setList((l) => (l ? removeNotice(l, n.id) : l));
    void send(`/me/notices/${encodeURIComponent(n.id)}`, { method: 'DELETE' });
  };
  // Opening a notice reads it, and follows its link — inside the shell as a
  // route, elsewhere on this instance as a page.
  const follow = (n: Notice) => {
    read(n);
    const href = noticeHref(n.link, window.location.href);
    if (!href) return;
    setOpen(false);
    const route = shellRoute(href, window.location.href);
    if (route) navigate(route);
    else window.location.assign(href);
  };

  const toggle = () => {
    if (!open) {
      void load();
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
          <span className="nb__title">Notices</span>
          {unread > 0 && (
            <Button variant="ghost" size="sm" leading={<CheckCheck size={14} />} onClick={readAll}>
              Mark All Read
            </Button>
          )}
        </div>
        {failed && <p className="nb__note">Notices could not be loaded just now.</p>}
        {list === null ? (
          !failed && (
            <div className="nb__note">
              <Spinner />
            </div>
          )
        ) : list.notices.length === 0 ? (
          <p className="nb__note">No notices. An addon you use can tell you something here.</p>
        ) : (
          <ul className="nb__list">
            {list.notices.map((n) => {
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
    ),
  };
}
