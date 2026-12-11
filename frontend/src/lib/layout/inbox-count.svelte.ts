import { clients } from "../api/clients";

/** Pending approvals for the sidebar badge. */
export const inboxCount = $state({ value: 0 });

export async function refreshInboxCount(): Promise<void> {
  try {
    const res = await clients.inbox.listApprovals({ pageSize: 1 });
    inboxCount.value = res.totalPending;
  } catch {
    // The badge is decorative; the inbox page surfaces real errors.
  }
}
