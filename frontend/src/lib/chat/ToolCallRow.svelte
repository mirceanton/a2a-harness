<script lang="ts">
  import { compactArgs, formatDuration, prettyJson, splitTool } from "./format";
  import type { ToolItem } from "./store.svelte";

  let { call, frozen = false }: { call: ToolItem; frozen?: boolean } = $props();
  const parts = $derived(splitTool(call.serverId, call.toolName));
  const args = $derived(compactArgs(call.args));
  const detail = $derived(
    [call.summary, formatDuration(call.durationMs)].filter(Boolean).join(" · "),
  );
</script>

<details class="tool" class:failed={!!call.error}>
  <summary>
    <span class="chev" aria-hidden="true"></span>
    {#if parts.server}<span class="server mono">{parts.server}</span> ·
    {/if}
    <span>{parts.tool}</span>
    {#if args}<span class="args mono">{args}</span>{/if}
    {#if !call.done}<span class="running">
        {frozen ? "In progress at share time" : "running…"}
      </span>{/if}
  </summary>
  <div class="body">
    {#if detail}<div class="mono detail">{detail}</div>{/if}
    {#if call.error}<div class="error">{call.error}</div>{/if}
    {#if call.args !== undefined}
      <div class="label">Arguments</div>
      <pre class="mono">{prettyJson(call.args)}</pre>
    {/if}
    {#if call.result !== undefined}
      <div class="label">Result</div>
      <pre class="mono">{prettyJson(call.result)}</pre>
    {/if}
  </div>
</details>

<style>
  .tool {
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md);
    padding: 10px 14px;
    font-size: var(--text-sm);
    color: var(--color-text-nav);
  }
  .tool.failed {
    border-color: var(--color-warning-border);
  }
  summary {
    cursor: pointer;
    list-style: none;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }
  summary::-webkit-details-marker {
    display: none;
  }
  .chev {
    width: 0;
    height: 0;
    border-left: 6px solid currentColor;
    border-top: 4px solid transparent;
    border-bottom: 4px solid transparent;
    margin-right: 4px;
    transition: transform 0.1s;
  }
  details[open] .chev {
    transform: rotate(90deg);
  }
  .server {
    font-size: var(--text-xs);
    color: var(--color-accent);
  }
  .args {
    font-size: var(--text-xs);
    color: var(--color-text-secondary);
  }
  .running {
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
  }
  .body {
    margin-top: var(--space-2);
    color: var(--color-text-muted);
  }
  .detail {
    font-size: var(--text-xs);
  }
  .label {
    margin-top: var(--space-2);
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
  }
  .error {
    margin-top: 6px;
    font-size: var(--text-xs);
    color: var(--color-danger);
  }
  pre {
    margin: 4px 0 0;
    padding: 8px 10px;
    border-radius: var(--radius-xs);
    background: var(--color-surface);
    font-size: var(--text-xs);
    overflow-x: auto;
    white-space: pre-wrap;
    word-break: break-word;
  }
</style>
