// The draft that saves itself, and a second admin's (R.C46): the server, its
// clock and the tab's storage stand in.
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { Draft, GIVE_UP_MS, LATE_MS, SAVE_AFTER_MS, type DraftDoc, type DraftIo, type Kept } from './draft.ts';

const settled = () => new Promise<void>((done) => setImmediate(done));

function world(start: { code?: string | null; revision?: number } = {}) {
  let now = 0;
  let timers: { at: number; f: () => void }[] = [];
  // up: the server answers; silent: it takes the request and says nothing;
  // fault: it says it ran into a problem; lost: it saves and the answer is lost.
  const server = {
    code: start.code === undefined ? 'a' : start.code,
    revision: start.revision ?? 1,
    by: 'other',
    mode: 'up' as 'up' | 'silent' | 'fault' | 'lost',
    puts: [] as [string, number][],
    kept: null as Kept | null,
    open: 0,
    most: 0,
    // How long a save, a drop and the reading of the version take.
    delay: 0,
    baseDelay: 0,
  };
  const doc = (): DraftDoc => ({
    name: 'own.x',
    revision: server.revision,
    savedBy: server.by,
    savedAt: `at ${server.revision}`,
    code: server.code,
    fault: null,
    problems: [],
    noAnswer: [],
    same: false,
  });
  const refused = (code: string) => Object.assign(new Error(code), { refusal: { code, values: { by: server.by, at: `at ${server.revision}` } } });
  const io: DraftIo = {
    get: async () => {
      if (server.mode === 'silent' || server.mode === 'fault') throw new Error('away');
      return doc();
    },
    put: (code, revision, signal) => {
      server.puts.push([code, revision]);
      server.most = Math.max(server.most, ++server.open);
      const answer = new Promise<DraftDoc>((done, failed) => {
        const come = () => {
          if (server.mode === 'silent') signal.addEventListener('abort', () => failed(new Error('given up')));
          else if (server.mode === 'fault') failed(new Error('500'));
          else if (revision !== server.revision) failed(refused('changed-meanwhile'));
          else {
            server.code = code;
            server.revision++;
            server.by = 'me';
            if (server.mode === 'lost') failed(new Error('lost'));
            else done(doc());
          }
        };
        if (server.delay) io.after(server.delay, come);
        else come();
      });
      return answer.finally(() => server.open--);
    },
    drop: async (revision) => {
      if (server.delay) await new Promise<void>((done) => io.after(server.delay, done));
      if (server.mode !== 'up') throw new Error('away');
      if (revision !== server.revision) throw refused('changed-meanwhile');
      server.code = null;
      server.revision++;
      return doc();
    },
    base: async () => {
      if (server.baseDelay) await new Promise<void>((done) => io.after(server.baseDelay, done));
      return 'version';
    },
    refusal: (e) => (e as { refusal?: { code: string; values: Record<string, unknown> } }).refusal ?? null,
    keep: (kept) => {
      server.kept = kept;
    },
    after: (ms, f) => {
      const timer = { at: now + ms, f };
      timers.push(timer);
      return () => {
        timers = timers.filter((t) => t !== timer);
      };
    },
  };
  const tick = async (ms: number) => {
    const end = now + ms;
    for (;;) {
      await settled();
      const next = timers.filter((t) => t.at <= end).sort((a, b) => a.at - b.at)[0];
      if (!next) break;
      timers = timers.filter((t) => t !== next);
      now = next.at;
      next.f();
    }
    now = end;
    await settled();
  };
  const another = (code: string | null) => {
    server.code = code;
    server.revision++;
    server.by = 'other';
  };
  const draft = (kept: Kept | null = null) => new Draft(io, doc(), 'version', kept);
  return { server, io, tick, another, draft, timers: () => timers.length };
}

