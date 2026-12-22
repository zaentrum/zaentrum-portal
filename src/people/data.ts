import { useCallback, useEffect, useRef, useState } from 'react';
import { usePortalApi } from '../lib/api';
import { failureOf, type LoadFailure } from '../lib/couldntLoad';
import type { PeopleDoc, Person } from '../lib/people';

// What the console holds of GET /people, shared by its list and a person's
// page, so that a person opens at once and both show the same.
export interface PeopleData {
  // doc: the last answer; null until the first.
  doc: PeopleDoc | null;
  // failure: why the last request failed; null once one is answered.
  failure: LoadFailure | null;
  // now: when the answer came, for the invite's days.
  now: number;
  // reload answers what it took in; null where it failed or a newer request
  // overtook it.
  reload: () => Promise<PeopleDoc | null>;
  // put takes in one person as a change answered them, a new one among them;
  // drop takes one out.
  put: (p: Person) => void;
  drop: (id: string) => void;
}

// The list of the console that is open. A change answered after the console
// that made it was left has this one read the list again.
let openList: (() => Promise<PeopleDoc | null>) | null = null;
const readOpen = () => openList?.() ?? Promise.resolve(null);

export function usePeopleData(): PeopleData {
  const api = usePortalApi();
  const [doc, setDoc] = useState<PeopleDoc | null>(null);
  const [failure, setFailure] = useState<LoadFailure | null>(null);
  const [now, setNow] = useState(() => Date.now());
  // Only the newest request's answer is taken: an older one that comes later
  // would show what no longer stands.
  const newest = useRef(0);

  // Set once the console is gone: its own list is then shown to nobody.
  const gone = useRef(false);

  const read = useCallback(async () => {
    const mine = ++newest.current;
    let taken: PeopleDoc | null = null;
    try {
      const answer = await api<PeopleDoc>('/people');
      if (mine !== newest.current) return null;
      setDoc(answer);
      setFailure(null);
      taken = answer;
    } catch (e) {
      if (mine !== newest.current) return null;
      setFailure(failureOf(e));
    }
    setNow(Date.now());
    return taken;
  }, [api]);

  useEffect(() => {
    gone.current = false;
    openList = read;
    void read();
    return () => {
      gone.current = true;
      if (openList === read) openList = null;
    };
  }, [read]);

  const reload = useCallback(() => (gone.current ? readOpen() : read()), [read]);
  const put = useCallback((p: Person) => {
    if (gone.current) return void readOpen();
    newest.current++;
    // By name, as portal-api lists them.
    setDoc((d) => d && { ...d, people: [...d.people.filter((o) => o.id !== p.id), p].sort((a, b) => a.displayName.localeCompare(b.displayName)) });
  }, []);
  const drop = useCallback((id: string) => {
    if (gone.current) return void readOpen();
    newest.current++;
    setDoc((d) => d && { ...d, people: d.people.filter((o) => o.id !== id) });
  }, []);

  return { doc, failure, now, reload, put, drop };
}
