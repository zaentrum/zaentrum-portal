import { Button, Status } from '@nalet/design-system';
import { STATE_STATUS, countText, startedBy, stateWord, type RunFacts } from '../lib/automationRuns';
import { words } from '../lib/automationsWords';

// Between two calls of one press.
export const wait = (ms: number) => new Promise<void>((done) => window.setTimeout(done, ms));

// The sign and its word, of a row of steps and of a card of the drawing
// (R.C52). On a card text is the word with its value. heard is read out before
// a text that doesn't name its state.
export function RunStatus({ state, appearance, text, className, heard }: { state: string; appearance?: 'chip' | 'text'; text?: string; className?: string; heard?: string }) {
  return (
    <Status state={STATE_STATUS[state] ?? 'neutral'} appearance={appearance} className={className} stateLabel={heard}>
      {text ?? stateWord(state)}
    </Status>
  );
}

// A word of ours with what goes with it under it: the person under “by hand”.
export function Under({ value, under }: { value: string; under?: string }) {
  if (!under) return <span className="automations__data automations__word">{value}</span>;
  return (
    <span className="automations__titled">
      <span className="automations__data automations__word">{value}</span>
      <bdi className="automations__data automations__label">{under}</bdi>
    </span>
  );
}

export function StartedBy({ run }: { run: RunFacts }) {
  const by = startedBy(run);
  return <Under value={by.kind} under={by.person} />;
}

// Under a table that is read in pages: how much of it stands, and “show more”.
export function Shown({ shown, total, busy, onMore }: { shown: number; total: number; busy: boolean; onMore: () => void }) {
  return (
    <div className="automations__shown">
      {shown < total && (
        <Button variant="default" size="sm" loading={busy} onClick={onMore}>
          {words.action.more}
        </Button>
      )}
      <span className="automations__label">{words.run.of(countText(shown), countText(Math.max(total, shown)))}</span>
    </div>
  );
}
