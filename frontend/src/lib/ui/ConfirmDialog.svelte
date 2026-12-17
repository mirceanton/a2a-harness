<!--
  The one confirmation dialog, for anything that would otherwise call
  window.confirm(). Render it while the question is open:

    {#if deleting}
      <ConfirmDialog
        title="Delete Nightly backup?"
        message="The automation and its run history are removed. This can’t be undone."
        confirmLabel="Delete automation"
        busyLabel="Deleting…"
        destructive
        {busy}
        error={deleteError}
        onconfirm={remove}
        oncancel={() => (deleting = false)}
      />
    {/if}

  It opens as a native modal <dialog> (focus trap, Esc closes and calls
  oncancel). The caller owns busy/error and closes it by unmounting.
-->
<script lang="ts">
  import type { Snippet } from "svelte";
  import Button from "./Button.svelte";

  interface Props {
    title: string;
    /** Plain message; pass children instead for rich content. */
    message?: string;
    children?: Snippet;
    confirmLabel?: string;
    /** Label while busy, e.g. "Deleting…". */
    busyLabel?: string;
    cancelLabel?: string;
    /** Red confirm button for actions that destroy or revoke something. */
    destructive?: boolean;
    busy?: boolean;
    error?: string;
    onconfirm: () => void | Promise<void>;
    oncancel: () => void;
  }

  let {
    title,
    message,
    children,
    confirmLabel = "Confirm",
    busyLabel,
    cancelLabel = "Cancel",
    destructive = false,
    busy = false,
    error = "",
    onconfirm,
    oncancel,
  }: Props = $props();

  const heading = $props.id();

  function open(node: HTMLDialogElement) {
    if (!node.open) node.showModal();
  }
</script>

<dialog
  class="form-dialog confirm-dialog"
  aria-labelledby={heading}
  use:open
  oncancel={(e) => {
    e.preventDefault();
    if (!busy) oncancel();
  }}
>
  <h2 id={heading}>{title}</h2>
  {#if children}
    <div class="body">{@render children()}</div>
  {:else if message}
    <p>{message}</p>
  {/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  <div class="dialog-actions">
    <Button disabled={busy} onclick={oncancel}>{cancelLabel}</Button>
    <Button
      variant={destructive ? "destructive" : "primary"}
      disabled={busy}
      onclick={() => void onconfirm()}
    >
      {busy && busyLabel ? busyLabel : confirmLabel}
    </Button>
  </div>
</dialog>

<style>
  .confirm-dialog {
    width: min(460px, calc(100vw - 28px));
  }
  .body {
    margin: 8px 0 15px;
    color: var(--color-text-muted);
  }
  .error {
    color: var(--color-danger);
  }
</style>
