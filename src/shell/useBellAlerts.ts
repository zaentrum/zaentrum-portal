import { useCallback, useEffect, useRef, useState } from 'react';
import { bellAlertsOf, seeAlert, seeAllAlerts, type Alert, type AlertsDoc, type BellAlerts } from '../lib/alerts';
import { ApiError, usePortalApi } from '../lib/api';
import { NOTICE_POLL_MS, READ_LIMIT_MS } from '../lib/notices';

// usePolled asks now, every minute while the page is shown, and when it is
// shown again. While one it asked is open it asks no other.
export function usePolled(load: () => Promise<void>) {
  useEffect(() => {
    let open = false;
    const ask = () => {
      if (open) return;
      open = true;
      void load().finally(() => (open = false));
    };
    ask();
    const onShow = () => document.visibilityState === 'visible' && ask();
    const t = window.setInterval(onShow, NOTICE_POLL_MS);
    document.addEventListener('visibilitychange', onShow);
    return () => {
      window.clearInterval(t);
      document.removeEventListener('visibilitychange', onShow);
    };
  }, [load]);
}

const NONE: BellAlerts = { alerts: [], unseen: 0 };

// useBellAlerts is the platform's alerts in the bell (R.C9), asked for by an
// admin alone. A portal-api without them (404) has none; one that does not
// answer keeps those it told, and failed says so.
export function useBellAlerts(isAdmin: boolean) {
  const api = usePortalApi();
  const [bell, setBell] = useState<BellAlerts>(NONE);
  const [failed, setFailed] = useState(false);
  // An answer asked for before an alert was seen, or before a later one was
  // asked for, is older than the list.
  const asked = useRef(0);

  const load = useCallback(async () => {
    const nth = ++asked.current;
    if (!isAdmin) {
      setBell(NONE);
      setFailed(false);
      return;
    }
    try {
      const doc = await api<AlertsDoc>('/alerts', { signal: AbortSignal.timeout(READ_LIMIT_MS) });
      if (nth !== asked.current) return;
      setBell(bellAlertsOf(doc, Date.now()));
      setFailed(false);
    } catch (e) {
      if (nth === asked.current) setFailed(!(e instanceof ApiError && e.status === 404));
    }
  }, [api, isAdmin]);
  usePolled(load);

  // Shown at once and sent; one portal-api refuses reads the list again.
  const send = (path: string, seen: (list: BellAlerts) => BellAlerts) => {
    asked.current++;
    setBell(seen);
    void api<unknown>(path, { method: 'POST' }).catch(() => load());
  };
  return {
    list: bell.alerts,
    unseen: bell.unseen,
    failed,
    load,
    see: (a: Alert) => {
      if (!a.seen) send(`/alerts/${encodeURIComponent(a.id)}/read`, (list) => seeAlert(list, a.id));
    },
    seeAll: () => send('/alerts/read-all', seeAllAlerts),
  };
}
