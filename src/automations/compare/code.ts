// Two codes side by side, or under 1,024 pixels the one after the other
// (R.C53), on CodeMirror's merge view: the lines that differ are marked, a run
// of equal lines is folded and a press opens it. Both are read alone.
import { EditorState, type Extension } from '@codemirror/state';
import { EditorView, ViewPlugin, lineNumbers, type ViewUpdate } from '@codemirror/view';
import { MergeView, unifiedMergeView } from '@codemirror/merge';
import { colours, special } from '../editor/code';

const FOLDED = { margin: 3, minSize: 4 };

// The fold of equal lines is a button: it takes the focus, and Enter or the
// space bar press it.
const folds = ViewPlugin.fromClass(
  class {
    constructor(view: EditorView) {
      this.mark(view);
    }
    update(update: ViewUpdate) {
      this.mark(update.view);
    }
    mark(view: EditorView) {
      view.requestMeasure({
        key: this,
        read: () => Array.from(view.dom.querySelectorAll<HTMLElement>('.cm-collapsedLines:not([role])')),
        write: (found) => {
          for (const fold of found) {
            fold.setAttribute('role', 'button');
            fold.tabIndex = 0;
          }
        },
      });
    }
  },
);

function read(label: string): Extension[] {
  return [
    EditorState.readOnly.of(true),
    EditorView.editable.of(false),
    // The number of the lines that are folded, and no words.
    EditorState.phrases.of({ '$ unchanged lines': '⋯ $' }),
    lineNumbers(),
    special,
    colours,
    folds,
    EditorView.lineWrapping,
    EditorView.contentAttributes.of({ 'aria-label': label, tabindex: '0', translate: 'no' }),
  ];
}

export interface Compared {
  code: string;
  label: string;
}

// Draws the comparison into its place and answers how to take it away again.
export function comparison(host: HTMLElement, older: Compared, later: Compared, beside: boolean): () => void {
  const view = beside
    ? new MergeView({
        parent: host,
        a: { doc: older.code, extensions: read(older.label) },
        b: { doc: later.code, extensions: read(later.label) },
        collapseUnchanged: FOLDED,
      })
    : new EditorView({
        parent: host,
        doc: later.code,
        extensions: [...read(`${older.label} → ${later.label}`), unifiedMergeView({ original: older.code, mergeControls: false, collapseUnchanged: FOLDED })],
      });
  const press = (event: KeyboardEvent) => {
    const fold = event.target as HTMLElement;
    if (!fold.classList.contains('cm-collapsedLines') || (event.key !== 'Enter' && event.key !== ' ')) return;
    event.preventDefault();
    // The fold goes with the press; its text takes the focus.
    const text = fold.closest('.cm-editor')?.querySelector<HTMLElement>('.cm-content');
    fold.click();
    text?.focus({ preventScroll: true });
  };
  host.addEventListener('keydown', press);
  return () => {
    host.removeEventListener('keydown', press);
    view.destroy();
  };
}
