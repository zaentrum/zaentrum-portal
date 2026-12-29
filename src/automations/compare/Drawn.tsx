// The later of two compared flows, drawn and read alone (R.C53): new and
// changed at its steps, and beside it those that are gone, each with where its
// exits led.
import { useId } from 'react';
import { Facts, Heading } from '@nalet/design-system';
import { words } from '../../lib/automationsWords';
import { differences, type Gone } from '../../lib/compare';
import type { Definition } from '../../lib/flow/form';
import Drawing from '../editor/Drawing';
import '../editor/editor.css';
import { KindIcon, kindWord } from '../FlowList';
import { Data } from '../parts';

// Nothing of a compared flow is selected, opened or changed.
const none = () => {};

export default function Drawn({ older, later }: { older: Definition; later: Definition }) {
  const { marks, gone } = differences(older, later);
  const says = new Map([...marks].map(([id, mark]) => [id, words.approve[mark]]));
  return (
    <div className="compare__drawn">
      <Drawing
        definition={later}
        palette={null}
        marks={[]}
        differs={says}
        selected={null}
        connection={null}
        readOnly
        grey={false}
        sight={null}
        onChange={none}
        onSelect={none}
        onLetGo={none}
        onSelectConnection={none}
        onLetGoConnection={none}
        onOpen={none}
        onAdd={none}
        onDrop={none}
        onOpenEnd={none}
      />
      {gone.length > 0 && <GoneList gone={gone} />}
    </div>
  );
}

function GoneList({ gone }: { gone: Gone[] }) {
  const id = useId();
  return (
    <section className="compare__gone" aria-labelledby={id}>
      <Heading level={2} id={id}>
        {words.approve.gone}
      </Heading>
      <ul className="automations__list">
        {gone.map((g) => (
          <li key={g.id}>
            <span className="automations__titled">
              <KindIcon kind={g.kind} start={g.start} />
              <span className="automations__label">{kindWord(g.kind, g.start)}</span>
              <Data text={g.title || g.id} />
            </span>
            <Facts
              items={g.exits.map((e) => ({
                id: e.name,
                name: words.exit[e.name] ?? <Data text={e.name} />,
                value: e.to ? <Data text={e.to} /> : '—',
              }))}
            />
          </li>
        ))}
      </ul>
    </section>
  );
}
