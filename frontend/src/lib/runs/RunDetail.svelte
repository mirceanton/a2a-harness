<!--
  Run detail, shared by /runs/[id], /automations/[id]/runs/[runId] and
  /inbox/runs/[id]. Summary, activity and a read-only transcript derived from
  the run's chat (GetChat), plus retry on failed runs: a new run through the
  automation's current settings, confirmed first when the previous run called
  tools that look mutating.
-->
<script lang="ts">
  import { goto } from "$app/navigation";
  import { SvelteSet } from "svelte/reactivity";
  import { approvals } from "#lib/approvals/client.ts";
  import { automations, automationError } from "#lib/automations/client.ts";
  import AgentAvatar from "#lib/chat/AgentAvatar.svelte";
  import FindingsBlock from "#lib/chat/FindingsBlock.svelte";
  import Markdown from "#lib/chat/Markdown.svelte";
  import ToolCallRow from "#lib/chat/ToolCallRow.svelte";
  import { ChatStore } from "#lib/chat/store.svelte.ts";
  import { clients } from "#lib/api/clients.ts";
  import {
    ApprovalState,
    TaskState,
    type Run,
  } from "#lib/gen/harness/v1/common_pb.ts";
  import Icon from "#lib/layout/Icon.svelte";
  import { looksMutating } from "../../routes/agents/client.ts";
  import { runActivity, type ActivityEntry } from "./activity.ts";
  import {
    formatRunDuration,
    runDate,
    runStateClass,
    runStateLabel,
  } from "./client.ts";

  let {
    run,
    backHref,
    backTitle,
    base = "runs",
    showAutomationLink = true,
  }: {
    run: Run;
    backHref: string;
    backTitle: string;
    /** Route prefix used to open the retry's new run in the same scope. */
    base?: string;
    /** Hidden when already inside the automation's own scope. */
    showAutomationLink?: boolean;
  } = $props();

  const store = new ChatStore();
  let activity = $state<ActivityEntry[]>([]);
  let transcriptState = $state<"loading" | "ready" | "error">("loading");
  let hasPendingApproval = $state(false);
  let retrying = $state(false);
  let retryConfirm = $state(false);
  let retryError = $state("");
  let transcriptEl = $state<HTMLElement>();

  const agentName = $derived(run.target?.name ?? "Agent");
  const lead = $derived(
    [
      runDate(run),
      run.triggerDescription,
      agentName,
      run.activeSeconds > 0n
        ? `${formatRunDuration(Number(run.activeSeconds))} active`
        : "",
    ]
      .filter(Boolean)
      .join(" · "),
  );
  const summary = $derived.by(() => {
    const last = store.items.filter((i) => i.kind === "agent").at(-1);
    return last?.text || "No summary available for this run.";
  });
  const mutatingTools = $derived.by(() => {
    const names = new SvelteSet<string>();
    for (const item of store.items)
      if (item.kind === "tool" && looksMutating(item.toolName))
        names.add(item.toolName);
    return [...names];
  });

  $effect(() => {
    const ac = new AbortController();
    transcriptState = "loading";
    hasPendingApproval = false;
    clients.chat
      .getChat({ chatId: run.chatId }, { signal: ac.signal })
      .then((snapshot) => {
        store.load(snapshot);
        activity = runActivity(snapshot.events);
        transcriptState = "ready";
      })
      .catch(() => {
        if (!ac.signal.aborted) transcriptState = "error";
      });
    approvals
      .list(run.chatId)
      .then((page) => {
        hasPendingApproval = page.approvals.some(
          (a) => a.state === ApprovalState.PENDING,
        );
      })
      .catch(() => {});
    return () => ac.abort();
  });

  /** Open a <dialog> as a modal: native focus handling and Esc to close. */
  function modal(node: HTMLDialogElement) {
    node.showModal();
  }

  function viewTranscript() {
    transcriptEl?.scrollIntoView({ behavior: "smooth", block: "start" });
    transcriptEl?.focus();
  }

  function requestRetry() {
    retryError = "";
    if (mutatingTools.length) retryConfirm = true;
    else void retry();
  }

  async function retry() {
    retryError = "";
    retrying = true;
    try {
      const fresh = (await automations.test(run.automationId)).run;
      retryConfirm = false;
      if (fresh) await goto(`/${base}/${fresh.id}`);
    } catch (e) {
      retryError = automationError(e);
    } finally {
      retrying = false;
    }
  }
</script>

<svelte:head><title>Run details</title></svelte:head>