test('a change is sent a second after the last one, with the revision it began from', async () => {
  const w = world();
  const d = w.draft();
  d.change('b');
  assert.equal(d.unsaved, true);
  assert.deepEqual(w.server.kept, { code: 'b', revision: 1 });
  await w.tick(SAVE_AFTER_MS - 1);
  d.change('c');
  await w.tick(SAVE_AFTER_MS - 1);
  assert.deepEqual(w.server.puts, []);
  await w.tick(1);
  assert.deepEqual(w.server.puts, [['c', 1]]);
  assert.equal(d.unsaved, false);
  assert.equal(d.get().revision, 2);
  assert.equal(d.get().savedAt, 'at 2');
  assert.equal(w.server.kept, null);
  assert.equal(w.timers(), 0);
});

test('one request at a time: what changes meanwhile goes with the next', async () => {
  const w = world();
  w.server.mode = 'silent';
  const d = w.draft();
  d.change('b');
  await w.tick(SAVE_AFTER_MS);
  d.change('c');
  await w.tick(5000);
  d.change('d');
  await w.tick(5000);
  assert.deepEqual(w.server.puts, [['b', 1]]);
  w.server.mode = 'up';
  await w.tick(GIVE_UP_MS);
  assert.equal(w.server.most, 1);
  assert.deepEqual(w.server.puts.at(-1), ['d', 1]);
  assert.equal(w.server.code, 'd');
  assert.equal(d.unsaved, false);
});

test('past 10 seconds the change is late, what was changed stays, and it is sent again by itself', async () => {
  const w = world();
  w.server.mode = 'fault';
  const d = w.draft();
  d.change('b');
  await w.tick(SAVE_AFTER_MS + LATE_MS - 1);
  assert.equal(d.get().late, false);
  await w.tick(1);
  assert.equal(d.get().late, true);
  assert.equal(d.get().code, 'b');
  assert.ok(w.server.puts.length > 2);
  w.server.mode = 'up';
  await w.tick(10_000);
  assert.equal(w.server.code, 'b');
  assert.equal(d.get().late, false);
  assert.equal(w.timers(), 0);
});

test('a server silent for 20 seconds: the save waits, and nothing is lost', async () => {
  const w = world();
  w.server.mode = 'silent';
  const d = w.draft();
  d.change('b');
  await w.tick(20_000);
  assert.equal(d.get().late, true);
  assert.equal(w.server.puts.length, 1);
  w.server.mode = 'up';
  // try again gives nothing up that is still on its way: the request is given
  // up after 30 seconds and sent anew.
  await w.tick(GIVE_UP_MS);
  assert.equal(w.server.code, 'b');
  assert.equal(d.unsaved, false);
});

test('try again sends at once what waits for its next try', async () => {
  const w = world();
  w.server.mode = 'fault';
  const d = w.draft();
  d.change('b');
  await w.tick(SAVE_AFTER_MS);
  w.server.mode = 'up';
  assert.equal(w.server.code, 'a');
  await d.retry();
  assert.equal(w.server.code, 'b');
});

test('saved over meanwhile: nothing is saved until one is pressed', async () => {
  const w = world();
  const d = w.draft();
  w.another('theirs');
  d.change('mine');
  await w.tick(SAVE_AFTER_MS);
  assert.deepEqual(d.get().conflict, { by: 'other', at: 'at 2' });
  d.change('mine too');
  await w.tick(60_000);
  assert.deepEqual(w.server.puts, [['mine', 1]]);
  assert.equal(w.server.code, 'theirs');
  assert.equal(d.get().late, false);
});

test('take theirs: theirs stands, and the history is told to begin anew', async () => {
  const w = world();
  const d = w.draft();
  w.another('theirs');
  d.change('mine');
  await w.tick(SAVE_AFTER_MS);
  await d.takeTheirs();
  assert.equal(d.get().code, 'theirs');
  assert.equal(d.get().conflict, null);
  assert.equal(d.get().theirs, 1);
  assert.equal(d.unsaved, false);
  assert.equal(w.server.kept, null);
});

test('keep mine: saved over theirs, with their revision', async () => {
  const w = world();
  const d = w.draft();
  w.another('theirs');
  d.change('mine');
  await w.tick(SAVE_AFTER_MS);
  await d.keepMine();
  assert.deepEqual(w.server.puts.at(-1), ['mine', 2]);
  assert.equal(w.server.code, 'mine');
  assert.equal(d.get().code, 'mine');
  assert.equal(d.get().conflict, null);
  assert.equal(d.get().theirs, 0);
});

