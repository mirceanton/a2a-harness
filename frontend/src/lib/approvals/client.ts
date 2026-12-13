import { Code, ConnectError } from "@connectrpc/connect";
import { clients } from "#lib/api/clients.ts";
import { history } from "#lib/chat/history.svelte.ts";
import { refreshInboxCount } from "#lib/layout/inbox-count.svelte.ts";

export const approvals = {
  list: (
    chatId = "",
    includeDecided = false,
    pageToken = "",
    allUsers = false,
  ) =>
    clients.inbox.listApprovals({
      chatId,
      includeDecided,
      pageToken,
      pageSize: 100,
      allUsers,
    }),
  get: async (id: string) =>
    (await clients.inbox.getApproval({ approvalId: id })).approval,
  approve: async (id: string) =>
    decided((await clients.inbox.approve({ approvalId: id })).approval),
  reject: async (id: string, reason: string) =>
    decided((await clients.inbox.reject({ approvalId: id, reason })).approval),
  answer: async (id: string, answers: string[][]) =>
    decided(
      (
        await clients.inbox.answerApproval({
          approvalId: id,
          answers: answers.map((values) => ({ values })),
        })
      ).approval,
    ),
  cancel: async (id: string) =>
    decided((await clients.inbox.cancelApproval({ approvalId: id })).approval),
};
function decided<T>(approval: T): T {
  void refreshInboxCount();
  history.refreshSoon();
  return approval;
}
export function approvalError(error: unknown): string {
  const e = ConnectError.from(error);
  return e.code === Code.FailedPrecondition
    ? `Already decided or expired (${e.rawMessage}).`
    : e.rawMessage || "Unable to update approval.";
}
