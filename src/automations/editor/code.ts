// The field of the view code (R.C46), on CodeMirror: numbered lines, the colours
// of the reader's own parts of a line, `layout` folded, the faults and problems
// behind their lines. It holds no history of its own: undo and redo are the
// editor's, over all views. What another view changed is written into it line
// by line, so that the cursor and what is folded stay. plain: the text is a
// script step's, with no colours of the YAML and nothing to fold.
import { Annotation, ChangeSet, Compartment, EditorSelection, EditorState, Prec, StateEffect, StateField, type Extension, type Transaction, type TransactionSpec } from '@codemirror/state';
import {
  Decoration,
  EditorView,
  ViewPlugin,
  WidgetType,
  highlightActiveLine,
  highlightActiveLineGutter,
  highlightSpecialChars,
  keymap,
  lineNumbers,
  type DecorationSet,
  type KeyBinding,
  type ViewUpdate,
} from '@codemirror/view';
import {
  cursorCharLeft,
  cursorCharRight,
  cursorDocEnd,
  cursorDocStart,
  cursorGroupLeft,
  cursorGroupRight,
  cursorLineBoundaryBackward,
  cursorLineBoundaryForward,
  cursorLineDown,
  cursorLineUp,
  cursorPageDown,
  cursorPageUp,
  deleteCharBackward,
  deleteCharForward,
  deleteGroupBackward,
  deleteGroupForward,
  selectAll,
  selectCharLeft,
  selectCharRight,
  selectDocEnd,
  selectDocStart,
  selectGroupLeft,
  selectGroupRight,
  selectLineBoundaryBackward,
  selectLineBoundaryForward,
  selectLineDown,
  selectLineUp,
  selectPageDown,
  selectPageUp,
} from '@codemirror/commands';
import { changesBetween, layoutFold, normalized, unseen } from '../../lib/codeText';
import { paint, type Span } from '../../lib/flow/paint';

// What stands behind a line: a fault, which is the line's own, or a problem or a
// hint.
export interface Note {
  line: number;
  tone: 'fault' | 'problem' | 'hint';
  // field: the field, where it is not written on the line.
  field: string;
  word: string;
}

export interface CodeHandlers {
  // What stands in the field after a person changed it there.
  typed: (code: string) => void;
  // The person moved the cursor, or changed the text.
  moved: () => void;
  left: () => void;
  undo: () => void;
  redo: () => void;
}

// A change that another view made.
const SYNC = Annotation.define<boolean>();

// ─── the colours ─────────────────────────────────────────────────────────────

const MARKS = { key: Decoration.mark({ class: 'cm-key' }), quoted: Decoration.mark({ class: 'cm-quoted' }), comment: Decoration.mark({ class: 'cm-remark' }) };

// The whole text is painted once after a change: a block of text is only known
// from where it begins. What is drawn is what is seen.
export const colours = ViewPlugin.fromClass(
  class {
    spans: Span[][];
    decorations: DecorationSet;
    constructor(view: EditorView) {
      this.spans = paint(view.state.doc.toString().split('\n'));
      this.decorations = this.draw(view);
    }
    update(update: ViewUpdate) {
      if (update.docChanged) this.spans = paint(update.state.doc.toString().split('\n'));
      if (update.docChanged || update.viewportChanged) this.decorations = this.draw(update.view);
    }
    draw(view: EditorView): DecorationSet {
      const out = [];
      for (const { from, to } of view.visibleRanges) {
        for (let pos = from; pos <= to; ) {
          const line = view.state.doc.lineAt(pos);
          for (const s of this.spans[line.number - 1] ?? []) out.push(MARKS[s.as].range(line.from + s.from, line.from + s.to));
          pos = line.to + 1;
        }
      }
      return Decoration.set(out, true);
    }
  },
  { decorations: (v) => v.decorations },
);

// ─── faults and problems ─────────────────────────────────────────────────────

const setNotes = StateEffect.define<Note[]>();

