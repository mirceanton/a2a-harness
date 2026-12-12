/** Date wording for the connected-app subtitles (mockups/ProfileApps.png). */

const date = (ts: { seconds: bigint }) => new Date(Number(ts.seconds) * 1000);

/** "12 Nov" */
export const shortDate = (ts: { seconds: bigint }) =>
  date(ts).toLocaleDateString("en-GB", { day: "numeric", month: "short" });

/** "2 hours ago" */
export function relative(ts: { seconds: bigint }) {
  const mins = Math.max(1, Math.round((Date.now() - date(ts).getTime()) / 6e4));
  if (mins < 60) return `${mins} minute${mins === 1 ? "" : "s"} ago`;
  const hours = Math.round(mins / 60);
  if (hours < 24) return `${hours} hour${hours === 1 ? "" : "s"} ago`;
  const days = Math.round(hours / 24);
  return `${days} day${days === 1 ? "" : "s"} ago`;
}

/** "yesterday at 14:02" */
export function dayAt(ts: { seconds: bigint }) {
  const d = date(ts);
  const today = new Date();
  const yesterday = new Date();
  yesterday.setDate(today.getDate() - 1);
  const day =
    d.toDateString() === today.toDateString()
      ? "today"
      : d.toDateString() === yesterday.toDateString()
        ? "yesterday"
        : shortDate(ts);
  return `${day} at ${d.toLocaleTimeString("en-GB", { hour: "2-digit", minute: "2-digit" })}`;
}
