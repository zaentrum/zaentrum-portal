import { useEffect, useRef, useState, type FormEvent } from 'react';
import { Banner, Button, Field, Input, Modal, Select, Switch } from '@nalet/design-system';
import { flushSync } from 'react-dom';
import { addProblems, addressRefusal, createBody, emptyNewPerson, errorText, offersMail, type MailReach, type NewPerson } from '../lib/people';
import { addWords, emailWords, linkWords } from '../lib/peopleWords';

// add person: a name, a username, an address if they have one, a role and, for
// a user, a cap, so that a child's account is capped before its invite link
// exists. It runs at once.
export function AddPerson({ reach, onClose, onAdd }: { reach: MailReach; onClose: () => void; onAdd: (body: ReturnType<typeof createBody>) => Promise<void> }) {
  const [draft, setDraft] = useState<NewPerson>(emptyNewPerson);
  const [tried, setTried] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  // The address portal-api refused, and why, until another is typed.
  const [refused, setRefused] = useState<{ email: string; why: string } | null>(null);
  const name = useRef<HTMLInputElement>(null);
  const username = useRef<HTMLInputElement>(null);
  const email = useRef<HTMLInputElement>(null);
  const rating = useRef<HTMLInputElement>(null);
  // After the dialog's own effect, which takes the focus to its first control:
  // typing starts in the name. (autoFocus would come before it, and the dialog
  // would then not know where the focus was to go back to.)
  useEffect(() => name.current?.focus(), []);
  const problems = tried ? addProblems(draft) : {};
  const emailProblem = problems.email ?? (refused && refused.email === draft.email.trim() ? refused.why : undefined);
  const set = (d: Partial<NewPerson>) => setDraft((cur) => ({ ...cur, ...d }));

  async function submit(e?: FormEvent) {
    e?.preventDefault();
    // Drawn first, so that the field is read with why it is not taken.
    flushSync(() => setTried(true));
    const found = addProblems(draft);
    const first = found.displayName ? name : found.username ? username : found.email ? email : found.maxRating ? rating : null;
    first?.current?.focus();
    if (busy || first) return;
    setBusy(true);
    setError(null);
    setRefused(null);
    const body = createBody(draft, reach);
    try {
      await onAdd(body);
    } catch (err) {
      const why = body.email ? addressRefusal(err) : null;
      // The field's error where it is the address's, else the dialog's.
      flushSync(() => {
        if (why) setRefused({ email: body.email!, why });
        else setError(errorText(err));
        setBusy(false);
      });
      if (why) email.current?.focus();
    }
  }

  return (
    <Modal
      open
      width={520}
      onClose={() => !busy && onClose()}
      title={addWords.title}
      footer={
        <>
          <Button variant="ghost" disabled={busy} onClick={onClose}>
            {addWords.cancel}
          </Button>
          <Button variant="primary" loading={busy} onClick={() => void submit()}>
            {addWords.add}
          </Button>
        </>
      }
    >
      <form className="ppl-form ppl-form--dialog" onSubmit={(e) => void submit(e)} noValidate>
        {error && <Banner state="error">{error}</Banner>}
        <Field label={addWords.name} error={problems.displayName}>
          <Input ref={name} value={draft.displayName} autoComplete="off" onChange={(e) => set({ displayName: e.target.value })} />
        </Field>
        <Field label={addWords.username} hint={addWords.usernameHint} error={problems.username}>
          <Input ref={username} value={draft.username} spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={(e) => set({ username: e.target.value })} />
        </Field>
        <Field label={emailWords.label} hint={emailWords.hint} error={emailProblem}>
          <Input ref={email} value={draft.email} inputMode="email" spellCheck={false} autoCapitalize="none" autoComplete="off" onChange={(e) => set({ email: e.target.value })} />
        </Field>
        {offersMail(reach, draft.email) && <Switch label={linkWords.byMail} checked={draft.send} onChange={(e) => set({ send: e.target.checked })} />}
        <Field label={addWords.role}>
          <Select
            value={draft.role}
            onChange={(e) => {
              const role = e.target.value as NewPerson['role'];
              set(role === 'admin' ? { role, maxRating: '' } : { role });
            }}
            options={[
              { value: 'user', label: addWords.roleUser },
              { value: 'admin', label: addWords.roleAdmin },
            ]}
          />
        </Field>
        <Field label={addWords.rating} hint={addWords.ratingHint} error={problems.maxRating}>
          <Input ref={rating} inputMode="numeric" value={draft.maxRating} disabled={draft.role === 'admin'} onChange={(e) => set({ maxRating: e.target.value })} />
        </Field>
        {/* Enter submits, as the button under the form does. */}
        <button type="submit" hidden />
      </form>
    </Modal>
  );
}
