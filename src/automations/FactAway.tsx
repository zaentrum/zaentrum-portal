// A fact nobody sends (R.C49): its label and that it is away, in the warning
// colour, as a storage that isn't there.
import { Facts, Status } from '@nalet/design-system';
import { words } from '../lib/automationsWords';
import type { Palette } from '../lib/palette';
import { factLabel } from '../lib/questions';
import { Data, useLoad } from './parts';

export function FactAway({ label }: { label: string }) {
  return (
    <span className="automations__titled">
      <Data text={label} />
      <Status state="warning">{words.away}</Status>
    </span>
  );
}

// Those of the installation's that automations name, on their list. Their
// labels are the palette's, read only where there is one.
export default function FactsAway({ names }: { names: string[] }) {
  const palette = useLoad<Palette>('/automation-steps');
  return (
    <Facts
      items={[
        {
          id: 'facts-away',
          name: words.start.fact,
          value: (
            <ul className="automations__list">
              {names.map((name) => (
                <li key={name}>
                  <FactAway label={factLabel(palette.data, name)} />
                </li>
              ))}
            </ul>
          ),
        },
      ]}
    />
  );
}
