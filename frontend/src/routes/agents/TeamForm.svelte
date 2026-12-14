<script lang="ts">
  import { onMount } from "svelte";
  import { create } from "@bufbuild/protobuf";
  import AgentAvatar from "#lib/chat/AgentAvatar.svelte";
  import { agentColors, agentInitials } from "#lib/composer/avatar.ts";
  import {
    AgentChangeSpecSchema,
    AgentDefinitionSchema,
    ChangeOperation,
    TeamStrategy,
    type Agent,
    type AgentChange,
    type AgentChangeSpec,
    type Model,
    type PreviewFile,
    type ValidationMessage,
  } from "#lib/gen/harness/v1/agent_pb.ts";
  import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";
  import {
    agentError,
    agentsApi,
    chatHref,
    httpUrl,
    pollChange,
  } from "./client";
  import MemberPicker from "./MemberPicker.svelte";
  import PreviewDialog from "./PreviewDialog.svelte";

  let { edit }: { edit?: Agent } = $props();

  let models: Model[] = $state([]);
  let agents: Agent[] = $state([]);
  let loading = $state(true);
  let loadError = $state("");

  // One-shot prefill: the route remounts this form per ?edit= name ({#key}).
  // svelte-ignore state_referenced_locally
  let name = $state(edit?.name ?? "");
  let iconUrl = $state("");
  let iconBroken = $state(false);
  let modelId = $state("");
  // svelte-ignore state_referenced_locally
  let description = $state(edit?.description ?? "");
  let instructions = $state("");
  let strategy = $state(TeamStrategy.PARALLEL);
  // svelte-ignore state_referenced_locally
  let selected: string[] = $state(edit ? [...edit.memberNames] : []);

  let fieldErrors: Record<string, string> = $state({});
  let serverError = $state("");
  let messages: ValidationMessage[] = $state([]);
  let deletedPaths: string[] = $state([]);
  let busy = $state(false);
  let preview: { files: PreviewFile[]; token: string } | undefined = $state();
  let showPreview = $state(false);
  let opened: AgentChange | undefined = $state();
  let stopPoll: (() => void) | undefined;

  const DNS_LABEL = /^[a-z0-9]([-a-z0-9]*[a-z0-9])?$/;
  const [fg, bg] = $derived(agentColors(name || "team"));
  /** The form's content; findings only block Open while they describe it. */
  const specKey = $derived(
    JSON.stringify([
      name,
      iconUrl,
      modelId,
      description,
      instructions,
      strategy,
      selected,
    ]),
  );
  let previewedKey = $state("");
  const iconOk = $derived(httpUrl(iconUrl.trim()));
  const blocking = $derived(
    previewedKey === specKey && messages.some((m) => m.severity === "ERROR"),
  );

  onMount(() => {
    void (async () => {
      try {
        const [m, a] = await Promise.all([
          agentsApi.models(),
          agentsApi.list(),
        ]);
        models = m;
        agents = a;
        if (edit) {
          // Prefill from Git. The lead prompt is generated, so instructions
          // comes back empty unless extra lead instructions were added.
          const { definition } = await agentsApi.definition(edit.name);
          if (definition) {
            iconUrl = definition.iconUrl;
            modelId = definition.modelId;
            description = definition.description;
            instructions = definition.instructions;
            selected = [...definition.memberNames];
            strategy =
              definition.teamStrategy === TeamStrategy.SEQUENTIAL
                ? TeamStrategy.SEQUENTIAL
                : TeamStrategy.PARALLEL;
          }
        }
      } catch (e) {
        loadError = agentError(e);
      } finally {
        loading = false;
      }
    })();
    return () => stopPoll?.();
  });

  function validate(): boolean {
    const errors: Record<string, string> = {};
    if (!name.trim()) errors.name = "Name is required.";
    else if (!DNS_LABEL.test(name) || name.length > 63)
      errors.name =
        "Use a DNS label: lowercase letters, digits and '-', at most 63 characters.";
    if (!description.trim())
      errors.description =
        "Description is required; it is published in the team card.";
    if (iconUrl.trim() && !iconOk)
      errors.iconUrl = "The icon must be an absolute http(s) URL.";
    if (selected.length === 0)
      errors.members = "Pick at least one agent for the team.";
    fieldErrors = errors;
    return Object.keys(errors).length === 0;
  }

  function spec(operation: ChangeOperation): AgentChangeSpec {
    return create(AgentChangeSpecSchema, {
      operation,
      definition: create(AgentDefinitionSchema, {
        name: name.trim(),
        kind: AgentKind.TEAM,
        description: description.trim(),
        iconUrl: iconUrl.trim(),
        modelId,
        instructions,
        tools: [],
        credentialReferences: [],
        memberNames: selected,
        teamStrategy: strategy,
      }),
    });
  }

  /** Preview is mandatory before Open: it returns the token and the checks. */
  async function runPreview(show: boolean) {
    serverError = "";
    messages = [];
    deletedPaths = [];
    if (!validate()) return undefined;
    busy = true;
    try {
      const res = await agentsApi.preview(
        spec(edit ? ChangeOperation.EDIT : ChangeOperation.CREATE),
      );
      preview = { files: res.files, token: res.previewToken };
      messages = res.messages;
      previewedKey = specKey;
      deletedPaths = res.deletedPaths;
      if (show) showPreview = true;
      return res;
    } catch (e) {
      serverError = agentError(e);
      return undefined;
    } finally {
      busy = false;
    }
  }

  async function open() {
    serverError = "";
    if (!validate()) return;
    busy = true;
    try {
      const change = spec(edit ? ChangeOperation.EDIT : ChangeOperation.CREATE);
      const res = await agentsApi.preview(change);
      messages = res.messages;
      previewedKey = specKey;
      deletedPaths = res.deletedPaths;
      if (res.messages.some((m) => m.severity === "ERROR")) {
        serverError = "Fix the errors below before opening the pull request.";
        return;
      }
      const openedChange = (await agentsApi.open(change, res.previewToken))
        .change;
      opened = openedChange;
      if (openedChange)
        stopPoll = pollChange(openedChange.id, (c) => (opened = c));
    } catch (e) {
      serverError = agentError(e);
    } finally {
      busy = false;
    }
  }

  const stateText = $derived(
    opened?.state === "ready"
      ? "Ready — Flux applied it and the team is live."
      : opened?.state === "merged"
        ? "Merged — waiting for Flux to apply it."
        : opened?.state === "failed"
          ? "Not Ready after the rollout window; still tracked. Open the PR for details."
          : opened?.state === "closed"
            ? "The pull request was closed without merging."
            : "Waiting for review, merge and Flux.",
  );
