<!--
  Agent detail: system prompt from GetAgentDefinition
  (degrades gracefully when GitOps isn't configured), model and MCP tools,
  the caller's conversations with this agent, and Start chat.
-->
<script lang="ts">
  import PageHeader from "#lib/layout/PageHeader.svelte";
  import { page } from "$app/state";
  import { Code, ConnectError } from "@connectrpc/connect";
  import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
  import AgentAvatar from "#lib/chat/AgentAvatar.svelte";
  import { listAllChats } from "#lib/chat/history.svelte.ts";
  import type { Chat } from "#lib/gen/harness/v1/chat_pb.ts";
  import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";
  import type { Agent, AgentDefinition } from "#lib/gen/harness/v1/agent_pb.ts";
  import { formatDate } from "#lib/format/time.ts";
  import Icon from "#lib/layout/Icon.svelte";
  import Button from "#lib/ui/Button.svelte";
  import { agentsApi, chatHref } from "../client.ts";

  let agent = $state<Agent>();
  let definition = $state<AgentDefinition>();
  let promptUnavailable = $state(false);
  let chats = $state<Chat[]>([]);
  let error = $state("");
  let loading = $state(true);

  const name = $derived(page.params.name ?? "");
  const kindLabel = $derived(agent?.kind === AgentKind.TEAM ? "Team" : "Agent");
  const tools = $derived(definition?.tools ?? agent?.tools ?? []);
  const modelId = $derived(definition?.modelId || agent?.modelId || "");

  $effect(() => {
    const current = name;
    agent = undefined;
    definition = undefined;
    promptUnavailable = false;
    chats = [];
    error = "";
    loading = true;
    void load(current);
  });

  async function load(current: string) {
    try {
      const all = await agentsApi.list();
      const found = all.find((a) => a.name === current);
      if (!found) {
        error = "This agent isn’t in the catalogue.";
        return;
      }
      agent = found;
      // The system prompt lives in Git; without GitOps configured the call
      // fails with FailedPrecondition and the rest of the page still works.
      agentsApi
        .definition(current)
        .then((res) => (definition = res.definition))
        .catch((e) => {
          if (ConnectError.from(e).code === Code.FailedPrecondition)
            promptUnavailable = true;
        });
      chats = await listAllChats({ agentName: current });
    } catch (e) {
      if (!redirectIfUnauthenticated(e))
        error = "This agent couldn’t be loaded.";
    } finally {
      loading = false;
    }
  }

  function chatDate(chat: Chat): string {
    if (!chat.updatedAt) return "";
    return formatDate(chat.updatedAt);
  }
</script>

<svelte:head><title>{agent?.displayName || name}</title></svelte:head>

{#if agent}
  {@const shown = agent}
  <div class="page">
    <PageHeader
      back={{ href: "/agents", label: "All agents" }}
      eyebrow={kindLabel}
      title={agent.displayName || agent.name}
      lead={agent.description}
    >
      {#snippet leading()}
        <AgentAvatar name={shown.name} size={52} />
      {/snippet}
      {#snippet actions()}
        <Button variant="primary" icon="chat" href={chatHref(shown)}>
          Start chat
        </Button>
      {/snippet}
    </PageHeader>

    <div class="agent-detail">
      <section class="detail-block">
        <h2>System prompt</h2>
        {#if definition?.instructions}
          <p class="prompt">{definition.instructions}</p>
        {:else if promptUnavailable}
          <p class="muted">
            The system prompt lives in Git and isn’t available in this
            deployment.
          </p>
        {:else}
          <p class="muted">Loading system prompt…</p>
        {/if}
      </section>
      <section class="detail-block">
        <h2>Configuration</h2>
        <dl class="config">
          <dt>Language model</dt>
          <dd>
            {modelId ||
              (agent.kind === AgentKind.TEAM
                ? "Delegated to members"
                : "Default")}
          </dd>
        </dl>
        {#if agent.kind === AgentKind.TEAM && agent.memberNames.length}
          <h3>Members</h3>
          <div class="tool-tags">
            {#each agent.memberNames as member (member)}
              <a class="member" href="/agents/{member}">
                <code>{member}</code>
              </a>
            {/each}
          </div>
        {/if}
        <h3>MCP servers &amp; tools</h3>
        {#if tools.length}
          {#if tools.some((t) => t.approvalToolNames.length)}
            <p class="legend">
              <code class="approval">Highlighted</code> tools need approval before
              they run.
            </p>
          {/if}
          {#each tools as selection (selection.serverId)}
            <details open>
              <summary>
                <Icon name="right" size={14} />
                <strong>{selection.serverId}</strong>
                <span>{selection.toolNames.length} tools</span>
              </summary>
              <div class="tool-tags">
                {#each selection.toolNames as tool (tool)}
                  <code
                    class:approval={selection.approvalToolNames.includes(tool)}
                    title={selection.approvalToolNames.includes(tool)
                      ? "Needs approval before it runs"
                      : undefined}
                  >
                    {tool}
                  </code>
                {/each}
              </div>
            </details>
          {/each}
        {:else}
          <p class="muted">No MCP tools configured.</p>
        {/if}
      </section>
    </div>

    <section class="history-section">
      <div class="section-title">
        <h2>Your conversations</h2>
        <span class="tag">{chats.length}</span>
      </div>
      {#if chats.length}
        <div class="link-list">
          {#each chats as chat (chat.id)}
            <a href="/chat/{chat.id}">
              <Icon name="chat" size={17} />
              <strong>{chat.title || "New chat"}</strong>
              {#if chat.archived}<span class="tag">Archived</span>{/if}
              <time>{chatDate(chat)}</time>
              <Icon name="right" size={14} />
            </a>
          {/each}
        </div>
      {:else}
        <p class="empty">You haven’t chatted with this agent yet.</p>
      {/if}
    </section>
  </div>
{:else if error}
  <div class="page">
    <Button variant="ghost" size="sm" icon="left" href="/agents">
      All agents
    </Button>
    <p class="error" role="alert">{error}</p>
  </div>
{:else if loading}
  <div class="page"><p class="muted">Loading agent…</p></div>
{/if}

<style>
  .error {
    color: var(--color-danger);
  }
  .agent-detail {
    display: grid;
    grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
    gap: 14px;
  }
  .config {
    margin: 10px 0 0;
    display: flex;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 6px;
  }
  .config dt {
    color: var(--color-text-muted);
  }
  .config dd {
    margin: 0;
  }
  .detail-block details {
    border-top: 1px solid var(--color-border);
  }
  .detail-block summary {
    cursor: pointer;
    padding: 8px 0;
    display: flex;
    align-items: center;
    gap: 6px;
    list-style: none;
  }
  .detail-block summary::-webkit-details-marker {
    display: none;
  }
  .detail-block summary :global(svg) {
    flex: none;
    color: var(--color-text-subtle);
    transition: transform 0.15s;
  }
  .detail-block details[open] > summary :global(svg) {
    transform: rotate(90deg);
  }
  .legend {
    margin: 0 0 6px;
    color: var(--color-text-muted);
    font-size: var(--text-xs);
  }
  .detail-block summary span {
    color: var(--color-text-subtle);
    margin-left: auto;
    font-size: var(--text-xs);
  }
  .tool-tags {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    padding-bottom: 8px;
  }
  .tool-tags code,
  .legend code {
    font-size: var(--text-2xs);
    padding: 2px 5px;
    border-radius: var(--radius-2xs);
    background: var(--color-surface-raised);
    color: var(--color-text-muted);
    overflow-wrap: anywhere;
  }
  .tool-tags code.approval,
  .legend code.approval {
    color: var(--color-warning);
    border: 1px solid var(--color-warning-border);
  }
  .member {
    text-decoration: none;
  }
  .member:hover code {
    color: var(--color-accent);
  }
  .link-list :global(svg) {
    color: var(--color-text-subtle);
    flex: none;
  }
  @media (max-width: 900px) {
    .agent-detail {
      grid-template-columns: 1fr;
    }
  }
</style>
