// Stands in for the federation plugin's virtual module, so ?view=app can
// render the app's own routes: the harness has no remote consoles to load.
export function __federation_method_setRemote(): void {}
export function __federation_method_getRemote(): Promise<never> {
  return Promise.reject(new Error('the harness has no remote consoles'));
}