class NoteWidget extends WidgetType {
  private note: Note;
  constructor(note: Note) {
    super();
    this.note = note;
  }
  eq(other: NoteWidget) {
    return other.note.word === this.note.word && other.note.field === this.note.field && other.note.tone === this.note.tone;
  }
  toDOM() {
    const span = document.createElement('span');
    span.className = `cm-note cm-note--${this.note.tone}`;
    // The list under the field says it, and it is told once when it appears.
    span.setAttribute('aria-hidden', 'true');
    if (this.note.field) span.appendChild(document.createElement('span')).textContent = this.note.field;
    span.appendChild(document.createElement('span')).textContent = this.note.word;
    return span;
  }
}

const noteField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(value, tr) {
    let set = value.map(tr.changes);
    for (const e of tr.effects) {
      if (!e.is(setNotes)) continue;
      const out = [];
      for (const note of e.value) {
        if (note.line < 1 || note.line > tr.state.doc.lines) continue;
        const line = tr.state.doc.line(note.line);
        if (note.tone === 'fault') out.push(Decoration.line({ class: 'cm-wrong' }).range(line.from));
        out.push(Decoration.widget({ widget: new NoteWidget(note), side: 2 }).range(line.to));
      }
      set = Decoration.set(out, true);
    }
    return set;
  },
  provide: (f) => EditorView.decorations.from(f),
});

// ─── layout, folded ──────────────────────────────────────────────────────────

// The lines of layout are folded only while nothing in them is to be seen:
// neither the cursor, nor what was just typed, nor a fault or a problem.

type Fold = NonNullable<ReturnType<typeof layoutFold>>;

const setFolded = StateEffect.define<boolean>();

const foldOf = (state: EditorState) => layoutFold(state.doc.toString());

// Folded again, the cursor doesn't stay in what is hidden.
function close(view: EditorView): void {
  const fold = foldOf(view.state);
  const { anchor, head } = view.state.selection.main;
  const inside = fold && [anchor, head].some((p) => p > fold.from && p < fold.to);
  view.dispatch({ effects: setFolded.of(true), ...(inside ? { selection: { anchor: fold.from } } : null) });
}

const open = (view: EditorView): void => view.dispatch({ effects: setFolded.of(false) });

// The button that stands for the lines of layout, or that folds them.
class FoldButton extends WidgetType {
  private folded: boolean;
  constructor(folded: boolean) {
    super();
    this.folded = folded;
  }
  eq(other: FoldButton) {
    return other.folded === this.folded;
  }
  toDOM(view: EditorView) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = this.folded ? 'cm-fold cm-fold--closed' : 'cm-fold';
    // The field's own name in the code.
    button.setAttribute('aria-label', 'layout');
    button.setAttribute('aria-expanded', String(!this.folded));
    button.textContent = this.folded ? '…' : '⌄';
    button.onclick = (event) => {
      event.preventDefault();
      (this.folded ? open : close)(view);
      view.dom.querySelector<HTMLElement>('.cm-fold')?.focus();
    };
    return button;
  }
  // Its keys and presses are its own.
  ignoreEvent() {
    return true;
  }
}

function inSight(tr: Transaction, { from, to }: Fold): boolean {
  if (tr.state.selection.ranges.some((r) => [r.anchor, r.head].some((p) => p > from && p < to))) return true;
  // Typed or pasted at its end: what came is one of the folded lines now.
  let came = false;
  if (!tr.annotation(SYNC) && tr.state.selection.main.head === to)
    tr.changes.iterChanges((_a, _b, start, end) => {
      if (end > start && start < to && end > from) came = true;
    });
  tr.state.field(noteField).between(from, to, (at) => {
    if (at > from && at <= to) came = true;
  });
  return came;
}

