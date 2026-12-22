import { useEffect, useState } from 'react';
import { Badge, Button, EmptyState, Status, Tooltip } from '@nalet/design-system';
import { couldntLoadWords, detailsOf, reasonOf, type LoadFailure } from '../lib/couldntLoad';
import { inviteOf, type Person } from '../lib/people';
import { cellWords, stateWords } from '../lib/peopleWords';

// The values of a person as the list and their page show them.

export function RoleBadges({ p }: { p: Person }) {
  return (
    <span className="ppl-badges">
      <Badge tone={p.role === 'admin' ? 'blue' : 'neutral'}>{p.role === 'admin' ? cellWords.admin : cellWords.user}</Badge>
      {p.managed === 'keycloak' && <Badge tone="neutral">{cellWords.identityProvider}</Badge>}
    </span>
  );
}

export function EnabledStatus({ p }: { p: Person }) {
  return <Status state={p.enabled ? 'success' : 'neutral'} text={p.enabled ? cellWords.enabled : cellWords.disabled} />;
}

// What became of the newest invite link, with its hint on hover and focus; a
// dash where none was sent.
export function InviteValue({ p, now }: { p: Person; now: number }) {
  const invite = inviteOf(p, now);
  if (!invite) return <span className="ppl-dim">{cellWords.noInvite}</span>;
  return (
    <Tooltip content={invite.hint} className="ppl-hint">
      <Badge tone={invite.tone}>{invite.text}</Badge>
    </Tooltip>
  );
}

// How long a page shows nothing while it loads, so that a quick answer doesn't
// flash a loading state.
const QUIET_MS = 400;

// Loading is a page whose answer is on the way: nothing for 0.4 seconds, then
// grey blocks in the shape of what is coming, which hold still. A screen reader
// hears it once, when the blocks appear.
const BLOCKS = {
  rows: ['head', 'row', 'row', 'row', 'row', 'row'],
  person: ['heading', 'facts', 'field', 'field', 'field'],
  security: ['facts', 'facts', 'facts', 'facts'],
};

export function Loading({ shape }: { shape: keyof typeof BLOCKS }) {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setShown(true), QUIET_MS);
    return () => window.clearTimeout(timer);
  }, []);
  return (
    <div className="ppl-loading">
      <span className="nc-sr-only" role="status">
        {shown ? stateWords.loading : ''}
      </span>
      {shown && (
        <div className={`ppl-loading__blocks ppl-loading__blocks--${shape}`} aria-hidden="true">
          {BLOCKS[shape].map((block, i) => (
            <div key={i} className={`ppl-loading__${block}`} />
          ))}
        </div>
      )}
    </div>
  );
}

// What title names couldn't load, the people unless it says otherwise: why, by
// the answer's status, try again, and the status under details.
export function CouldntLoad({ failure, onTryAgain, title = stateWords.couldnt }: { failure: LoadFailure; onTryAgain: () => void; title?: string }) {
  return (
    <EmptyState
      illustration="error"
      title={title}
      description={reasonOf(failure) ?? couldntLoadWords.reasons.refused}
      actions={<Button onClick={onTryAgain}>{stateWords.tryAgain}</Button>}
      details={detailsOf(failure) ?? undefined}
    />
  );
}
