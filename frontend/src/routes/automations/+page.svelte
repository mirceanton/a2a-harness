<!--
  Automations list (mockups/workspace): one row per automation linking to its
  detail. Run history and New automation live in the heading; pause, edit and
  delete moved to the detail and editor pages.
-->
<script lang="ts">
  import { onMount } from "svelte";
  import { automations, automationError } from "#lib/automations/client.ts";
  import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
  import AgentAvatar from "#lib/chat/AgentAvatar.svelte";
  import type { Automation } from "#lib/gen/harness/v1/automation_pb.ts";
  import Icon from "#lib/layout/Icon.svelte";

  let rows = $state<Automation[]>([]);
  let loading = $state(true);
  let error = $state("");

  function triggerLabel(a: Automation): string {
    return a.trigger.case === "schedule"
      ? `${a.trigger.value.cron} · ${a.trigger.value.timeZone}`
      : "Webhook";
  }

  onMount(async () => {
    try {
      const all: Automation[] = [];
      let token = "";
      do {
        const page = await automations.list(token);
        all.push(...page.automations);
        token = page.nextPageToken;
      } while (token);
      rows = all;
    } catch (e) {
      if (!redirectIfUnauthenticated(e)) error = automationError(e);
    } finally {
      loading = false;
    }
  });
</script>

<svelte:head><title>Automations</title></svelte:head>

<div class="page">
  <header class="page-heading">
    <div>
      <p class="eyebrow">Schedules &amp; webhooks</p>
      <h1 class="page-title">Automations</h1>
      <p class="lead">Configure what runs in the background and when.</p>
    </div>
    <div class="heading-actions">
      <a class="button" href="/runs">
        <Icon name="clock" size={16} /> Run history
      </a>
      <a class="button primary" href="/automations/new">
        <Icon name="plus" size={17} /> New automation
      </a>
    </div>
  </header>

  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if loading}
    <p class="muted">Loading automations…</p>
  {:else}
    <div class="automation-list">
      {#each rows as a (a.id)}
        <a class="automation-row" href="/automations/{a.id}">
          <AgentAvatar name={a.target?.name ?? ""} size={26} />
          <span>
            <strong>{a.name}</strong>
            <small>
              {triggerLabel(a)} <span aria-hidden="true">·</span>
              {a.target?.name}
            </small>
          </span>
          <span class="tag" class:succeeded={!a.paused}>
            {a.paused ? "Paused" : "Active"}
          </span>
          <Icon name="right" size={17} />
        </a>
      {:else}
        <p class="empty">No automations yet. Create one to get started.</p>
      {/each}
    </div>
  {/if}
</div>

<style>
  .heading-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 7px;
    align-items: center;
  }
  .error {
    color: var(--color-danger);
  }
  .automation-list {
    display: grid;
    gap: 8px;
  }
  .automation-row {
    background: var(--color-surface-input);
    border: 1px solid var(--color-border);
    border-radius: 10px;
    display: grid;
    grid-template-columns: auto minmax(0, 1fr) auto auto;
    align-items: center;
    gap: 10px;
    padding: var(--unit);
    color: var(--color-text);
    text-decoration: none;
  }
  .automation-row:hover {
    background: var(--color-surface-hover);
    border-color: var(--color-border-strong);
    color: var(--color-text);
  }
  .automation-row strong {
    overflow-wrap: anywhere;
  }
  .automation-row small {
    display: block;
    color: var(--color-text-subtle);
  }
  .automation-row > :global(svg) {
    color: var(--color-text-subtle);
  }
  .tag.succeeded {
    color: var(--color-success);
  }
</style>
