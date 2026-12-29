// A page's code is loaded when the page is opened. A page loaded before an
// update no longer finds it: the portal is then loaded anew, once.
export function loadedAnew<T>(code: Promise<T>): Promise<T> {
  return code.catch((e: unknown) => {
    if (sessionStorage.getItem('portal.reloaded')) throw e;
    sessionStorage.setItem('portal.reloaded', '1');
    window.location.reload();
    return new Promise<never>(() => {});
  });
}
