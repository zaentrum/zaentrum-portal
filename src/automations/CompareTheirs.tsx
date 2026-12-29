// compare in the banner of a second admin's save (R.C53): what the server
// holds beside what stands on the page, before one of them is taken.
import { useState } from 'react';
import { Button } from '@nalet/design-system';
import type { Doc } from '../lib/automations';
import { words } from '../lib/automationsWords';
import type { DraftDoc } from '../lib/draft';
import { Comparison } from './Comparison';
import { useSend } from './parts';

// by: who saved over it, "" where the draft was dropped or published.
export function CompareTheirs({ name, title, by, code }: { name: string; title: string; by: string; code: () => string }) {
  const send = useSend();
  const path = `/automations/${encodeURIComponent(name)}`;
  const [mine, setMine] = useState<string | null>(null);

  // Without a draft the server holds the version that runs.
  async function theirs(): Promise<string> {
    const draft = await send<DraftDoc>(`${path}/draft`);
    if (draft.code !== null) return draft.code;
    const now = await send<Doc>(path);
    return now.version === null ? '' : (await send<{ code: string }>(`${path}/versions/${now.version}`)).code;
  }

  return (
    <>
      <Button size="sm" onClick={() => setMine(code())}>
        {words.action.compare}
      </Button>
      {mine !== null && (
        <Comparison
          title={title}
          name={name}
          sources={[
            { id: 'theirs', label: by ? `${words.edit.by} ${by}` : words.edit.changed, load: theirs },
            { id: 'mine', label: words.edit.unsaved, load: () => Promise.resolve(mine) },
          ]}
          older="theirs"
          later="mine"
          onClose={() => setMine(null)}
        />
      )}
    </>
  );
}
