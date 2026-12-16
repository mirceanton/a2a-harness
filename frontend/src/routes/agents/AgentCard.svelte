<script lang="ts">
  import { goto } from "$app/navigation";
  import AgentAvatar from "#lib/chat/AgentAvatar.svelte";
  import type { Agent } from "#lib/gen/harness/v1/agent_pb.ts";
  import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";
  import {
    canManage,
    changePending,
    httpUrl,
    cardBadge,
    cardState,
    changeTooltip,
    chatHref,
    editHref,
    manageTooltip,
  } from "./client";

  let {
    agent,
    isAdmin = false,
    ondelete,
  }: {
    agent: Agent;
    isAdmin?: boolean;
    ondelete: (agent: Agent) => void;
  } = $props();

  const team = $derived(agent.kind === AgentKind.TEAM);
  const state = $derived(cardState(agent));
  const pending = $derived(state === "pr_open" || state === "merged");
  const prUrl = $derived(httpUrl(agent.change?.prUrl ?? ""));
  // One change per agent at a time: while a PR or rollout is in flight the
  // buttons wait for it (the backend would refuse with "already open").
  const busyChange = $derived(
    changePending(agent.change) && agent.change?.state !== "failed",
  );
  const manageable = $derived(canManage(agent, isAdmin) && !busyChange);
  // A member agent cannot be deleted while a team still lists it (T28).
  const deleteBlocked = $derived(!team && agent.teamNames.length > 0);
  const unavailable = $derived(
    busyChange && canManage(agent, isAdmin)
      ? "A change for this agent is already in flight; wait for it to finish."
      : manageTooltip(agent, isAdmin),
  );
  const editTitle = $derived(
    manageable ? "Edit through a pull request" : unavailable,
  );
  const deleteTitle = $derived(
    !manageable
      ? unavailable
      : deleteBlocked
        ? `Remove it from ${agent.teamNames.join(", ")} first; a team member cannot be deleted.`
        : "Delete through a pull request",
  );
</script>

