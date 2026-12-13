<script lang="ts">
  import type { McpServer } from "#lib/gen/harness/v1/agent_pb.ts";
  import { looksMutating } from "./client";

  /** One checked server: its selected tools and the approval-gated subset. */
  export interface PickerSelection {
    serverId: string;
    toolNames: string[];
    approvalNames: string[];
  }

  let {
    servers,
    selections = $bindable([]),
  }: {
    servers: McpServer[];
    selections: PickerSelection[];
  } = $props();

  function selectionOf(id: string): PickerSelection | undefined {
    return selections.find((s) => s.serverId === id);
  }

  function toggleServer(server: McpServer, on: boolean) {
    if (!on) {
      selections = selections.filter((s) => s.serverId !== server.id);
      return;
    }
    selections = [
      ...selections,
      {
        serverId: server.id,
        toolNames: server.tools.map((t) => t.name),
        approvalNames: server.tools
          .filter((t) => t.requiresApproval || looksMutating(t.name))
          .map((t) => t.name),
      },
    ];
  }

  function toggleTool(server: McpServer, tool: string) {
    const sel = selectionOf(server.id);
    if (!sel) return;
    const on = !sel.toolNames.includes(tool);
    const toolNames = on
      ? [...sel.toolNames, tool]
      : sel.toolNames.filter((t) => t !== tool);
    if (toolNames.length === 0) {
      // No tools left means the server is not used at all.
      selections = selections.filter((s) => s.serverId !== server.id);
      return;
    }
    selections = selections.map((s) =>
      s.serverId === server.id
        ? {
            ...s,
            toolNames,
            approvalNames: on
              ? server.tools.find((t) => t.name === tool)?.requiresApproval ||
                looksMutating(tool)
                ? [...new Set([...s.approvalNames, tool])]
                : s.approvalNames
              : s.approvalNames.filter((t) => t !== tool),
          }
        : s,
    );
  }

  function toggleApproval(server: McpServer, tool: string) {
    const sel = selectionOf(server.id);
    if (!sel) return;
    const on = !sel.approvalNames.includes(tool);
    selections = selections.map((s) =>
      s.serverId === server.id
        ? {
            ...s,
            approvalNames: on
              ? [...s.approvalNames, tool]
              : s.approvalNames.filter((t) => t !== tool),
          }
        : s,
    );
  }
</script>

<div class="tools" role="group" aria-label="Tools from MCP servers">
  {#each servers as server (server.id)}
    {@const sel = selectionOf(server.id)}
    <div class="server" class:used={!!sel}>
      <label class="row">
        <input
          type="checkbox"
          checked={!!sel}
          onchange={(e) => toggleServer(server, e.currentTarget.checked)}
        />
        <span class="name mono">{server.name}</span>
        <span class="count">
          {sel
            ? `${sel.toolNames.length} of ${server.tools.length} tools`
            : "Not used"}
        </span>
      </label>
      {#if sel}
        <div class="chips">
          {#each server.tools as tool (tool.name)}
            {@const on = sel.toolNames.includes(tool.name)}
            {@const gated = sel.approvalNames.includes(tool.name)}
            <span class="chip" class:on>
              <button
                type="button"
                class="tool mono"
                aria-pressed={on}
                title={tool.description}
                onclick={() => toggleTool(server, tool.name)}
              >
                {tool.name}
              </button>
              {#if on}
                <button
                  type="button"
                  class="tag"
                  class:gated
                  class:quiet={!gated}
                  aria-pressed={gated}
                  aria-label={`Require approval for ${tool.name}`}
                  title={gated
                    ? "Runs only after your approval"
                    : "Runs without approval"}
                  onclick={() => toggleApproval(server, tool.name)}
                >
                  approval
                </button>
              {:else if tool.requiresApproval}
                <span class="tag gated">approval</span>
              {/if}
            </span>
          {/each}
        </div>
      {/if}
    </div>
  {/each}
</div>

<style>
  .tools {
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md);
    overflow: hidden;
  }
  .server + .server {
    border-top: 1px solid var(--color-border);
  }
  .row {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 12px 16px;
    min-height: var(--tap-target);
    cursor: pointer;
  }
  .row input {
    width: 16px;
    height: 16px;
    accent-color: var(--color-accent-ring);
  }
  .name {
    font-weight: 600;
  }
  .count {
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    padding: 0 16px 14px 44px;
  }
  .chip {
    display: inline-flex;
    align-items: stretch;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    overflow: hidden;
    opacity: 0.55;
  }
  .chip.on {
    opacity: 1;
    border-color: var(--color-accent-ring);
  }
  .tool {
    background: none;
    border: 0;
    color: var(--color-text);
    padding: 6px 10px;
    font-size: var(--text-sm);
    cursor: pointer;
  }
  .tag {
    border: 0;
    border-left: 1px solid var(--color-border-strong);
    background: var(--color-warning-surface);
    color: var(--color-warning);
    font-size: var(--text-xs);
    padding: 6px 8px;
    cursor: pointer;
  }
  .tag:not(.gated) {
    background: none;
    color: var(--color-text-subtle);
  }
  /* Free tools hide their approval toggle until hovered or focused. */
  .tag.quiet {
    opacity: 0;
  }
  .chip:hover .tag.quiet,
  .chip:focus-within .tag.quiet {
    opacity: 1;
  }
  @media (max-width: 700px) {
    .chips {
      padding-left: 16px;
    }
  }
</style>
