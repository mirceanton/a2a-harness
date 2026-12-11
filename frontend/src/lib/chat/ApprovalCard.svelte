<script lang="ts">
  import {
    ApprovalKind,
    ApprovalState,
    type Approval,
  } from "../gen/harness/v1/common_pb";
  import AgentAvatar from "./AgentAvatar.svelte";
  import InlineMarkdown from "./InlineMarkdown.svelte";
  import { compactArgs } from "./format";

  /**
   * Placeholder for the approval card: it shows what is waiting and who asks, but the actions do nothing
   * yet. T21 makes Approve, View diff and Reject work.
   */
  let { approval }: { approval: Approval } = $props();
  const pending = $derived(approval.state === ApprovalState.PENDING);
  const label = $derived(
    {
      [ApprovalState.APPROVED]: "approved",
      [ApprovalState.REJECTED]: "rejected",
      [ApprovalState.EXPIRED]: "expired",
      [ApprovalState.CANCELED]: "canceled",
    }[approval.state as number] ?? "input-required",
  );
  const heading = $derived(
    approval.kind === ApprovalKind.ASK_USER
      ? "Question"
      : pending
        ? "Approval needed"
        : "Approval",
  );
</script>

<section class="approval" class:done={!pending} aria-label="Approval request">
  <div class="top">
    <span class="who">
      <AgentAvatar name={approval.agentName || "agent"} size={20} />
      {heading} · {approval.agentName}
    </span>
    <span class="state">{label}</span>
  </div>
  <div class="body">
    {#if approval.kind === ApprovalKind.ASK_USER}
      {approval.title}
    {:else if approval.tools.length > 0}
      {#each approval.tools as tool (tool.id)}
        <div>
          Run <span class="mono">{tool.name}</span>
          {#if tool.args}<span class="mono">{compactArgs(tool.args)}</span>{/if}
        </div>
      {/each}
    {:else}
      <InlineMarkdown text={approval.description || approval.title} />
    {/if}
  </div>
  {#if pending}
    <div class="actions">
      <button type="button" class="approve" disabled>Approve</button>
      <button type="button" class="diff" disabled>View diff</button>
      <button type="button" class="reject" disabled>Reject</button>
    </div>
  {/if}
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
  }
  .approval.done {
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
  .state {
    color: var(--color-text-nav);
  }
  .body {
    font-size: var(--text-base);
    line-height: 1.5;
    overflow-wrap: anywhere;
  }
  .body .mono {
    font-size: var(--text-xs);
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
    cursor: default;
    opacity: 1;
  }
  .approve {
    background: var(--color-warning);
    color: var(--color-on-warning);
    border: 0;
    padding: 0 var(--space-4);
    font-weight: 600;
  }
  .diff {
    background: transparent;
    color: var(--color-text);
    border: 1px solid var(--color-border-hover);
    padding: 0 var(--space-4);
    font-weight: 500;
  }
  .reject {
    background: transparent;
    color: var(--color-text-nav);
    border: 0;
    padding: 0 var(--space-3);
    font-weight: 500;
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
    .approve,
    .diff,
    .reject {
      min-height: var(--tap-target);
    }
    .reject {
      border: 1px solid var(--color-border-strong);
    }
  }
</style>
