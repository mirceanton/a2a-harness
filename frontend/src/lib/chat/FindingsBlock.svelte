<script lang="ts">
  import AgentAvatar from "./AgentAvatar.svelte";
  import InlineMarkdown from "./InlineMarkdown.svelte";
  import type { Finding } from "./store.svelte";

  let { findings }: { findings: Finding[] } = $props();
</script>

<ul class="findings" aria-label="Findings from the team">
  {#each findings as f, i (i)}
    <li>
      <span class="who">
        <AgentAvatar name={f.agentName} size={20} />{f.agentName}
      </span>
      <span class="text"><InlineMarkdown text={f.text} /></span>
    </li>
  {/each}
</ul>

<style>
  .findings {
    list-style: none;
    margin: 0;
    padding: 0;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md);
    overflow: hidden;
  }
  li {
    display: flex;
    gap: 10px;
    padding: 10px 14px;
    font-size: var(--text-sm);
  }
  li + li {
    border-top: 1px solid var(--color-border);
  }
  .who {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    font-weight: 600;
    min-width: 140px;
    flex-shrink: 0;
  }
  .text {
    color: var(--color-text-secondary);
    min-width: 0;
    overflow-wrap: anywhere;
  }
  @media (max-width: 560px) {
    li {
      flex-direction: column;
      gap: 4px;
    }
  }
</style>
