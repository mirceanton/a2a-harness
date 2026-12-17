<!--
  Automation editor, shared by /automations/new and /automations/[id]/edit.
  Keeps the real editor's capabilities: webhook URL + secret lifecycle, policy radios with the
  auto-approve warning, continuity, notifications, template-variable hints and
  the sample-payload test run.
-->
<script lang="ts">
  import PageHeader from "#lib/layout/PageHeader.svelte";
  import { onMount, untrack } from "svelte";
  import { goto } from "$app/navigation";
  import { create } from "@bufbuild/protobuf";
  import type { JsonObject } from "@bufbuild/protobuf";
  import { clients } from "#lib/api/clients.ts";
  import { automations, automationError } from "#lib/automations/client.ts";
  import Callout from "#lib/chat/Callout.svelte";
  import {
    AutomationPolicy,
    AutomationSchema,
    type Automation,
  } from "#lib/gen/harness/v1/automation_pb.ts";
  import { AgentKind, type Run } from "#lib/gen/harness/v1/common_pb.ts";
  import type { Agent } from "#lib/gen/harness/v1/agent_pb.ts";
  import { scheduleLabel } from "#lib/format/schedule.ts";
  import { runBadge } from "#lib/runs/client.ts";
  import Button from "#lib/ui/Button.svelte";
  import ConfirmDialog from "#lib/ui/ConfirmDialog.svelte";
  import Select from "#lib/ui/Select.svelte";
  import StatusBadge from "#lib/ui/StatusBadge.svelte";

  let { initial }: { initial?: Automation } = $props();
  // One-time seed from the prop: editing the form must not reset fields when
  // the local `automation` copy changes after create.
  const seed = untrack(() => initial);
  // Local copy: after create it becomes the saved automation so the one-time
  // webhook secret can be copied before leaving the form.
  let automation = $state<Automation | undefined>(seed);

  const example = JSON.stringify(
    {
      groupKey: '{}/{alertname="HighCPU"}',
      status: "firing",
      receiver: "harness",
      commonLabels: { alertname: "HighCPU" },
      alerts: [
        {
          labels: { alertname: "HighCPU", instance: "server-1" },
          annotations: { summary: "CPU is high" },
          startsAt: "2026-01-01T12:00:00Z",
        },
      ],
    },
    null,
    2,
  );

  let agents = $state<Agent[]>([]);
  let name = $state(seed?.name ?? "");
  let trigger = $state<"schedule" | "webhook">(
    seed?.trigger.case === "webhook" ? "webhook" : "schedule",
  );
  let cron = $state(
    seed?.trigger.case === "schedule" ? seed.trigger.value.cron : "0 6 * * *",
  );
  let zone = $state(
    seed?.trigger.case === "schedule" ? seed.trigger.value.timeZone : "UTC",
  );
  let target = $state(seed?.target?.name ?? "");
  let prompt = $state(seed?.promptTemplate ?? "");
  let policy = $state(seed?.policy || AutomationPolicy.READ_ONLY);
  let continuity = $state(seed?.continuity ?? false);
  let notify = $state(seed?.notifyOnlyApprovalOrFailure ?? false);
  let secret = $state("");
  let error = $state("");
  let busy = $state(false);
  let rotating = $state(false);
  let rotateBusy = $state(false);
  let rotateError = $state("");
  let sample = $state(seed?.trigger.case === "webhook" ? example : "");
  let testRun = $state<Run>();
  let testing = $state(false);

  const backHref = $derived(
    automation ? `/automations/${automation.id}` : "/automations",
  );
  const backLabel = $derived(
    automation ? "Automation details" : "All automations",
  );

  function describe(expression: string) {
    if (expression.trim().split(/\s+/).length !== 5)
      return "Enter five cron fields";
    return scheduleLabel(expression);
  }

  const triggerOptions = [
    { value: "schedule", label: "Schedule" },
    { value: "webhook", label: "Webhook" },
  ];
  const statusOptions = [
    { value: "active", label: "Active" },
    { value: "paused", label: "Paused" },
  ];
  const targetOptions = $derived(
    agents.map((a) => ({
      value: a.name,
      label: a.displayName || a.name,
      description: a.kind === AgentKind.TEAM ? "Team" : "Agent",
    })),
  );
  // The Select works on strings; `paused` stays a boolean for the request.
  let statusValue = $state(seed?.paused ? "paused" : "active");
  const paused = $derived(statusValue === "paused");

  onMount(async () => {
    try {
      const catalog = await clients.agent.listAgents({ pageSize: 200 });
      agents = catalog.agents.filter(
        (a) =>
          (a.kind === AgentKind.AGENT || a.kind === AgentKind.TEAM) &&
          a.name !== "generic-agent",
      );
    } catch (e) {
      error = automationError(e);
    }
  });

  async function save() {
    error = "";
    const agent = agents.find((a) => a.name === target);
    if (!name.trim() || !agent || !prompt.trim()) {
      error = "Name, target and prompt template are required.";
      return;
    }
    if (trigger === "schedule") {
      if (cron.trim().split(/\s+/).length !== 5 || !zone.trim()) {
        error = "Enter a five-field cron expression and a time zone.";
        return;
      }
      try {
        Intl.DateTimeFormat("en", { timeZone: zone });
      } catch {
        error =
          "Enter a valid IANA time zone, such as UTC or Europe/Bucharest.";
        return;
      }
    }
    busy = true;
    try {
      const a = create(AutomationSchema, {
        ...automation,
        $typeName: undefined,
        id: automation?.id ?? "",
        name: name.trim(),
        trigger:
          trigger === "schedule"
            ? { case: "schedule", value: { cron, timeZone: zone } }
            : {
                case: "webhook",
                value: {
                  url:
                    automation?.trigger.case === "webhook"
                      ? automation.trigger.value.url
                      : "",
                },
              },
        target: { name: agent.name, kind: agent.kind },
        promptTemplate: prompt,
        policy,
        continuity,
        notifyOnlyApprovalOrFailure: notify,
        paused,
      });
      let saved: Automation | undefined;
      if (automation) {
        saved = await automations.update(a);
      } else {
        const response = await automations.create(a);
        saved = response.automation;
        secret = response.webhookSecret;
      }
      if (!saved) throw new Error("Server did not return the automation");
      if (secret) {
        // Stay on the form so the one-time secret can be copied first.
        automation = saved;
      } else {
        await goto(`/automations/${saved.id}`);
      }
    } catch (e) {
      error = automationError(e);
    } finally {
      busy = false;
    }
  }

  async function rotate() {
    if (!automation) return;
    rotateBusy = true;
    rotateError = "";
    try {
      secret = (await automations.rotate(automation.id)).secret;
      rotating = false;
    } catch (e) {
      rotateError = automationError(e);
    } finally {
      rotateBusy = false;
    }
  }

  async function test() {
    if (!automation) return;
    error = "";
    testing = true;
    try {
      let payload: JsonObject | undefined;
      if (sample.trim()) {
        const parsed = JSON.parse(sample);
        if (!parsed || typeof parsed !== "object" || Array.isArray(parsed))
          throw new Error("Sample payload must be a JSON object.");
        payload = parsed;
      }
      testRun = (await automations.test(automation.id, payload)).run;
    } catch (e) {
      error =
        e instanceof SyntaxError
          ? "Sample payload must be valid JSON."
          : automationError(e);
    } finally {
      testing = false;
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

<div class="page">
  <PageHeader
    back={{ href: backHref, label: backLabel }}
    eyebrow="Automation configuration"
    title={automation ? "Edit automation" : "New automation"}
    lead="Configure what runs in the background and when."
  />

  {#if error}<p class="error" role="alert">{error}</p>{/if}

  <form
    class="automation-form detail-block"
    onsubmit={(e) => {
      e.preventDefault();
      void save();
    }}
  >
    <label>
      Name
      <input
        bind:value={name}
        maxlength={100}
        required
        placeholder="e.g. Morning inventory"
      />
    </label>

    <div class="field-pair">
      <div class="field">
        <label for="automation-trigger">Trigger</label>
        <Select
          id="automation-trigger"
          ariaLabel="Trigger"
          options={triggerOptions}
          bind:value={trigger}
          disabled={!!automation}
          onchange={() => (sample = trigger === "webhook" ? example : "")}
        />
      </div>
      <div class="field">
        <label for="automation-target">Target agent or team</label>
        <Select
          id="automation-target"
          ariaLabel="Target agent or team"
          options={targetOptions}
          bind:value={target}
          placeholder="Select a target"
        />
      </div>
    </div>

    {#if trigger === "schedule"}
      <div class="field-pair">
        <label>
          Cron expression
          <input bind:value={cron} required aria-describedby="cron-hint" />
          <small id="cron-hint">
            Five fields; for example, 0 8 * * * runs daily at 08:00. {describe(
              cron,
            )}
          </small>
        </label>
        <label>
          Time zone
          <input bind:value={zone} required placeholder="UTC" />
        </label>
      </div>
    {:else}
      {#if automation?.trigger.case === "webhook"}
        <label>
          Webhook URL
          <div class="copy">
            <input readonly value={automation.trigger.value.url} />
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
          </div>
        </label>
        <div>
          <Button
            variant="danger"
            onclick={() => {
              rotateError = "";
              rotating = true;
            }}
          >
            Rotate secret
          </Button>
        </div>
      {:else}
        <small>Webhook URL will be available after creation.</small>
      {/if}
      <small>
        Bearer: <code>Authorization: Bearer &lt;secret&gt;</code>. Alertmanager:
        <code>
          http_config.authorization: &#123;type: Bearer, credentials_file:
          …&#125;
        </code>.
      </small>
      <small>
        HMAC: <code>
          X-Harness-Signature: sha256=&lt;lowercase hex HMAC-SHA256(secret, raw
          body)&gt;
        </code>. Use the full secret string as the key, including its
        <code>whsec_</code> prefix. Optionally send
        <code>X-Harness-Timestamp: &lt;unix seconds&gt;</code> and sign
        <code>"&lt;timestamp&gt;." + body</code>; the timestamp must be within
        ±5 minutes. Optionally send <code>Idempotency-Key</code>.
      </small>
      {#if secret}
        <div class="secret">
          <strong>Save this secret now. It will not be shown again.</strong>
          <div class="copy">
            <input readonly value={secret} aria-label="Webhook secret" />
            <Button onclick={() => copy(secret)}>Copy</Button>
          </div>
          <div class="secret-actions">
            <Button onclick={() => (secret = "")}>Dismiss secret</Button>
            {#if automation}
              <Button
                variant="primary"
                href="/automations/{automation.id}"
                iconAfter="arrow"
              >
                Continue to automation
              </Button>
            {/if}
          </div>
        </div>
      {/if}
    {/if}

    <label>
      Prompt template
      <textarea
        bind:value={prompt}
        required
        rows="5"
        placeholder="Describe what the agent should do on each run."></textarea>
      <small>
        Schedule variables: <code>.automation</code>, <code>.scheduledAt</code>,
        <code>.scheduledDate</code>, <code>.scheduledTime</code>,
        <code>.timeZone</code>. Webhook payload fields are available as-is;
        objects print as JSON. Functions:
        <code>json upper lower trim join truncate default</code>. For optional
        objects use
        <code>
          &#123;&#123; with .commonLabels &#125;&#125;…&#123;&#123; end
          &#125;&#125;
        </code>.
      </small>
    </label>

    <fieldset>
      <legend>Approval policy</legend>
      <label class="check">
        <input
          type="radio"
          bind:group={policy}
          value={AutomationPolicy.READ_ONLY}
        />
        Read-only — approval requests are automatically rejected.
      </label>
      <label class="check">
        <input
          type="radio"
          bind:group={policy}
          value={AutomationPolicy.APPROVAL_REQUIRED}
        />
        Approval required — requests go to your Inbox.
      </label>
      <label class="check">
        <input
          type="radio"
          bind:group={policy}
          value={AutomationPolicy.AUTO_APPROVE}
        />
        Auto-approve — every approval request is approved automatically.
      </label>
      {#if policy === AutomationPolicy.AUTO_APPROVE}
        <Callout kind="warning">
          Warning: the agent may make changes without asking you. Every action
          it requests will run with your identity and connected apps. Questions
          to you cancel the run.
        </Callout>
      {/if}
    </fieldset>

    <div class="field-pair">
      <fieldset>
        <legend>Context</legend>
        <label class="check">
          <input type="checkbox" bind:checked={continuity} />
          Include previous run summary
        </label>
      </fieldset>
      <fieldset>
        <legend>Notifications</legend>
        <label class="check">
          <input type="checkbox" bind:checked={notify} />
          Notify only on approval or failure
        </label>
      </fieldset>
    </div>

    <div class="field">
      <label for="automation-status">Status</label>
      <Select
        id="automation-status"
        ariaLabel="Status"
        options={statusOptions}
        bind:value={statusValue}
      />
    </div>

    <Callout kind="note">Runs use your identity and connected apps.</Callout>

    <div class="dialog-actions">
      <Button href={backHref}>Cancel</Button>
      <Button variant="primary" type="submit" disabled={busy}>
        {busy ? "Saving…" : automation ? "Save changes" : "Create automation"}
      </Button>
    </div>
  </form>

  {#if automation}
    <section class="history-section detail-block">
      <div class="section-title"><h2>Test with sample payload</h2></div>
      <label>
        Sample JSON
        <textarea
          bind:value={sample}
          rows="6"
          placeholder="Optional JSON object"></textarea>
      </label>
      <div class="dialog-actions">
        <Button disabled={testing} onclick={test}>
          {testing ? "Starting…" : "Run test"}
        </Button>
      </div>
      {#if testRun}
        <p class="muted">
          Test run: <StatusBadge {...runBadge(testRun.state)} />
          {testRun.title || automation.name}
          {#if testRun.error}— {testRun.error}{/if}
          <a href="/automations/{automation.id}/runs/{testRun.id}">View run</a>
        </p>
      {/if}
    </section>
  {/if}
</div>

{#if rotating}
  <ConfirmDialog
    title="Rotate this secret?"
    message="The previous secret will stop working."
    confirmLabel="Rotate secret"
    busyLabel="Rotating…"
    destructive
    busy={rotateBusy}
    error={rotateError}
    onconfirm={rotate}
    oncancel={() => (rotating = false)}
  />
{/if}

<style>
  .error {
    color: var(--color-danger);
  }
  .automation-form {
    display: grid;
    gap: 14px;
  }
  .automation-form label {
    display: flex;
    flex-direction: column;
    gap: 5px;
    min-width: 0;
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  .field {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 5px;
    min-width: 0;
  }
  .field label {
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  .field-pair {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 14px;
  }
  input,
  textarea {
    font: inherit;
    color: var(--color-text);
    background: var(--color-bg);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-xs);
    padding: 8px;
    width: 100%;
    box-sizing: border-box;
  }
  textarea {
    resize: vertical;
    font-family: var(--font-mono);
    font-size: var(--text-sm);
  }
  small {
    color: var(--color-text-subtle);
    font-size: var(--text-xs);
    line-height: 1.6;
  }
  fieldset {
    border: 0;
    padding: 0;
    margin: 0;
    display: grid;
    gap: 8px;
    min-width: 0;
  }
  legend {
    color: var(--color-text-muted);
    font-size: var(--text-sm);
    margin-bottom: 6px;
    padding: 0;
  }
  .automation-form .check {
    flex-direction: row;
    align-items: flex-start;
    gap: 8px;
    color: var(--color-text);
  }
  .automation-form .check input {
    flex: none;
    width: auto;
    margin-top: 3px;
  }
  .copy {
    display: flex;
    gap: 6px;
  }
  .copy input {
    min-width: 0;
  }
  .secret {
    display: grid;
    gap: 8px;
    color: var(--color-warning);
    padding: 12px;
    background: var(--color-warning-surface);
    border-radius: var(--radius-sm);
  }
  .secret-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 7px;
  }
  .dialog-actions {
    justify-content: flex-start;
  }
  a {
    color: var(--color-accent);
  }
  @media (max-width: 700px) {
    .field {
      position: relative;
      display: flex;
      flex-direction: column;
      gap: 5px;
      min-width: 0;
    }
    .field label {
      color: var(--color-text-muted);
      font-size: var(--text-sm);
    }
    .field-pair {
      grid-template-columns: 1fr;
    }
  }
</style>
