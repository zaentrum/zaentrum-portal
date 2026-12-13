import { EmptyState } from '@nalet/design-system';
import { nothingToOpenWords } from '../lib/couldntLoad';
import './couldntLoad.css';

// NothingToOpen is the home page of an account that may open no tile at all
// (H.C16, figure 15): the design system's empty state of its nothing-yet
// kind, under the top bar. It has no button: nothing on the page can change
// it.
export function NothingToOpen() {
  return (
    <div className="lp-couldnt">
      <EmptyState illustration="empty" title={nothingToOpenWords.title} description={nothingToOpenWords.description} />
    </div>
  );
}
