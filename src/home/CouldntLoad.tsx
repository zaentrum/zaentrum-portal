import { useEffect, useRef } from 'react';
import { Button, EmptyState } from '@nalet/design-system';
import { couldntLoadWords, detailsOf, reasonOf, type LoadFailure } from '../lib/couldntLoad';
import './couldntLoad.css';

// CouldntLoad is the home page when the spaces couldn't load (H.C15, figure
// 14): the design system's empty state of its error kind, at its large size,
// in the space's place and without the spaces bar. Its title says what
// couldn't load, the sentence under it why, by the answer's status; try again
// asks once more, and details, closed at first, holds the status and its
// reason phrase. try again has the focus each time the state appears, after a
// try again that failed too: the way out gets the focus first, and the state
// is in no live region, so the focus is what tells a screen reader.
export function CouldntLoad({ failure, onTryAgain }: { failure: LoadFailure; onTryAgain: () => void }) {
  const tryAgain = useRef<HTMLButtonElement>(null);
  useEffect(() => tryAgain.current?.focus(), []);
  return (
    <div className="lp-couldnt">
      <EmptyState
        illustration="error"
        size="lg"
        title={couldntLoadWords.title}
        description={reasonOrRefused(failure)}
        actions={<Button ref={tryAgain} onClick={onTryAgain}>{couldntLoadWords.tryAgain}</Button>}
        details={detailsOf(failure) ?? undefined}
      />
    </div>
  );
}

// CouldntLoadLine is the line above the spaces a page still holds when asking
// again failed: the same words, the title and the reason.
export function CouldntLoadLine({ failure }: { failure: LoadFailure }) {
  return (
    <p className="lp-couldnt__line">
      {couldntLoadWords.title}. {reasonOrRefused(failure)}
    </p>
  );
}

// A 401 that comes again right after the portal signed the person in again is
// a request the server doesn't accept.
function reasonOrRefused(failure: LoadFailure): string {
  return reasonOf(failure) ?? couldntLoadWords.reasons.refused;
}
