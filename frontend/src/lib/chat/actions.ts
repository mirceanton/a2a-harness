import { Code, ConnectError } from "@connectrpc/connect";
import { redirectIfUnauthenticated } from "../auth/guard";

/** Manual titles are capped at 200 characters, matching the backend's RenameChat. */
export const MAX_TITLE_LENGTH = 200;

/** The actions offered on a chat history row. */
export type ChatAction =
  "rename" | "regenerate" | "archive" | "unarchive" | "delete";

/** Returns a user-facing problem with a proposed title, or "" when it is usable. */
export function validateTitle(title: string): string {
  const trimmed = title.trim();
  if (!trimmed) return "The title can’t be empty.";
  if ([...trimmed].length > MAX_TITLE_LENGTH)
    return `The title is too long (at most ${MAX_TITLE_LENGTH} characters).`;
  return "";
}

/**
 * A user-facing message for a failed history action. Unauthenticated sends the browser to login and
 * returns "" (nothing to show). Server messages for InvalidArgument and FailedPrecondition are already
 * written for people; everything else falls back to the action's own wording.
 */
export function describeActionError(err: unknown, fallback: string): string {
  if (redirectIfUnauthenticated(err)) return "";
  const e = ConnectError.from(err);
  switch (e.code) {
    case Code.NotFound:
      return "That chat no longer exists.";
    case Code.InvalidArgument:
    case Code.FailedPrecondition:
      return e.rawMessage;
    case Code.Unimplemented:
      return "Automatic titles aren’t available on this deployment yet.";
    case Code.Unavailable:
    case Code.DeadlineExceeded:
      return "The service didn’t respond. Try again in a moment.";
    default:
      return fallback;
  }
}
