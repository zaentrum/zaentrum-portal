// The switch of the runner (R.C38): the resource's value, not the runner's
// state. It stands where it was put, and the list is read again until
// `enabled` agrees, as portal-api is started again by it. Nothing of that is an
// error before two minutes are over. What is under way is kept here, so that a
// page left and opened again meanwhile still knows.
import { useEffect, useRef, useState } from 'react';
import { refusalOf, saidOf, type List, type Said } from '../lib/automations';
import { words } from '../lib/automationsWords';
import { unanswered } from '../lib/automationRuns';
import { problemOf } from '../lib/mail';
import { useSend } from './parts';

export const SWITCH_READ_MS = 5_000;
export const SWITCH_LIMIT_MS = 120_000;

interface Switching {
  to: boolean;
  since: number;
  // The list as it was last read.
  list: List;
}
let held: Switching | null = null;

export function useSwitch(data: List | null, load: () => Promise<void>) {
  const send = useSend();
  const [pending, setPending] = useState(held);
  const [late, setLate] = useState(false);
  const [refused, setRefused] = useState<Said | null>(null);
  const sending = useRef(false);
  // What was read when it was pressed: only a later read can agree.
  const before = useRef<List | null>(null);

  const keep = (next: Switching | null) => {
    held = next;
    setPending(next);
    if (!next) setLate(false);
  };

  useEffect(() => {
    if (!data || !held) return;
    if (data !== before.current && data.enabled === held.to && !sending.current) keep(null);
    else held.list = data;
  }, [data, pending]);

  const since = pending?.since;
  useEffect(() => {
    if (since === undefined) return;
    const over = () => Date.now() - since >= SWITCH_LIMIT_MS;
    const read = () => {
      if (document.visibilityState !== 'visible' || sending.current) return;
      void load().finally(() => over() && setLate(true));
    };
    const every = window.setInterval(read, SWITCH_READ_MS);
    // A read that hangs ends nothing.
    const limit = window.setTimeout(() => document.visibilityState === 'visible' && setLate(true), Math.max(0, since + SWITCH_LIMIT_MS - Date.now()));
    document.addEventListener('visibilitychange', read);
    return () => {
      window.clearInterval(every);
      window.clearTimeout(limit);
      document.removeEventListener('visibilitychange', read);
    };
  }, [since, load]);

  async function put(to: boolean) {
    const list = data ?? held?.list;
    if (sending.current || !list) return;
    sending.current = true;
    const was = held;
    before.current = data;
    setRefused(null);
    setLate(false);
    keep({ to, since: Date.now(), list });
    try {
      await send('/automations/settings', { method: 'PATCH', body: JSON.stringify({ enabled: to }) });
    } catch (e) {
      // Without an answer it may have been written: the reads will say.
      if (!unanswered(e)) {
        keep(was);
        const r = refusalOf(e);
        setRefused(r ? saidOf(words.switch, r) : { message: `${words.switch}: ${words.runFailed}`, detail: problemOf(e).detail ?? problemOf(e).message });
      }
    }
    sending.current = false;
  }

  return {
    // The list to show: what was read, or what was read last where this page
    // was opened while portal-api is away.
    list: data ?? pending?.list ?? null,
    on: pending ? pending.to : (data?.enabled ?? false),
    pending: !!pending,
    late: !!pending && late,
    refused,
    put,
  };
}
