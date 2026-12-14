<script lang="ts">
  import { onMount } from "svelte";
  import { create } from "@bufbuild/protobuf";
  import type { JsonObject } from "@bufbuild/protobuf";
  import { clients } from "#lib/api/clients.ts";
  import { automations, automationError } from "#lib/automations/client.ts";
  import {
    AutomationPolicy,
    AutomationSchema,
    type Automation,
  } from "#lib/gen/harness/v1/automation_pb.ts";
  import {
    AgentKind,
    TaskState,
    type Run,
  } from "#lib/gen/harness/v1/common_pb.ts";
  import type { Agent } from "#lib/gen/harness/v1/agent_pb.ts";
  import Callout from "#lib/chat/Callout.svelte";
  import Select, { type Option } from "#lib/Select.svelte";

  let rows: Automation[] = $state([]);
  let agents: Agent[] = $state([]);
  let selected: Automation | undefined = $state();
  let runs: Run[] = $state([]);
  let name = $state("");
  let trigger = $state<"schedule" | "webhook">("schedule");
  let cron = $state("0 6 * * *");
  let zone = $state("UTC");
  let target = $state("");
  let prompt = $state("");
  let policy = $state(AutomationPolicy.READ_ONLY);
  let continuity = $state(false);
  let notify = $state(false);
  let secret = $state("");
  let error = $state("");
  let busy = $state(false);
  let editing = $state(false);
  let sample = $state("");
  let testRun: Run | undefined = $state();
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
  const triggerOptions: Option[] = [
    { value: "schedule", label: "Schedule" },
    { value: "webhook", label: "Webhook" },
  ];
  const targetOptions = $derived([
    { value: "", label: "Select a target" },
    ...agents.map((agent) => ({
      value: agent.name,
      label: `${agent.kind === AgentKind.TEAM ? "◈" : "●"} ${agent.displayName || agent.name}`,
    })),
  ]);
  function status(state: TaskState) {
    return {
      [TaskState.WORKING]: "Running",
      [TaskState.SUBMITTED]: "Queued",
      [TaskState.COMPLETED]: "Success",
      [TaskState.FAILED]: "Failed",
      [TaskState.INPUT_REQUIRED]: "Waiting for approval",
      [TaskState.CANCELED]: "Canceled",
      [TaskState.REJECTED]: "Rejected",
      [TaskState.AUTH_REQUIRED]: "Authentication required",
      [TaskState.UNSPECIFIED]: "Unknown",
    }[state];
  }
  function time(run?: Run) {
    return run?.startedAt
      ? new Date(Number(run.startedAt.seconds) * 1000).toLocaleString()
      : "Never";
  }
  function describe(expression: string) {
    const p = expression.trim().split(/\s+/);
    if (p.length !== 5) return "Enter five cron fields";
    if (
      p[0] === "0" &&
      /^\d+$/.test(p[1]) &&
      p.slice(2).every((x) => x === "*")
    )
      return `Every day at ${p[1].padStart(2, "0")}:00`;
    return `Cron: ${expression}`;
  }
  async function refresh() {
    const all: Automation[] = [];
    let token = "";
    do {
      const page = await automations.list(token);
      all.push(...page.automations);
      token = page.nextPageToken;
    } while (token);
    rows = all;
  }
  async function loadRuns(id: string) {
    const all: Run[] = [];
    let token = "";
    do {
      const page = await automations.runs(id, token);
      all.push(...page.runs);
      token = page.nextPageToken;
    } while (token);
    runs = all;
  }
  onMount(async () => {
    try {
      const [, catalog] = await Promise.all([
        refresh(),
        clients.agent.listAgents({ pageSize: 200 }),
      ]);
      agents = catalog.agents.filter(
        (a) =>
          (a.kind === AgentKind.AGENT || a.kind === AgentKind.TEAM) &&
          a.name !== "generic-agent",
      );
    } catch (e) {
      error = automationError(e);
    }
  });
  function open(a?: Automation) {
    selected = a;
    editing = true;
    secret = "";
    error = "";
    testRun = undefined;
    runs = [];
    name = a?.name ?? "";
    trigger = a?.trigger.case === "webhook" ? "webhook" : "schedule";
    cron = a?.trigger.case === "schedule" ? a.trigger.value.cron : "0 6 * * *";
    zone = a?.trigger.case === "schedule" ? a.trigger.value.timeZone : "UTC";
    target = a?.target?.name ?? "";
    prompt = a?.promptTemplate ?? "";
    policy = a?.policy || AutomationPolicy.READ_ONLY;
    continuity = a?.continuity ?? false;
    notify = a?.notifyOnlyApprovalOrFailure ?? false;
    sample = trigger === "webhook" ? example : "";
    if (a) void loadRuns(a.id).catch((e) => (error = automationError(e)));
  }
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
        error = "Enter a valid IANA time zone.";
        return;
      }
    }
    busy = true;
    try {
      const a = create(AutomationSchema, {
        ...selected,
        $typeName: undefined,
        id: selected?.id ?? "",
        name: name.trim(),
        trigger:
          trigger === "schedule"
            ? { case: "schedule", value: { cron, timeZone: zone } }
            : {
                case: "webhook",
                value: {
                  url:
                    selected?.trigger.case === "webhook"
                      ? selected.trigger.value.url
                      : "",
                },
              },
        target: { name: agent.name, kind: agent.kind },
        promptTemplate: prompt,
        policy,
        continuity,
        notifyOnlyApprovalOrFailure: notify,
        paused: selected?.paused ?? false,
      });
      let saved: Automation | undefined;
      if (selected) {
        saved = await automations.update(a);
      } else {
        const response = await automations.create(a);
        saved = response.automation;
        secret = response.webhookSecret;
      }
      if (!saved) throw new Error("Server did not return the automation");
      selected = saved;
      await refresh();
      await loadRuns(saved.id);
    } catch (e) {
      error = automationError(e);
    } finally {
      busy = false;
    }
  }
  async function pause(a: Automation) {
    try {
      await automations.pause(a.id, !a.paused);
      await refresh();
      if (selected?.id === a.id) selected = rows.find((x) => x.id === a.id);
    } catch (e) {
      error = automationError(e);
    }
  }
  async function remove(a: Automation) {
    if (!confirm(`Delete ${a.name}? This cannot be undone.`)) return;
    try {
      await automations.delete(a.id);
      if (selected?.id === a.id) {
        editing = false;
        selected = undefined;
        secret = "";
      }
      await refresh();
    } catch (e) {
      error = automationError(e);
    }
  }
  async function rotate() {
    if (
      !selected ||
      !confirm("Rotate this secret? The previous secret will stop working.")
    )
      return;
    try {
      secret = (await automations.rotate(selected.id)).secret;
    } catch (e) {
      error = automationError(e);
    }
  }
  async function test() {
    if (!selected) return;
    error = "";
    try {
      let payload: JsonObject | undefined;
      if (sample.trim()) {
        const parsed = JSON.parse(sample);
        if (!parsed || typeof parsed !== "object" || Array.isArray(parsed))
          throw new Error("Sample payload must be a JSON object.");
        payload = parsed;
      }
      testRun = (await automations.test(selected.id, payload)).run;
      await loadRuns(selected.id);
      await refresh();
    } catch (e) {
      error =
        e instanceof SyntaxError
          ? "Sample payload must be valid JSON."
          : automationError(e);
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

<div class="layout">
  <div class="content">
    <header>
      <div>
        <h1>Automations</h1>
        <p>Schedules and webhooks that start runs on your specialized agents</p>
      </div>
      <button class="primary" onclick={() => open()}>New automation</button>
    </header>
    {#if error && !editing}<p class="error" role="alert">{error}</p>{/if}
    <div class="table">
      <div class="tablehead">
        <span>Name</span><span>Trigger</span><span>Target</span><span>
          Last run
        </span><span>Status</span><span>Actions</span>
      </div>
      {#each rows as a (a.id)}<div
          class:active={selected?.id === a.id && editing}
          class="row"
        >
          <button class="link name" onclick={() => open(a)}>
            {a.name}
          </button><span>
            {a.trigger.case === "schedule"
              ? `${describe(a.trigger.value.cron)} · ${a.trigger.value.timeZone}`
              : "Webhook"}
          </span><span>
            {a.target?.kind === AgentKind.TEAM ? "◈" : "●"}
            {a.target?.name}
          </span><span>
            {time(a.lastRun)}{#if a.lastRun}<br />{status(a.lastRun.state)}{/if}
          </span><span class:success={!a.paused}>
            {a.paused ? "Paused" : "Active"}
          </span><span class="actions">
            <button onclick={() => pause(a)}>
              {a.paused ? "Resume" : "Pause"}
            </button><button onclick={() => open(a)}>Edit</button><button
              onclick={() => remove(a)}
            >
              Delete
            </button>
          </span>
        </div>{:else}<p class="empty">
          No automations yet. Create one to get started.
        </p>{/each}
    </div>
  </div>
  {#if editing}<aside aria-label="Automation editor">
      <div class="asidehead">
        <h2>{selected ? "Edit automation" : "New automation"}</h2>
        <button
          onclick={() => {
            editing = false;
            secret = "";
          }}
        >
          Close
        </button>
      </div>
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <form
        onsubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <label>Name<input bind:value={name} required /></label>
        <label>
          Trigger
          <span class="select-wrap">
            <Select
              options={triggerOptions}
              bind:value={trigger}
              disabled={!!selected}
              onchange={() => (sample = trigger === "webhook" ? example : "")}
            />
          </span>
        </label>
        {#if trigger === "schedule"}<label>
            Cron expression<input bind:value={cron} required />
          </label><small>{describe(cron)}</small><label>
            Time zone<input bind:value={zone} required placeholder="UTC" />
          </label>{:else}{#if selected?.trigger.case === "webhook"}<label>
              Webhook URL
              <div class="copy">
                <input readonly value={selected.trigger.value.url} /><button
                  type="button"
                  onclick={() =>
                    copy(
                      selected!.trigger.case === "webhook"
                        ? selected!.trigger.value.url
                        : "",
                    )}
                >
                  Copy
                </button>
              </div>
            </label><button type="button" onclick={rotate}>
              Rotate secret
            </button>{:else}<small>
              Webhook URL will be available after creation.
            </small>{/if}<small>
            Bearer: <code>Authorization: Bearer &lt;secret&gt;</code>.
            Alertmanager:
            <code>
              http_config.authorization: &#123;type: Bearer, credentials_file:
              …&#125;
            </code>.
          </small><small>
            HMAC: <code>
              X-Harness-Signature: sha256=&lt;lowercase hex HMAC-SHA256(secret,
              raw body)&gt;
            </code>. Use the full secret string as the key, including its
            <code>whsec_</code>
            prefix. Optionally send
            <code>X-Harness-Timestamp: &lt;unix seconds&gt;</code>
            and sign <code>"&lt;timestamp&gt;." + body</code>; the timestamp
            must be within ±5 minutes. Optionally send
            <code>Idempotency-Key</code>.
          </small>{#if secret}<div class="secret">
              <strong>Save this secret now. It will not be shown again.</strong>
              <div class="copy">
                <input
                  readonly
                  value={secret}
                  aria-label="Webhook secret"
                /><button type="button" onclick={() => copy(secret)}>
                  Copy
                </button>
              </div>
              <button type="button" onclick={() => (secret = "")}>
                Dismiss secret
              </button>
            </div>{/if}{/if}
        <label>
          Target agent or team
          <span class="select-wrap">
            <Select options={targetOptions} bind:value={target} />
          </span>
        </label>
        <label>
          Prompt template<textarea bind:value={prompt} required rows="6"
          ></textarea>
        </label><small>
          Schedule variables: <code>.automation</code>,
          <code>.scheduledAt</code>,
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
        <fieldset>
          <legend>Policy</legend><label class="check">
            <input
              type="radio"
              bind:group={policy}
              value={AutomationPolicy.READ_ONLY}
            /> Read-only — approval requests are automatically rejected.
          </label><label class="check">
            <input
              type="radio"
              bind:group={policy}
              value={AutomationPolicy.APPROVAL_REQUIRED}
            /> Approval required — requests go to your Inbox.
          </label><label class="check">
            <input
              type="radio"
              bind:group={policy}
              value={AutomationPolicy.AUTO_APPROVE}
            /> Auto-approve — every approval request is approved automatically.
          </label>{#if policy === AutomationPolicy.AUTO_APPROVE}<Callout
              kind="warning"
            >
              Warning: the agent may make changes without asking you. Every
              action it requests will run with your identity and connected apps.
              Questions to you cancel the run.
            </Callout>{/if}
        </fieldset>
        <fieldset>
          <legend>Context</legend><label class="check">
            <input type="checkbox" bind:checked={continuity} /> Include previous run
            summary
          </label>
        </fieldset>
        <fieldset>
          <legend>Notifications</legend><label class="check">
            <input type="checkbox" bind:checked={notify} /> Notify only on approval
            or failure
          </label>
        </fieldset>
        <Callout kind="note">
          Runs use your identity and connected apps.
        </Callout><button class="primary" disabled={busy}> Save </button>
      </form>
      {#if selected}<section>
          <h3>Test with sample payload</h3>
          <label>
            Sample JSON<textarea
              bind:value={sample}
              rows="6"
              placeholder="Optional JSON object"></textarea>
          </label><button onclick={test}>Run test</button>{#if testRun}<p>
              Test run: {status(testRun.state)}
              · {testRun.title || selected.name}
              {#if testRun.state === TaskState.FAILED && testRun.error}
                — {testRun.error}
              {/if}
              {#if testRun.chatId}<a
                  href="/chat/{encodeURIComponent(testRun.chatId)}"
                >
                  Open chat
                </a>{/if}
            </p>{/if}
        </section>
        <section>
          <h3>Recent runs</h3>
          {#each runs as run (run.id)}<p>
              {run.title || selected.name} · {time(run)} · {status(run.state)}
              {#if run.state === TaskState.FAILED && run.error}
                — {run.error}
              {/if}
              {#if run.chatId}<a href="/chat/{encodeURIComponent(run.chatId)}">
                  Open chat
                </a>{/if}
            </p>{:else}<p>No runs yet.</p>{/each}
        </section>{/if}
    </aside>{/if}
</div>

<style>
  .layout {
    display: flex;
    min-height: 100%;
    max-width: 1600px;
    margin: 0 auto;
  }
  .content {
    padding: 32px;
    flex: 1;
    min-width: 0;
    max-width: 1100px;
    margin: 0 auto;
    box-sizing: border-box;
  }
  header,
  .asidehead {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
  }
  h1 {
    font-size: var(--text-title);
    margin: 0;
  }
  h2 {
    font-size: var(--text-lg);
    margin: 0;
  }
  h3 {
    font-size: var(--text-md);
  }
  p,
  small {
    color: var(--color-text-muted);
  }
  header p {
    margin: 6px 0 20px;
  }
  button,
  input,
  textarea {
    font: inherit;
    color: var(--color-text);
    background: var(--color-surface-input);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    padding: 9px;
  }
  button {
    cursor: pointer;
  }
  button:hover {
    border-color: var(--color-accent);
  }
  .primary {
    background: var(--color-accent);
    color: var(--color-on-accent);
    border: 0;
    font-weight: 600;
  }
  .table {
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md);
    overflow: hidden;
  }
  .tablehead,
  .row {
    display: grid;
    grid-template-columns: 1.4fr 1.1fr 1fr 1fr 0.65fr 1.3fr;
    gap: 12px;
    padding: 13px 16px;
    align-items: center;
    font-size: var(--text-sm);
  }
  .tablehead {
    background: var(--color-surface);
    color: var(--color-text-muted);
  }
  .row {
    border-top: 1px solid var(--color-border);
  }
  .row.active {
    background: var(--color-surface-active);
  }
  .success {
    color: var(--color-success);
  }
  .link {
    background: none;
    border: 0;
    text-align: left;
    padding: 0;
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  }
  .actions button {
    font-size: var(--text-xs);
    padding: 5px;
  }
  .empty {
    padding: 16px;
  }
  aside {
    width: 520px;
    max-width: 45%;
    box-sizing: border-box;
    flex: none;
    border-left: 1px solid var(--color-border);
    padding: 28px 24px;
    overflow: auto;
  }
  form,
  section {
    display: grid;
    gap: 12px;
    margin-top: 20px;
  }
  label {
    display: grid;
    gap: 6px;
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  input,
  textarea {
    width: 100%;
    box-sizing: border-box;
  }
  .select-wrap {
    position: relative;
    display: block;
  }
  textarea {
    resize: vertical;
    font-family: var(--font-mono);
  }
  fieldset {
    border: 0;
    padding: 0;
    display: grid;
    gap: 8px;
  }
  legend {
    color: var(--color-text-muted);
    margin-bottom: 8px;
  }
  .check {
    display: flex;
    align-items: flex-start;
    color: var(--color-text);
  }
  .check input {
    width: auto;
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
  }
  .error {
    color: var(--color-danger);
  }
  a {
    color: var(--color-accent);
  }
  @media (max-width: 1100px) {
    .tablehead {
      display: none;
    }
    .row {
      grid-template-columns: 1fr 1fr;
    }
    .actions {
      grid-column: 1/-1;
    }
  }
  @media (max-width: 700px) {
    .layout {
      display: block;
    }
    .content {
      padding: 20px;
    }
    aside {
      position: fixed;
      inset: 0;
      z-index: 60;
      width: 100%;
      max-width: none;
      background: var(--color-surface);
      border: 0;
      padding: 20px;
    }
    .row {
      grid-template-columns: 1fr 1fr;
    }
    header {
      align-items: flex-start;
      flex-direction: column;
    }
  }
</style>
