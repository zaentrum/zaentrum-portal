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

export function CompareVersions({ doc, onSaid }: { doc: Doc; onSaid: (said: Said | null) => void }) {
  const send = useSend();
  const path = `/automations/${encodeURIComponent(doc.name)}`;
  const [versions, setVersions] = useState<Version[] | null>(null);
  const [busy, setBusy] = useState(false);
  const drafted = doc.from === 'own' && doc.draft;

  if (doc.versions.length + (drafted ? 1 : 0) < 2) return null;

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
      setVersions(all.sort((a, b) => b.number - a.number));
    } catch (e) {
      onSaid(refused(words.action.compare, e));
    } finally {
      setBusy(false);
    }
  }

  function sides(all: Version[]) {
    const sources = [...(drafted ? [draftSource(send, path)] : []), ...all.map((v) => versionSource(send, path, v.number))];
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
      {versions && <Comparison title={doc.title} name={doc.name} {...sides(versions)} pick onClose={() => setVersions(null)} />}
    </>
  );
}
