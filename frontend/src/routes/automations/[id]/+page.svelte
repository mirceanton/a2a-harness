<!--
  Automation detail: prompt template, configuration, webhook management and a
  RunOverview scoped to this automation's runs.
-->
<script lang="ts">
  import { page } from "$app/state";
  import { goto } from "$app/navigation";
  import { automations, automationError } from "#lib/automations/client.ts";
  import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
  import {
    AutomationPolicy,
    type Automation,
  } from "#lib/gen/harness/v1/automation_pb.ts";
  import type { Run } from "#lib/gen/harness/v1/common_pb.ts";
  import Icon from "#lib/layout/Icon.svelte";
  import { fetchAutomationRuns } from "#lib/runs/client.ts";
  import RunOverview from "#lib/runs/RunOverview.svelte";

  let automation = $state<Automation>();
  let runs = $state<Run[]>([]);
  let error = $state("");
  let secret = $state("");
  let busy = $state(false);

  const POLICY_LABELS: Record<AutomationPolicy, string> = {
    [AutomationPolicy.UNSPECIFIED]: "Read-only",
    [AutomationPolicy.READ_ONLY]: "Read-only",
    [AutomationPolicy.APPROVAL_REQUIRED]: "Approval required",
    [AutomationPolicy.AUTO_APPROVE]: "Auto-approve",
  };

  $effect(() => {
    const id = page.params.id ?? "";
    automation = undefined;
    runs = [];
    error = "";
    secret = "";
    automations
      .get(id)
      .then((a) => (automation = a))
      .catch((e) => {
        if (!redirectIfUnauthenticated(e)) error = automationError(e);
      });
    fetchAutomationRuns(id)
      .then((r) => (runs = r))
      .catch(() => {});
  });

  async function togglePaused() {
    if (!automation) return;
    busy = true;
    try {
      automation = (await automations.pause(automation.id, !automation.paused))
        .automation;
    } catch (e) {
      error = automationError(e);
    } finally {
      busy = false;
    }
  }

  async function remove() {
    if (!automation) return;
    if (!confirm(`Delete ${automation.name}? This cannot be undone.`)) return;
    busy = true;
    try {
      await automations.delete(automation.id);
      await goto("/automations");
    } catch (e) {
      error = automationError(e);
      busy = false;
    }
  }

  async function rotate() {
    if (!automation) return;
    if (!confirm("Rotate this secret? The previous secret will stop working."))
      return;
    try {
      secret = (await automations.rotate(automation.id)).secret;
    } catch (e) {
      error = automationError(e);
    }
  }

  async function copy(value: string) {
    try {
      await navigator.clipboard.writeText(value);
    } catch {
      error = "Could not copy to clipboard.";
    }
  }
</script>

<svelte:head><title>{automation?.name ?? "Automation"}</title></svelte:head>

{#if automation}
  <div class="page">
    <a class="back-link" href="/automations">
      <Icon name="left" size={15} /> All automations
    </a>
    <header class="page-heading">
      <div>
        <p class="eyebrow">Automation</p>
        <h1 class="page-title">{automation.name}</h1>
        <p class="lead">
          {automation.target?.name} · {automation.paused ? "Paused" : "Active"}
        </p>
      </div>
      <div class="heading-actions">
        <button
          type="button"
          class="button"
          disabled={busy}
          onclick={togglePaused}
        >
          {automation.paused ? "Resume" : "Pause"}
        </button>
        <button
          type="button"
          class="button danger"
          disabled={busy}
          onclick={remove}
        >
          <Icon name="trash" size={15} /> Delete
        </button>
        <a class="button primary" href="/automations/{automation.id}/edit">
          <Icon name="edit" size={17} /> Edit automation
        </a>
      </div>
    </header>

    {#if error}<p class="error" role="alert">{error}</p>{/if}

    <div class="agent-detail">
      <section class="detail-block">
        <h2>Prompt template</h2>
        <p class="prompt">{automation.promptTemplate}</p>
      </section>
      <section class="detail-block">
        <h2>Configuration</h2>
        <dl class="automation-config">
          <div>
            <dt>Trigger</dt>
            <dd>
              {automation.trigger.case === "webhook" ? "Webhook" : "Schedule"}
            </dd>
          </div>
          {#if automation.trigger.case === "schedule"}
            <div>
              <dt>Cron expression</dt>
              <dd><code>{automation.trigger.value.cron}</code></dd>
            </div>
            <div>
              <dt>Time zone</dt>
              <dd>{automation.trigger.value.timeZone}</dd>
            </div>
          {/if}
          <div>
            <dt>Target</dt>
            <dd>
              <a href="/agents/{automation.target?.name}">
                {automation.target?.name}
              </a>
            </dd>
          </div>
          <div>
            <dt>Approval policy</dt>
            <dd>{POLICY_LABELS[automation.policy]}</dd>
          </div>
          <div>
            <dt>Previous run summary</dt>
            <dd>{automation.continuity ? "Included" : "Not included"}</dd>
          </div>
          <div>
            <dt>Notifications</dt>
            <dd>
              {automation.notifyOnlyApprovalOrFailure
                ? "Only on approval or failure"
                : "All outcomes"}
            </dd>
          </div>
          <div>
            <dt>Status</dt>
            <dd>{automation.paused ? "Paused" : "Active"}</dd>
          </div>
        </dl>
        {#if automation.trigger.case === "webhook"}
          <h3>Webhook</h3>
          <div class="copy">
            <input
              readonly
              value={automation.trigger.value.url}
              aria-label="Webhook URL"
            />
            <button
              type="button"
              class="button"
              onclick={() =>
                copy(
                  automation?.trigger.case === "webhook"
                    ? automation.trigger.value.url
                    : "",
                )}
            >
              Copy
            </button>
            <button type="button" class="button" onclick={rotate}>
              Rotate secret
            </button>
          </div>
          {#if secret}
            <div class="secret">
              <strong>Save this secret now. It will not be shown again.</strong>
              <div class="copy">
                <input readonly value={secret} aria-label="Webhook secret" />
                <button
                  type="button"
                  class="button"
                  onclick={() => copy(secret)}
                >
                  Copy
                </button>
              </div>
              <button
                type="button"
                class="button"
                onclick={() => (secret = "")}
              >
                Dismiss secret
              </button>
            </div>
          {/if}
        {/if}
      </section>
    </div>

    <RunOverview {runs} base="automations/{automation.id}/runs" />
  </div>
{:else if error}
  <div class="page"><p class="error" role="alert">{error}</p></div>
{:else}
  <div class="page"><p class="muted">Loading automation…</p></div>
{/if}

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
  .agent-detail {
    display: grid;
    grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr);
    gap: 14px;
  }
  .automation-config {
    margin: 8px 0;
    display: grid;
    gap: 5px;
  }
  .automation-config div {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 5px 12px;
  }
  .automation-config dt {
    color: var(--color-text-muted);
  }
  .automation-config dd {
    margin: 0;
  }
  .automation-config a {
    color: var(--color-accent);
  }
  .copy {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    margin-top: 6px;
  }
  .copy input {
    flex: 1;
    min-width: 120px;
    font: inherit;
    font-size: var(--text-sm);
    color: var(--color-text);
    background: var(--color-bg);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-xs);
    padding: 8px;
  }
  .secret {
    display: grid;
    gap: 8px;
    color: var(--color-warning);
    padding: 12px;
    margin-top: 10px;
    background: var(--color-warning-surface);
    border-radius: var(--radius-sm);
  }
  @media (max-width: 900px) {
    .agent-detail {
      grid-template-columns: 1fr;
    }
  }
</style>
