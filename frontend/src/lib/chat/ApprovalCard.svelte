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
  /** Agents often repeat the questions in the hint; don't show it twice. */
  const redundantDescription = $derived(
    approval.kind === ApprovalKind.ASK_USER &&
      approval.description ===
        approval.questions.map((q) => q.question).join("; "),
  );
  const isAnswered = (i: number) => !!answers[i]?.some((v) => v.trim());
  const answeredCount = $derived(
    approval.questions.filter((_, i) => isAnswered(i)).length,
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
  {#if approval.description && !redundantDescription}<p class="description">
      {approval.description}
    </p>{/if}
  {#if !pending && approval.decisionReason}<small class="decision">
      {approval.decisionReason}
    </small>{/if}
  {#if approval.kind === ApprovalKind.ASK_USER}
    {#if pending}
      <div class="questions">
        {#each approval.questions as question, i (i)}
          <div class="qblock">
            <fieldset class="question" disabled={busy || adminOnly}>
              <legend>
                <span
                  class="step"
                  class:answered={isAnswered(i)}
                  aria-hidden="true"
                >
                  {isAnswered(i) ? "✓" : i + 1}
                </span>
                <span>{question.question}</span>
              </legend>
              {#if question.multiple}<p class="hint">
                  Select all that apply
                </p>{/if}
              {#if question.choices.length}
                <div class="options">
                  {#each question.choices as choice (choice)}
                    <label class="option" class:square={question.multiple}>
                      <input
                        type={question.multiple ? "checkbox" : "radio"}
                        name={`question-${approval.id}-${i}`}
                        value={choice}
                        checked={answers[i]?.includes(choice) ?? false}
                        onchange={(e) =>
                          setAnswer(
                            i,
                            choice,
                            question.multiple,
                            e.currentTarget.checked,
                          )}
                      />
                      <span class="mark" aria-hidden="true"></span>
                      <span class="option-text">{choice}</span>
                    </label>
                  {/each}
                </div>
              {:else}<input
                  class="free"
                  aria-label={question.question}
                  type="text"
                  placeholder="Type your answer…"
                  value={answers[i]?.[0] ?? ""}
                  oninput={(e) =>
                    setAnswer(i, e.currentTarget.value, false, true)}
                />{/if}
            </fieldset>
          </div>
        {/each}
      </div>
    {:else}
      <div class="settled">
        {#each approval.questions as question, i (i)}
          <div>
            <p class="settled-q">{question.question}</p>
            {#each answers[i] ?? [] as value (value)}
              <p class="settled-a">
                <span class="tick" aria-hidden="true">✓</span>{value}
              </p>
            {/each}
          </div>
        {/each}
      </div>
    {/if}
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
  {#if pending}<div
      class="actions"
      class:submit={approval.kind === ApprovalKind.ASK_USER && !adminOnly}
    >
      {#if adminOnly}<button
          class="reject"
          disabled={busy || !approval.id}
          onclick={() => act("cancel")}
        >
          Cancel
        </button>
      {:else if approval.kind === ApprovalKind.ASK_USER}
        {#if approval.questions.length > 1}<span
            class="progress"
            aria-live="polite"
          >
            {answeredCount} of {approval.questions.length} answered
          </span>{/if}
        <button
          class="approve"
          disabled={busy ||
            !approval.id ||
            answeredCount < approval.questions.length}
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
  .description {
    color: var(--color-text-secondary);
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

  /* ---- Questions (ask_user) ---- */
  .questions {
    display: flex;
    flex-direction: column;
    gap: var(--space-4);
  }
  .question {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    border: 0;
    padding: 0;
    margin: 0;
    min-width: 0;
  }
  .qblock + .qblock {
    border-top: 1px solid var(--color-warning-border);
    padding-top: var(--space-4);
  }
  .question legend {
    display: flex;
    align-items: flex-start;
    gap: var(--space-2);
    padding: 0;
    margin-bottom: var(--space-1);
    font-size: var(--text-md);
    font-weight: 650;
    line-height: 1.35;
  }
  .step {
    flex: none;
    width: 22px;
    height: 22px;
    margin-top: 1px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border-radius: 50%;
    background: var(--color-warning-border);
    color: var(--color-warning);
    font-size: var(--text-xs);
    font-weight: 700;
  }
  .step.answered {
    background: color-mix(
      in srgb,
      var(--color-success) 22%,
      var(--color-surface)
    );
    color: var(--color-success);
  }
  .hint {
    font-size: var(--text-xs);
    color: var(--color-text-muted);
  }
  .options {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
  }
  /* The whole row is the tap target; the native input stays for keyboard
     and screen-reader semantics but is painted by .mark instead. */
  .option {
    position: relative;
    display: flex;
    align-items: flex-start;
    gap: 10px;
    min-height: 44px;
    padding: 10px 12px;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-md);
    background: var(--color-surface-input);
    cursor: pointer;
    transition:
      border-color 0.12s ease,
      background 0.12s ease;
  }
  .option:hover {
    border-color: var(--color-border-hover);
    background: var(--color-surface-hover);
  }
  .option input {
    position: absolute;
    opacity: 0;
    pointer-events: none;
  }
  .option:has(input:focus-visible) {
    box-shadow: var(--shadow-focus);
  }
  .option:has(input:checked) {
    border-color: var(--color-accent);
    background: var(--color-accent-soft);
  }
  .option-text {
    font-size: var(--text-base);
    line-height: 1.45;
  }
  .mark {
    flex: none;
    width: 20px;
    height: 20px;
    margin-top: 1px;
    display: grid;
    place-items: center;
    border: 2px solid var(--color-border-hover);
    border-radius: var(--radius-pill);
    background: var(--color-surface-input);
    transition:
      border-color 0.12s ease,
      background 0.12s ease;
  }
  .square .mark {
    border-radius: var(--radius-xs);
  }
  .option:has(input:checked) .mark {
    border-color: var(--color-accent);
  }
  .option:not(.square):has(input:checked) .mark::after {
    content: "";
    width: 10px;
    height: 10px;
    border-radius: 50%;
    background: var(--color-accent);
  }
  .square:has(input:checked) .mark {
    background: var(--color-accent);
  }
  .square:has(input:checked) .mark::after {
    content: "";
    width: 5px;
    height: 9px;
    margin-top: -2px;
    border: solid var(--color-on-accent);
    border-width: 0 2px 2px 0;
    transform: rotate(45deg);
  }
  fieldset:disabled .option {
    cursor: default;
  }
  fieldset:disabled .option:not(:has(input:checked)) {
    opacity: 0.65;
  }
  fieldset:disabled .option:not(:has(input:checked)):hover {
    border-color: var(--color-border-strong);
    background: var(--color-surface-input);
  }
  .free {
    min-height: var(--tap-target);
  }
  input[type="text"],
  textarea {
    background: var(--color-surface);
    color: var(--color-text);
    border: 1px solid var(--color-border-hover);
    border-radius: var(--radius-sm);
    padding: var(--space-2) var(--space-3);
    width: 100%;
    box-sizing: border-box;
  }
  .submit {
    align-items: center;
    justify-content: flex-end;
  }
  .progress {
    margin-right: auto;
    font-size: var(--text-sm);
    color: var(--color-text-muted);
  }

  /* Decided ask_user cards collapse to the answers that were given. */
  .settled {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
  }
  .settled-q {
    font-size: var(--text-sm);
    color: var(--color-text-muted);
  }
  .settled-a {
    display: flex;
    align-items: baseline;
    gap: var(--space-2);
    margin-top: 4px;
    font-size: var(--text-base);
    font-weight: 550;
  }
  .tick {
    color: var(--color-success);
    font-weight: 700;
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
    .submit .progress {
      grid-column: 1 / -1;
      text-align: center;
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
