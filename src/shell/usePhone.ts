import { useSyncExternalStore } from 'react';
import { isPhone } from '../lib/spaces';

const onResize = (changed: () => void) => {
  window.addEventListener('resize', changed);
  return () => window.removeEventListener('resize', changed);
};

// usePhone says whether the window is a phone's, held either way: less than
// 600 px on its short side. It follows the window as it is turned or resized.
export function usePhone(): boolean {
  return useSyncExternalStore(onResize, () => isPhone(window.innerWidth, window.innerHeight));
}
