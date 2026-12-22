import { useEffect, useState } from 'react';
import { Banner, Button, Input, KeepCase, Modal } from '@nalet/design-system';
import { Copy } from 'lucide-react';
import { Link } from 'react-router-dom';
import { expiryText, inviteUrl, type InviteLink, type LinkMail } from '../lib/people';
import { linkWords } from '../lib/peopleWords';
import { linkShown } from './drafts';

// A new invite link, shown once, with what became of its mail. onSetUp is
// called as set up mail is followed, out of the dialog.
export function InviteLinkDialog({
  name,
  link,
  mail,
  now,
  onSetUp,
  onClose,
}: {
  name: string;
  link: InviteLink;
  mail: LinkMail | null;
  now: number;
  onSetUp: () => void;
  onClose: () => void;
}) {
  const url = inviteUrl(link, window.location.origin);
  const [copied, setCopied] = useState(false);
  // While it is shown, the browser asks before a reload.
  useEffect(linkShown, []);

  async function copy() {
    try {
      await navigator.clipboard.writeText(url);
      setCopied(true);
    } catch {
      // No clipboard (an http page): the link is selected, to copy by hand.
      const input = document.getElementById('ppl-link') as HTMLInputElement | null;
      input?.select();
    }
  }

  // The title is lowercase; the person's name in it keeps its case.
  const [before, after] = linkWords.title('\u0000').split('\u0000');

  return (
    <Modal
      open
      width={560}
      onClose={onClose}
      title={
        <>
          {before}
          <KeepCase>{name}</KeepCase>
          {after}
        </>
      }
      footer={<Button onClick={onClose}>{linkWords.done}</Button>}
    >
      <div className="ppl-shown">
        <p className="ppl-text">{linkWords.send(name)}</p>
        <div className="ppl-copy">
          <Input id="ppl-link" readOnly value={url} spellCheck={false} aria-label={linkWords.title(name)} onFocus={(e) => e.currentTarget.select()} />
          <Button variant="primary" leading={<Copy size={14} />} onClick={() => void copy()}>
            {copied ? linkWords.copied : linkWords.copy}
          </Button>
        </div>
        <p className="ppl-hinttext">{expiryText(link.expiresAt, now)}</p>
        {mail?.state === 'failed' ? (
          <Banner state="error" details={mail.detail}>
            {mail.text}
          </Banner>
        ) : (
          mail && (
            <p className="ppl-text">
              {mail.text}
              {mail.state === 'not-set-up' && (
                <>
                  {' '}
                  <Link className="nc-link" to="/mail" onClick={onSetUp}>
                    {linkWords.setUp}
                  </Link>
                </>
              )}
            </p>
          )
        )}
      </div>
    </Modal>
  );
}
