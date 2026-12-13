<script lang="ts">
  import { onMount } from "svelte";
  import { approvals, approvalError } from "#lib/approvals/client.ts";
  import {
    ApprovalKind,
    ApprovalState,
    type Approval,
  } from "../gen/harness/v1/common_pb";
  import AgentAvatar from "./AgentAvatar.svelte";
  let {
    approval,
    adminOnly = false,
    onchange,
  }: {
    approval: Approval;
    adminOnly?: boolean;
    onchange?: (approval: Approval) => void;
  } = $props();
  let busy = $state(false),
    error = $state(""),
    reason = $state(""),
    rejecting = $state(false),
    showArgs = $state(false),
    now = $state(Date.now());
  let answers = $state<string[][]>([]);
  const pending = $derived(approval.state === ApprovalState.PENDING);
  const stateLabel = $derived(
    (
      {
        [ApprovalState.PENDING]: "input-required",
        [ApprovalState.APPROVED]: "approved",
        [ApprovalState.REJECTED]: "rejected",
        [ApprovalState.EXPIRED]: "expired",
        [ApprovalState.CANCELED]: "cancelled",
      } as Record<number, string>
    )[approval.state] || "unknown",
  );
  const remaining = $derived(
    approval.expiresAt
      ? Math.max(
          0,
          Math.ceil((Number(approval.expiresAt.seconds) * 1000 - now) / 60000),
        )
      : undefined,
  );
  onMount(() => {
    const timer = setInterval(() => (now = Date.now()), 1000);
    return () => clearInterval(timer);
  });
  async function act(action: "approve" | "reject" | "answer" | "cancel") {
    busy = true;
    error = "";
    try {
      const result =
        action === "approve"
          ? await approvals.approve(approval.id)
          : action === "reject"
            ? await approvals.reject(approval.id, reason)
            : action === "answer"
              ? await approvals.answer(
                  approval.id,
                  approval.questions.map((_, i) => answers[i] || []),
                )
              : await approvals.cancel(approval.id);
      if (result) onchange?.(result);
    } catch (e) {
      error = approvalError(e);
      try {
        const latest = await approvals.get(approval.id);
        if (latest) onchange?.(latest);
      } catch {
        /* retain the error when lookup fails */
      }
    } finally {
      busy = false;
    }
  }
  function setAnswer(
    index: number,
    value: string,
    multiple: boolean,
    checked: boolean,
  ) {
    const next = [...(answers[index] || [])];
    answers[index] = multiple
      ? checked
        ? [...next, value]
        : next.filter((v) => v !== value)
      : [value];
  }
</script>

