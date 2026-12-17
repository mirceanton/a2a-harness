/** Date wording for the connected-app subtitles, via the shared formatters. */
import {
  formatDate,
  formatDateTime,
  formatRelative,
} from "#lib/format/time.ts";

type Ts = { seconds: bigint };

/** "Dec 14" */
export const shortDate = (ts: Ts) => formatDate(ts);

/** "2 hr. ago" */
export const relative = (ts: Ts) => formatRelative(ts);

/** "Yesterday, 14:02" */
export const dayAt = (ts: Ts) => formatDateTime(ts);
