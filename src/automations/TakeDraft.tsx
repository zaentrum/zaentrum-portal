// take as draft (R.C46): an older version of one of the installation's own comes
// back as its draft, and the editor opens on it. It asks only where a draft
// stands that would be lost.
import { useEffect, useRef, useState } from 'react';
import { Button, Facts } from '@nalet/design-system';
import { useNavigate } from 'react-router-dom';
import type { Doc, Said } from '../lib/automations';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import type { DraftDoc } from '../lib/draft';
import { Dialog, refused } from './Dialogs';
import { useSend } from './parts';

// What would be lost, and what takes its place.
interface Asked {
  draft: DraftDoc;
  code: string;
}

export function TakeDraft({ doc, version, onSaid }: { doc: Doc; version: number; onSaid: (said: Said | null) => void }) {
  const send = useSend();
  const navigate = useNavigate();
  const path = `/automations/${encodeURIComponent(doc.name)}`;
  const [asked, setAsked] = useState<Asked | null>(null);
  const [busy, setBusy] = useState(false);
  // An answer that comes after the page was left leads nowhere.
  const here = useRef(true);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);

  // Saved over the draft it began from, as the editor saves.
  async function take({ draft, code }: Asked) {
    await send(`${path}/draft`, { method: 'PUT', body: JSON.stringify({ code, revision: draft.revision }) });
    if (here.current) navigate(`${path}/edit`, { state: { heading: true } });
  }

  async function pressed() {
    if (busy) return;
    setBusy(true);
    onSaid(null);
    try {
      const draft = await send<DraftDoc>(`${path}/draft`);
      const { code } = await send<{ code: string }>(`${path}/versions/${version}`);
      if (draft.code === null || draft.same || draft.code === code) await take({ draft, code });
      else if (here.current) setAsked({ draft, code });
    } catch (e) {
      if (here.current) onSaid(refused(words.versions.take, e));
    } finally {
      if (here.current) setBusy(false);
    }
  }

  return (
    <>
      <Button variant="ghost" size="sm" loading={busy} aria-label={`${words.versions.take}: ${words.field.version} ${version}`} onClick={() => void pressed()}>
        {words.versions.take}
      </Button>
      {asked && (
        <Dialog title={doc.title} name={doc.name} action={words.versions.take} danger onClose={() => setAsked(null)} onDo={() => take(asked)}>
          <DraftFacts draft={asked.draft} version={version} />
        </Dialog>
      )}
    </>
  );
}

// The draft that would be lost: when it was saved and by whom; before it the
// version that takes its place, where it is one.
export function DraftFacts({ draft, version }: { draft: DraftDoc; version?: number }) {
  return (
    <Facts
      items={[
        ...(version === undefined ? [] : [{ name: words.field.version, value: version }]),
        {
          name: words.field.draft,
          value: (
            <span className="automations__titled">
              {draft.savedAt && <span>{dateText(draft.savedAt)}</span>}
              {draft.savedBy && <span className="automations__data">{draft.savedBy}</span>}
            </span>
          ),
        },
      ]}
    />
  );
}
