import { createRouterTransport, type Transport } from "@connectrpc/connect";
import { ChatGroup, ChatService } from "../gen/harness/v1/chat_pb";
import { ConfigService } from "../gen/harness/v1/config_pb";
import { InboxService } from "../gen/harness/v1/inbox_pb";
import { ProfileService } from "../gen/harness/v1/profile_pb";

/**
 * In-memory backend for `VITE_MOCK_API=1`. Keep it small: add a handler here
 * when a page needs data, using the same sample data as mockups/. Methods
 * without a handler fail with `unimplemented`.
 */
export function createMockTransport(): Transport {
  return createRouterTransport(({ service }) => {
    service(ConfigService, {
      getConfig: () => ({ appName: "harness", featureFlags: {} }),
    });
    service(ProfileService, {
      getProfile: () => ({
        displayName: "Mircea Anton",
        username: "mircea",
        email: "mircea@example.com",
        realm: "homelab",
        roles: ["user"],
      }),
    });
    service(InboxService, {
      listApprovals: () => ({ approvals: [], totalPending: 2 }),
    });
    service(ChatService, {
      listChats: () => ({
        groups: [
          {
            group: ChatGroup.TODAY,
            chats: [
              { id: "c1", title: "Pods restarting the most" },
              {
                id: "c2",
                title: "NFS mounts failing in media ns",
                waitingForApproval: true,
              },
            ],
          },
          {
            group: ChatGroup.YESTERDAY,
            chats: [{ id: "c3", title: "Explain this Flux error" }],
          },
        ],
      }),
    });
  });
}
