// The switch of the runner (R.C38): the resource's value, not the runner's
// state. It stands where it was put, and the list is read again until
// `enabled` agrees, as portal-api is started again by it. Nothing of that is an
// error before two minutes are over. What was asked and what came of it is one
// store of this module, so that whichever page is open by then says it.
import { useEffect, useSyncExternalStore } from 'react';
import type { List } from '../lib/automations';
import { NOT_SWITCHED, SWITCH_LIMIT_MS, failed, nextOrder, switched, type Happened } from '../lib/automationSwitch';
import { useSend } from './parts';

export const SWITCH_READ_MS = 5_000;

let state = NOT_SWITCHED;
const listeners = new Set<() => void>();
function happened(what: Happened) {
  const next = switched(state, what);
  if (next === state) return;
  state = next;
  listeners.forEach((changed) => changed());
}
const subscribe = (changed: () => void) => {
  listeners.add(changed);
  return () => {
    listeners.delete(changed);
  };
};
const current = () => state;

// How many pages show the switch.
let pages = 0;

export function useSwitch(data: List | null, order: number, load: () => Promise<void>) {
  const send = useSend();
  const { asked, late, refused, list } = useSyncExternalStore(subscribe, current);

  useEffect(() => {
    pages++;
    // Left once no page is left: one that is drawn twice in a row stays.
    return () => {
      pages--;
      queueMicrotask(() => pages === 0 && happened({ type: 'left' }));
    };
  }, []);

  useEffect(() => {
    if (data) happened({ type: 'read', list: data, order });
  }, [data, order]);

  const since = asked?.since;
  useEffect(() => {
    if (since === undefined) return;
    const read = () => {
      if (document.visibilityState !== 'visible' || state.sending) return;
      // Looked at before the read, not after it: a read that hangs ends nothing.
      if (Date.now() - since >= SWITCH_LIMIT_MS) happened({ type: 'limit' });
      void load();
    };
    const every = window.setInterval(read, SWITCH_READ_MS);
    document.addEventListener('visibilitychange', read);
    return () => {
      window.clearInterval(every);
      document.removeEventListener('visibilitychange', read);
    };
  }, [since, load]);

  async function put(to: boolean) {
    if (state.sending || !(data ?? state.list)) return;
    happened({ type: 'pressed', to, at: Date.now(), order: nextOrder() });
    try {
      await send('/automations/settings', { method: 'PATCH', body: JSON.stringify({ enabled: to }) });
      happened({ type: 'answered' });
    } catch (e) {
      happened(failed(e));
    }
  }

  // The list to show: what was read, or what was read last where this page was
  // opened while portal-api is away.
  const shownList = data ?? (asked ? list : null);
  return {
    list: shownList,
    on: asked ? asked.to : (data?.enabled ?? false),
    pending: !!asked,
    late,
    refused,
    put,
  };
}
