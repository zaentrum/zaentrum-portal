// The draft that saves itself, and a second admin's (R.C46): a second after the
// last change the code is sent with the revision it began from, one request at
// a time; what could not be sent is kept and tried again; what another saved is
// taken only where nothing of one's own is unsaved. Pure, its network, clock
// and storage handed in, so npm test runs it under node.

export interface DraftDoc {
  name: string;
  revision: number;
  savedBy?: string;
  savedAt?: string;
  // code: null where there is no draft.
  code: string | null;
  fault: { line: number; code: string } | null;
  problems: { line: number; step?: string; path: string; code: string }[];
  noAnswer: string[];
  same: boolean;
}

// What the tab keeps of a change that was not saved, for a page that is loaded
// anew, as after a sign-in.
export interface Kept {
  code: string;
  revision: number;
}

export interface DraftIo {
  get(): Promise<DraftDoc>;
  put(code: string, revision: number, signal: AbortSignal): Promise<DraftDoc>;
  drop(revision: number): Promise<DraftDoc>;
  // The code of the version that runs: what an automation without a draft holds.
  base(): Promise<string>;
  // A refusal's code and values, null for anything else that went wrong.
  refusal(e: unknown): { code: string; values: Record<string, unknown> } | null;
  keep(kept: Kept | null): void;
  // after runs f in ms and answers how to call it off.
  after(ms: number, f: () => void): () => void;
}

export interface Conflict {
  by: string;
  at: string;
}

export interface DraftState {
  // code: what the page holds. saved: what the server holds, the draft, else
  // the version that runs. Unsaved where they differ.
  code: string;
  saved: string;
  drafted: boolean;
  revision: number;
  savedAt?: string;
  // answer: the server's last word on `saved`: its problems, what did not
  // answer, whether it differs from the version.
  answer: DraftDoc | null;
  conflict: Conflict | null;
  // late: a change has waited more than 10 seconds to be saved.
  late: boolean;
  // theirs counts each time the draft was replaced by what the server holds:
  // the page's history begins anew with it.
  theirs: number;
}

export const SAVE_AFTER_MS = 1000;
export const LATE_MS = 10_000;
// A request that has had no answer for this long is given up and sent again.
export const GIVE_UP_MS = 30_000;
const AGAIN_MS = [2000, 5000, 10_000];

export class Draft {
  private io: DraftIo;
  private state: DraftState;
  private listeners = new Set<() => void>();
  private inflight: Promise<void> | null = null;
  private timer: (() => void) | null = null;
  private lateTimer: (() => void) | null = null;
  private failures = 0;
  // What was sent since the last answer: a save whose answer was lost is one's
  // own, not another's.
  private sent = new Set<string>();
  private closed = false;

  constructor(io: DraftIo, doc: DraftDoc, base: string, kept: Kept | null = null) {
    this.io = io;
    const saved = doc.code ?? base;
    this.state = {
      code: saved,
      saved,
      drafted: doc.code !== null,
      revision: doc.revision,
      savedAt: doc.savedAt,
      answer: doc.code === null ? null : doc,
      conflict: null,
      late: false,
      theirs: 0,
    };
    if (kept && kept.code !== saved) {
      this.state.code = kept.code;
      // Saved over meanwhile: the person says whose stays.
      if (kept.revision !== doc.revision) this.state.conflict = { by: doc.savedBy ?? '', at: doc.savedAt ?? '' };
      else this.schedule(SAVE_AFTER_MS);
    } else if (kept) io.keep(null);
  }

