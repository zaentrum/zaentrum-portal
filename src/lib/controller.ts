import type { OperatorController } from './api';

// The operator's own controller, worded for the console.
//
// The platform updates its own images. The controller that reconciles the CR
// is not one of them: it runs in its own namespace, outside the portal's
// permissions, and it is installed and upgraded outside the product. So the
// console's job is to show what is in charge, say whether something newer
// exists, and name the path — and to offer nothing that would suggest it can
// walk that path for you. Everything here is text; none of it is an action.

// Install sources the operator reports. Anything else is passed through: a
// source this build has not heard of is still the truth about the install.
export const SOURCE_OLM = 'olm';
export const SOURCE_MANIFEST = 'manifest';
export const SOURCE_APPLIANCE = 'appliance';
export const SOURCE_UNKNOWN = 'unknown';

export interface ControllerPath {
  // installed: how it got here, for the "installed by" fact.
  installed: string;
  // path: where it is updated, '' where the operator did not say how it got
  // here. Never something the portal could carry out.
  path: string;
}

// The card's names and values.
export const controllerWords = {
  title: 'operator controller',
  version: 'version',
  installedBy: 'installed by',
  updated: 'outside the platform',
  updatedName: 'updated',
  updateIn: 'update in',
  image: 'image',
  observed: 'observed',
  controller: 'controller',
  notReported: 'not reported',
} as const;

// controllerPath maps an install source onto the place an administrator has
// to go. The sources differ in exactly that, which is why the operator
// reports the source at all.
export function controllerPath(source: string | undefined): ControllerPath {
  switch ((source ?? '').trim()) {
    case SOURCE_OLM:
      return { installed: 'OLM subscription', path: 'the OLM subscription' };
    case SOURCE_MANIFEST:
      return { installed: 'install manifest', path: 'the install manifest' };
    case SOURCE_APPLIANCE:
      return { installed: 'appliance', path: 'the appliance' };
    case '':
    case SOURCE_UNKNOWN:
      return { installed: controllerWords.notReported, path: '' };
    default:
      return { installed: source as string, path: source as string };
  }
}

// controllerVersion names the build in one word: what the operator reported,
// else the tag or digest head of the image it runs, else that nobody can tell.
// An image with neither tag nor digest is pulled as :latest, which says
// nothing about which build is running — so it is not treated as a version.
export function controllerVersion(c: OperatorController | undefined): string {
  const version = (c?.version ?? '').trim();
  if (version) return version;
  return shortVersion(c?.image ?? '');
}

function shortVersion(image: string): string {
  const ref = image.trim();
  if (!ref) return SOURCE_UNKNOWN;
  const at = ref.lastIndexOf('@');
  if (at >= 0) {
    const digest = ref.slice(at + 1);
    const [alg, hex] = digest.split(':');
    if (hex && hex.length > 12) return `${alg}:${hex.slice(0, 12)}`;
    return digest || SOURCE_UNKNOWN;
  }
  const name = ref.slice(ref.lastIndexOf('/') + 1);
  const colon = name.indexOf(':');
  if (colon >= 0 && name.slice(colon + 1)) return name.slice(colon + 1);
  return SOURCE_UNKNOWN;
}

// hasController reports whether there is anything to render. An operator may
// send the object with nothing in it, and a card of dashes claiming to be
// information is worse than a line saying it cannot be known.
export function hasController(c: OperatorController | undefined): boolean {
  if (!c) return false;
  return [c.image, c.version, c.source, c.availableUpdate, c.observedAt].some((v) => !!(v ?? '').trim());
}

// controllerUpdate is the newer version on the channel, '' when there is none
// or the operator does not look for one. It is information, not a button.
export function controllerUpdate(c: OperatorController | undefined): string {
  const update = (c?.availableUpdate ?? '').trim();
  if (!update || update === controllerVersion(c)) return '';
  return update;
}

// isVersionLike reports whether a value names a release rather than a moving
// tag: `v` and a digit (v0.5.0), or dotted numbers on their own (1.5.0,
// 2.0.0-rc1). Everything else — latest, stable, edge — is a name that outlives
// every image it points at.
export function isVersionLike(value: string | undefined): boolean {
  const v = (value ?? '').trim();
  if (!v) return false;
  // A leading v and a digit is the release convention, and settles it.
  if (/^[vV][0-9]/.test(v)) return true;
  // Otherwise: dotted numbers, with a pre-release or build suffix allowed —
  // a suffix does not change what the value is.
  return /^[0-9]+(\.[0-9]+)+([-+].*)?$/.test(v);
}

// controllerUpdateLabel is what the card says about an update, '' when there
// is nothing to say.
//
// Two different facts arrive in one field and they cannot share a sentence. A
// version is a point you are on or are not on, so "update available: v0.5.0"
// is complete. A CHANNEL TAG is not: an install running :sha-19ea431 against a
// channel serving :latest rendered as "update available: latest", which reads
// as a version number and names nothing a reader can compare against. The tag
// has not changed and never will — what it points at has, so that is what the
// label says.
export function controllerUpdateLabel(c: OperatorController | undefined): string {
  const update = controllerUpdate(c);
  if (!update) return '';
  if (isVersionLike(update)) return `update available: ${update}`;
  return `"${update}" serves a different image`;
}
