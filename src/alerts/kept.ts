import type { Typed } from '../lib/alerts';

// The thresholds typed and not saved, kept while the admin is on another page
// of the portal, as the mail page keeps its form: coming back shows them
// again, each as long as the threshold set is still the one it was typed over.
// A reload or a sign-out forgets them, and nobody else who signs in gets them.
interface Kept {
  who: string;
  typed: Typed;
  // over: the threshold that was set, by the alert's kind, as last read.
  over: Record<string, number>;
}
let kept: Kept | null = null;

// While something is kept the browser asks before a reload or a close, from
// whatever page of the portal it comes.
function ask(e: BeforeUnloadEvent) {
  e.preventDefault();
  e.returnValue = '';
}

function keep(next: Kept | null) {
  kept = next;
  if (next) window.addEventListener('beforeunload', ask);
  else window.removeEventListener('beforeunload', ask);
}

// keepThresholds keeps what who typed over the thresholds set; nothing typed
// keeps nothing.
export function keepThresholds(who: string, typed: Typed, over: Record<string, number>) {
  if (Object.keys(typed).length === 0) return keep(null);
  keep({ who, typed, over: { ...(kept?.who === who ? kept.over : {}), ...over } });
}

// keptThresholds is what who typed and is still to be saved, given the
// thresholds set now. One that can't be read now stays.
export function keptThresholds(who: string, set: Record<string, number>): Typed {
  if (kept?.who !== who) return {};
  const { typed, over } = kept;
  return Object.fromEntries(Object.entries(typed).filter(([kind]) => !(kind in set) || set[kind] === over[kind]));
}

// thresholdsSaved forgets what was sent, on whatever page the save ends.
export function thresholdsSaved(who: string, sent: Typed) {
  if (kept?.who !== who) return;
  const { typed, over } = kept;
  keepThresholds(who, Object.fromEntries(Object.entries(typed).filter(([kind, value]) => sent[kind] !== value)), over);
}

// forgetOthersThresholds drops what another user than who typed.
export function forgetOthersThresholds(who: string | undefined) {
  if (kept && who !== undefined && kept.who !== who) keep(null);
}
