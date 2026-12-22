import { useEffect, useState } from 'react';
import { couldntLoadWords } from '../lib/couldntLoad';
import './loading.css';

// How long the home page shows nothing while it loads, so that a quick answer
// doesn't flash a loading state (H.C14).
export const QUIET_MS = 400;

// Loading is the home page while its answer is on the way (figure 13):
// nothing for the first 0.4 seconds, then grey blocks in the shape of a
// space's title and its tiles, as the design system's loading pattern has it
// for a page. They hold still, so there is no motion to take back for a
// person who asked for less. A screen reader hears “Loading your apps” once,
// when the blocks appear.
export function Loading() {
  const [shown, setShown] = useState(false);
  useEffect(() => {
    const timer = window.setTimeout(() => setShown(true), QUIET_MS);
    return () => window.clearTimeout(timer);
  }, []);
  return (
    <div className="lp-loading">
      <span className="nc-sr-only" role="status">
        {shown ? couldntLoadWords.loading : ''}
      </span>
      {shown && (
        <div className="lp-loading__blocks" aria-hidden="true">
          <div className="lp-loading__title" />
          <div className="lp__tiles">
            <div className="lp-loading__tile" />
            <div className="lp-loading__tile" />
            <div className="lp-loading__tile" />
          </div>
        </div>
      )}
    </div>
  );
}
