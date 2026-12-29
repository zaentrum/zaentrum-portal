// A page's code is loaded when the page is opened. A page loaded before an
// update no longer finds it: the portal is then loaded anew, and not again
// within a minute, so that a file that stays away is no loop.
const AGAIN_MS = 60_000;
export function loadedAnew<T>(code: Promise<T>): Promise<T> {
  return code.catch((e: unknown) => {
    if (Date.now() - Number(sessionStorage.getItem('portal.reloaded')) <= AGAIN_MS) throw e;
    sessionStorage.setItem('portal.reloaded', String(Date.now()));
    window.location.reload();
    return new Promise<never>(() => {});
  });
}