const foldField = StateField.define<{ folded: boolean; decorations: DecorationSet }>({
  create: (state) => folding(true, foldOf(state)),
  update(value, tr) {
    let folded = value.folded;
    for (const e of tr.effects) if (e.is(setFolded)) folded = e.value;
    const changed = tr.docChanged || folded !== value.folded;
    // Only a folded place can hide something new.
    if (!changed && !(folded && (tr.selection || tr.effects.some((e) => e.is(setNotes))))) return value;
    const fold = foldOf(tr.state);
    if (folded && fold && inSight(tr, fold)) folded = false;
    else if (!changed) return value;
    return folding(folded, fold);
  },
  provide: (f) => [
    EditorView.decorations.from(f, (v) => v.decorations),
    EditorView.atomicRanges.of((view) => view.state.field(f).decorations),
  ],
});

function folding(folded: boolean, fold: Fold | null): { folded: boolean; decorations: DecorationSet } {
  if (!fold) return { folded, decorations: Decoration.none };
  const widget = new FoldButton(folded);
  const set = folded
    ? Decoration.replace({ widget }).range(fold.from, fold.to)
    : Decoration.widget({ widget, side: 1 }).range(fold.from);
  return { folded, decorations: Decoration.set([set]) };
}

// A key takes nothing that is folded away: a deletion there opens the fold and
// no more. From a cursor that is any that reaches into it, from a selection one
// of what is in it alone; a selection of more goes as it was made.
const keepsFolded = EditorState.transactionFilter.of((tr) => {
  if (!tr.docChanged || tr.annotation(SYNC) || !tr.startState.field(foldField).folded) return tr;
  const fold = foldOf(tr.startState);
  if (!fold) return tr;
  const cursor = tr.startState.selection.main.empty;
  let takes = false;
  tr.changes.iterChanges((from, to) => {
    if (to > from && from < fold.to && to > fold.from && (cursor || (from >= fold.from && to <= fold.to))) takes = true;
  });
  return takes ? { effects: setFolded.of(false) } : tr;
});

// ─── the keys ────────────────────────────────────────────────────────────────

// A new line stands as far in as the one before it. In a script a line of
// spaces alone is left empty: the code writes such a text on one line.
function keepIndent(view: EditorView, trim = false): boolean {
  const { state } = view;
  // A change of the page's own, which a field to read alone is not asked about.
  if (state.readOnly) return false;
  view.dispatch(
    state.changeByRange((range) => {
      const line = state.doc.lineAt(range.from);
      const insert = '\n' + /^ */.exec(line.text.slice(0, range.from - line.from))![0];
      const from = trim && /^ +$/.test(line.text.slice(0, range.from - line.from)) ? line.from : range.from;
      return { changes: { from, to: range.to, insert }, range: EditorSelection.cursor(from + insert.length) };
    }),
    { scrollIntoView: true, userEvent: 'input' },
  );
  return true;
}

// The keys a text field has. Tab is none of them: it goes on to the next
// control.
const MOVES: KeyBinding[] = [
  { key: 'ArrowLeft', run: cursorCharLeft, shift: selectCharLeft },
  { key: 'ArrowRight', run: cursorCharRight, shift: selectCharRight },
  { key: 'Mod-ArrowLeft', mac: 'Alt-ArrowLeft', run: cursorGroupLeft, shift: selectGroupLeft },
  { key: 'Mod-ArrowRight', mac: 'Alt-ArrowRight', run: cursorGroupRight, shift: selectGroupRight },
  { mac: 'Cmd-ArrowLeft', run: cursorLineBoundaryBackward, shift: selectLineBoundaryBackward },
  { mac: 'Cmd-ArrowRight', run: cursorLineBoundaryForward, shift: selectLineBoundaryForward },
  { key: 'ArrowUp', run: cursorLineUp, shift: selectLineUp },
  { key: 'ArrowDown', run: cursorLineDown, shift: selectLineDown },
  { mac: 'Cmd-ArrowUp', run: cursorDocStart, shift: selectDocStart },
  { mac: 'Cmd-ArrowDown', run: cursorDocEnd, shift: selectDocEnd },
  { key: 'PageUp', run: cursorPageUp, shift: selectPageUp },
  { key: 'PageDown', run: cursorPageDown, shift: selectPageDown },
  { key: 'Home', run: cursorLineBoundaryBackward, shift: selectLineBoundaryBackward },
  { key: 'End', run: cursorLineBoundaryForward, shift: selectLineBoundaryForward },
  { key: 'Mod-Home', run: cursorDocStart, shift: selectDocStart },
  { key: 'Mod-End', run: cursorDocEnd, shift: selectDocEnd },
  { key: 'Mod-a', run: selectAll },
  { key: 'Backspace', run: deleteCharBackward, shift: deleteCharBackward },
  { key: 'Delete', run: deleteCharForward },
  { key: 'Mod-Backspace', mac: 'Alt-Backspace', run: deleteGroupBackward },
  { key: 'Mod-Delete', mac: 'Alt-Delete', run: deleteGroupForward },
];

