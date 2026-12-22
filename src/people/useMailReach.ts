import { useEffect, useState } from 'react';
import { usePortalApi } from '../lib/api';
import type { MailDoc } from '../lib/mail';
import { reachOf, type MailReach } from '../lib/people';

// Where mail stands, for the console's switch and the link's dialog: read as
// the console opens and again as a dialog opens or closes, since saved settings
// become ready on their own. null until it is known, and where it can't be
// read: no switch is offered then.
export function useMailReach(dialog: boolean): MailReach {
  const api = usePortalApi();
  const [reach, setReach] = useState<MailReach>(null);
  useEffect(() => {
    let current = true;
    api<MailDoc>('/mail').then(
      (doc) => current && setReach(reachOf(doc)),
      () => current && setReach(null),
    );
    return () => {
      current = false;
    };
  }, [api, dialog]);
  return reach;
}
