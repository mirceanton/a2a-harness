import { create, type MessageInitShape } from "@bufbuild/protobuf";
import { TimestampSchema } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import {
  AgentConditionSchema,
  AgentChangeSpecSchema,
  AgentSchema,
  AgentChangeSchema,
  AgentDefinitionSchema,
  ChangeOperation,
  McpServerSchema,
  PreviewFileSchema,
  TeamStrategy,
  ValidationMessageSchema,
  type Agent,
  type AgentChange,
  type AgentChangeSpec,
  type AgentDefinition,
  type McpServer,
  type PreviewFile,
  type ValidationMessage,
} from "#lib/gen/harness/v1/agent_pb.ts";
import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";
import {
  approvalNames,
  templateInput,
  type McpServerInput,
  type TemplateInput,
} from "../../routes/agents/template-input";

/**
 * In-memory AgentService for VITE_MOCK_API=1: the mockups' catalog, the Git
 * credential references, and the PR lifecycle (pr_open → merged → ready, or
 * failed/closed). Preview renders the T27 input shape through routes/agents/
 * template-input.ts, the same mapping T28 does server-side; the YAML here is
 * illustrative, the real bundle comes from gitops/render.
 */

const MODELS = [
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
];

const SERVERS: McpServer[] = [
  create(McpServerSchema, {
    id: "kubernetes",
    name: "kubernetes",
    description: "Cluster resources and logs",
    credentialMode: "agent",
    tools: [
      { name: "get_pods", description: "List pods" },
      { name: "get_events", description: "Namespace events" },
      { name: "get_logs", description: "Pod logs" },
      { name: "describe", description: "Describe a resource" },
      {
        name: "rollout_restart",
        description: "Restart a workload",
        requiresApproval: true,
      },
      {
        name: "delete_pod",
        description: "Delete a pod",
        requiresApproval: true,
      },
    ],
  }),
  create(McpServerSchema, {
    id: "loki",
    name: "loki",
    description: "Log queries over Loki",
    credentialMode: "agent",
    tools: [{ name: "query_logs", description: "LogQL queries" }],
  }),
  create(McpServerSchema, {
    id: "prometheus",
    name: "prometheus",
    description: "Metrics and alerts",
    credentialMode: "agent",
    tools: [
      { name: "query", description: "PromQL queries" },
      { name: "alerts", description: "Firing alerts" },
      { name: "rules", description: "Recording and alert rules" },
    ],
  }),
  create(McpServerSchema, {
    id: "github",
    name: "github",
    description: "Repos, PRs and issues",
    credentialMode: "agent",
    tools: [
      { name: "list_prs", description: "List pull requests" },
      { name: "get_pr", description: "Read a pull request" },
      {
        name: "create_pr",
        description: "Open a pull request",
        requiresApproval: true,
      },
      {
        name: "merge_pr",
        description: "Merge a pull request",
        requiresApproval: true,
      },
    ],
  }),
  create(McpServerSchema, {
    id: "flux",
    name: "flux",
    description: "Flux reconciliation state",
    credentialMode: "agent",
    tools: [
      { name: "get_flux_instance", description: "Kustomizations and sources" },
      {
        name: "reconcile",
        description: "Force a reconciliation",
        requiresApproval: true,
      },
    ],
  }),
  create(McpServerSchema, {
    id: "mikrotik",
    name: "mikrotik",
    description: "RouterOS config",
    credentialMode: "agent",
    tools: [
      { name: "get_interfaces", description: "Interfaces and addresses" },
      { name: "get_routes", description: "Routing table" },
      {
        name: "set_port",
        description: "Change a switch port",
        requiresApproval: true,
      },
    ],
  }),
  create(McpServerSchema, {
    id: "truenas",
    name: "truenas",
    description: "Pools and shares",
    credentialMode: "agent",
    tools: [
      { name: "list_shares", description: "SMB/NFS shares" },
      { name: "get_dataset", description: "Dataset properties" },
      {
        name: "create_snapshot",
        description: "Snapshot a dataset",
        requiresApproval: true,
      },
    ],
  }),
  create(McpServerSchema, {
    id: "utils",
    name: "utils",
    description: "Date/time and exact decimal calculator",
    credentialMode: "user",
    tools: [
      { name: "get_current_datetime", description: "Current time" },
      { name: "resolve_period", description: "Named periods" },
      {
        name: "calculate",
        description: "Exact decimal arithmetic",
        requiresApproval: true,
      },
    ],
  }),
];

