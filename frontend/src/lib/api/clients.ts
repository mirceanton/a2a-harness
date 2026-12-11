import { createClient, type Transport } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { authInterceptor } from "../auth/guard";
import { AgentService } from "../gen/harness/v1/agent_pb";
import { AutomationService } from "../gen/harness/v1/automation_pb";
import { ChatService } from "../gen/harness/v1/chat_pb";
import { ConfigService } from "../gen/harness/v1/config_pb";
import { ConnectedAppService } from "../gen/harness/v1/connected_app_pb";
import { InboxService } from "../gen/harness/v1/inbox_pb";
import { ProfileService } from "../gen/harness/v1/profile_pb";
import { ShareService } from "../gen/harness/v1/share_pb";
import { createMockTransport } from "../mock/handlers";

export const API_BASE_URL = "/api";

/** True when built or served with VITE_MOCK_API=1: no backend needed. */
export const MOCK_API = import.meta.env.VITE_MOCK_API === "1";

export function createTransport(): Transport {
  if (MOCK_API) return createMockTransport();
  return createConnectTransport({
    baseUrl: API_BASE_URL,
    interceptors: [authInterceptor],
    fetch: (input, init) =>
      fetch(input, { ...init, credentials: "same-origin" }),
  });
}

export function createClients(transport: Transport) {
  return {
    agent: createClient(AgentService, transport),
    automation: createClient(AutomationService, transport),
    chat: createClient(ChatService, transport),
    config: createClient(ConfigService, transport),
    connectedApp: createClient(ConnectedAppService, transport),
    inbox: createClient(InboxService, transport),
    profile: createClient(ProfileService, transport),
    share: createClient(ShareService, transport),
  };
}

/** One typed client per service, shared by the whole app. */
export const clients = createClients(createTransport());
