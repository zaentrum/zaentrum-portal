// compare (R.C53) as the three places that open it have it: the versions, two
// admins' banner and the question of a script. The comparison itself is loaded
// once it is opened.
import { lazy, Suspense } from 'react';
import { ApiError } from '../lib/api';
import { words } from '../lib/automationsWords';
import type { DraftDoc } from '../lib/draft';
import { loadedAnew } from '../lib/loadedAnew';
import type { CompareProps, Source } from './compare/Compare';
import type { useSend } from './parts';

const Compare = lazy(() => loadedAnew(import('./compare/Compare')));

export function Comparison(props: CompareProps) {
  return (
    <Suspense fallback={null}>
      <Compare {...props} />
    </Suspense>
  );
}

type Send = ReturnType<typeof useSend>;

export const versionSource = (send: Send, path: string, version: number): Source => ({
  id: String(version),
  label: `${words.field.version} ${version}`,
  load: async () => (await send<{ code: string }>(`${path}/versions/${version}`)).code,
});

// The draft as the server holds it. One that is gone is refused, never compared
// as an empty flow.
export const draftSource = (send: Send, path: string): Source => ({
  id: 'draft',
  label: words.field.draft,
  load: async () => {
    const { code } = await send<DraftDoc>(`${path}/draft`);
    if (code === null) throw new ApiError(409, JSON.stringify({ error: 'no-draft' }));
    return code;
  },
});
