// compare (R.C53): two versions of an automation, or the draft and one, as code
// without `layout`, and on the drawing the later one with what is new and
// changed at its steps and what is gone beside it.
import { useEffect, useRef, useState } from 'react';
import { Banner, Button, Facts, Field, Modal, Select, Tabs } from '@nalet/design-system';
import type { Said } from '../../lib/automations';
import { words } from '../../lib/automationsWords';
import { withoutLayout } from '../../lib/compare';
import { parse } from '../../lib/flow/read';
import { refused } from '../Dialogs';
import { download } from '../files';
import { Data, FullName, Loading, Seen } from '../parts';
import { useBeside, useNarrow } from '../useNarrow';
import { comparison } from './code';
import Drawn from './Drawn';
import './compare.css';

// One side that can be compared: a version by its number, or a draft.
export interface Source {
  id: string;
  label: string;
  load: () => Promise<string>;
}

export interface CompareProps {
  title: string;
  name: string;
  sources: Source[];
  older: string;
  later: string;
  // The two are chosen by number; else they are the two that were asked for.
  pick?: boolean;
  onClose: () => void;
}

interface Codes {
  older: string;
  later: string;
}

export default function Compare({ title, name, sources, older, later, pick = false, onClose }: CompareProps) {
  const [chosen, setChosen] = useState({ older, later });
  const [codes, setCodes] = useState<(Codes & { of: typeof chosen }) | null>(null);
  const [said, setSaid] = useState<Said | null>(null);
  const [attempt, setAttempt] = useState(0);
  const [view, setView] = useState<'code' | 'drawing'>('code');
  const narrow = useNarrow();
  // The page behind may answer other objects for the same sides meanwhile.
  const all = useRef(sources);
  all.current = sources;
  const of = (id: string) => all.current.find((s) => s.id === id)!;

  useEffect(() => {
    let dropped = false;
    setSaid(null);
    Promise.all([of(chosen.older).load(), of(chosen.later).load()]).then(
      ([a, b]) => {
        if (!dropped) setCodes({ older: a, later: b, of: chosen });
      },
      (e) => {
        if (!dropped) setSaid(refused(words.action.compare, e));
      },
    );
    return () => {
      dropped = true;
    };
  }, [chosen, attempt]);

  const read = codes?.of === chosen ? codes : null;
  const a = read && withoutLayout(read.older);
  const b = read && withoutLayout(read.later);
  const [withoutName, withoutValue] = words.versions.without.split(': ');
  const shownView = narrow ? 'code' : view;
  const side = (which: 'older' | 'later', label: string) => {
    const id = chosen[which];
    const source = of(id);
    const code = read?.[which];
    return (
      <div className="compare__side">
        {pick ? (
          <Field label={label}>
            <Select value={id} options={sources.map((s) => ({ value: s.id, label: s.label }))} onChange={(e) => setChosen({ ...chosen, [which]: e.target.value })} />
          </Field>
        ) : (
          <Facts items={[{ name: label, value: <Data text={source.label} /> }]} />
        )}
        <Button variant="ghost" size="sm" disabled={code === undefined} aria-label={`${words.action.export}: ${source.label}`} onClick={() => download(name, code!)}>
          {words.action.export}
        </Button>
      </div>
    );
  };

  return (
    <Modal open width={1200} className="automations__dialog compare" closeOnBackdrop={false} onClose={onClose} title={<Data text={title} />}>
      <div className="automations__body">
        <FullName name={name} />
        <div className="compare__sides">
          {side('older', words.approve.old)}
          {side('later', words.approve.new)}
        </div>
        <Facts items={[{ name: withoutName, value: withoutValue }]} />
        {said && (
          <Seen of={said}>
            <Banner state="error" details={said.detail} actions={<Button size="sm" onClick={() => setAttempt((n) => n + 1)}>{words.tryAgain}</Button>}>
              {said.message}
            </Banner>
          </Seen>
        )}
        {!read && !said && <Loading blocks={[6]} />}
        {read && a === b && <p className="compare__same">{words.versions.same}</p>}
        {read && a !== b && (
          <>
            {!narrow && (
              <Tabs
                items={(['code', 'drawing'] as const).map((value) => ({ value, label: words.edit[value] }))}
                value={shownView}
                onChange={(value) => setView(value as 'code' | 'drawing')}
              />
            )}
            {shownView === 'code' ? (
              <Code older={{ code: a!, label: of(chosen.older).label }} later={{ code: b!, label: of(chosen.later).label }} />
            ) : (
              <Drawing older={{ code: a!, label: of(chosen.older).label }} later={{ code: read.later, label: of(chosen.later).label }} />
            )}
          </>
        )}
      </div>
    </Modal>
  );
}

interface Side {
  code: string;
  label: string;
}

function Code({ older, later }: { older: Side; later: Side }) {
  const host = useRef<HTMLDivElement>(null);
  const beside = useBeside();
  useEffect(() => comparison(host.current!, older, later, beside), [older.code, older.label, later.code, later.label, beside]);
  return <div className={beside ? 'compare__code compare__code--beside' : 'compare__code'} ref={host} />;
}

// The drawing needs both to be read: of one with a fault its line is said.
function Drawing({ older, later }: { older: Side; later: Side }) {
  const reads = [older, later].map((side) => ({ label: side.label, read: parse(side.code) }));
  const faults = reads.flatMap(({ label, read }) => ('fault' in read ? [{ label, fault: read.fault }] : []));
  const [before, after] = reads.map(({ read }) => ('definition' in read ? read.definition : null));
  return (
    <>
      {faults.map(({ label, fault }) => (
        <Banner key={label} state="error">{`${label}, ${words.reasonLine(fault.line)}: ${words.fault[fault.code] ?? fault.code}`}</Banner>
      ))}
      {before && after && <Drawn older={before} later={after} />}
    </>
  );
}
