// The palette (R.C46): a search, the starts, the flow's own kinds, then each
// service's commands, all as the palette's answer names them. One is added by a
// press or by Enter; a command's summary shows over its name.
import { useState, type RefObject } from 'react';
import { Button, Input } from '@nalet/design-system';
import { CANVAS_DRAG_TYPE } from '@nalet/design-system/canvas';
import { Search } from 'lucide-react';
import { shown } from '../../lib/automations';
import { words } from '../../lib/automationsWords';
import type { Palette as Answer } from '../../lib/palette';
import { groupsOf, kindOfItem, type Item } from '../../lib/steps';
import { KindIcon } from '../FlowList';
import { Data, FullName } from '../parts';

export function Palette({
  palette,
  self,
  asked,
  onAdd,
  onBack,
  searchRef,
}: {
  palette: Answer;
  // The automation that is edited.
  self: string;
  // A step is asked for after another: no start stands there.
  asked: boolean;
  onAdd: (item: Item) => void;
  // Escape goes back to where the palette was called from.
  onBack: () => void;
  searchRef: RefObject<HTMLInputElement | null>;
}) {
  const [search, setSearch] = useState('');
  const groups = groupsOf(palette, search, self).filter((g) => !asked || g.key !== 'start');
  const add = (item: Item) => {
    setSearch('');
    onAdd(item);
  };
  return (
    <div
      className="flow-palette"
      onKeyDown={(e) => {
        if (e.key !== 'Escape') return;
        e.preventDefault();
        e.stopPropagation();
        // What was searched for goes first.
        if (search) setSearch('');
        else onBack();
      }}
    >
      <Input
        ref={searchRef}
        type="search"
        aria-label={words.edit.search}
        placeholder={words.edit.search}
        leading={<Search aria-hidden size={14} />}
        value={search}
        onChange={(e) => setSearch(e.target.value)}
        onKeyDown={(e) => {
          // Enter adds the first that is found; where a step is asked for, only
          // once something was searched for.
          if (e.key !== 'Enter' || !groups.length || (asked && !search.trim())) return;
          e.preventDefault();
          add(groups[0].items[0].item);
        }}
      />
      {groups.map((group) => (
        <div key={group.key} role="group" aria-labelledby={`flow-palette-${group.key}`} className="flow-palette__group">
          <span id={`flow-palette-${group.key}`} className="automations__label">
            <Data text={group.title} />
          </span>
          {group.items.map((listed) => (
            <Button
              key={listed.key}
              variant="ghost"
              size="sm"
              title={listed.summary && shown(listed.summary)}
              onClick={() => add(listed.item)}
              // Or dragged onto the drawing.
              draggable
              onDragStart={(e) => e.dataTransfer.setData(CANVAS_DRAG_TYPE, listed.key)}
              leading={<KindIcon kind={kindOfItem(listed.item)} start={listed.item.of === 'start'} />}
            >
              {listed.name ? (
                <span className="automations__titled">
                  <Data text={listed.label} />
                  <FullName name={listed.name} />
                </span>
              ) : (
                <Data text={listed.label} />
              )}
              {listed.word && <span className="automations__label flow-palette__word">{listed.word}</span>}
            </Button>
          ))}
        </div>
      ))}
    </div>
  );
}
