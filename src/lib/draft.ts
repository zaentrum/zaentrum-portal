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
  // The next three times of each start by a schedule, by the start's id, each
  // as the clock of the platform's time zone says it.
  next?: Record<string, string[]>;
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
  // The number of the version whose code base read as this, where it did.
  versionOf?(code: string): number | null;
  // A refusal's code and values, null for anything else that went wrong.
  refusal(e: unknown): { code: string; values: Record<string, unknown> } | null;
  keep(kept: Kept | null): void;
  // after runs f in ms and answers how to call it off.
  after(ms: number, f: () => void): () => void;
}

export interface Conflict {
  // by: who saved over it; "" where the draft was dropped or published.
  by: string;
  at: string;
}

export interface DraftState {
  // code: what the page holds. saved: what the server last said it holds, the
  // draft, else the version that runs.
  code: string;
  saved: string;
  // doubt: a save was sent, and no answer has said yet what the server holds.
  doubt: boolean;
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

export const unsavedOf = (s: DraftState): boolean => s.doubt || s.conflict !== null || s.code !== s.saved;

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
  // Each change made here, so that a read that was on its way knows of it.
  private changes = 0;
  // take theirs or drop draft is under way: nothing is saved meanwhile.
  private holding = false;
  private stopped = false;

  constructor(io: DraftIo, doc: DraftDoc, base: string, kept: Kept | null = null) {
    this.io = io;
    const saved = doc.code ?? base;
    this.state = {
      code: saved,
      saved,
      doubt: false,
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
      if (kept.revision !== doc.revision) {
        // Saved over meanwhile: the person says whose stays. Until then the
        // change is kept under the revision it began from, however often the
        // page is loaded anew.
        this.state.conflict = { by: doc.savedBy ?? '', at: doc.savedAt ?? '' };
        this.state.revision = kept.revision;
      } else this.schedule(SAVE_AFTER_MS);
    } else if (kept) io.keep(null);
  }

  get = (): DraftState => this.state;

  subscribe = (listener: () => void): (() => void) => {
    this.listeners.add(listener);
    return () => void this.listeners.delete(listener);
  };

  get unsaved(): boolean {
    return unsavedOf(this.state);
  }

  // Of a flow without a draft: the version whose code the server was last said
  // to hold, which is what the page shows.
  versionShown(): number | null {
    return this.io.versionOf?.(this.state.saved) ?? null;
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
    this.changes++;
    this.set({ code });
    this.remember();
    if (!this.unsaved && !this.inflight) this.settle();
    else if (!this.state.conflict) this.schedule(SAVE_AFTER_MS);
  }

  private schedule(ms: number): void {
    this.timer?.();
    this.timer = null;
    if (this.stopped) return;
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

  private awaitLate(): void {
    this.lateTimer ??= this.io.after(LATE_MS, () => this.set({ late: true }));
  }

  // try again: what waits is sent now.
  retry(): Promise<void> {
    this.timer?.();
    this.timer = null;
    return this.save();
  }

  private save(): Promise<void> {
    if (this.inflight) return this.inflight;
    if (this.stopped || this.holding || this.state.conflict || !this.unsaved) return Promise.resolve();
    this.awaitLate();
    this.inflight = this.send().finally(() => {
      this.inflight = null;
      if (!this.unsaved) this.settle();
      // What changed meanwhile goes with the next, where nothing waits already.
      else if (!this.timer && !this.state.conflict && !this.failures) this.schedule(SAVE_AFTER_MS);
    });
    return this.inflight;
  }

  private async send(): Promise<void> {
    const { code, revision } = this.state;
    const given = new AbortController();
    const stop = this.io.after(GIVE_UP_MS, () => given.abort());
    this.sent.add(code);
    // From here until an answer says what the server holds, this is not saved,
    // whatever it is equal to.
    this.set({ doubt: true });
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
      this.schedule(AGAIN_MS[Math.min(this.failures, AGAIN_MS.length) - 1]);
    } finally {
      stop();
    }
  }

  private answered(doc: DraftDoc, code: string): void {
    this.failures = 0;
    this.sent.clear();
    this.lateTimer?.();
    this.lateTimer = null;
    this.set({ saved: code, doubt: false, drafted: true, revision: doc.revision, savedAt: doc.savedAt, answer: doc, late: false });
    // The 10 seconds count from the last answer.
    if (this.state.code !== code) this.awaitLate();
    this.remember();
  }

  // What the server holds takes the place of what stands here.
  private take(doc: DraftDoc, saved: string): void {
    this.settle();
    this.set({
      code: saved,
      saved,
      doubt: false,
      drafted: doc.code !== null,
      revision: doc.revision,
      savedAt: doc.savedAt,
      answer: doc.code === null ? null : doc,
      conflict: null,
      theirs: this.state.theirs + 1,
    });
    this.io.keep(null);
  }

  private get busy(): boolean {
    return this.stopped || this.holding || this.inflight !== null || this.unsaved;
  }

  // poll reads the draft where nothing of one's own waits: what another saved
  // is taken.
  async poll(): Promise<void> {
    if (this.busy) return;
    const { revision } = this.state;
    const { changes } = this;
    // Something done here while a read was on its way is not written over: a
    // save finds out.
    const stands = () => !this.busy && this.changes === changes && this.state.revision === revision;
    const doc = await this.io.get();
    if (!stands()) return;
    if (doc.revision === revision) {
      if (doc.code !== null) this.set({ answer: doc });
      return;
    }
    const saved = doc.code ?? (await this.io.base());
    if (stands()) this.take(doc, saved);
  }

  // What was asked for is done with nothing else being saved: a change made
  // after the press goes with it.
  private async alone(run: () => Promise<void>): Promise<void> {
    this.holding = true;
    try {
      await this.inflight;
      await run();
    } finally {
      this.holding = false;
      if (this.unsaved && !this.state.conflict && !this.timer) this.schedule(SAVE_AFTER_MS);
    }
  }

  takeTheirs(): Promise<void> {
    return this.alone(async () => {
      const doc = await this.io.get();
      this.take(doc, doc.code ?? (await this.io.base()));
    });
  }

  async keepMine(): Promise<void> {
    const doc = await this.io.get();
    const saved = doc.code ?? (await this.io.base());
    this.sent.clear();
    this.set({ conflict: null, doubt: false, revision: doc.revision, saved, drafted: doc.code !== null, answer: doc.code === null ? null : doc });
    this.remember();
    if (this.unsaved) await this.save();
    else this.settle();
  }

  drop(): Promise<void> {
    return this.alone(async () => {
      const doc = await this.io.drop(this.state.revision);
      this.take(doc, doc.code ?? (await this.io.base()));
    });
  }

  // leave sends what is open at once: the page that showed the draft is gone,
  // the draft is not, and goes on being saved.
  leave(): void {
    if (this.unsaved && !this.state.conflict) void this.retry();
  }

  // A sign-out: nothing more is sent.
  stop(): void {
    this.stopped = true;
    this.timer?.();
    this.timer = null;
    this.lateTimer?.();
    this.lateTimer = null;
  }
}
