const MONTHS = ['January', 'February', 'March', 'April', 'May', 'June', 'July', 'August', 'September', 'October', 'November', 'December'];
const two = (n: number) => String(n).padStart(2, '0');

const RFC3339 = /^(\d{4})-(\d\d)-(\d\d)T\d\d:\d\d:\d\d(\.\d+)?(Z|[+-]\d\d:\d\d)$/;

// isTime says that a text is exactly a time with its zone (RFC 3339), of a day
// the month has: a date alone and a longer text are none.
export function isTime(text: string): boolean {
  const m = RFC3339.exec(text);
  if (!m || Number.isNaN(Date.parse(text))) return false;
  return new Date(Date.UTC(Number(m[1]), Number(m[2]) - 1, Number(m[3]))).getUTCDate() === Number(m[3]);
}

// dateText is a time as the chapter writes dates, “15 November 2026, 00:00”,
// in the browser's time zone. What is no time stays as it is.
export function dateText(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  return `${d.getDate()} ${MONTHS[d.getMonth()]} ${d.getFullYear()}, ${two(d.getHours())}:${two(d.getMinutes())}`;
}
