<!--
  The one status indicator: a small pill with a coloured dot and a
  human-readable label. Use it for any state a user scans for (run state,
  agent readiness, automation active/paused, approval pending…). Counts and
  free-form labels stay as .tag.

  Tones
    neutral  idle, paused, archived, unknown
    success  succeeded, ready, active, approved
    warning  waiting, needs approval, pending review
    danger   failed, rejected, errored
    info     running, in progress
    accent   highlight that is not a state of health (e.g. "New")
-->
<script module lang="ts">
  export type Tone =
    "neutral" | "success" | "warning" | "danger" | "info" | "accent";
</script>

<script lang="ts">
  import type { Snippet } from "svelte";

  interface Props {
    tone?: Tone;
    /** Plain label; pass children instead for rich content. */
    label?: string;
    /** Pulse the dot for live states such as "Running". */
    live?: boolean;
    /** Hover text for extra detail ("Expires in 60 min"). */
    title?: string;
    children?: Snippet;
  }

  let {
    tone = "neutral",
    label,
    live = false,
    title,
    children,
  }: Props = $props();
</script>

<span class="status-badge {tone}" class:live {title}>
  <span class="dot" aria-hidden="true"></span>
  {#if children}{@render children()}{:else}{label}{/if}
</span>

<style>
  .status-badge {
    --tone: var(--color-text-muted);
    display: inline-flex;
    align-items: center;
    gap: 6px;
    width: fit-content;
    flex: none;
    padding: 1px 8px 1px 7px;
    min-height: 20px;
    border: 1px solid color-mix(in srgb, var(--tone) 32%, var(--color-border));
    border-radius: var(--radius-pill);
    background: color-mix(in srgb, var(--tone) 9%, transparent);
    color: var(--tone);
    font-size: var(--text-xs);
    font-weight: 550;
    line-height: 1.3;
    white-space: nowrap;
  }
  .dot {
    width: 6px;
    height: 6px;
    border-radius: 50%;
    background: currentColor;
    flex: none;
  }
  .success {
    --tone: var(--color-success);
  }
  .warning {
    --tone: var(--color-warning);
  }
  .danger {
    --tone: var(--color-danger);
  }
  .info {
    --tone: var(--color-info);
  }
  .accent {
    --tone: var(--color-accent);
  }
  .live .dot {
    animation: pulse 1.6s ease-in-out infinite;
  }
  @keyframes pulse {
    50% {
      opacity: 0.35;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .live .dot {
      animation: none;
    }
  }
</style>
