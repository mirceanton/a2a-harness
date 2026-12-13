<!--
  Agents catalogue (mockups/screenshots/Agents.png): teams first, then the
  specialized agents they are built from. Every card shows its rollout state;
  pending changes (PR open, merged waiting for Flux) poll GetAgentChange until
  the Agent is Ready. Edit and Delete are admin-only in the UI (the backend
  enforces it too) and go through the same preview → pull-request flow.
-->
<script lang="ts">
  import { onMount } from "svelte";
  import { SvelteMap } from "svelte/reactivity";
  import { create } from "@bufbuild/protobuf";
  import { clients } from "#lib/api/clients.ts";
  import {
    AgentChangeSpecSchema,
    AgentDefinitionSchema,
    ChangeOperation,
    type Agent,
  } from "#lib/gen/harness/v1/agent_pb.ts";
  import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";
  import AgentCard from "./AgentCard.svelte";
  import {
    agentError,
    agentsApi,
    changePending,
    httpUrl,
    pollChange,
  } from "./client";

  let agents: Agent[] = $state([]);
  let isAdmin = $state(false);
  let loading = $state(true);
  let error = $state("");

  let deleting: Agent | undefined = $state();
  let deleteBusy = $state(false);
  let deleteError = $state("");
  let deleted: { agent: Agent; prUrl: string; prNumber: bigint } | undefined =
    $state();

  const teams = $derived(agents.filter((a) => a.kind === AgentKind.TEAM));
  const specialists = $derived(
    agents.filter((a) => a.kind === AgentKind.AGENT),
  );
  const polls = new SvelteMap<string, () => void>();

  async function load() {
    error = "";
    try {
      const [list, profile] = await Promise.all([
        agentsApi.list(),
        clients.profile.getProfile({}),
      ]);
      agents = list;
      isAdmin = profile.isAdmin;
      watchPending();
    } catch (e) {
      error = agentError(e);
    } finally {
      loading = false;
    }
  }

  /** Poll every tracked change; refresh the catalogue when one settles. */
  function watchPending() {
    for (const agent of agents) {
      const change = agent.change;
      if (!change || !changePending(change) || polls.has(change.id)) continue;
      polls.set(
        change.id,
        pollChange(change.id, (updated) => {
          agents = agents.map((a) =>
            a.change?.id === updated.id ? { ...a, change: updated } : a,
          );
          // Ready and closed settle the change: stop and refresh the catalogue
          // once. A failed change keeps its slow poll and updates in place, so
          // a refresh here can never restart the poll in a loop.
          if (updated.state === "ready" || updated.state === "closed") {
            polls.get(updated.id)?.();
            polls.delete(updated.id);
            void load();
          }
        }),
      );
    }
  }

  async function confirmDelete() {
    if (!deleting) return;
    deleteBusy = true;
    deleteError = "";
    const target = deleting;
    try {
      const change = create(AgentChangeSpecSchema, {
        operation: ChangeOperation.DELETE,
        definition: create(AgentDefinitionSchema, {
          name: target.name,
          kind: target.kind,
          description: target.description,
        }),
      });
      const res = await agentsApi.preview(change);
      const opened = (await agentsApi.open(change, res.previewToken)).change;
      if (!opened) throw new Error("no change returned");
      deleted = {
        agent: target,
        prUrl: opened.prUrl,
        prNumber: opened.prNumber,
      };
      deleting = undefined;
      agents = agents.map((a) =>
        a.name === target.name ? { ...a, change: opened } : a,
      );
      watchPending();
    } catch (e) {
      deleteError = agentError(e);
    } finally {
      deleteBusy = false;
    }
  }

  onMount(() => {
    void load();
    return () => {
      for (const stop of polls.values()) stop();
      polls.clear();
    };
  });
</script>

<svelte:head><title>Agents</title></svelte:head>

