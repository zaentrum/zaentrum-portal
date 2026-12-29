// export (R.C53): a version's or the draft's code, written in the browser to
// `<name>.yaml`, as the server gave it.
import { fileName } from '../lib/compare';

export function download(name: string, code: string): void {
  const url = URL.createObjectURL(new Blob([code], { type: 'application/yaml' }));
  const link = document.createElement('a');
  link.href = url;
  link.download = fileName(name);
  document.body.append(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 1000);
}
