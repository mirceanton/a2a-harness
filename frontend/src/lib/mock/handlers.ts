import { createRouterTransport, type Transport } from "@connectrpc/connect";
import { AgentService } from "../gen/harness/v1/agent_pb";
import { AgentKind } from "../gen/harness/v1/common_pb";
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
    service(AgentService, {
      listModels: () => ({
        models: [
          {
            id: "sonnet",
            displayName: "Sonnet 5.5",
            description: "Everyday work",
            route: "anthropic",
          },
          {
            id: "opus",
            displayName: "Opus 5.5",
            description: "Hardest problems",
            route: "anthropic",
          },
          {
            id: "qwen",
            displayName: "Qwen3 32B",
            description: "Local GPU node",
            route: "local",
          },
        ],
      }),
      listAgents: () => ({
        agents: [
          {
            name: "homelab-team",
            displayName: "homelab-team",
            kind: AgentKind.TEAM,
            description: "Team: lead plus 4 agents",
          },
          {
            name: "rca-agent",
            displayName: "rca-agent",
            kind: AgentKind.AGENT,
            description: "Cluster root-cause analysis",
          },
          {
            name: "gitops-fixer",
            displayName: "gitops-fixer",
            kind: AgentKind.AGENT,
            description: "PRs to homelab-gitops",
          },
          {
            name: "mikrotik-agent",
            displayName: "mikrotik-agent",
            kind: AgentKind.AGENT,
            description: "RouterOS network checks",
          },
          {
            name: "truenas-agent",
            displayName: "truenas-agent",
            kind: AgentKind.AGENT,
            description: "Pools, shares and scrubs",
          },
        ],
      }),
      listMcpServers: () => ({
        servers: [
          {
            id: "kubernetes",
            name: "kubernetes",
            description: "Cluster resources and logs",
          },
          {
            id: "prometheus",
            name: "prometheus",
            description: "Metrics and alerts",
          },
          {
            id: "github",
            name: "github",
            description: "Repos, PRs and issues",
          },
          { id: "mikrotik", name: "mikrotik", description: "RouterOS config" },
          { id: "truenas", name: "truenas", description: "Pools and shares" },
        ],
      }),
    });
  });
}
