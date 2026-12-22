import { useEffect, useRef, useState, type MutableRefObject } from 'react';
import { Banner, Button, EmptyState } from '@nalet/design-system';
import { Link } from 'react-router-dom';
import { couldntLoadWords, detailsOf, reasonOf, type LoadFailure } from '../lib/couldntLoad';
import { useLeaveOutPicture } from './useLeaveOutPicture';
import './couldntLoad.css';

// CouldntLoad is the home page when the spaces couldn't load (H.C15, figure
// 14): the design system's empty state of its error kind, at its large size,
// in the space's place and without the spaces bar. Its title says what
// couldn't load, the sentence under it why, by the answer's status; try again
// asks once more, and details, closed at first, holds the status and its
// reason phrase. try again takes the focus each time the state appears, after
// a try again that failed too, unless something else has it: the way out gets
// the focus first, and the state is in no live region, so the focus is what
// tells a screen reader. An admin also gets a link to the platform's logs,
// and in a window too short for both the picture is left out.
export function CouldntLoad({ failure, isAdmin, onTryAgain }: { failure: LoadFailure; isAdmin: boolean; onTryAgain: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const tryAgain = useRef<HTMLButtonElement>(null);
  useLeaveOutPicture(box);
  useEffect(() => {
    if (document.activeElement === document.body) tryAgain.current?.focus();
  }, []);
  return (
    <div className="lp-couldnt" ref={box}>
      <EmptyState
        illustration="error"
        size="lg"
        title={couldntLoadWords.title}
        description={reasonOrRefused(failure)}
        actions={
          <>
            <Button ref={tryAgain} onClick={onTryAgain}>{couldntLoadWords.tryAgain}</Button>
            {isAdmin && (
              // A link, in the look of the design system's quiet button.
              <Link className="nc-btn nc-btn--ghost nc-btn--md lp-couldnt__logs" to="/logs">
                {couldntLoadWords.logs}
              </Link>
            )}
          </>
        }
        details={detailsOf(failure) ?? undefined}
      />
    </div>
  );
}

// CouldntLoadBanner stands above the spaces a page still holds when asking
// again failed: the design system's warning banner with the same words, the
// title and the reason, try again, and the status under details. It is read
// out as it appears. It takes no focus, except back onto try again where the
// person pressed that (refocus) and nothing else has the focus. While that
// try runs, the banner stays with its button off, and a status says so to a
// screen reader; after one that failed, the status says what couldn't load,
// as a banner that stayed isn't read out again.
export function CouldntLoadBanner({
  failure,
  running,
  onTryAgain,
  refocus,
}: {
  failure: LoadFailure;
  running: boolean;
  onTryAgain: () => void;
  refocus: MutableRefObject<boolean>;
}) {
  const tryAgain = useRef<HTMLButtonElement>(null);
  const [ran, setRan] = useState(false);
  if (running && !ran) setRan(true);
  useEffect(() => {
    if (running || !refocus.current) return;
    refocus.current = false;
    if (document.activeElement === document.body) tryAgain.current?.focus();
  }, [running, refocus]);
  return (
    <>
      <Banner
        state="warning"
        // An alert is read out when it is put into the page; a polite region
        // that arrives with its words often isn't.
        live="assertive"
        actions={
          <Button ref={tryAgain} variant="ghost" disabled={running} onClick={onTryAgain}>
            {couldntLoadWords.tryAgain}
          </Button>
        }
        details={detailsOf(failure) ?? undefined}
      >
        {couldntLoadWords.title}. {reasonOrRefused(failure)}
      </Banner>
      <span className="nc-sr-only" role="status">
        {running ? couldntLoadWords.loading : ran ? couldntLoadWords.title : ''}
      </span>
    </>
  );
}

// A 401 that comes again right after the portal signed the person in again is
// a request the server doesn't accept.
function reasonOrRefused(failure: LoadFailure): string {
  return reasonOf(failure) ?? couldntLoadWords.reasons.refused;
}