<div class="page">
  <a class="back-link" href={backHref}>
    <Icon name="left" size={15} /> Back to {backTitle}
  </a>
  <header class="page-heading">
    <div>
      <p class="eyebrow">Automation run</p>
      <h1 class="page-title">{run.title || "Run"}</h1>
      <p class="lead">{lead}</p>
    </div>
    <div class="heading-actions">
      {#if showAutomationLink}
        <a class="button" href="/automations/{run.automationId}">
          View automation <Icon name="arrow" size={15} />
        </a>
      {/if}
      <button type="button" class="button" onclick={viewTranscript}>
        <Icon name="chat" size={16} /> View transcript
      </button>
      {#if run.state === TaskState.FAILED}
        <button
          type="button"
          class="button primary"
          disabled={retrying}
          onclick={requestRetry}
        >
          {retrying ? "Starting…" : "Retry run"}
        </button>
      {/if}
    </div>
  </header>
  {#if retryError && !retryConfirm}
    <p class="error" role="alert">{retryError}</p>
  {/if}

  <section class="detail-block">
    <div class="section-title">
      <h2>Run summary</h2>
      <span class="tag state {runStateClass(run.state)}">
        {runStateLabel(run.state)}
      </span>
    </div>
    <p class="muted summary">{summary}</p>
    {#if run.error}<p class="error" role="alert">{run.error}</p>{/if}
    {#if hasPendingApproval}
      <a class="button run-review" href="/inbox">
        Review request in Inbox <Icon name="arrow" size={15} />
      </a>
    {/if}
  </section>

  <section class="history-section">
    <div class="section-title"><h2>Activity</h2></div>
    {#if activity.length}
      <ol class="run-events">
        {#each activity as entry, i (i)}
          <li>
            <time>{entry.time}</time>
            <div>
              <h3>{entry.title}</h3>
              {#if entry.detail}<p>{entry.detail}</p>{/if}
            </div>
          </li>
        {/each}
      </ol>
    {:else}
      <p class="empty">
        {transcriptState === "loading"
          ? "Loading activity…"
          : "No activity recorded for this run."}
      </p>
    {/if}
  </section>

  <section
    bind:this={transcriptEl}
    class="history-section run-transcript"
    id="run-transcript"
    aria-labelledby="run-transcript-title"
    tabindex="-1"
  >
    <div class="section-title">
      <h2 id="run-transcript-title">Agent transcript</h2>
      <span class="tag">Read-only</span>
    </div>
    {#if transcriptState === "loading"}
      <p class="muted">Loading transcript…</p>
    {:else if transcriptState === "error"}
      <p class="empty">The transcript for this run is no longer available.</p>
    {:else}
      <div class="transcript">
        {#each store.items as item (item.id)}
          {#if item.kind === "user"}
            <article class="message automation">
              <div class="speaker">
                <span class="avatar automation-avatar">
                  <Icon name="clock" size={15} />
                </span>
                Automation prompt
              </div>
              <Markdown text={item.text} />
            </article>
          {:else if item.kind === "agent"}
            <article class="message agent">
              <div class="speaker">
                <AgentAvatar name={item.agentName || agentName} size={22} />
                {item.agentName || agentName}
              </div>
              <Markdown text={item.text} />
            </article>
          {:else if item.kind === "tool"}
            <ToolCallRow call={item} frozen />
          {:else if item.kind === "findings"}
            <FindingsBlock findings={item.findings} />
          {:else if item.kind === "approval"}
            <p class="approval-note">
              <span class="tag state waiting">Waiting</span>
              {item.approval.description || item.approval.title}
              {#if item.approval.state === ApprovalState.PENDING}
                <a href="/inbox">Review in Inbox</a>
              {/if}
            </p>
          {:else if item.kind === "notice"}
            <p class="muted">{item.message}</p>
          {/if}
        {:else}
          <p class="empty">This run has no transcript yet.</p>
        {/each}
      </div>
    {/if}
  </section>
</div>

{#if retryConfirm}
  <dialog
    class="form-dialog"
    aria-label="Retry run"
    use:modal
    onclose={() => (retryConfirm = false)}
  >
    <h2>Retry this run?</h2>
    <p>
      The previous run called tools that can change things outside the app:
      <code>{mutatingTools.join(", ")}</code>. Retrying starts a new run with
      the automation's current settings and may repeat those actions.
    </p>
    {#if retryError}<p class="error" role="alert">{retryError}</p>{/if}
    <div class="dialog-actions">
      <button
        type="button"
        class="button"
        onclick={() => (retryConfirm = false)}
      >
        Cancel
      </button>
      <button
        type="button"
        class="button primary"
        disabled={retrying}
        onclick={() => void retry()}
      >
        {retrying ? "Starting…" : "Retry run"}
      </button>
    </div>
  </dialog>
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
  .summary {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    margin: 6px 0 0;
  }
  .run-review {
    margin-top: 12px;
  }
  .run-events {
    list-style: none;
    margin: 0;
    padding: 0;
    border: 1px solid var(--color-border);
    border-radius: 9px;
    background: var(--color-surface-input);
  }
  .run-events li {
    display: grid;
    grid-template-columns: 58px minmax(0, 1fr);
    gap: 10px;
    padding: var(--unit);
  }
  .run-events li + li {
    border-top: 1px solid var(--color-border);
  }
  .run-events time,
  .run-events p {
    color: var(--color-text-muted);
  }
  .run-events h3 {
    font-size: var(--text-sm);
    margin: 0;
  }
  .run-events p {
    margin: 3px 0 0;
    font-size: var(--text-sm);
  }
  .run-transcript {
    scroll-margin-top: 16px;
  }
  .transcript {
    display: grid;
    gap: var(--unit);
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    border-radius: 10px;
    padding: var(--unit);
  }
  .message {
    width: min(100%, 670px);
    min-width: 0;
  }
  .message.automation {
    margin-left: auto;
    padding: 13px 16px;
    border: 1px solid var(--color-border);
    background: var(--color-surface-input);
    border-radius: 10px;
  }
  .message.agent {
    padding: 0 16px;
  }
  .speaker {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: var(--text-xs);
    color: var(--color-text-muted);
    font-weight: 700;
  }
  .avatar {
    display: inline-grid;
    place-items: center;
    width: 27px;
    height: 27px;
    border-radius: 50%;
    flex: none;
  }
  .automation-avatar {
    color: var(--color-accent);
    background: color-mix(
      in srgb,
      var(--color-accent) 12%,
      var(--color-surface-input)
    );
  }
  .approval-note {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    color: var(--color-text-muted);
    font-size: var(--text-sm);
    margin: 0;
  }
  .approval-note a {
    color: var(--color-accent);
  }
</style>