<article class="card" class:team class:pending>
  <div class="head">
    <AgentAvatar name={agent.name} size={34} />
    <h3>
      <a class="name-link" href="/agents/{agent.name}">
        {agent.displayName || agent.name}
      </a>
    </h3>
    <span class="badge {state}" title={changeTooltip(agent)}>
      {#if state === "ready" && !team}<span class="dot">•</span>{/if}
      {#if state === "waiting"}<span class="dot">•</span>{/if}
      {cardBadge(agent)}
    </span>
  </div>
  <p class="desc">{agent.description}</p>
  {#if team}
    <div class="members">
      <span class="chips">
        {#each agent.memberNames as member (member)}
          <span title={member}>
            <AgentAvatar name={member} size={22} icon={false} />
          </span>
        {/each}
      </span>
      <a
        class="meta-link"
        href={pending || state === "failed" || state === "closed"
          ? prUrl
          : chatHref(agent)}
      >
        {pending || state === "failed" || state === "closed"
          ? "View pull request"
          : "Start chat"}
      </a>
    </div>
  {:else}
    <div class="chips tools">
      {#each agent.mcpServerIds as server (server)}
        <code class="chip mono">{server}</code>
      {/each}
    </div>
    <div class="meta">
      {#if agent.credentialDescription}<p>{agent.credentialDescription}</p>{/if}
      {#if agent.teamNames.length}
        <p>Member of {agent.teamNames.join(", ")}</p>
      {/if}
      {#if isAdmin && !agent.appManaged}
        <p class="readonly">Managed in Git: read-only here.</p>
      {/if}
      {#if agent.modelId}<p class="mono">Model {agent.modelId}</p>{/if}
    </div>
  {/if}
  <div class="actions">
    {#if !team}
      <a
        href={pending || state === "failed" || state === "closed"
          ? prUrl
          : chatHref(agent)}
      >
        {pending || state === "failed" || state === "closed"
          ? "View pull request"
          : "Chat"}
      </a>
    {/if}
    <!-- A disabled button shows no tooltip, so the wrapper carries the reason. -->
    <span title={editTitle}>
      <button
        class="admin"
        disabled={!manageable}
        onclick={() => goto(editHref(agent))}
      >
        Edit
      </button>
    </span>
    <span title={deleteTitle}>
      <button
        class="admin danger"
        disabled={!manageable || deleteBlocked}
        onclick={() => ondelete(agent)}
      >
        Delete
      </button>
    </span>
  </div>
</article>

<style>
  .card {
    display: flex;
    flex-direction: column;
    gap: 12px;
    padding: 18px;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-lg);
    background: var(--color-surface);
  }
  .card.team {
    border-color: var(--color-accent-soft);
  }
  .card.pending {
    border-color: var(--color-warning-border);
  }
  .head {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  h3 {
    margin: 0;
    font-size: var(--text-lg);
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
  .name-link {
    color: inherit;
    text-decoration: none;
  }
  .name-link:hover {
    color: var(--color-accent);
  }
  .badge {
    font-size: var(--text-xs);
    color: var(--color-text-muted);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-xs);
    padding: 3px 8px;
    white-space: nowrap;
  }
  .badge.ready {
    border: 0;
    color: var(--color-success);
    padding: 3px 0;
  }
  .badge.waiting,
  .badge.degraded,
  .badge.pr_open,
  .badge.merged {
    color: var(--color-warning);
    border-color: var(--color-warning-border);
    background: var(--color-warning-surface);
  }
  .badge.waiting {
    border: 0;
    background: none;
  }
  .badge.failed {
    color: var(--color-danger);
    border-color: var(--color-danger);
  }
  .badge.closed {
    color: var(--color-text-muted);
  }
  .dot {
    margin-right: 4px;
  }
  .desc {
    margin: 0;
    color: var(--color-text-secondary);
    font-size: var(--text-sm);
  }
  .members {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    margin-top: auto;
  }
  .chips {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .tools {
    gap: 8px;
  }
  .chip {
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-xs);
    background: var(--color-surface-input);
    padding: 3px 8px;
    font-size: var(--text-xs);
    color: var(--color-text-secondary);
  }
  .meta {
    border-top: 1px solid var(--color-border);
    padding-top: 10px;
    display: grid;
    gap: 4px;
  }
  .meta p {
    margin: 0;
    color: var(--color-text-muted);
    font-size: var(--text-xs);
  }
  .actions {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-top: auto;
  }
  .actions a {
    font-size: var(--text-sm);
    margin-right: auto;
    display: inline-flex;
    align-items: center;
    min-height: var(--tap-target);
    padding: 0 14px;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    color: var(--color-text);
    background: transparent;
    text-decoration: none;
    white-space: nowrap;
  }
  .actions a:hover {
    border-color: var(--color-accent);
    background: var(--color-surface-hover);
  }
  .actions a:active {
    background: var(--color-surface-active);
  }
  .meta-link {
    font-size: var(--text-sm);
    display: inline-flex;
    align-items: center;
    min-height: var(--tap-target);
    padding: 0 14px;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    color: var(--color-text);
    text-decoration: none;
    white-space: nowrap;
  }
  .meta-link:hover {
    border-color: var(--color-accent);
    background: var(--color-surface-hover);
  }
  .admin {
    background: none;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-xs);
    color: var(--color-text-nav);
    font-size: var(--text-xs);
    padding: 6px 10px;
    min-height: 32px;
    cursor: pointer;
  }
  .admin:hover:not(:disabled) {
    border-color: var(--color-accent);
    color: var(--color-text);
  }
  .admin:disabled {
    opacity: 0.45;
    cursor: not-allowed;
  }
  .admin.danger:hover:not(:disabled) {
    border-color: var(--color-danger);
    color: var(--color-danger);
  }
  @media (max-width: 1023.98px), (pointer: coarse) {
    .name-link {
      display: inline-flex;
      align-items: center;
      min-height: var(--tap-target);
    }
    .admin {
      min-height: var(--tap-target);
      padding: 10px 14px;
    }
    .actions a,
    .meta-link {
      min-height: var(--tap-target);
      min-width: var(--tap-target);
      display: inline-flex;
      align-items: center;
    }
  }
  .readonly {
    color: var(--color-text-muted);
    font-size: var(--text-xs);
  }
</style>