/** Secrets already in Git (SOPS); the form can only reference these. */
const REFERENCES = [
  "kagent-media-agent",
  "agent-truenas-readonly",
  "homelab-gitops-app",
  "agent-routeros-ro",
];

/** Server-side full definitions: what T28 reads from Git for edit merges. */
const DEFINITIONS: Record<string, AgentDefinition> = {
  "rca-agent": create(AgentDefinitionSchema, {
    name: "rca-agent",
    kind: AgentKind.AGENT,
    description:
      "Investigates cluster incidents and writes root-cause reports. Read-only.",
    modelId: "sonnet",
    instructions:
      "You investigate cluster incidents. Read events and logs before concluding anything. You are read-only: report what you checked, what you found and what you would change.",
    tools: [
      {
        serverId: "kubernetes",
        toolNames: ["get_pods", "get_events", "get_logs", "describe"],
        approvalToolNames: [],
      },
      {
        serverId: "prometheus",
        toolNames: ["query", "alerts"],
        approvalToolNames: [],
      },
      { serverId: "loki", toolNames: ["query_logs"], approvalToolNames: [] },
    ],
  }),
  "gitops-fixer": create(AgentDefinitionSchema, {
    name: "gitops-fixer",
    kind: AgentKind.AGENT,
    description:
      "Turns fixes into pull requests on the GitOps repo. Every change needs approval.",
    modelId: "sonnet",
    instructions:
      "You turn diagnosed problems into pull requests on the GitOps repo. Every change waits for human approval. Never merge without an explicit approval.",
    tools: [
      {
        serverId: "github",
        toolNames: ["list_prs", "get_pr", "create_pr", "merge_pr"],
        approvalToolNames: ["create_pr", "merge_pr"],
      },
      {
        serverId: "flux",
        toolNames: ["get_flux_instance", "reconcile"],
        approvalToolNames: ["reconcile"],
      },
    ],
    credentialReferences: ["homelab-gitops-app"],
  }),
  "mikrotik-agent": create(AgentDefinitionSchema, {
    name: "mikrotik-agent",
    kind: AgentKind.AGENT,
    description:
      "Troubleshoots routing, firewall, VLANs and switch ports on RouterOS.",
    modelId: "qwen",
    instructions:
      "You troubleshoot RouterOS. Read interfaces and routes first. Port changes wait for approval.",
    tools: [
      {
        serverId: "mikrotik",
        toolNames: ["get_interfaces", "get_routes", "set_port"],
        approvalToolNames: ["set_port"],
      },
    ],
    credentialReferences: ["agent-routeros-ro"],
  }),
  "truenas-agent": create(AgentDefinitionSchema, {
    name: "truenas-agent",
    kind: AgentKind.AGENT,
    description: "Checks pools, scrubs, shares and replication on the NAS.",
    modelId: "qwen",
    instructions:
      "You check the NAS: pools, scrubs, shares and replication. Snapshots wait for approval.",
    tools: [
      {
        serverId: "truenas",
        toolNames: ["list_shares", "get_dataset", "create_snapshot"],
        approvalToolNames: ["create_snapshot"],
      },
    ],
    credentialReferences: ["agent-truenas-readonly"],
  }),
  "homelab-team": create(AgentDefinitionSchema, {
    name: "homelab-team",
    kind: AgentKind.TEAM,
    description: "Incidents anywhere in the lab: cluster, network or NAS.",
    modelId: "sonnet",
    memberNames: [
      "rca-agent",
      "gitops-fixer",
      "mikrotik-agent",
      "truenas-agent",
    ],
    teamStrategy: TeamStrategy.PARALLEL,
  }),
  "backup-team": create(AgentDefinitionSchema, {
    name: "backup-team",
    kind: AgentKind.TEAM,
    description:
      "Checks snapshots and replication. Appears here for chat once Flux applies it.",
    modelId: "sonnet",
    memberNames: ["truenas-agent", "gitops-fixer"],
    teamStrategy: TeamStrategy.SEQUENTIAL,
  }),
};

/**
 * App-managed entries may be edited/deleted in the app (admins only).
 * gitops-fixer was written by hand: read-only here, change it in Git.
 */
const APP_MANAGED = new Set([
  "rca-agent",
  "mikrotik-agent",
  "truenas-agent",
  "homelab-team",
  "backup-team",
]);

