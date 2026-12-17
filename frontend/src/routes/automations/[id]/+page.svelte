<!--
  Automation detail: prompt template, configuration, webhook management and a
  RunOverview scoped to this automation's runs.
-->
<script lang="ts">
  import PageHeader from "#lib/layout/PageHeader.svelte";
  import { page } from "$app/state";
  import { goto } from "$app/navigation";
  import { automations, automationError } from "#lib/automations/client.ts";
  import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
  import {
    AutomationPolicy,
    type Automation,
  } from "#lib/gen/harness/v1/automation_pb.ts";
  import type { Run } from "#lib/gen/harness/v1/common_pb.ts";
  import { describeCron, scheduleLabel } from "#lib/format/schedule.ts";
  import Button from "#lib/ui/Button.svelte";
  import ConfirmDialog from "#lib/ui/ConfirmDialog.svelte";
  import StatusBadge from "#lib/ui/StatusBadge.svelte";
  import { fetchAutomationRuns } from "#lib/runs/client.ts";
  import RunOverview from "#lib/runs/RunOverview.svelte";

  let automation = $state<Automation>();
  let runs = $state<Run[]>([]);
  let error = $state("");
  let secret = $state("");
  let busy = $state(false);
  let deleting = $state(false);
  let rotating = $state(false);
  let dialogError = $state("");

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
    busy = true;
    dialogError = "";
    try {
      await automations.delete(automation.id);
      await goto("/automations");
    } catch (e) {
      dialogError = automationError(e);
      busy = false;
    }
  }

  async function rotate() {
    if (!automation) return;
    busy = true;
    dialogError = "";
    try {
      secret = (await automations.rotate(automation.id)).secret;
      rotating = false;
    } catch (e) {
      dialogError = automationError(e);
    } finally {
      busy = false;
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
  {@const shown = automation}
  <div class="page">
    <PageHeader
      back={{ href: "/automations", label: "All automations" }}
      eyebrow="Automation"
      title={automation.name}
      lead="{automation.target?.name} · {automation.paused
        ? 'Paused'
        : 'Active'}"
    >
      {#snippet actions()}
        <Button disabled={busy} onclick={togglePaused}>
          {shown.paused ? "Resume" : "Pause"}
        </Button>
        <Button
          variant="danger"
          icon="trash"
          disabled={busy}
          onclick={() => {
            dialogError = "";
            deleting = true;
          }}
        >
          Delete
        </Button>
        <Button
          variant="primary"
          icon="edit"
          href="/automations/{shown.id}/edit"
        >
          Edit automation
        </Button>
      {/snippet}
    </PageHeader>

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
              <dt>Schedule</dt>
              <dd>
                {scheduleLabel(automation.trigger.value.cron)}
                {#if describeCron(automation.trigger.value.cron)}
                  <code>{automation.trigger.value.cron}</code>
                {/if}
              </dd>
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
            <dd>
              <StatusBadge
                tone={automation.paused ? "neutral" : "success"}
                label={automation.paused ? "Paused" : "Active"}
              />
            </dd>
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
            <Button
              onclick={() =>
                copy(
                  automation?.trigger.case === "webhook"
                    ? automation.trigger.value.url
                    : "",
                )}
            >
              Copy
            </Button>
            <Button
              variant="danger"
              onclick={() => {
                dialogError = "";
                rotating = true;
              }}
            >
              Rotate secret
            </Button>
          </div>
          {#if secret}
            <div class="secret">
              <strong>Save this secret now. It will not be shown again.</strong>
              <div class="copy">
                <input readonly value={secret} aria-label="Webhook secret" />
                <Button onclick={() => copy(secret)}>Copy</Button>
              </div>
              <div>
                <Button onclick={() => (secret = "")}>Dismiss secret</Button>
              </div>
            </div>
          {/if}
        {/if}
      </section>
    </div>

    <RunOverview {runs} base="automations/{automation.id}/runs" />
  </div>

  {#if deleting}
    <ConfirmDialog
      title="Delete {shown.name}?"
      message="This cannot be undone."
      confirmLabel="Delete"
      busyLabel="Deleting…"
      destructive
      {busy}
      error={dialogError}
      onconfirm={remove}
      oncancel={() => (deleting = false)}
    />
  {/if}
  {#if rotating}
    <ConfirmDialog
      title="Rotate this secret?"
      message="The previous secret will stop working."
      confirmLabel="Rotate secret"
      busyLabel="Rotating…"
      destructive
      {busy}
      error={dialogError}
      onconfirm={rotate}
      oncancel={() => (rotating = false)}
    />
  {/if}
{:else if error}
  <div class="page"><p class="error" role="alert">{error}</p></div>
{:else}
  <div class="page"><p class="muted">Loading automation…</p></div>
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