<section class="approval" class:done={!pending} aria-label="Approval request">
  <div class="top">
    <span class="who">
      <AgentAvatar name={approval.agentName || "agent"} size={20} />
      {pending ? "Approval needed" : "Approval"}{approval.agentName
        ? ` · ${approval.agentName}`
        : ""}
    </span><span class="state">{stateLabel}</span>
  </div>
  {#if adminOnly}<p>Owner: {approval.ownerDisplayName || "Unknown"}</p>{/if}
  {#if approval.description}<p>{approval.description}</p>{/if}
  {#if !pending && approval.decisionReason}<small class="decision">
      {approval.decisionReason}
    </small>{/if}
  {#if approval.kind === ApprovalKind.ASK_USER}
    {#each approval.questions as question, i (i)}
      <fieldset disabled={!pending || busy || adminOnly}>
        <legend>{question.question}</legend>
        {#if question.choices.length}
          {#each question.choices as choice (choice)}<label>
              <input
                type={question.multiple ? "checkbox" : "radio"}
                name={`question-${approval.id}-${i}`}
                value={choice}
                onchange={(e) =>
                  setAnswer(
                    i,
                    choice,
                    question.multiple,
                    e.currentTarget.checked,
                  )}
              />
              {choice}
            </label>{/each}
        {:else}<input
            aria-label={question.question}
            type="text"
            oninput={(e) => setAnswer(i, e.currentTarget.value, false, true)}
          />{/if}
      </fieldset>
    {/each}
  {:else}
    {#each approval.tools as tool (tool.id)}<div>
        Run <strong class="mono">{tool.name}</strong>
        {#if !adminOnly}<details>
            <summary>Arguments preview</summary>
            <pre>{JSON.stringify(tool.args ?? {}, null, 2)}</pre>
          </details>{/if}
      </div>{/each}
    {#if !approval.tools.length && !approval.description}<p>
        {approval.title}
      </p>{/if}
  {/if}
  {#if remaining !== undefined && pending}<small>
      Expires {remaining ? `in ${remaining} min` : "soon"}
    </small>{/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if rejecting && pending}<label>
      Reason (optional)<textarea bind:value={reason}></textarea>
    </label>{/if}
  {#if pending}<div class="actions">
      {#if adminOnly}<button
          class="reject"
          disabled={busy || !approval.id}
          onclick={() => act("cancel")}
        >
          Cancel
        </button>
      {:else if approval.kind === ApprovalKind.ASK_USER}<button
          class="approve"
          disabled={busy ||
            !approval.id ||
            approval.questions.some(
              (_, i) => !answers[i]?.some((v) => v.trim()),
            )}
          onclick={() => act("answer")}
        >
          Submit answer
        </button>
      {:else}<button
          class="approve"
          disabled={busy || !approval.id}
          onclick={() => act("approve")}
        >
          Approve
        </button><button class="diff" onclick={() => (showArgs = true)}>
          View diff
        </button><button
          class="reject"
          disabled={busy || !approval.id}
          onclick={() => (rejecting ? act("reject") : (rejecting = true))}
        >
          {rejecting ? "Confirm reject" : "Reject"}
        </button>{/if}
    </div>{/if}
  {#if showArgs}<div class="overlay" role="presentation">
      <div
        class="sheet"
        role="dialog"
        aria-modal="true"
        aria-label="Full arguments"
      >
        <h2>Full arguments</h2>
        <p>Arguments are the change preview; no separate diff is available.</p>
        {#each approval.tools as tool (tool.id)}<h3>{tool.name}</h3>
          <pre>{JSON.stringify(tool.args ?? {}, null, 2)}</pre>{/each}<button
          class="diff"
          onclick={() => (showArgs = false)}
        >
          Close
        </button>
      </div>
    </div>{/if}
</section>

<style>
  .approval {
    border: 1px solid var(--color-warning);
    background: var(--color-warning-surface);
    border-radius: var(--radius-lg);
    padding: 14px var(--space-4);
    display: flex;
    flex-direction: column;
    gap: 10px;
    overflow-wrap: anywhere;
  }
  .done {
    border-color: var(--color-warning-border);
  }
  .top {
    display: flex;
    justify-content: space-between;
    gap: var(--space-3);
    font-size: var(--text-sm);
  }
  .who {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    font-weight: 600;
    color: var(--color-warning);
  }
  .state,
  small {
    color: var(--color-text-nav);
  }
  p {
    margin: 0;
  }
  pre {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    font-size: var(--text-xs);
  }
  summary {
    cursor: pointer;
  }
  .actions {
    display: flex;
    gap: var(--space-2);
    flex-wrap: wrap;
  }
  button {
    min-height: 36px;
    border-radius: var(--radius-sm);
    font-size: var(--text-sm);
    cursor: pointer;
    padding: 0 var(--space-4);
  }
  @media (max-width: 1023.98px), (pointer: coarse) {
    button {
      min-height: var(--tap-target);
    }
  }
  button:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }
  .approve {
    background: var(--color-warning);
    color: var(--color-on-warning);
    border: 0;
    font-weight: 600;
  }
  .diff,
  .reject {
    background: transparent;
    color: var(--color-text);
    border: 1px solid var(--color-border-hover);
  }
  fieldset {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    border: 0;
    padding: 0;
  }
  input[type="text"],
  textarea {
    background: var(--color-surface);
    color: var(--color-text);
    border: 1px solid var(--color-border-hover);
    border-radius: var(--radius-sm);
    padding: var(--space-2);
    width: 100%;
    box-sizing: border-box;
  }
  .overlay {
    position: fixed;
    inset: 0;
    z-index: 100;
    background: rgba(0, 0, 0, 0.7);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: var(--space-4);
  }
  .sheet {
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-lg);
    padding: var(--space-4);
    max-width: 700px;
    width: 100%;
    max-height: 80vh;
    overflow: auto;
  }
  @media (max-width: 560px) {
    .state {
      display: none;
    }
    .actions {
      display: grid;
      grid-template-columns: 1fr 1fr;
    }
    .approve {
      grid-column: 1 / -1;
    }
    button {
      min-height: var(--tap-target);
    }
    .overlay {
      align-items: end;
      bottom: max(0px, calc(100dvh - var(--app-height, 100dvh)));
      padding-bottom: calc(var(--space-4) + var(--safe-bottom));
      padding-left: calc(var(--space-4) + env(safe-area-inset-left));
      padding-right: calc(var(--space-4) + env(safe-area-inset-right));
    }
    .sheet {
      max-height: 100%;
    }
  }
</style>
