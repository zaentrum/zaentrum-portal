// publish (R.C46), beside undo and redo, with its question. After it the
// automation's page.
import { useEffect, useRef, useState } from 'react';
import { Button } from '@nalet/design-system';
import { useNavigate } from 'react-router-dom';
import type { Doc } from '../../lib/automations';
import { words } from '../../lib/automationsWords';
import { Question } from '../Question';

// revision: that of the draft the page shows, as the question is opened.
// button: whether it can be asked for here; the question that is open stays.
export function Publish({ doc, off, button, revision }: { doc: Doc; off: boolean; button: boolean; revision: () => number }) {
  const [asked, setAsked] = useState<number | null>(null);
  const navigate = useNavigate();
  // An answer that comes after the page was left leads nowhere.
  const here = useRef(true);
  useEffect(() => {
    here.current = true;
    return () => {
      here.current = false;
    };
  }, []);
  return (
    <>
      {button && (
        <Button variant="primary" disabled={off} onClick={() => setAsked(revision())}>
          {words.publish.publish}
        </Button>
      )}
      {asked !== null && (
        <Question
          doc={doc}
          publish={asked}
          onClose={() => setAsked(null)}
          onDoc={() => {
            if (here.current) navigate(`/automations/${encodeURIComponent(doc.name)}`, { state: { heading: true } });
          }}
        />
      )}
    </>
  );
}