test('a save whose answer was lost is one’s own, not another’s', async () => {
  const w = world();
  w.server.mode = 'lost';
  const d = w.draft();
  d.change('b');
  await w.tick(SAVE_AFTER_MS);
  w.server.mode = 'up';
  await w.tick(10_000);
  assert.equal(d.get().conflict, null);
  assert.equal(d.unsaved, false);
  assert.equal(d.get().revision, w.server.revision);
});

test('what another saved is taken where nothing of one’s own is unsaved', async () => {
  const w = world();
  const d = w.draft();
  await d.poll();
  assert.equal(d.get().theirs, 0);
  w.another('theirs');
  await d.poll();
  assert.equal(d.get().code, 'theirs');
  assert.equal(d.get().theirs, 1);
  d.change('mine');
  w.another('theirs again');
  await d.poll();
  assert.equal(d.get().code, 'mine');
});

test('what was changed while a read was on its way is not written over', async () => {
  const w = world();
  const d = w.draft();
  w.another('theirs');
  const read = d.poll();
  d.change('mine');
  await read;
  assert.equal(d.get().code, 'mine');
  await w.tick(SAVE_AFTER_MS);
  assert.ok(d.get().conflict);
});

test('leaving sends what is open at once', async () => {
  const w = world();
  const d = w.draft();
  d.change('b');
  d.leave();
  await w.tick(0);
  assert.deepEqual(w.server.puts, [['b', 1]]);
  assert.equal(w.server.kept, null);
  assert.equal(w.timers(), 0);
});

test('a change kept from before the page was loaded anew is sent', async () => {
  const w = world();
  const d = w.draft({ code: 'kept', revision: 1 });
  assert.equal(d.get().code, 'kept');
  assert.equal(d.unsaved, true);
  await w.tick(SAVE_AFTER_MS);
  assert.equal(w.server.code, 'kept');
});

test('a change kept from before another saved is asked about, not sent', async () => {
  const w = world({ revision: 3 });
  const d = w.draft({ code: 'kept', revision: 2 });
  assert.equal(d.get().code, 'kept');
  assert.deepEqual(d.get().conflict, { by: 'other', at: 'at 3' });
  await w.tick(60_000);
  assert.deepEqual(w.server.puts, []);
});

test('a change kept over another’s save is asked about however often the page is loaded anew or changed', async () => {
  const w = world({ revision: 3 });
  const second = w.draft({ code: 'kept', revision: 2 });
  second.change('kept and more');
  await w.tick(60_000);
  assert.deepEqual(w.server.kept, { code: 'kept and more', revision: 2 });
  const third = w.draft(w.server.kept);
  await w.tick(60_000);
  assert.deepEqual(third.get().conflict, { by: 'other', at: 'at 3' });
  assert.equal(third.get().code, 'kept and more');
  assert.deepEqual(w.server.puts, []);
});

test('an answer lost, then undone back: not saved until the server says so, and the undone code stays', async () => {
  const w = world();
  w.server.mode = 'lost';
  const d = w.draft();
  d.change('b');
  await w.tick(SAVE_AFTER_MS);
  w.server.mode = 'up';
  const shown: string[] = [];
  d.subscribe(() => shown.push(d.get().code));
  d.change('a');
  assert.equal(d.unsaved, true);
  await d.poll();
  await w.tick(60_000);
  await d.poll();
  assert.equal(w.server.code, 'a');
  assert.equal(d.get().code, 'a');
  assert.equal(shown.includes('b'), false);
  assert.equal(d.get().theirs, 0);
  assert.equal(d.unsaved, false);
});

test('the 10 seconds count from the last answer', async () => {
  const w = world();
  w.server.delay = 1500;
  const d = w.draft();
  for (let i = 0; i < 10; i++) {
    d.change(`v${i}`);
    await w.tick(2000);
    assert.equal(d.get().late, false);
  }
  await w.tick(10_000);
  assert.equal(w.server.code, 'v9');
});

