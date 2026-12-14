<script lang="ts">
  import type { Attachment } from "../gen/harness/v1/common_pb";
  import { available, type Selection } from "./preview";
  import { formatSize } from "./format";

  let {
    file,
    chatId = "",
    shareId,
    onpreview,
  }: {
    file: Attachment;
    chatId?: string;
    shareId?: string;
    onpreview: (selection: Selection) => void;
  } = $props();
  const enabled = $derived(available(file, chatId, shareId));
</script>

<button
  type="button"
  disabled={!enabled}
  aria-haspopup="dialog"
  onclick={(event) => onpreview({ file, opener: event.currentTarget })}
>
  <svg
    aria-hidden="true"
    width="16"
    height="16"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="1.75"
    stroke-linecap="round"
    stroke-linejoin="round"
  >
    <path d="M14 3H7a2 2 0 0 0-2 2v14a2 2 0 0 0 2 2h10a2 2 0 0 0 2-2V8z" /><path
      d="M14 3v5h5"
    />
  </svg>
  <bdi class="mono">{file.name}</bdi>
  <span>
    {file.expired
      ? "Expired"
      : enabled
        ? formatSize(Number(file.sizeBytes))
        : "Unavailable"}
  </span>
</button>

<style>
  button {
    display: inline-flex;
    align-items: center;
    gap: var(--space-2);
    width: fit-content;
    max-width: 100%;
    min-height: var(--tap-target);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-md);
    padding: var(--space-2) var(--space-3);
    font-size: var(--text-sm);
    color: var(--color-text-secondary);
    background: var(--color-surface);
  }
  button:enabled {
    cursor: pointer;
  }
  button:enabled:hover {
    background: var(--color-surface-active);
  }
  svg {
    flex: none;
  }
  bdi {
    font-size: var(--text-xs);
    overflow-wrap: anywhere;
  }
  span {
    color: var(--color-text-subtle);
  }
</style>
