import { useEffect, useRef, type MutableRefObject } from 'react';
import { Banner, Button, EmptyState } from '@nalet/design-system';
import { couldntLoadWords, detailsOf, reasonOf, type LoadFailure } from '../lib/couldntLoad';
import './couldntLoad.css';

// CouldntLoad is the home page when the spaces couldn't load (H.C15, figure
// 14): the design system's empty state of its error kind, at its large size,
// in the space's place and without the spaces bar. Its title says what
// couldn't load, the sentence under it why, by the answer's status; try again
// asks once more, and details, closed at first, holds the status and its
// reason phrase. try again takes the focus each time the state appears, after
// a try again that failed too, unless something else has it: the way out gets
// the focus first, and the state is in no live region, so the focus is what
// tells a screen reader.
export function CouldntLoad({ failure, onTryAgain }: { failure: LoadFailure; onTryAgain: () => void }) {
  const tryAgain = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (document.activeElement === document.body) tryAgain.current?.focus();
  }, []);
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

// CouldntLoadBanner stands above the spaces a page still holds when asking
// again failed: the design system's warning banner with the same words, the
// title and the reason, try again, and the status under details. It is read
// out as it appears. It takes no focus, except back onto try again where the
// person pressed that (refocus): the button went while the page asked.
export function CouldntLoadBanner({
  failure,
  onTryAgain,
  refocus,
}: {
  failure: LoadFailure;
  onTryAgain: () => void;
  refocus: MutableRefObject<boolean>;
}) {
  const tryAgain = useRef<HTMLButtonElement>(null);
  useEffect(() => {
    if (!refocus.current) return;
    refocus.current = false;
    tryAgain.current?.focus();
  }, [refocus]);
  return (
    <Banner
      state="warning"
      // An alert is read out when it is put into the page; a polite region
      // that arrives with its words often isn't.
      live="assertive"
      actions={<Button ref={tryAgain} variant="ghost" onClick={onTryAgain}>{couldntLoadWords.tryAgain}</Button>}
      details={detailsOf(failure) ?? undefined}
    >
      {couldntLoadWords.title}. {reasonOrRefused(failure)}
    </Banner>
  );
}

// A 401 that comes again right after the portal signed the person in again is
// a request the server doesn't accept.
function reasonOrRefused(failure: LoadFailure): string {
  return reasonOf(failure) ?? couldntLoadWords.reasons.refused;
}
