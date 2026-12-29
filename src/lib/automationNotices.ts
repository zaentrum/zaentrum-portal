// What automations told the admins (R.C38), as the shell's bell reads it (GET
// /api/portal/automation-notices) and marks it read. The shell loads this with
// its first page, so it holds no words and nothing of the automations' pages;
// what an entry looks like is shell/ToldEntry.tsx. Pure, so npm test runs it
// under node.

export interface Shown {
  name: string;
  // null with reason “value-missing”; the beginning alone where cut.
  value: unknown;
  reason?: string;
  cut?: boolean;
  size?: number;
}

export interface Told {
  id: string;
  automation: string;
  title: string;
  step: string;
  shows: Shown[];
  // null where the entry stands for several, which name no run.
  run: string | null;
  at: string;
  count: number;
  seen: boolean;
}

export interface ToldList {
  notices: Told[];
  // portal-api's own number: it counts what the answer had no room for too.
  unseen: number;
}

export const NONE_TOLD: ToldList = { notices: [], unseen: 0 };

// The answer is portal-api's own: anything else holds nothing.
export function toldListOf(raw: unknown): ToldList {
  const doc = raw as Partial<ToldList> | null;
  return Array.isArray(doc?.notices) ? { notices: doc.notices, unseen: doc.unseen ?? 0 } : NONE_TOLD;
}

// markTold is the list once one is read, or without an id all of them.
export function markTold(list: ToldList, id?: string): ToldList {
  const notices = list.notices.map((n) => (id === undefined || n.id === id ? { ...n, seen: true } : n));
  return { notices, unseen: id === undefined ? 0 : Math.max(0, list.unseen - 1) };
}

// byTime stands the person's own notices and what automations told in one
// list, the newest first. Each of the two keeps its own order.
export function byTime<N extends { createdAt: string }>(own: N[], told: Told[]): ({ own: N } | { told: Told })[] {
  const rows: ({ at: string } & ({ own: N } | { told: Told }))[] = [];
  for (const n of own) rows.push({ own: n, at: n.createdAt });
  for (const n of told) rows.push({ told: n, at: n.at });
  return rows.sort((a, b) => Date.parse(b.at) - Date.parse(a.at));
}
