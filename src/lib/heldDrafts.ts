// The drafts held beyond the page that shows them (R.C46): one for each
// automation and whoever is signed in, while a page shows it or something of it
// is not saved. One that is not saved goes on being sent, and is what the next
// page of its automation shows, with its undo. Pure, so npm test runs it under
// node.
import type { Session } from './editing.ts';

interface Held {
  session: Session;
  shown: number;
  // Changed by a page that doesn't show it, and not shown since.
  kept: boolean;
  off: () => void;
}

export class HeldDrafts {
  private held = new Map<string, Held>();
  private asks: (unsaved: boolean) => void;

  // asks: whether something is not saved, so the browser is to ask before the
  // tab is closed.
  constructor(asks: (unsaved: boolean) => void) {
    this.asks = asks;
  }

  get(who: string, name: string): Session | undefined {
    return this.held.get(`${who}\n${name}`)?.session;
  }

  // show: a page shows the draft. What it answers is called once it no longer
  // does: what is open is then sent at once.
  show(who: string, name: string, session: Session): () => void {
    const key = `${who}\n${name}`;
    const shown = this.hold(key, session);
    shown.kept = false;
    shown.shown++;
    this.look(key);
    return () => {
      if (this.held.get(key) !== shown) return;
      shown.shown--;
      if (shown.shown === 0) shown.session.draft.leave();
      this.look(key);
    };
  }

  // keep: a page changed the draft without showing it. It is held, saved or not,
  // until a page shows it, so that undo there takes the change back.
  keep(who: string, name: string, session: Session): void {
    const key = `${who}\n${name}`;
    const it = this.hold(key, session);
    if (it.shown === 0) it.kept = true;
    this.look(key);
  }

  private hold(key: string, session: Session): Held {
    let it = this.held.get(key);
    if (!it) {
      it = { session, shown: 0, kept: false, off: session.draft.subscribe(() => this.look(key)) };
      this.held.set(key, it);
    }
    return it;
  }

  // Saved, shown nowhere and kept for no page, it goes.
  private look(key: string): void {
    const it = this.held.get(key);
    if (it && it.shown === 0 && !it.kept && !it.session.draft.unsaved) {
      it.off();
      this.held.delete(key);
    }
    this.asks([...this.held.values()].some((h) => h.session.draft.unsaved));
  }

  // A sign-out, or another's sign-in: what anyone but `who` changed is gone
  // from memory. What the tab keeps still names whose it is.
  forget(who?: string): void {
    for (const [key, it] of [...this.held]) {
      if (who !== undefined && key.startsWith(`${who}\n`)) continue;
      it.off();
      it.session.draft.stop();
      this.held.delete(key);
    }
    this.asks([...this.held.values()].some((h) => h.session.draft.unsaved));
  }
}
