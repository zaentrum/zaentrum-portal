import { useEffect, useState } from 'react';
import { usePortalApi, type LaunchSetup, type SetupStatus } from '../lib/api';
import { setupPath } from '../lib/addonSetup';
import { UNKNOWN_SETUP, parseSetupStatus } from '../lib/addons';

// useSetupStates asks each addon whose setup tile is on the page how its setup
// stands (H.C17), by the addon's key: when the tiles come on the page, and again
// when which addons are asked changes or the API client does, as when the
// sign-in's token is renewed.
export function useSetupStates(asked: LaunchSetup[]): Record<string, SetupStatus | undefined> {
  const api = usePortalApi();
  const [states, setStates] = useState<Record<string, SetupStatus | undefined>>({});
  // The list as one string: a new answer of the launchpad that asks the same
  // is no reason to ask again.
  const wanted = JSON.stringify(asked.map((s) => [s.addon, setupPath(s)]));
  useEffect(() => {
    let live = true;
    for (const [addon, path] of JSON.parse(wanted) as [string, string][]) {
      const keep = (status: SetupStatus) => live && setStates((s) => ({ ...s, [addon]: status }));
      api<unknown>(path)
        .then((raw) => keep(parseSetupStatus(raw)))
        .catch(() => keep(UNKNOWN_SETUP));
    }
    return () => {
      live = false;
    };
  }, [api, wanted]);
  return states;
}