/** Catalog entries the mockup shows as not Ready yet (no tracked change). */
const WAITING = new Set(["gitops-fixer"]);

function catalogEntry(
  name: string,
  change?: AgentChange,
  definition?: AgentDefinition,
): Agent {
  const def = definition ?? DEFINITIONS[name]!;
  const team = def.kind === AgentKind.TEAM;
  return create(AgentSchema, {
    name,
    displayName: name,
    kind: def.kind,
    description: def.description,
    iconUrl: `/api/agents/${name}/icon`,
    status:
      change && change.state !== "ready"
        ? "not_ready"
        : WAITING.has(name)
          ? "not_ready"
          : "ready",
    mcpServerIds: def.tools.map((t) => t.serverId),
    memberNames: def.memberNames,
    teamNames: team
      ? []
      : Object.values(DEFINITIONS)
          .filter(
            (d) => d.kind === AgentKind.TEAM && d.memberNames.includes(name),
          )
          .map((d) => d.name),
    credentialDescription: team
      ? ""
      : ({
          "rca-agent": "Acts as SA agent/rca-agent",
          "gitops-fixer": "Acts as GitHub App homelab-gitops",
          "mikrotik-agent": "Acts as RouterOS user agent-ro",
          "truenas-agent": "Acts as API key agent-readonly",
        }[name] ?? ""),
    change,
    acceptedInputTypes: ["text"],
    tools: def.tools,
    modelId: def.modelId,
    appManaged: APP_MANAGED.has(name),
  });
}

interface TrackedChange {
  change: AgentChange;
  openedAt: number;
  spec: AgentChangeSpec;
}

const changes = new Map<string, TrackedChange>();
const previews = new Map<
  string,
  { spec: AgentChangeSpec; messages: ValidationMessage[] }
>();
let nextPr = 143;
let nextChange = 1;

function newChange(
  init: MessageInitShape<typeof AgentChangeSchema> & {
    id: string;
    agentName: string;
  },
): AgentChange {
  const now = create(TimestampSchema, {
    seconds: BigInt(Math.floor(Date.now() / 1000)),
  });
  return create(AgentChangeSchema, {
    requestedBy: "mircea",
    branch: `agents/${init.agentName}`,
    createdAt: now,
    updatedAt: now,
    ...init,
  });
}

/** The mockups' pending team: PR #142, still open when the page loads. */
changes.set("chg-142", {
  change: newChange({
    id: "chg-142",
    prNumber: 142n,
    prUrl: "https://github.com/mirceanton/home-ops-agents/pull/142",
    state: "pr_open",
    agentName: "backup-team",
    kind: AgentKind.TEAM,
    operation: ChangeOperation.CREATE,
    message: "Waiting for review and merge.",
  }),
  openedAt: Date.now(),
  spec: create(AgentChangeSpecSchema, {
    operation: ChangeOperation.CREATE,
    definition: DEFINITIONS["backup-team"],
  }),
});

function fail(code: Code, message: string): never {
  throw new ConnectError(message, code);
}

const DNS_LABEL = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;

/**
 * The CI checks T27's workflow runs. Structural problems (bad name, team in
 * team, unknown member, model outside the allowlist) are InvalidArgument; the
 * rest come back as preview messages with ERROR severity, which disable Open.
 */
function checkDefinition(def: AgentDefinition, operation: number): void {
  if (operation === ChangeOperation.DELETE) {
    if (!DEFINITIONS[def.name])
      fail(Code.NotFound, `name: ${def.name} is not in Git`);
    return;
  }
  if (!DNS_LABEL.test(def.name) || def.name.length > 63)
    fail(
      Code.InvalidArgument,
      "name: must be a DNS label (lowercase, digits, '-', at most 63)",
    );
  // The model maps a model.<id> role, so it must come from the picker's list.
  if (def.modelId && !MODELS.some((m) => m.id === def.modelId))
    fail(
      Code.InvalidArgument,
      `model ${def.modelId} is not in the allowlist; pick one of the offered models`,
    );
  if (def.kind === AgentKind.TEAM) {
    for (const member of def.memberNames) {
      const known = DEFINITIONS[member];
      if (!known)
        fail(Code.InvalidArgument, `members: ${member} is not an agent in Git`);
      if (known.kind === AgentKind.TEAM)
        fail(
          Code.InvalidArgument,
          `members: ${member} is a team; only specialized agents can join`,
        );
    }
  }
}

