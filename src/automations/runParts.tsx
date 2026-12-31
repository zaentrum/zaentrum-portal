import type { ReactNode } from 'react';
import { Button, Status } from '@nalet/design-system';
import { shown } from '../lib/automations';
import { STATE_STATUS, countText, startedBy, stateWord, type RunFacts } from '../lib/automationRuns';
import { words } from '../lib/automationsWords';
import { dateText } from '../lib/date';
import { occurredBefore } from '../lib/questions';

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
export function Under({ value, under }: { value: string; under?: ReactNode | ReactNode[] }) {
  const lines = (Array.isArray(under) ? under : [under]).filter(Boolean);
  if (lines.length === 0) return <span className="automations__data automations__word">{value}</span>;
  return (
    <span className="automations__titled">
      <span className="automations__data automations__word">{value}</span>
      {lines.map((line, i) => (
        <bdi key={i} className="automations__data automations__label">
          {line}
        </bdi>
      ))}
    </span>
  );
}

// fact is the label of the fact that started the run, where the page knows the
// palette; other leads to the run it is inside, or to the one that failed.
export function StartedBy({ run, fact, other }: { run: RunFacts; fact?: string; other?: ReactNode }) {
  const by = startedBy(run);
  const at = fact === undefined ? null : occurredBefore(run);
  return (
    <Under
      value={by.kind}
      under={[
        by.person,
        fact === undefined ? null : shown(fact),
        at && (
          <time key="at" dateTime={at}>
            {dateText(at)}
          </time>
        ),
        other,
      ]}
    />
  );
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
