import { useCallback, useRef, useState } from 'react';
import { NONE_TOLD, markTold, toldListOf, type Told, type ToldList } from '../lib/automationNotices';
import { ApiError, usePortalApi } from '../lib/api';
import { READ_LIMIT_MS } from '../lib/notices';
import { usePolled } from './useBellAlerts';

// A portal-api from before these routes: asked once in a page's life.
let missing = false;

// useBellTold is what automations told (R.C38), asked for by an admin alone and
// every time the bell reads. An answer that fails keeps what was told.
export function useBellTold(isAdmin: boolean) {
  const api = usePortalApi();
  const [bell, setBell] = useState<ToldList>(NONE_TOLD);
  // An answer asked for before something was marked read is older than the list.
  const changed = useRef(0);
  const pending = useRef<Promise<void> | null>(null);

  const load = useCallback((): Promise<void> => {
    if (!isAdmin) {
      setBell(NONE_TOLD);
      return Promise.resolve();
    }
    if (missing || document.visibilityState !== 'visible') return Promise.resolve();
    if (pending.current) return pending.current;
    const before = changed.current;
    pending.current = api<unknown>('/automation-notices', { signal: AbortSignal.timeout(READ_LIMIT_MS) })
      .then(
        (doc) => {
          if (before === changed.current) setBell(toldListOf(doc));
        },
        (e) => {
          if (e instanceof ApiError && e.status === 404) missing = true;
        },
      )
      .finally(() => (pending.current = null));
    return pending.current;
  }, [api, isAdmin]);
  usePolled(load);

  // Shown at once and sent; one portal-api refuses reads the list again.
  const send = (path: string, seen: (list: ToldList) => ToldList) => {
    changed.current++;
    pending.current = null;
    setBell(seen);
    void api<unknown>(path, { method: 'POST' }).catch(() => load());
  };
  return {
    list: bell.notices,
    unseen: bell.unseen,
    questions: bell.questions,
    questionsTotal: bell.questionsTotal,
    load,
    see: (n: Told) => {
      if (!n.seen) send(`/automation-notices/${encodeURIComponent(n.id)}/read`, (list) => markTold(list, n.id));
    },
    seeAll: () => send('/automation-notices/read-all', (list) => markTold(list)),
  };
}
