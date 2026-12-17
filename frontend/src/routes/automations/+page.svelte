<!--
  Automations list: one row per automation linking to its
  detail. Run history and New automation live in the heading; pause, edit and
  delete moved to the detail and editor pages.
-->
<script lang="ts">
  import PageHeader from "#lib/layout/PageHeader.svelte";
  import { onMount } from "svelte";
  import { automations, automationError } from "#lib/automations/client.ts";
  import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
  import AgentAvatar from "#lib/chat/AgentAvatar.svelte";
  import type { Automation } from "#lib/gen/harness/v1/automation_pb.ts";
  import { scheduleLabel } from "#lib/format/schedule.ts";
  import Icon from "#lib/layout/Icon.svelte";
  import Button from "#lib/ui/Button.svelte";
  import StatusBadge from "#lib/ui/StatusBadge.svelte";

  let rows = $state<Automation[]>([]);
  let loading = $state(true);
  let error = $state("");

  function triggerLabel(a: Automation): string {
    return a.trigger.case === "schedule"
      ? `${scheduleLabel(a.trigger.value.cron)} · ${a.trigger.value.timeZone}`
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
  <PageHeader
    eyebrow="Schedules & webhooks"
    title="Automations"
    lead="Configure what runs in the background and when."
  >
    {#snippet actions()}
      <Button href="/runs" icon="clock">Run history</Button>
      <Button variant="primary" href="/automations/new" icon="plus">
        New automation
      </Button>
    {/snippet}
  </PageHeader>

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
          <StatusBadge
            tone={a.paused ? "neutral" : "success"}
            label={a.paused ? "Paused" : "Active"}
          />
          <Icon name="right" size={17} />
        </a>
      {:else}
        <p class="empty">No automations yet. Create one to get started.</p>
      {/each}
    </div>
  {/if}
</div>

<style>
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
    border-radius: var(--radius-md);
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
</style>