const enter = (trim: boolean): KeyBinding => {
  const run = (view: EditorView) => keepIndent(view, trim);
  return { key: 'Enter', run, shift: run };
};

// As every page writes a sign that can't be seen.
export function unseenSign(code: number): HTMLElement {
  const span = document.createElement('span');
  span.className = 'cm-unseen';
  span.textContent = code > 0xffff ? `\\u{${code.toString(16)}}` : `\\u${code.toString(16).padStart(4, '0')}`;
  return span;
}

export const special = highlightSpecialChars({ specialChars: unseen(), render: unseenSign });

// The field outlives its place on the page: what stands in it, its cursor and
// what is folded are kept while another view is shown, and the element is made
// anew where it is shown again.
export class CodeView {
  private view: EditorView | null = null;
  private kept: EditorState;
  // What is to be in sight when the field stands again, and whether it then
  // takes the focus.
  private scrolled: StateEffect<unknown> | undefined;
  private wanted = false;
  // Where a change of another view was made last.
  private changedAt: number | null = null;
  // What the page says of the field to a screen reader, beside its name.
  private described = new Compartment();

  constructor(code: string, label: string, handlers: () => CodeHandlers, readOnly = false, plain = false) {
    const undo = () => (handlers().undo(), true);
    const redo = () => (handlers().redo(), true);
    const extensions: Extension[] = [
      // To read alone: the cursor moves and layout opens, and no key writes.
      EditorState.readOnly.of(readOnly),
      // A script to read alone is no field to write in; the keyboard reaches it.
      ...(readOnly && plain ? [EditorView.editable.of(false), EditorView.contentAttributes.of({ tabindex: '0' })] : []),
      lineNumbers(),
      highlightActiveLine(),
      highlightActiveLineGutter(),
      special,
      noteField,
      ...(plain ? [] : [colours, foldField, keepsFolded]),
      this.described.of([]),
      EditorView.lineWrapping,
      EditorView.contentAttributes.of({ 'aria-label': label, spellcheck: 'false', autocorrect: 'off', autocapitalize: 'off', translate: 'no' }),
      // Undo and redo as the page reads them. The keymap takes a small "z" with
      // Shift held, as Caps Lock makes it, for undo.
      Prec.high(
        EditorView.domEventHandlers({
          keydown: (event) => {
            if (!(event.ctrlKey || event.metaKey) || event.altKey || event.key.toLowerCase() !== 'z') return false;
            event.preventDefault();
            return event.shiftKey ? redo() : undo();
          },
        }),
      ),
      keymap.of([
        { key: 'Mod-z', run: undo, shift: redo, preventDefault: true },
        // Not on a Mac, where ⌘Y is the browser's.
        { win: 'Ctrl-y', linux: 'Ctrl-y', run: redo, preventDefault: true },
        ...(plain
          ? []
          : [
              { key: 'Ctrl-Shift-[', mac: 'Cmd-Alt-[', run: (v: EditorView) => (close(v), true) },
              { key: 'Ctrl-Shift-]', mac: 'Cmd-Alt-]', run: (v: EditorView) => (open(v), true) },
            ]),
        ...MOVES,
        enter(plain),
      ]),
      EditorView.domEventHandlers({
        // Undo from a menu, not by its keys.
        beforeinput: (event) => {
          if (event.inputType !== 'historyUndo' && event.inputType !== 'historyRedo') return false;
          event.preventDefault();
          return event.inputType === 'historyUndo' ? undo() : redo();
        },
        blur: () => void handlers().left(),
      }),
      EditorView.updateListener.of((update) => {
        const person = update.transactions.filter((t) => !t.annotation(SYNC));
        if (update.docChanged && person.some((t) => t.docChanged)) handlers().typed(update.state.doc.toString());
        if (person.some((t) => (t.selection || t.docChanged) && ['select', 'input', 'delete', 'move'].some((e) => t.isUserEvent(e)))) handlers().moved();
      }),
    ];
    this.kept = EditorState.create({ doc: normalized(code), extensions });
  }

