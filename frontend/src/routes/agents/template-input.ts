import {
  TeamStrategy,
  type AgentDefinition,
  type McpServer,
  type ToolSelection,
} from "#lib/gen/harness/v1/agent_pb.ts";
import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";

/**
 * The form payload → the T27 template input (gitops/templates/README.md), the
 * exact JSON `gitops/cmd/render` consumes. T28 does this mapping server-side
 * from the form's AgentDefinition plus what only the backend knows (a team
 * member's current instructions and tools, read from Git); the mock backend
 * and the tests use this same function so the shape stays pinned in one place.
 *
 * Empty optional fields are omitted so the renderer's defaults apply (model
 * deepseek-v4.1-flash, server description, mcp.<name> role).
 */

export interface ToolInput {
  name: string;
  requireApproval?: boolean;
  role?: string;
}

export interface McpServerInput {
  name: string;
  description?: string;
  role?: string | null;
  tools: ToolInput[];
}

export interface MemberInput {
  name: string;
  description: string;
  instructions: string;
  mcpServers?: McpServerInput[];
}

export interface TemplateInput {
  kind: "agent" | "team";
  name: string;
  description: string;
  iconUrl?: string;
  model?: string;
  instructions?: string;
  credentialRef?: string;
  mcpServers?: McpServerInput[];
  style?: "parallel" | "sequential";
  members?: MemberInput[];
}

/** Backend-side knowledge for team members: their current Git definition. */
export interface MemberContext {
  description: string;
  instructions: string;
  mcpServers?: McpServerInput[];
}

export interface TemplateContext {
  servers: McpServer[];
  members?: Record<string, MemberContext>;
}

/**
 * The approval gate is ToolSelection.approval_tool_names: the subset of
 * tool_names that pauses for human approval (T28).
 */
export function approvalNames(selection: ToolSelection): string[] {
  return selection.approvalToolNames;
}

function serverInput(selection: ToolSelection): McpServerInput | undefined {
  if (selection.toolNames.length === 0) return undefined;
  const approval = new Set(approvalNames(selection));
  return {
    name: selection.serverId,
    tools: selection.toolNames.map((name) =>
      approval.has(name) ? { name, requireApproval: true } : { name },
    ),
  };
}

export function templateInput(
  def: AgentDefinition,
  ctx: TemplateContext,
): TemplateInput {
  const team = def.kind === AgentKind.TEAM;
  const input: TemplateInput = {
    kind: team ? "team" : "agent",
    name: def.name,
    description: def.description,
  };
  if (def.iconUrl) input.iconUrl = def.iconUrl;
  if (def.modelId) input.model = def.modelId;
  if (def.instructions) input.instructions = def.instructions;
  if (!team && def.credentialReferences.length > 0)
    input.credentialRef = def.credentialReferences[0];
  const servers = def.tools
    .map((s) => serverInput(s))
    .filter((s): s is McpServerInput => !!s);
  if (servers.length > 0) input.mcpServers = servers;
  if (team) {
    input.style =
      def.teamStrategy === TeamStrategy.SEQUENTIAL ? "sequential" : "parallel";
    // Per-member role descriptions ride on AgentDefinition.members once the
    // proto carries it (T29 report); the backend fills them from the card.
    const overrides = new Map(
      (
        def as AgentDefinition & {
          members?: { name: string; description?: string }[];
        }
      ).members?.map((m) => [m.name, m.description]) ?? [],
    );
    input.members = def.memberNames.map((name) => {
      const known = ctx.members?.[name];
      const member: MemberInput = {
        name,
        description: overrides.get(name) || known?.description || "",
        instructions: known?.instructions ?? "",
      };
      if (known?.mcpServers?.length) member.mcpServers = known.mcpServers;
      return member;
    });
  }
  return input;
}
