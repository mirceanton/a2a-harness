<script lang="ts">
  let {
    kind = "note",
    children,
  }: {
    kind?: "note" | "warning";
    children: import("svelte").Snippet;
  } = $props();

  const icons: Record<typeof kind, { viewBox: string; d: string }> = {
    note: {
      viewBox: "0 0 16 16",
      d: "M8 1.5a6.5 6.5 0 1 0 0 13 6.5 6.5 0 0 0 0-13zM8 4a.75.75 0 0 1 .75.75v3a.75.75 0 0 1-1.5 0v-3A.75.75 0 0 1 8 4zm0 7a1 1 0 1 1 0-2 1 1 0 0 1 0 2z",
    },
    warning: {
      viewBox: "0 0 16 16",
      d: "M8.22 1.62a.749.749 0 0 0-1.44 0l-5.5 13.5a.749.749 0 0 0 .72 1.38h11.5a.75.75 0 0 0 .72-1.38L8.22 1.62zM8 5.5a.75.75 0 0 1 .75.75v3a.75.75 0 0 1-1.5 0v-3A.75.75 0 0 1 8 5.5zm0 7a1 1 0 1 1 0-2 1 1 0 0 1 0 2z",
    },
  };
</script>

<div
  class="callout"
  class:warning={kind === "warning"}
  class:note={kind === "note"}
>
  <svg
    aria-hidden="true"
    width="16"
    height="16"
    viewBox={icons[kind].viewBox}
    fill="currentColor"
  >
    <path d={icons[kind].d} />
  </svg>
  <span class="body">{@render children()}</span>
</div>

<style>
  .callout {
    display: flex;
    align-items: flex-start;
    gap: 8px;
    padding: 10px 12px;
    border-radius: var(--radius-sm);
    font-size: var(--text-sm);
    line-height: 1.5;
  }
  .callout svg {
    flex-shrink: 0;
    margin-top: 1px;
  }
  .note {
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border);
    color: var(--color-text-muted);
  }
  .note svg {
    color: var(--color-accent);
    opacity: 0.8;
  }
  .warning {
    background: var(--color-warning-surface);
    border: 1px solid var(--color-warning-border);
    color: var(--color-warning);
  }
  .warning svg {
    color: var(--color-warning);
  }
  .body {
    min-width: 0;
  }
</style>