function validationMessages(
  def: AgentDefinition,
  operation: number,
): ValidationMessage[] {
  const out: ValidationMessage[] = [];
  const error = (file: string, message: string) =>
    out.push(
      create(ValidationMessageSchema, { severity: "ERROR", file, message }),
    );
  const warn = (file: string, message: string) =>
    out.push(
      create(ValidationMessageSchema, { severity: "WARN", file, message }),
    );
  if (operation === ChangeOperation.DELETE) return out;
  const dir = `${def.kind === AgentKind.TEAM ? "teams" : "agents"}/${def.name}`;
  if (!def.description.trim())
    error(`${dir}/agent.yaml`, "description is required");
  if (def.kind !== AgentKind.TEAM && !def.instructions.trim())
    error(`${dir}/prompt.configmap.yaml`, "instructions are required");
  if (def.iconUrl && !/^https?:\/\//.test(def.iconUrl))
    error(`${dir}/agent.yaml`, "iconUrl must be an absolute http(s) URL");
  for (const ref of def.credentialReferences)
    if (!REFERENCES.includes(ref))
      error(
        `${dir}/identity.yaml`,
        `credentialRef ${ref} is not a Secret in Git`,
      );
  for (const sel of def.tools) {
    const server = SERVERS.find((s) => s.id === sel.serverId);
    if (!server) {
      error(`${dir}/mcp.yaml`, `${sel.serverId} is not in the catalog`);
      continue;
    }
    if (sel.toolNames.length === 0)
      error(`${dir}/mcp.yaml`, `${sel.serverId} needs at least one tool`);
    for (const tool of sel.toolNames)
      if (!server.tools.some((t) => t.name === tool))
        error(`${dir}/mcp.yaml`, `${sel.serverId} has no tool ${tool}`);
    for (const tool of sel.approvalToolNames)
      if (!sel.toolNames.includes(tool))
        error(
          `${dir}/agent.yaml`,
          `approval tool ${tool} is not selected on ${sel.serverId}`,
        );
  }
  if (def.kind === AgentKind.TEAM && def.memberNames.length === 0)
    error(`${dir}/agent.yaml`, "pick at least one agent");
  if (def.kind !== AgentKind.TEAM && !def.modelId)
    warn(`${dir}/modelconfig.yaml`, "no model picked; the default applies");
  return out;
}

/** Edit merges over the current Git definition: empty fields keep current. */
function mergedDefinition(spec: AgentChangeSpec): AgentDefinition {
  const def = spec.definition;
  if (!def) fail(Code.InvalidArgument, "change: definition required");
  if (spec.operation !== ChangeOperation.EDIT) return def;
  const current = DEFINITIONS[def.name];
  if (!current) fail(Code.NotFound, `name: ${def.name} is not in Git`);
  return create(AgentDefinitionSchema, {
    ...current,
    description: def.description || current.description,
    iconUrl: def.iconUrl || current.iconUrl,
    modelId: def.modelId || current.modelId,
    instructions: def.instructions || current.instructions,
    credentialReferences: def.credentialReferences.length
      ? def.credentialReferences
      : current.credentialReferences,
    tools: def.tools.length ? def.tools : current.tools,
    memberNames: def.memberNames.length ? def.memberNames : current.memberNames,
    teamStrategy: def.teamStrategy || current.teamStrategy,
  });
}

function memberServers(name: string): McpServerInput[] {
  return DEFINITIONS[name]!.tools.filter((s) => s.toolNames.length > 0).map(
    (s) => ({
      name: s.serverId,
      tools: s.toolNames.map((tool) =>
        approvalNames(s).includes(tool)
          ? { name: tool, requireApproval: true }
          : { name: tool },
      ),
    }),
  );
}

function templateContext() {
  return {
    servers: SERVERS,
    members: Object.fromEntries(
      Object.entries(DEFINITIONS)
        .filter(([, d]) => d.kind === AgentKind.AGENT)
        .map(([name, d]) => [
          name,
          {
            description: d.description,
            instructions: d.instructions,
            mcpServers: memberServers(name),
          },
        ]),
    ),
  };
}

/** The bundle's file names, for deleted_paths. */
function bundlePaths(input: TemplateInput): string[] {
  const dir = `${input.kind === "team" ? "teams" : "agents"}/${input.name}`;
  const paths = [
    "agent.yaml",
    "modelconfig.yaml",
    "prompt.configmap.yaml",
    "mcp.yaml",
    "identity.yaml",
    "worker.yaml",
    "kustomization.yaml",
  ].map((f) => `${dir}/${f}`);
  if (input.members?.length) paths.splice(6, 0, `${dir}/templates.yaml`);
  return paths;
}

/** Illustrative bundle YAML; the real files come from gitops/render in T28. */
function renderFiles(input: TemplateInput): PreviewFile[] {
  const dir = `${input.kind === "team" ? "teams" : "agents"}/${input.name}`;
  const annotations = [
    `    harness.mirceanton.com/kind: ${input.kind}`,
    input.iconUrl
      ? `    harness.mirceanton.com/icon-url: ${input.iconUrl}`
      : "",
    input.credentialRef
      ? `    harness.mirceanton.com/credential-ref: ${input.credentialRef}`
      : "",
    input.members
      ? `    harness.mirceanton.com/team-members: '${JSON.stringify(
          input.members.map((m) => ({ namespace: "ai-agents", name: m.name })),
        )}'`
      : "",
  ]
    .filter(Boolean)
    .join("\n");
  const bindings = (input.mcpServers ?? [])
    .map((s) => {
      const free = s.tools.filter((t) => !t.requireApproval);
      const gated = s.tools.filter((t) => t.requireApproval);
      const lines: string[] = [];
      if (free.length)
        lines.push(
          `        - mcp:\n            server: { kind: RemoteMCPServer, name: ${input.name}-${s.name} }\n            tools: [${free.map((t) => t.name).join(", ")}]`,
        );
      if (gated.length)
        lines.push(
          `        - mcp:\n            server: { kind: RemoteMCPServer, name: ${input.name}-${s.name} }\n            requireApproval: true\n            tools: [${gated.map((t) => t.name).join(", ")}]`,
        );
      return lines.join("\n");
    })
    .join("\n");
  const subAgents = (input.members ?? [])
    .map(
      (m) =>
        `        - subAgent:\n            name: ${m.name}\n            description: ${JSON.stringify(m.description)}`,
    )
    .join("\n");
  const files: PreviewFile[] = [
    create(PreviewFileSchema, {
      path: `${dir}/agent.yaml`,
      yaml: `apiVersion: kagent.dev/v1alpha3
kind: Agent
metadata:
  name: ${input.name}
  namespace: ai-agents
  annotations:
${annotations}
  labels:
    app.kubernetes.io/part-of: harness
spec:
  template:
    inline:
      description: ${JSON.stringify(input.description)}
      modelConfig: ${input.name}-model
      systemPromptFrom:
        name: kagent-${input.name}-prompt
        key: prompt.md
      tools:
${subAgents || bindings || "        []"}
`,
    }),
    create(PreviewFileSchema, {
      path: `${dir}/modelconfig.yaml`,
      yaml: `apiVersion: kagent.dev/v1alpha3
kind: ModelConfig
metadata:
  name: ${input.name}-model
  namespace: ai-agents
spec:
  model: ${input.model ?? "deepseek-v4.1-flash"}
  provider: agentgateway
`,
    }),
    create(PreviewFileSchema, {
      path: `${dir}/prompt.configmap.yaml`,
      yaml: `apiVersion: v1
kind: ConfigMap
metadata:
  name: kagent-${input.name}-prompt
  namespace: ai-agents
data:
  prompt.md: |
${(input.instructions ?? "")
  .split("\n")
  .map((l) => `    ${l}`)
  .join("\n")}
`,
    }),
    create(PreviewFileSchema, {
      path: `${dir}/mcp.yaml`,
      yaml: (input.mcpServers ?? [])
        .map(
          (s) => `apiVersion: kagent.dev/v1alpha3
kind: RemoteMCPServer
metadata:
  name: ${input.name}-${s.name}
  namespace: ai-agents
spec:
  protocol: STREAMABLE_HTTP
  url: https://mcp-gw.home.mirceanton.com/mcp/${s.name}
---
`,
        )
        .join(""),
    }),
    create(PreviewFileSchema, {
      path: `${dir}/identity.yaml`,
      yaml: `# KeycloakClient kagent-${input.name} (token exchange, act.sub mapper),
# model.${input.model ?? "deepseek-v4.1-flash"} and MCP role mappings,
# Password generator + ExternalSecret oidc, Webhook generator + token.
# Identity and token objects carry kustomize.toolkit.fluxcd.io/prune: disabled.
`,
    }),
    create(PreviewFileSchema, {
      path: `${dir}/worker.yaml`,
      yaml: `# ServiceAccount kagent-${input.name}-worker, credential-provider Role
# and RoleBinding (get-only on the referenced Secret), WorkerPool (gvisor),
# Harness and the worker Service.
`,
    }),
  ];
  if (input.members?.length)
    files.push(
      create(PreviewFileSchema, {
        path: `${dir}/templates.yaml`,
        yaml: input.members
          .map(
            (m) => `apiVersion: kagent.dev/v1alpha3
kind: AgentTemplate
metadata:
  name: ${input.name}-${m.name}
  namespace: ai-agents
spec:
  inline:
    systemPrompt: |
${m.instructions
  .split("\n")
  .map((l) => `      ${l}`)
  .join("\n")}
---
`,
          )
          .join(""),
      }),
    );
  files.push(
    create(PreviewFileSchema, {
      path: `${dir}/kustomization.yaml`,
      yaml: `apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
${files.map((f) => `  - ./${f.path.split("/").pop()}`).join("\n")}
`,
    }),
  );
  return files;
}

/** Apply the definition once a change reaches ready (create/edit/delete). */
function applyReady(tracked: TrackedChange): void {
  const name = tracked.change.agentName;
  if (tracked.spec.operation === ChangeOperation.DELETE) {
    delete DEFINITIONS[name];
    APP_MANAGED.delete(name);
    return;
  }
  DEFINITIONS[name] = mergedDefinition(tracked.spec);
  if (tracked.spec.operation === ChangeOperation.CREATE) APP_MANAGED.add(name);
}

function advance(tracked: TrackedChange): AgentChange {
  const { change, openedAt } = tracked;
  if (change.state === "ready" || change.state === "closed") return change;
  const age = Date.now() - openedAt;
  const name = change.agentName;
  const before = change.state;
  if (name.startsWith("fail")) change.state = "failed";
  else if (name.startsWith("close")) change.state = "closed";
  else if (age > 16000) change.state = "ready";
  else if (age > 8000) change.state = "merged";
  if (change.state !== before)
    change.updatedAt = create(TimestampSchema, {
      seconds: BigInt(Math.floor(Date.now() / 1000)),
    });
  if (change.state === "merged")
    change.message = "ResolvedRefs: waiting for Flux to apply the bundle.";
  if (change.state === "failed")
    change.message = "Ready: not Ready 30 minutes after merge.";
  if (change.state === "closed")
    change.message = "The pull request was closed without merging.";
  if (change.state === "ready") {
    change.message = "";
    change.conditions = ["Accepted", "ResolvedRefs", "Ready"].map((type) =>
      create(AgentConditionSchema, {
        type,
        status: "True",
        reason: type,
        message: "",
      }),
    );
    applyReady(tracked);
  }
  return change;
}

function liveChange(name: string): AgentChange | undefined {
  for (const tracked of changes.values())
    if (tracked.change.agentName === name) return advance(tracked);
  return undefined;
}

/** Open (unmerged, unsettled) change for a name, if any. */
function openChangeFor(name: string): TrackedChange | undefined {
  for (const tracked of changes.values())
    if (
      tracked.change.agentName === name &&
      (tracked.change.state === "pr_open" || tracked.change.state === "merged")
    )
      return tracked;
  return undefined;
}

export const mockAgents = {
  listModels: () => ({ models: MODELS }),
  // The mock serves the same catalog for both modes (catalog flag ignored).
  listMcpServers: () => ({ servers: SERVERS }),
  listCredentialReferences: () => ({ references: REFERENCES }),
  listAgents: () => {
    const agents = Object.keys(DEFINITIONS).map((name) =>
      catalogEntry(name, liveChange(name)),
    );
    // PR-only agents: a create whose PR is not merged yet still gets a card.
    for (const tracked of changes.values()) {
      const { change, spec } = tracked;
      if (DEFINITIONS[change.agentName] || !spec.definition) continue;
      if (change.state === "ready" || change.state === "closed") continue;
      agents.push(
        catalogEntry(change.agentName, advance(tracked), spec.definition),
      );
    }
    agents.sort((a, b) =>
      a.kind === b.kind
        ? a.name.localeCompare(b.name)
        : a.kind === AgentKind.TEAM
          ? -1
          : 1,
    );
    return { agents, attachmentsAvailable: true };
  },
  getAgentDefinition: (req: { name?: string }) => {
    const def = DEFINITIONS[req.name ?? ""];
    if (!def) fail(Code.NotFound, `name: ${req.name} is not in Git`);
    return { definition: def, appManaged: APP_MANAGED.has(def.name) };
  },
  previewAgentChange: (req: { change?: AgentChangeSpec }) => {
    const spec = req.change;
    if (!spec?.definition)
      fail(Code.InvalidArgument, "change: definition required");
    checkDefinition(spec.definition, spec.operation);
    const merged = mergedDefinition(spec);
    const messages = validationMessages(spec.definition, spec.operation);
    const token = `preview-${nextChange++}`;
    previews.set(token, { spec, messages });
    if (spec.operation === ChangeOperation.DELETE) {
      const input = templateInput(merged, templateContext());
      return {
        files: [
          create(PreviewFileSchema, {
            path: `${merged.kind === AgentKind.TEAM ? "teams" : "agents"}/${merged.name}/ (removed)`,
            yaml: "# This pull request removes the whole directory.\n",
          }),
        ],
        previewToken: token,
        messages,
        deletedPaths: bundlePaths(input),
      };
    }
    const input = templateInput(merged, templateContext());
    // Edits delete the files of servers the agent no longer uses.
    const current = DEFINITIONS[merged.name];
    const deletedPaths =
      spec.operation === ChangeOperation.EDIT && current
        ? current.tools
            .filter(
              (old) => !merged.tools.some((t) => t.serverId === old.serverId),
            )
            .map(
              () =>
                `${input.kind === "team" ? "teams" : "agents"}/${merged.name}/mcp.yaml`,
            )
        : [];
    return {
      files: renderFiles(input),
      previewToken: token,
      messages,
      deletedPaths: [...new Set(deletedPaths)],
    };
  },
  openAgentChange: (req: {
    change?: AgentChangeSpec;
    previewToken?: string;
  }) => {
    const spec = req.change;
    if (!spec?.definition)
      fail(Code.InvalidArgument, "change: definition required");
    const preview = req.previewToken
      ? previews.get(req.previewToken)
      : undefined;
    if (!preview)
      fail(
        Code.FailedPrecondition,
        "preview_token: preview the change before opening the PR",
      );
    if (preview.messages.some((m) => m.severity === "ERROR"))
      fail(
        Code.FailedPrecondition,
        "validation: fix the preview errors before opening the PR",
      );
    checkDefinition(spec.definition, spec.operation);
    const merged = mergedDefinition(spec);
    if (spec.operation === ChangeOperation.CREATE && DEFINITIONS[merged.name])
      fail(Code.AlreadyExists, `name: ${merged.name} is already in Git`);
    if (openChangeFor(merged.name))
      fail(Code.AlreadyExists, `a change for ${merged.name} is already open`);
    if (
      spec.operation !== ChangeOperation.CREATE &&
      !APP_MANAGED.has(merged.name)
    )
      fail(
        Code.FailedPrecondition,
        `${merged.name} was not created by the app; change it in Git`,
      );
    const id = `chg-${nextPr}`;
    const change = newChange({
      id,
      prNumber: BigInt(nextPr),
      prUrl: `https://github.com/mirceanton/home-ops-agents/pull/${nextPr}`,
      state: "pr_open",
      agentName: merged.name,
      kind: merged.kind,
      operation: spec.operation,
      message: "Waiting for review and merge.",
    });
    nextPr++;
    changes.set(id, { change, openedAt: Date.now(), spec });
    return { change };
  },
  getAgentChange: (req: { changeId?: string }) => {
    const tracked = changes.get(req.changeId ?? "");
    if (!tracked) fail(Code.NotFound, "change_id: unknown change");
    return { change: advance(tracked) };
  },
};

/**
 * Test hook: settle a tracked change immediately instead of waiting for the
 * mock PR clock (8s merged, 16s ready). Names starting with "fail"/"close"
 * settle to failed/closed on their own.
 */
export function settleMockChange(changeId: string, state: string): void {
  const tracked = changes.get(changeId);
  if (!tracked) throw new Error(`unknown change ${changeId}`);
  tracked.change.state = state;
  tracked.change.message =
    state === "merged"
      ? "ResolvedRefs: waiting for Flux to apply the bundle."
      : state === "failed"
        ? "Ready: not Ready 30 minutes after merge."
        : "";
  if (state === "ready") applyReady(tracked);
}
