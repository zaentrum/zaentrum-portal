import { useSyncExternalStore } from 'react';

// Below 768 pixels the editor doesn't open: the flow is shown as a list, to
// read (R.C46).
const query = () => window.matchMedia('(max-width: 767.98px)');

export function useNarrow(): boolean {
  return useSyncExternalStore(
    (changed) => {
      const media = query();
      media.addEventListener('change', changed);
      return () => media.removeEventListener('change', changed);
    },
    () => query().matches,
  );
}