<div class="page">
  <header>
    <div>
      <h1>Agents</h1>
      <p class="subtitle">
        Teams you can chat with, and the specialized agents they are built from
      </p>
    </div>
    <div class="new">
      <a class="btn" href="/agents/new">+ New agent</a>
      <a class="btn primary" href="/teams/new">+ New team</a>
    </div>
  </header>

  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if loading}<p class="muted">Loading the catalogue…</p>{/if}
  {#if !loading && !isAdmin && agents.length}
    <p class="muted">
      Anyone can propose a new agent or team. Editing or deleting one is for
      admins, and only for agents created here; the others are managed in Git.
    </p>
  {/if}

  {#if deleted}
    <p class="banner" role="status">
      Pull request
      {#if httpUrl(deleted.prUrl)}
        <a href={deleted.prUrl} target="_blank" rel="noopener">
          #{deleted.prNumber}
        </a>
      {:else}#{deleted.prNumber}{/if}
      opened to delete {deleted.agent.name}. It disappears once the PR merges
      and Flux applies it.
      <button type="button" onclick={() => (deleted = undefined)}>
        Dismiss
      </button>
    </p>
  {/if}

  {#if !loading && teams.length}
    <section aria-label="Teams">
      <h2>Teams</h2>
      <div class="grid">
        {#each teams as agent (agent.name)}
          <AgentCard {agent} {isAdmin} ondelete={(a) => (deleting = a)} />
        {/each}
      </div>
    </section>
  {/if}

  {#if !loading && specialists.length}
    <section aria-label="Specialized agents">
      <h2>Specialized agents</h2>
      <div class="grid">
        {#each specialists as agent (agent.name)}
          <AgentCard {agent} {isAdmin} ondelete={(a) => (deleting = a)} />
        {/each}
      </div>
    </section>
  {/if}

  {#if !loading && !agents.length && !error}
    <p class="muted">
      Nothing in Git yet. Propose the first agent or team with the buttons
      above.
    </p>
  {/if}
</div>

{#if deleting}
  <div
    class="scrim"
    role="presentation"
    onclick={() => !deleteBusy && (deleting = undefined)}
    onkeydown={(e) => {
      if (e.key === "Escape" && !deleteBusy) deleting = undefined;
    }}
  >
    <div
      class="dialog"
      role="alertdialog"
      aria-modal="true"
      aria-label="Delete {deleting.name}"
      tabindex="-1"
      onclick={(e) => e.stopPropagation()}
      onkeydown={(e) => e.stopPropagation()}
    >
      <h2>Delete {deleting.name}?</h2>
      <p>
        This opens a pull request on home-ops-agents removing
        <code>
          {deleting.kind === AgentKind.TEAM
            ? "teams"
            : "agents"}/{deleting.name}/
        </code>. Nothing is deleted until the PR merges and Flux applies it.
        {#if deleting.kind === AgentKind.TEAM}
          The member agents stay in Git.
        {:else if deleting.teamNames.length}
          It is still a member of {deleting.teamNames.join(", ")}; those teams
          will fail their checks until the membership is updated.
        {/if}
      </p>
      {#if deleteError}<p class="error" role="alert">{deleteError}</p>{/if}
      <div class="buttons">
        <button
          type="button"
          disabled={deleteBusy}
          onclick={() => (deleting = undefined)}
        >
          Cancel
        </button>
        <button
          type="button"
          class="danger"
          disabled={deleteBusy}
          onclick={() => void confirmDelete()}
        >
          {deleteBusy ? "Opening PR…" : "Delete via pull request"}
        </button>
      </div>
    </div>
  </div>
{/if}

<style>
  .page {
    padding: 32px;
    max-width: 1200px;
    margin: 0 auto;
    display: grid;
    gap: 24px;
    align-content: start;
  }
  header {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 16px;
    flex-wrap: wrap;
  }
  h1 {
    font-size: var(--text-title);
    margin: 0;
  }
  .subtitle {
    margin: 4px 0 0;
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  .new {
    display: flex;
    gap: 10px;
  }
  .btn {
    display: inline-flex;
    align-items: center;
    min-height: var(--tap-target);
    padding: 0 16px;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    color: var(--color-text);
    font-size: var(--text-sm);
    text-decoration: none;
    white-space: nowrap;
  }
  .btn:hover {
    border-color: var(--color-accent);
  }
  .btn.primary {
    background: var(--color-accent);
    border-color: var(--color-accent);
    color: var(--color-on-accent);
    font-weight: 600;
  }
  h2 {
    font-size: var(--text-lg);
    margin: 0 0 12px;
    color: var(--color-text-secondary);
  }
  .grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(320px, 1fr));
    gap: 16px;
  }
  .error {
    color: var(--color-danger);
    margin: 0;
  }
  .muted {
    color: var(--color-text-muted);
  }
  .banner {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    margin: 0;
    border: 1px solid var(--color-accent-soft);
    border-radius: var(--radius-md);
    background: var(--color-surface);
    padding: 12px 16px;
    font-size: var(--text-sm);
    color: var(--color-text-secondary);
  }
  .banner button {
    margin-left: auto;
    background: none;
    border: 0;
    color: var(--color-text-muted);
    cursor: pointer;
    font-size: var(--text-xs);
  }
  .scrim {
    position: fixed;
    inset: 0;
    z-index: 80;
    background: var(--color-overlay);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 24px;
  }
  .dialog {
    width: min(480px, 100%);
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-modal);
    padding: 22px;
    display: grid;
    gap: 14px;
  }
  .dialog h2 {
    margin: 0;
    color: var(--color-text);
  }
  .dialog p {
    margin: 0;
    color: var(--color-text-secondary);
    font-size: var(--text-sm);
  }
  .dialog code {
    font-family: var(--font-mono);
    font-size: var(--text-xs);
  }
  .buttons {
    display: flex;
    justify-content: flex-end;
    gap: 10px;
  }
  .buttons button {
    font: inherit;
    font-size: var(--text-sm);
    cursor: pointer;
    border-radius: var(--radius-sm);
    padding: 10px 14px;
    min-height: var(--tap-target);
    background: none;
    border: 1px solid var(--color-border-strong);
    color: var(--color-text);
  }
  .buttons button:disabled {
    opacity: 0.6;
    cursor: default;
  }
  .buttons .danger {
    background: var(--color-danger);
    border-color: var(--color-danger);
    color: var(--color-on-accent);
    font-weight: 600;
  }
  @media (max-width: 700px) {
    .page {
      padding: 20px;
    }
    .grid {
      grid-template-columns: 1fr;
    }
    .new {
      width: 100%;
    }
    .new .btn {
      flex: 1;
      justify-content: center;
    }
  }
</style>
