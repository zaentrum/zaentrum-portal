// Two codes side by side, or under 1,024 pixels the one after the other
// (R.C53), on CodeMirror's merge view: the lines that differ are marked, a run
// of equal lines is folded and a press opens it. Both are read alone.
import { EditorState, type Extension } from '@codemirror/state';
import { EditorView, ViewPlugin, lineNumbers, type ViewUpdate } from '@codemirror/view';
import { MergeView, unifiedMergeView } from '@codemirror/merge';
import { unseen } from '../../lib/codeText';
import { colours, special, unseenSign } from '../editor/code';

const FOLDED = { margin: 3, minSize: 4 };

// One after the other, the library draws the lines that went by itself, past
// what shows the signs that can't be seen: they are written there too.
const signs = ViewPlugin.fromClass(
  class {
    constructor(view: EditorView) {
      this.write(view);
    }
    update(update: ViewUpdate) {
      this.write(update.view);
    }
    write(view: EditorView) {
      view.requestMeasure({
        key: this,
        read: () => {
          const found: Text[] = [];
          for (const went of Array.from(view.dom.querySelectorAll('.cm-deletedChunk'))) {
            const texts = document.createTreeWalker(went, NodeFilter.SHOW_TEXT);
            while (texts.nextNode()) if (unseen().test((texts.currentNode as Text).data)) found.push(texts.currentNode as Text);
          }
          return found;
        },
        write: (found) => {
          for (const text of found) {
            const parts: (string | Node)[] = [];
            let at = 0;
            for (const sign of text.data.matchAll(unseen())) {
              parts.push(text.data.slice(at, sign.index), unseenSign(sign[0].codePointAt(0)!));
              at = sign.index + sign[0].length;
            }
            text.replaceWith(...parts, text.data.slice(at));
          }
        },
      });
    }
  },
);

// One after the other. The library would fold a run of more than 2,000 lines
// that went, in its own words, and lose characters where it is opened: every run
// is drawn whole.
function unified(original: string): Extension {
  const merge = unifiedMergeView({ original, mergeControls: false, collapseUnchanged: FOLDED });
  for (const part of merge as unknown as { value?: { deletedChunkMaxLines?: number } }[]) {
    if (part.value?.deletedChunkMaxLines !== undefined) part.value.deletedChunkMaxLines = Infinity;
  }
  return [merge, signs];
}

// The fold of equal lines calls itself a button: here it takes the focus, and
// Enter or the space bar press it.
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
        read: () => Array.from(view.dom.querySelectorAll<HTMLElement>('.cm-collapsedLines:not([tabindex])')),
        write: (found) => {
          for (const fold of found) fold.tabIndex = 0;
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
        extensions: [...read(`${older.label} → ${later.label}`), unified(older.code)],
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
