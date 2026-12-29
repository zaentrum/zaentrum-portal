// import into one of the installation's own (R.C53): a file's code becomes its
// draft, and the editor opens on it. Where a draft stands that would be lost,
// the question says whose it is.
import { useEffect, useRef, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import type { Doc, Said } from '../lib/automations';
import { words } from '../lib/automationsWords';
import type { DraftDoc } from '../lib/draft';
import { Dialog, Refused, refused } from './Dialogs';
import { FileField } from './FileField';
import { useSend } from './parts';
import { DraftFacts } from './TakeDraft';

export function ImportDraft({ doc, onClose }: { doc: Doc; onClose: () => void }) {
  const send = useSend();
  const navigate = useNavigate();
  const path = `/automations/${encodeURIComponent(doc.name)}`;
  const [code, setCode] = useState<string | null>(null);
  const [draft, setDraft] = useState<DraftDoc | null>(null);
  const [said, setSaid] = useState<Said | null>(null);
  // An answer that comes after the dialog was left leads nowhere.
  const here = useRef(true);

  async function read() {
    try {
      const next = await send<DraftDoc>(`${path}/draft`);
      if (here.current) setDraft(next);
    } catch (e) {
      if (here.current) setSaid(refused(words.action.import, e));
    }
  }
  useEffect(() => {
    here.current = true;
    void read();
    return () => {
      here.current = false;
    };
  }, []);

  const lost = code !== null && draft !== null && draft.code !== null && !draft.same && draft.code !== code;
  return (
    <Dialog
      title={doc.title}
      name={doc.name}
      action={words.action.import}
      danger={lost}
      off={code === null || !draft}
      onClose={onClose}
      // Another may have saved meanwhile: the question asks of what stands now.
      onRefused={() => void read()}
      onDo={async () => {
        await send(`${path}/draft`, { method: 'PUT', body: JSON.stringify({ code, revision: draft!.revision }) });
        if (here.current) navigate(`${path}/edit`, { state: { heading: true } });
      }}
    >
      <Refused said={said} />
      <FileField onCode={setCode} />
      {lost && <DraftFacts draft={draft} />}
    </Dialog>
  );
}