</script>

<div class="page">
  <nav class="crumbs" aria-label="Breadcrumb">
    <a href="/agents">Agents</a>
    <span>/</span>
    <span>{edit ? "Edit team" : "New team"}</span>
  </nav>
  <h1>{edit ? `Edit ${edit.name}` : "New team"}</h1>

  {#if loadError}<p class="error" role="alert">{loadError}</p>{/if}
  {#if loading}<p class="muted">Loading the catalog…</p>{/if}

  {#if opened}
    <section class="done" role="status">
      <h2>Pull request #{opened.prNumber} opened</h2>
      {#if httpUrl(opened.prUrl)}
        <a href={opened.prUrl} target="_blank" rel="noopener">{opened.prUrl}</a>
      {/if}
      <p class="state {opened.state}">{stateText}</p>
      {#if opened.message}<p class="detail">{opened.message}</p>{/if}
      {#if opened.state === "ready"}
        <a class="chat-btn" href={chatHref({ name: opened.agentName })}>
          Start chat
        </a>
      {/if}
      <a class="back" href="/agents">Back to agents</a>
    </section>
  {:else if !loading}
    <form
      novalidate
      onsubmit={(e) => {
        e.preventDefault();
        void open();
      }}
    >
      {#if serverError}<p class="error" role="alert">{serverError}</p>{/if}
      {#if messages.length}
        <ul class="checks" aria-label="Validation results">
          {#each messages as msg (msg.file + msg.message)}
            <li class={msg.severity === "ERROR" ? "error" : "warn"}>
              <strong>{msg.severity}</strong>
              {#if msg.file}<code>{msg.file}</code>{/if}
              {msg.message}
            </li>
          {/each}
        </ul>
      {/if}
      <div class="row3">
        <label class="icon">
          Icon
          <span class="iconrow">
            <span
              class="preview"
              style:background={bg}
              style:color={fg}
              aria-hidden="true"
            >
              {#if iconOk && !iconBroken}
                <img
                  src={iconOk}
                  alt=""
                  referrerpolicy="no-referrer"
                  loading="lazy"
                  onerror={() => (iconBroken = true)}
                  onload={() => (iconBroken = false)}
                />
              {:else}
                {agentInitials(name || "team")}
              {/if}
            </span>
            <input
              type="url"
              placeholder="https://…/icon.png"
              bind:value={iconUrl}
              oninput={() => (iconBroken = false)}
              aria-label="Icon URL"
            />
          </span>
          {#if fieldErrors.iconUrl}<small class="fielderror">
              {fieldErrors.iconUrl}
            </small>{/if}
          {#if edit && !iconUrl}<small>
              Blank removes the icon; initials are shown.
            </small>{/if}
        </label>
        <label>
          Name
          <input bind:value={name} disabled={!!edit} required />
          {#if fieldErrors.name}<small class="fielderror">
              {fieldErrors.name}
            </small>{/if}
          {#if edit}<small>
              The name is fixed; renaming means a new team.
            </small>{/if}
        </label>
        <label>
          Lead model
          <select bind:value={modelId}>
            <option value=""> Default — deepseek-v4.1-flash (cheapest) </option>
            {#each models as model (model.id)}
              <option value={model.id}>{model.displayName}</option>
            {/each}
          </select>
        </label>
      </div>

      <label>
        Description, published in the team card
        <input bind:value={description} required />
        {#if fieldErrors.description}<small class="fielderror">
            {fieldErrors.description}
          </small>{/if}
      </label>

      <label>
        Instructions for the lead
        <textarea bind:value={instructions} rows="4"></textarea>
        {#if edit}
          <small>
            The lead prompt is generated from the members. Anything here is
            extra lead instructions; leaving it empty drops them.
          </small>
        {/if}
      </label>

      <fieldset class="style">
        <legend>How the lead runs the members</legend>
        {#if edit}
          <small class="note">
            The style is not stored in Git as a field; choose it again.
          </small>
        {/if}
        <label class="option" class:on={strategy === TeamStrategy.PARALLEL}>
          <input
            type="radio"
            name="strategy"
            value={TeamStrategy.PARALLEL}
            bind:group={strategy}
          />
          <span>
            <strong>Parallel</strong>
            <small>The lead fans work out to members at the same time.</small>
          </span>
        </label>
        <label class="option" class:on={strategy === TeamStrategy.SEQUENTIAL}>
          <input
            type="radio"
            name="strategy"
            value={TeamStrategy.SEQUENTIAL}
            bind:group={strategy}
          />
          <span>
            <strong>Sequential</strong>
            <small>
              Members run one after another, each seeing the previous result.
            </small>
          </span>
        </label>
      </fieldset>

      <div class="group">
        <span class="grouplabel">Members · agents from Git</span>
        <MemberPicker {agents} bind:selected />
        {#if fieldErrors.members}<small class="fielderror">
            {fieldErrors.members}
          </small>{/if}
        {#each selected as member (member)}
          {@const known = agents.find((a) => a.name === member)}
          <p class="role">
            <AgentAvatar name={member} size={18} icon={false} />
            <span class="mono">{member}</span>
            <span>{known?.description ?? ""}</span>
          </p>
        {/each}
        <small>
          Each member keeps its own role description, prompt and tools from Git;
          the team lead delegates to them.
        </small>
      </div>

      <p class="info">
        <span class="check" aria-hidden="true">✓</span>
        Opens a pull request on home-ops-agents {edit ? "updating" : "adding"}
        <code>teams/{name || "<name>"}/</code> and its RBAC. The team shows up here
        once Flux applies it.
      </p>

      <div class="buttons">
        <button class="primary" type="submit" disabled={busy || blocking}>
          {busy ? "Working…" : "Open pull request"}
        </button>
        <button
          type="button"
          disabled={busy}
          onclick={() => void runPreview(true)}
        >
          Preview YAML
        </button>
        <a class="cancel" href="/agents">Cancel</a>
      </div>
    </form>
  {/if}
</div>

{#if showPreview && preview}
  <PreviewDialog
    files={preview.files}
    {messages}
    {deletedPaths}
    onclose={() => (showPreview = false)}
  />
{/if}

<style>
  .page {
    padding: 32px;
    max-width: 1000px;
    margin: 0 auto;
  }
  .crumbs {
    display: flex;
    gap: 8px;
    font-size: var(--text-sm);
    color: var(--color-text-muted);
  }
  h1 {
    font-size: var(--text-title);
    margin: 6px 0 24px;
  }
  form {
    display: grid;
    gap: 18px;
  }
  .row3 {
    display: grid;
    grid-template-columns: 1.1fr 1.2fr 1fr;
    gap: 16px;
    align-items: start;
  }
  label,
  .group {
    display: grid;
    gap: 6px;
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  input,
  select,
  textarea {
    font: inherit;
    color: var(--color-text);
    background: var(--color-surface-input);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    padding: 10px;
    width: 100%;
    box-sizing: border-box;
  }
  textarea {
    resize: vertical;
    font-family: var(--font-mono);
    font-size: var(--text-sm);
  }
  input:disabled {
    opacity: 0.6;
  }
  .iconrow {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .preview {
    width: 40px;
    height: 40px;
    flex-shrink: 0;
    border-radius: var(--radius-sm);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-weight: 600;
    position: relative;
    overflow: hidden;
  }
  .preview img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  small {
    color: var(--color-text-subtle);
    font-size: var(--text-xs);
  }
  .fielderror {
    color: var(--color-danger);
  }
  .error {
    color: var(--color-danger);
    margin: 0;
  }
  .muted {
    color: var(--color-text-muted);
  }
  .checks {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
  }
  .checks li {
    font-size: var(--text-sm);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-sm);
    padding: 8px 12px;
  }
  .checks li.error {
    border-color: var(--color-danger);
    color: var(--color-danger);
  }
  .checks li.warn {
    border-color: var(--color-warning-border);
    color: var(--color-warning);
  }
  .checks code {
    font-family: var(--font-mono);
    font-size: var(--text-xs);
    margin: 0 6px;
  }
  .detail {
    margin: 0;
    color: var(--color-text-muted);
    font-size: var(--text-xs);
  }
  .style {
    border: 0;
    padding: 0;
    margin: 0;
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 12px;
  }
  .style legend {
    color: var(--color-text-muted);
    font-size: var(--text-sm);
    padding: 0 0 6px;
  }
  .option {
    display: flex;
    gap: 10px;
    align-items: flex-start;
    padding: 12px;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-md);
    background: var(--color-surface-input);
    cursor: pointer;
  }
  .option.on {
    border-color: var(--color-accent-ring);
    background: var(--color-accent-soft);
  }
  .option input {
    width: 16px;
    height: 16px;
    margin-top: 2px;
    accent-color: var(--color-accent-ring);
    flex-shrink: 0;
  }
  .option span {
    display: grid;
    gap: 2px;
  }
  .option strong {
    color: var(--color-text);
  }
  .role {
    display: flex;
    align-items: center;
    gap: 8px;
    margin: 0;
    font-size: var(--text-xs);
    color: var(--color-text-muted);
  }
  .info {
    display: flex;
    gap: 10px;
    align-items: flex-start;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md);
    background: var(--color-surface);
    padding: 14px 16px;
    margin: 0;
    color: var(--color-text-secondary);
    font-size: var(--text-sm);
  }
  .check {
    color: var(--color-accent);
  }
  .info code {
    font-family: var(--font-mono);
    font-size: var(--text-xs);
  }
  .buttons {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  button {
    font: inherit;
    cursor: pointer;
    border-radius: var(--radius-sm);
    padding: 11px 16px;
    min-height: var(--tap-target);
    background: none;
    border: 1px solid var(--color-border-strong);
    color: var(--color-text);
  }
  button:disabled {
    opacity: 0.6;
    cursor: default;
  }
  .primary {
    background: var(--color-accent);
    color: var(--color-on-accent);
    border: 0;
    font-weight: 600;
  }
  .cancel {
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  .done {
    display: grid;
    gap: 10px;
    border: 1px solid var(--color-accent-soft);
    border-radius: var(--radius-md);
    background: var(--color-surface);
    padding: 20px;
  }
  .done h2 {
    margin: 0;
    font-size: var(--text-lg);
  }
  .state {
    margin: 0;
    color: var(--color-warning);
    font-size: var(--text-sm);
  }
  .state.ready {
    color: var(--color-success);
  }
  .state.failed {
    color: var(--color-danger);
  }
  .back {
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  .chat-btn {
    display: inline-flex;
    align-items: center;
    min-height: var(--tap-target);
    padding: 0 16px;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    color: var(--color-text);
    text-decoration: none;
    font-size: var(--text-sm);
    white-space: nowrap;
  }
  .chat-btn:hover {
    border-color: var(--color-accent);
    background: var(--color-surface-hover);
  }
  @media (max-width: 700px) {
    .page {
      padding: 20px;
    }
    .row3,
    .style {
      grid-template-columns: 1fr;
    }
    .buttons {
      flex-wrap: wrap;
    }
    .buttons button {
      flex: 1;
    }
  }
</style>
