import { useEffect } from 'react';

// useConsoleSheet links a hosted console's stylesheet, which ships beside its
// bundle, while the console is on the page, and takes it out again when the
// person leaves it (#10). A console's sheet comes after the shell's, so it
// wins every tie between rules for one class: left in the page, it would
// restyle the shell's own pages for the rest of the visit. The sheet of the
// console that is open applies, and no other.
export function useConsoleSheet(base: string, key: string): void {
  useEffect(() => {
    const link = document.createElement('link');
    link.rel = 'stylesheet';
    link.href = `${base}embed/assets/console.css`;
    link.dataset.app = key;
    document.head.appendChild(link);
    return () => link.remove();
  }, [base, key]);
}