  private get state(): EditorState {
    return this.view?.state ?? this.kept;
  }

  private dispatch(spec: TransactionSpec): void {
    if (this.view) this.view.dispatch(spec);
    else this.kept = this.kept.update(spec).state;
  }

  // The cursor at a place, and the place in sight.
  private put(pos: number, y: 'center' | 'nearest'): void {
    const scroll = EditorView.scrollIntoView(pos, { y });
    if (!this.view) this.scrolled = scroll;
    this.dispatch({ selection: { anchor: pos }, effects: scroll });
  }

  attach(parent: HTMLElement): void {
    this.view = new EditorView({ state: this.kept, parent, scrollTo: this.scrolled });
    if (this.wanted) this.view.focus();
    this.wanted = false;
  }

  detach(): void {
    const view = this.view;
    if (!view) return;
    this.kept = view.state;
    this.scrolled = view.scrollSnapshot();
    // Taken off the page with the focus in it and put back at once, as React
    // does in development: it has it again. Later it isn't asked for any more:
    // the person has gone on.
    if (view.hasFocus) {
      this.wanted = true;
      queueMicrotask(() => (this.wanted = false));
    }
    this.view = null;
    view.destroy();
  }

  text(): string {
    return this.state.doc.toString();
  }

  // What another view made of the code, written into the lines that differ.
  sync(code: string): void {
    const changes = changesBetween(this.text(), normalized(code));
    if (!changes.length) return;
    const set = ChangeSet.of(changes, this.state.doc.length);
    this.changedAt = set.mapPos(changes[changes.length - 1].to, 1);
    this.dispatch({ changes: set, annotations: SYNC.of(true) });
  }

  // The cursor behind what was changed last, as undo and redo leave it.
  toChange(): void {
    if (this.changedAt !== null) this.put(Math.min(this.changedAt, this.state.doc.length), 'nearest');
  }

  notes(notes: Note[]): void {
    this.dispatch({ effects: setNotes.of(notes) });
  }

  describe(attributes: Record<string, string>): void {
    this.dispatch({ effects: this.described.reconfigure(EditorView.contentAttributes.of(attributes)) });
  }

  // The line the cursor stands in, from 1.
  line(): number {
    return this.state.doc.lineAt(this.state.selection.main.head).number;
  }

  // The cursor to the start of a line's words, the line in sight; focus: the
  // field takes it, where it isn't on the page yet as soon as it is.
  go(line: number, focus: boolean): void {
    const { doc } = this.state;
    const at = doc.line(Math.max(1, Math.min(line, doc.lines)));
    this.put(at.from + /^ */.exec(at.text)![0].length, 'center');
    if (focus) this.focus();
  }

  focus(): void {
    if (this.view) this.view.focus();
    else this.wanted = true;
  }

  get focused(): boolean {
    return this.view?.hasFocus ?? false;
  }
}