  get = (): DraftState => this.state;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => void this.listeners.delete(listener);
  };

  get unsaved(): boolean {
    return this.state.code !== this.state.saved;
  }

  private set(next: Partial<DraftState>): void {
    this.state = { ...this.state, ...next };
    for (const listener of this.listeners) listener();
  }

  private remember(): void {
    this.io.keep(this.unsaved ? { code: this.state.code, revision: this.state.revision } : null);
  }

  change(code: string): void {
    if (code === this.state.code) return;
    this.set({ code });
    this.remember();
    if (!this.unsaved && !this.inflight) this.settle();
    else if (!this.state.conflict) this.schedule(SAVE_AFTER_MS);
  }

  private schedule(ms: number): void {
    this.timer?.();
    this.timer = this.io.after(ms, () => {
      this.timer = null;
      void this.save();
    });
  }

  // Nothing waits to be saved.
  private settle(): void {
    this.timer?.();
    this.timer = null;
    this.lateTimer?.();
    this.lateTimer = null;
    this.failures = 0;
    this.sent.clear();
    if (this.state.late) this.set({ late: false });
  }

  // try again: what waits is sent now.
  retry(): Promise<void> {
    this.timer?.();
    this.timer = null;
    return this.save();
  }

  private save(): Promise<void> {
    if (this.inflight) return this.inflight;
    if (this.state.conflict || !this.unsaved) return Promise.resolve();
    this.lateTimer ??= this.io.after(LATE_MS, () => this.set({ late: true }));
    this.inflight = this.send().finally(() => {
      this.inflight = null;
      if (!this.unsaved) this.settle();
      // What changed meanwhile goes with the next, where nothing waits already.
      else if (!this.timer && !this.state.conflict && !this.failures) this.schedule(this.closed ? 0 : SAVE_AFTER_MS);
    });
    return this.inflight;
  }

  private async send(): Promise<void> {
    const { code, revision } = this.state;
    const given = new AbortController();
    const stop = this.io.after(GIVE_UP_MS, () => given.abort());
    this.sent.add(code);
    try {
      this.answered(await this.io.put(code, revision, given.signal), code);
    } catch (e) {
      const refusal = this.io.refusal(e);
      if (refusal?.code === 'changed-meanwhile') {
        try {
          // A save of this page's whose answer was lost took the revision.
          const now = await this.io.get();
          if (now.code !== null && this.sent.has(now.code)) return this.answered(now, now.code);
          this.failures = 0;
          this.timer?.();
          this.timer = null;
          this.lateTimer?.();
          this.lateTimer = null;
          this.set({ conflict: { by: String(refusal.values.by ?? ''), at: String(refusal.values.at ?? '') }, late: false });
          return;
        } catch {
          // Read at the next try.
        }
      }
      this.failures++;
      if (!this.closed) this.schedule(AGAIN_MS[Math.min(this.failures, AGAIN_MS.length) - 1]);
    } finally {
      stop();
    }
  }

  private answered(doc: DraftDoc, code: string): void {
    this.failures = 0;
    this.set({ saved: code, drafted: true, revision: doc.revision, savedAt: doc.savedAt, answer: doc });
    this.remember();
  }

  private async replace(doc: DraftDoc): Promise<void> {
    const saved = doc.code ?? (await this.io.base());
    this.settle();
    this.set({
      code: saved,
      saved,
      drafted: doc.code !== null,
      revision: doc.revision,
      savedAt: doc.savedAt,
      answer: doc.code === null ? null : doc,
      conflict: null,
      theirs: this.state.theirs + 1,
    });
    this.io.keep(null);
  }

  // poll reads the draft where nothing of one's own waits: what another saved
  // is taken.
  async poll(): Promise<void> {
    if (this.closed || this.inflight || this.state.conflict || this.unsaved) return;
    const before = this.state.revision;
    const doc = await this.io.get();
    // Something was done here while it was on its way: a save finds out.
    if (this.closed || this.inflight || this.unsaved || this.state.revision !== before) return;
    if (doc.revision !== before) await this.replace(doc);
    else if (doc.code !== null) this.set({ answer: doc });
  }

  async takeTheirs(): Promise<void> {
    await this.replace(await this.io.get());
  }

  async keepMine(): Promise<void> {
    const doc = await this.io.get();
    const saved = doc.code ?? (await this.io.base());
    this.set({ conflict: null, revision: doc.revision, saved, drafted: doc.code !== null, answer: doc.code === null ? null : doc });
    this.remember();
    await this.save();
  }

  async drop(): Promise<void> {
    this.timer?.();
    this.timer = null;
    await this.inflight;
    try {
      await this.replace(await this.io.drop(this.state.revision));
    } catch (e) {
      // Still there: what waits goes on being saved.
      if (this.unsaved && !this.state.conflict) this.schedule(SAVE_AFTER_MS);
      throw e;
    }
  }

  // leave sends what is open at once, and asks nothing: the page is gone.
  leave(): void {
    this.closed = true;
    this.timer?.();
    this.timer = null;
    this.lateTimer?.();
    this.lateTimer = null;
    void this.save();
  }

  // The page is back, as React mounts an effect again.
  open(): void {
    this.closed = false;
  }
}
