export const SHARE_PATH = "/share-target";
export const SHARE_PREFIX = "#share:";
export const SHARE_FIELDS = ["title", "text", "url"] as const;

const draftKey = "harness:shared-draft";

/** Keep a newly shared draft in this tab across the sign-in round trip. */
export function shareReturnHash(pathname: string, hash: string): string {
  if (pathname !== "/" || !hash.startsWith(SHARE_PREFIX)) return hash;
  try {
    sessionStorage.setItem(draftKey, hash);
  } catch {
    // Keep the draft out of the login URL when storage is disabled.
  }
  return "";
}

export function takeSharedDraft(hash: string): string {
  let fragment = hash;
  try {
    if (!fragment.startsWith(SHARE_PREFIX)) {
      fragment = sessionStorage.getItem(draftKey) ?? "";
    }
    sessionStorage.removeItem(draftKey);
  } catch {
    // A draft in the fragment is still available without storage.
  }
  if (!fragment.startsWith(SHARE_PREFIX)) return "";
  const fields = new URLSearchParams(fragment.slice(SHARE_PREFIX.length));
  return SHARE_FIELDS.map((field) => fields.get(field)?.trim())
    .filter(Boolean)
    .join("\n\n");
}
