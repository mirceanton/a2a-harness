<!--
  Agent detail (mockups/workspace): system prompt from GetAgentDefinition
  (degrades gracefully when GitOps isn't configured), model and MCP tools,
  the caller's conversations with this agent, and Start chat.
-->
<script lang="ts">
  import { page } from "$app/state";
  import { Code, ConnectError } from "@connectrpc/connect";
  import { clients } from "#lib/api/clients.ts";
  import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
  import AgentAvatar from "#lib/chat/AgentAvatar.svelte";
  import { browserTimeZone } from "#lib/chat/history.svelte.ts";
  import { ArchiveFilter, type Chat } from "#lib/gen/harness/v1/chat_pb.ts";
  import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";
  import type { Agent, AgentDefinition } from "#lib/gen/harness/v1/agent_pb.ts";
  import Icon from "#lib/layout/Icon.svelte";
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
      const conversations: Chat[] = [];
      let pageToken = "";
      do {
        const res = await clients.chat.listChats({
          pageSize: 100,
          pageToken,
          timeZone: browserTimeZone(),
          archiveFilter: ArchiveFilter.ALL,
          filter: { case: "agentName", value: current },
        });
        for (const group of res.groups) conversations.push(...group.chats);
        pageToken = res.nextPageToken;
      } while (pageToken);
      chats = conversations;
    } catch (e) {
      if (!redirectIfUnauthenticated(e))
        error = "This agent couldn’t be loaded.";
    } finally {
      loading = false;
    }
  }

  function chatDate(chat: Chat): string {
    if (!chat.updatedAt) return "";
    return new Date(Number(chat.updatedAt.seconds) * 1000).toLocaleDateString(
      undefined,
      { month: "short", day: "numeric" },
    );
  }
</script>

<svelte:head><title>{agent?.displayName || name}</title></svelte:head>

{#if agent}
  <div class="page">
    <a class="back-link" href="/agents">
      <Icon name="left" size={15} /> All agents
    </a>
    <header class="page-heading agent-heading">
      <div class="agent-identity">
        <AgentAvatar name={agent.name} size={52} />
        <div>
          <p class="eyebrow">{kindLabel}</p>
          <h1 class="page-title">{agent.displayName || agent.name}</h1>
          <p class="lead">{agent.description}</p>
        </div>
      </div>
      <a class="button primary" href={chatHref(agent)}>
        <Icon name="plus" size={17} /> Start chat
      </a>
    </header>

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
          {#each tools as selection (selection.serverId)}
            <details open>
              <summary>
                {selection.serverId}
                <span>{selection.toolNames.length} tools</span>
              </summary>
              <div class="tool-tags">
                {#each selection.toolNames as tool (tool)}
                  <code
                    class:approval={selection.approvalToolNames.includes(tool)}
                    title={selection.approvalToolNames.includes(tool)
                      ? "Requires approval"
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
        <div class="history">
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
    <a class="back-link" href="/agents">
      <Icon name="left" size={15} /> All agents
    </a>
    <p class="error" role="alert">{error}</p>
  </div>
{:else if loading}
  <div class="page"><p class="muted">Loading agent…</p></div>
{/if}

<style>
  .error {
    color: var(--color-danger);
  }
  .agent-heading {
    align-items: flex-start;
  }
  .agent-identity {
    display: flex;
    align-items: flex-start;
    gap: 16px;
    min-width: 0;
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
  }
  .detail-block summary span {
    color: var(--color-text-subtle);
    float: right;
    font-size: var(--text-xs);
  }
  .tool-tags {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
    padding-bottom: 8px;
  }
  .tool-tags code {
    font-size: 11px;
    padding: 2px 5px;
    border-radius: 4px;
    background: var(--color-surface-raised);
    color: var(--color-text-muted);
    overflow-wrap: anywhere;
  }
  .tool-tags code.approval {
    color: var(--color-warning);
    border: 1px solid var(--color-warning-border);
  }
  .member {
    text-decoration: none;
  }
  .member:hover code {
    color: var(--color-accent);
  }
  .history :global(svg) {
    color: var(--color-text-subtle);
    flex: none;
  }
  @media (max-width: 900px) {
    .agent-detail {
      grid-template-columns: 1fr;
    }
  }
</style>
