import { clone, create } from "@bufbuild/protobuf";
import { timestampNow } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError, type ServiceImpl } from "@connectrpc/connect";
import { ApprovalState } from "../gen/harness/v1/common_pb";
import {
  GetSharedViewResponseSchema,
  ShareSchema,
  type GetSharedViewResponse,
  type Share,
  type ShareService,
} from "../gen/harness/v1/share_pb";
import { FIXTURES } from "./chat-fixtures";
import { mockApprovals } from "./approvals";

export function mockShares(): ServiceImpl<typeof ShareService> {
  const shares = new Map<
    string,
    { share: Share; view?: GetSharedViewResponse }
  >();
  const notFound = () =>
    new ConnectError("Chat or share not found", Code.NotFound);

  return {
    createShare({ chatId, options }) {
      const fixture = FIXTURES[chatId];
      if (!fixture) throw notFound();
      const id = crypto.randomUUID();
      const share = create(ShareSchema, {
        id,
        chatId,
        options,
        url: `/share/${id}`,
        createdAt: timestampNow(),
      });
      const view = clone(
        GetSharedViewResponseSchema,
        create(GetSharedViewResponseSchema, {
          chat: fixture.chat,
          messages: fixture.messages,
          events: fixture.events,
        }),
      );
      for (const { event, createdAt } of view.events) {
        if (event.case === "messageCompleted" && event.value.message) {
          view.messages.push({ ...event.value.message, createdAt });
        }
      }
      if (view.chat && !options?.includePendingApprovals)
        view.chat.waitingForApproval = false;
      view.events = view.events.filter(
        ({ event }) =>
          event.case === "subAgentFinding" ||
          (options?.includeToolDetails &&
            (event.case === "toolCallStarted" ||
              event.case === "toolCallFinished")),
      );
      if (!options?.includeAttachments) {
        for (const msg of view.messages)
          msg.parts = msg.parts.filter((p) => p.content.case === "text");
      }
      for (const approval of mockApprovals) {
        if (
          approval.chatId !== chatId ||
          (!options?.includePendingApprovals &&
            approval.state === ApprovalState.PENDING)
        )
          continue;
        const event = create(GetSharedViewResponseSchema, {
          events: [
            {
              createdAt: approval.createdAt,
              event: {
                case: "approvalRequested",
                value: {
                  ...approval,
                  tools: options?.includeToolDetails ? approval.tools : [],
                },
              },
            },
          ],
        }).events[0];
        view.events.push(event);
      }
      shares.set(id, { share, view });
      return { share };
    },
    listShares({ chatId, pageSize, pageToken }) {
      if (!FIXTURES[chatId]) throw notFound();
      const matching = [...shares.values()]
        .map(({ share }) => share)
        .filter((share) => share.chatId === chatId)
        .reverse();
      const start = pageToken
        ? matching.findIndex((share) => share.id === pageToken) + 1
        : 0;
      const page = matching.slice(start, start + (pageSize || 25));
      return {
        shares: page,
        nextPageToken: matching[start + page.length] ? page.at(-1)?.id : "",
      };
    },
    revokeShare({ shareId }) {
      const item = shares.get(shareId);
      if (!item) throw notFound();
      item.share = { ...item.share, url: "", revokedAt: timestampNow() };
      item.view = undefined;
      return {};
    },
    getSharedView({ shareId }) {
      const view = shares.get(shareId)?.view;
      if (!view) throw notFound();
      return view;
    },
  };
}
