// H.C15, couldn't load: say why. When the launchpad's answer couldn't be
// loaded, the home page says what couldn't load and why, by the cause the
// design system's empty states give for the answer's status, never by the
// error's text; the status and its reason phrase go under details, for the
// people who fix things. Pure, so npm test runs it under node.

// LoadFailure is why a request failed: the answer's status, or null where no
// answer came; unreachable says the request never reached the server.
export interface LoadFailure {
  status: number | null;
  unreachable: boolean;
}

// failureOf is a failed request as the page tells it: a thrown error with a
// status is an answer that wasn't 2xx (ApiError); the browser's TypeError is
// a request that got no answer; anything else, such as an answer that isn't
// JSON, came back without a status that says more.
export function failureOf(e: unknown): LoadFailure {
  const status = (e as { status?: unknown } | null)?.status;
  if (typeof status === 'number') return { status, unreachable: false };
  return { status: null, unreachable: e instanceof TypeError };
}

// noConnection is a request that never reached its server, such as the
// sign-in service's.
export const noConnection: LoadFailure = { status: null, unreachable: true };

// The causes the home page tells apart. signedOut has no empty state: the
// portal signs the person in again.
export type Cause = 'unreachable' | 'problem' | 'busy' | 'refused' | 'signedOut';

// causeOf is the cause for a failure, as the design system's empty states
// give it for a list: no answer or 408, the connection; 5xx, a problem on the
// server; 429, busy; 401, signed out; any other 4xx, a request the server
// didn't accept. A failure with no status that isn't the connection's is a
// problem on the server's side.
export function causeOf(f: LoadFailure): Cause {
  const s = f.status;
  if (s === null) return f.unreachable ? 'unreachable' : 'problem';
  if (s === 408) return 'unreachable';
  if (s === 401) return 'signedOut';
  if (s === 429) return 'busy';
  if (s >= 500) return 'problem';
  if (s >= 400) return 'refused';
  return 'problem';
}

// The words, as the chapter's Words section has them.
export const couldntLoadWords = {
  title: "couldn't load your apps",
  reasons: {
    unreachable: "Can't reach the server.",
    problem: 'The server ran into a problem.',
    busy: 'The server is busy.',
    refused: "The server didn't accept the request. Check for an app update.",
  },
  tryAgain: 'try again',
  // The link an admin gets beside try again, by the logs tile's name.
  logs: 'logs',
  // Said to a screen reader alone, while the answer is on its way.
  loading: 'Loading your apps',
} as const;

// reasonOf is the sentence under the title for a failure; null for one that
// is no couldn't-load at all (signed out).
export function reasonOf(f: LoadFailure): string | null {
  const cause = causeOf(f);
  return cause === 'signedOut' ? null : couldntLoadWords.reasons[cause];
}

// The reason phrases of the statuses an answer may come with.
const PHRASES: Record<number, string> = {
  400: 'Bad Request',
  401: 'Unauthorized',
  403: 'Forbidden',
  404: 'Not Found',
  405: 'Method Not Allowed',
  406: 'Not Acceptable',
  408: 'Request Timeout',
  409: 'Conflict',
  410: 'Gone',
  413: 'Content Too Large',
  415: 'Unsupported Media Type',
  422: 'Unprocessable Content',
  429: 'Too Many Requests',
  500: 'Internal Server Error',
  501: 'Not Implemented',
  502: 'Bad Gateway',
  503: 'Service Unavailable',
  504: 'Gateway Timeout',
};

// detailsOf is what stands under details: the status and its reason phrase,
// "HTTP 500 Internal Server Error"; the status alone where it has no phrase
// here; null where no status came, and the page then has no details.
export function detailsOf(f: LoadFailure): string | null {
  if (f.status === null) return null;
  const phrase = PHRASES[f.status];
  return phrase ? `HTTP ${f.status} ${phrase}` : `HTTP ${f.status}`;
}

// H.C16: the words of the home page of an account that may open no tile. An
// empty list of spaces is no couldn't-load; its words stand here beside the
// others the home page says in place of a space.
export const nothingToOpenWords = {
  title: 'no apps to open',
  description: 'An admin decides which apps each account can open.',
} as const;
