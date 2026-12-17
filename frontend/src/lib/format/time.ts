/**
 * The one way the app writes dates and times. Every helper uses the browser
 * locale (12/24-hour, day/month order) so all screens agree:
 *
 *   formatDateTime  "Today, 09:14" · "Yesterday, 08:00" · "Dec 14, 06:00" · "Dec 14, 2025"
 *   formatDate      "Today" · "Yesterday" · "Dec 14" · "Dec 14, 2025"
 *   formatRelative  "just now" · "5 min. ago" · "3 hr. ago" · "2 days ago" · then formatDate
 *   formatTime      "09:14"
 *
 * Inputs are protobuf Timestamps ({ seconds: bigint }), Dates or epoch ms.
 */

export type TimeInput = { seconds: bigint } | Date | number;

const DAY = 86_400_000;

export function toDate(t: TimeInput): Date {
  if (t instanceof Date) return t;
  if (typeof t === "number") return new Date(t);
  return new Date(Number(t.seconds) * 1000);
}

function startOfDay(d: Date): number {
  const c = new Date(d);
  c.setHours(0, 0, 0, 0);
  return c.getTime();
}

/** Whole calendar days between `d` and `now` (0 = same day, 1 = yesterday). */
function daysBefore(d: Date, now: Date): number {
  return Math.round((startOfDay(now) - startOfDay(d)) / DAY);
}

/** "09:14" (or "9:14 AM", per locale). */
export function formatTime(t: TimeInput): string {
  return toDate(t).toLocaleTimeString(undefined, {
    hour: "2-digit",
    minute: "2-digit",
  });
}

function calendarDate(d: Date, now: Date): string {
  return d.toLocaleDateString(undefined, {
    month: "short",
    day: "numeric",
    ...(d.getFullYear() !== now.getFullYear() && { year: "numeric" }),
  });
}

/** "Today" / "Yesterday" / "Dec 14" / "Dec 14, 2025". */
export function formatDate(t: TimeInput, now: TimeInput = Date.now()): string {
  const d = toDate(t);
  const n = toDate(now);
  const days = daysBefore(d, n);
  if (days === 0) return "Today";
  if (days === 1) return "Yesterday";
  return calendarDate(d, n);
}

/**
 * "Today, 09:14" / "Yesterday, 08:00" / "Dec 14, 06:00". Dates in another
 * year drop the time: "Dec 14, 2025".
 */
export function formatDateTime(
  t: TimeInput,
  now: TimeInput = Date.now(),
): string {
  const d = toDate(t);
  const n = toDate(now);
  if (d.getFullYear() !== n.getFullYear()) return calendarDate(d, n);
  return `${formatDate(d, n)}, ${formatTime(d)}`;
}

const relativeFormat = () =>
  new Intl.RelativeTimeFormat(undefined, { numeric: "auto", style: "short" });

/**
 * "just now" / "5 min. ago" / "3 hr. ago" / "2 days ago" for the last week,
 * then the calendar date. Future times read "in 5 min.".
 */
export function formatRelative(
  t: TimeInput,
  now: TimeInput = Date.now(),
): string {
  const d = toDate(t);
  const n = toDate(now);
  const diff = d.getTime() - n.getTime();
  const abs = Math.abs(diff);
  const sign = diff < 0 ? -1 : 1;
  if (abs < 60_000) return "just now";
  const rtf = relativeFormat();
  if (abs < 3_600_000)
    return rtf.format(sign * Math.round(abs / 60_000), "minute");
  if (abs < DAY) return rtf.format(sign * Math.round(abs / 3_600_000), "hour");
  if (abs < 7 * DAY) return rtf.format(sign * Math.round(abs / DAY), "day");
  return calendarDate(d, n);
}
