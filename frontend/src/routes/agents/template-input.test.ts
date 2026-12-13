import { create } from "@bufbuild/protobuf";
import { describe, expect, it } from "vitest";
import {
  AgentDefinitionSchema,
  McpServerSchema,
  TeamStrategy,
} from "#lib/gen/harness/v1/agent_pb.ts";
import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";
import { templateInput } from "./template-input";

const servers = [
  create(McpServerSchema, {
    id: "kubernetes",
    name: "kubernetes",
    tools: [
      { name: "get_pods", description: "List pods" },
      {
        name: "delete_pod",
        description: "Delete a pod",
        requiresApproval: true,
      },
    ],
  }),
];

describe("templateInput", () => {
  it("maps an agent to the T27 input, splitting approval into its own gate", () => {
    const def = create(AgentDefinitionSchema, {
      name: "media-agent",
      kind: AgentKind.AGENT,
      description: "Checks the media stack.",
      iconUrl: "https://example.com/icon.png",
      modelId: "sonnet",
      instructions: "Check the media stack.",
      tools: [
        {
          serverId: "kubernetes",
          toolNames: ["get_pods", "delete_pod"],
          approvalToolNames: ["delete_pod"],
        },
      ],
      credentialReferences: ["kagent-media-agent"],
    });
    const input = templateInput(def, { servers });
    expect(input).toEqual({
      kind: "agent",
      name: "media-agent",
      description: "Checks the media stack.",
      iconUrl: "https://example.com/icon.png",
      model: "sonnet",
      instructions: "Check the media stack.",
      credentialRef: "kagent-media-agent",
      mcpServers: [
        {
          name: "kubernetes",
          tools: [
            { name: "get_pods" },
            { name: "delete_pod", requireApproval: true },
          ],
        },
      ],
    });
  });

  it("omits empty optionals so the renderer defaults apply", () => {
    const def = create(AgentDefinitionSchema, {
      name: "bare-agent",
      kind: AgentKind.AGENT,
      description: "Bare.",
      instructions: "Be bare.",
    });
    const input = templateInput(def, { servers });
    expect(input).toEqual({
      kind: "agent",
      name: "bare-agent",
      description: "Bare.",
      instructions: "Be bare.",
    });
  });

  it("fills team members from their Git cards and maps the strategy", () => {
    const def = create(AgentDefinitionSchema, {
      name: "media-team",
      kind: AgentKind.TEAM,
      description: "The media team.",
      memberNames: ["media-agent"],
      teamStrategy: TeamStrategy.SEQUENTIAL,
    });
    const input = templateInput(def, {
      servers,
      members: {
        "media-agent": {
          description: "Checks the media stack.",
          instructions: "Check the media stack.",
          mcpServers: [
            {
              name: "kubernetes",
              tools: [{ name: "get_pods" }],
            },
          ],
        },
      },
    });
    expect(input.kind).toBe("team");
    expect(input.style).toBe("sequential");
    expect(input.members).toEqual([
      {
        name: "media-agent",
        description: "Checks the media stack.",
        instructions: "Check the media stack.",
        mcpServers: [{ name: "kubernetes", tools: [{ name: "get_pods" }] }],
      },
    ]);
    // Teams carry no direct tools or credential of their own.
    expect(input.mcpServers).toBeUndefined();
    expect(input.credentialRef).toBeUndefined();
  });

  it("defaults an unspecified strategy to parallel", () => {
    const def = create(AgentDefinitionSchema, {
      name: "par-team",
      kind: AgentKind.TEAM,
      description: "Parallel.",
      memberNames: ["media-agent"],
    });
    const input = templateInput(def, {
      servers,
      members: {
        "media-agent": { description: "d", instructions: "i" },
      },
    });
    expect(input.style).toBe("parallel");
  });
});
