// A refusal of an automations route says itself in words too, in `message`, for
// a terminal. Its page writes its own words from the code and the values, so a
// page takes none of them.

// withoutTerminalWords is an answer's text as a page reads it: an automations
// route's refusal without its message, and without values where it has none,
// and any other text as it is. The codes of those routes have no "_"; every
// other refusal that has values has one in its code, and its message is its
// page's own sentence.
export function withoutTerminalWords(text: string): string {
  try {
    const { error, values, message, ...rest } = (JSON.parse(text) ?? {}) as Record<string, unknown>;
    if (typeof error !== 'string' || error.includes('_') || typeof values !== 'object' || values === null) return text;
    return JSON.stringify({ error, ...(Object.keys(values).length ? { values } : {}), ...rest });
  } catch {
    return text;
  }
}
