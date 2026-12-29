// compare beside the versions of an automation (R.C53): two of them, or the
// draft and one, chosen by number. It opens on what is newest and the one that
// runs.
import { useState } from 'react';
import { Button } from '@nalet/design-system';
import type { Doc, Said, Version } from '../lib/automations';
import { words } from '../lib/automationsWords';
import { Comparison, draftSource, versionSource } from './Comparison';
import { refused } from './Dialogs';
import { useSend } from './parts';

// compare where a copy says what its original is now: the version the copy was
// made from beside the original's newest.
export function CompareOriginal({ of }: { of: { name: string; title: string; version: number; originalNow: number } }) {
  const send = useSend();
  const path = `/automations/${encodeURIComponent(of.name)}`;
  // The two as they were when it was opened.
  const [open, setOpen] = useState<{ older: number; later: number } | null>(null);
  return (
    <>
      <Button variant="ghost" size="sm" aria-label={`${words.field.originalNow}: ${words.action.compare}`} onClick={() => setOpen({ older: of.version, later: of.originalNow })}>
        {words.action.compare}
      </Button>
      {open && (
        <Comparison
          title={of.title}
          name={of.name}
          sources={[versionSource(send, path, open.older), versionSource(send, path, open.later)]}
          older={String(open.older)}
          later={String(open.later)}
          onClose={() => setOpen(null)}
        />
      )}
    </>
  );
}

export function CompareVersions({ doc, onSaid }: { doc: Doc; onSaid: (said: Said | null) => void }) {
  const send = useSend();
  const path = `/automations/${encodeURIComponent(doc.name)}`;
  // What can be chosen is what there was when it was opened: a side that is
  // chosen doesn't go while the comparison is read.
  const [listed, setListed] = useState<{ versions: Version[]; drafted: boolean } | null>(null);
  const [busy, setBusy] = useState(false);
  const drafted = doc.from === 'own' && doc.draft;

  // A removed one has no action.
  if (doc.state === 'removed' || doc.versionsTotal + (drafted ? 1 : 0) < 2) return null;

  // The page holds the newest ones; the older are read for the choice.
  async function open() {
    if (busy) return;
    setBusy(true);
    onSaid(null);
    try {
      const all = [...doc.versions];
      while (all.length < doc.versionsTotal) {
        const page = await send<{ versions: Version[] }>(`${path}/versions?offset=${all.length}`);
        if (page.versions.length === 0) break;
        all.push(...page.versions);
      }
      setListed({ versions: all.sort((a, b) => b.number - a.number), drafted });
    } catch (e) {
      onSaid(refused(words.action.compare, e));
    } finally {
      setBusy(false);
    }
  }

  function sides({ versions, drafted }: { versions: Version[]; drafted: boolean }) {
    const sources = [...(drafted ? [draftSource(send, path)] : []), ...versions.map((v) => versionSource(send, path, v.number))];
    const later = sources[0].id;
    // Against the one that runs, else against the one before.
    const running = doc.version === null ? '' : String(doc.version);
    const older = running !== '' && running !== later ? running : sources[1].id;
    return { sources, older, later };
  }

  return (
    <>
      <Button variant="ghost" size="sm" loading={busy} onClick={() => void open()}>
        {words.action.compare}
      </Button>
      {listed && <Comparison title={doc.title} name={doc.name} {...sides(listed)} pick onClose={() => setListed(null)} />}
    </>
  );
}