test('leaving while a save is on its way: what changed meanwhile goes with the next', async () => {
  const w = world();
  w.server.delay = 5000;
  const d = w.draft();
  d.change('b');
  await w.tick(SAVE_AFTER_MS);
  d.change('c');
  d.leave();
  await w.tick(60_000);
  assert.equal(w.server.code, 'c');
  assert.equal(d.unsaved, false);
  assert.equal(w.timers(), 0);
});

test('leaving while saving fails: it is tried on until it is saved', async () => {
  const w = world();
  w.server.mode = 'fault';
  const d = w.draft();
  d.change('b');
  d.leave();
  await w.tick(120_000);
  assert.ok(w.server.puts.length > 3);
  w.server.mode = 'up';
  await w.tick(10_000);
  assert.equal(w.server.code, 'b');
});

test('after a sign-out nothing more is sent', async () => {
  const w = world();
  w.server.mode = 'fault';
  const d = w.draft();
  d.change('b');
  await w.tick(SAVE_AFTER_MS);
  d.stop();
  d.change('c');
  await w.tick(120_000);
  assert.equal(w.server.puts.length, 1);
  assert.equal(w.timers(), 0);
});

test('a change made while the version is read is not written over', async () => {
  const w = world();
  const d = w.draft();
  w.another(null);
  w.server.baseDelay = 2000;
  const read = d.poll();
  await w.tick(100);
  d.change('typed meanwhile');
  await w.tick(5000);
  await read;
  assert.equal(d.get().code, 'typed meanwhile');
  assert.equal(d.get().theirs, 0);
});

test('take theirs: what is changed after the press goes with it', async () => {
  const w = world();
  const d = w.draft();
  w.another('theirs');
  d.change('mine');
  await w.tick(SAVE_AFTER_MS);
  const pressed = d.takeTheirs();
  d.change('after the press');
  await pressed;
  await w.tick(60_000);
  assert.equal(d.get().code, 'theirs');
  assert.equal(w.server.code, 'theirs');
  assert.equal(d.unsaved, false);
});

test('drop draft: nothing is saved while it is under way, and what is changed after the press goes with it', async () => {
  const w = world();
  const d = w.draft();
  w.server.delay = 5000;
  const pressed = d.drop();
  d.change('after the press');
  await w.tick(60_000);
  await pressed;
  assert.deepEqual(w.server.puts, []);
  assert.equal(d.get().code, 'version');
  assert.equal(d.get().conflict, null);
  assert.equal(d.unsaved, false);
});

test('drop draft waits for the save on its way', async () => {
  const w = world();
  const d = w.draft();
  w.server.delay = 5000;
  d.change('b');
  await w.tick(SAVE_AFTER_MS);
  const pressed = d.drop();
  await w.tick(60_000);
  await pressed;
  assert.equal(w.server.code, null);
  assert.equal(d.get().code, 'version');
  assert.equal(d.get().conflict, null);
});

test('drop draft while a save is late takes the late with it', async () => {
  const w = world();
  w.server.mode = 'fault';
  const d = w.draft();
  d.change('b');
  await w.tick(SAVE_AFTER_MS + LATE_MS);
  assert.equal(d.get().late, true);
  w.server.mode = 'up';
  await d.drop();
  assert.equal(d.get().late, false);
  assert.equal(d.unsaved, false);
});

test('drop draft goes back to the version that runs', async () => {
  const w = world();
  const d = w.draft();
  await d.drop();
  assert.equal(d.get().code, 'version');
  assert.equal(d.get().drafted, false);
  assert.equal(d.get().theirs, 1);
});

test('a drop that did not come through leaves what waits to be saved', async () => {
  const w = world();
  const d = w.draft();
  d.change('b');
  w.server.mode = 'fault';
  await assert.rejects(d.drop());
  w.server.mode = 'up';
  await w.tick(SAVE_AFTER_MS);
  assert.equal(w.server.code, 'b');
});
