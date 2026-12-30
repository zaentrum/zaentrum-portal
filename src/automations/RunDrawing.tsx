// The view drawing of a run (R.C52): the editor's drawing on the flow the run
// runs, to read. It is loaded with this view alone.
import { useRef } from 'react';
import type { Definition } from '../lib/flow/form';
import type { Mark } from '../lib/flowList';
import type { Palette } from '../lib/palette';
import type { Sight } from '../lib/runDrawing';
import type { Choice } from '../lib/runItems';
import Drawing from './editor/Drawing';
import type { Sight as Reach } from './editor/reach';
import './editor/editor.css';

// A run's flow has no problems to mark.
const NONE: Mark[] = [];
const nothing = () => {};

export interface RunDrawingProps {
  definition: Definition;
  palette: Palette | null;
  run: Sight;
  selected: string | null;
  // The step that stands in the middle as the drawing comes: the one selected.
  middle: string | null;
  onSelect: (id: string) => void;
  onItem: (frame: string, how: Choice) => void;
}

export default function RunDrawing({ definition, palette, run, selected, middle, onSelect, onItem }: RunDrawingProps) {
  const reach = useRef<Reach>(null);
  return (
    // A press selects, as the space key and enter do. One step is always
    // selected: what would let it go, the space key on it and escape, does
    // nothing and says nothing.
    <div
      className="automations__drawing"
      onKeyDownCapture={(event) => {
        // A field on a frame's head has its keys to itself.
        if ((event.target as HTMLElement).closest('.item-field')) return;
        const id = (event.target as HTMLElement).closest<HTMLElement>('[data-nc-card]')?.dataset.ncCard;
        if (event.key !== 'Escape' && !(event.key === ' ' && id !== undefined && id === selected)) return;
        event.preventDefault();
        event.stopPropagation();
      }}
      onClick={(event) => {
        const id = (event.target as HTMLElement).closest<HTMLElement>('[data-nc-card]')?.dataset.ncCard;
        if (id !== undefined) onSelect(id);
      }}
    >
      <Drawing
        sight={reach}
        definition={definition}
        palette={palette}
        marks={NONE}
        run={run}
        middle={middle}
        selected={selected}
        connection={null}
        readOnly
        onSelect={onSelect}
        onOpen={onSelect}
        onChange={nothing}
        onLetGo={nothing}
        onSelectConnection={nothing}
        onLetGoConnection={nothing}
        onAdd={nothing}
        onDrop={nothing}
        onOpenEnd={nothing}
        onItem={onItem}
        onReach={(field) => reach.current?.bring(field)}
      />
    </div>
  );
}
