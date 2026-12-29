import { useSyncExternalStore } from 'react';

function useMedia(query: string): boolean {
  return useSyncExternalStore(
    (changed) => {
      const media = window.matchMedia(query);
      media.addEventListener('change', changed);
      return () => media.removeEventListener('change', changed);
    },
    () => window.matchMedia(query).matches,
  );
}

// Below 768 pixels the editor doesn't open: the flow is shown as a list, to
// read (R.C46).
export const useNarrow = (): boolean => useMedia('(max-width: 767.98px)');

// From 1,024 pixels on two codes that are compared stand side by side (R.C53).
export const useBeside = (): boolean => useMedia('(min-width: 1024px)');

// From 1,200 pixels on the code stands beside the drawing (the view "both").
export const useWide = (): boolean => useMedia('(min-width: 1200px)');
