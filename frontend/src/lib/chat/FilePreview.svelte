<script lang="ts">
  import { onMount } from "svelte";
  import Button from "#lib/ui/Button.svelte";
  import { loadPreview, type Selection } from "./preview";

  let { selection, onclose }: { selection: Selection; onclose: () => void } =
    $props();
  let dialog: HTMLDialogElement;
  let image = $state("");
  let text = $state<string>();
  let error = $state("");
  const failure =
    "Couldn’t load the preview. Try downloading the file instead.";

  function close() {
    dialog.close();
    selection.opener.focus();
    onclose();
  }

  onMount(() => {
    const narrow = window.matchMedia?.("(max-width: 1099px)");
    function show() {
      if (dialog.open) dialog.close();
      if (narrow?.matches) dialog.showModal();
      else dialog.show();
      dialog.querySelector<HTMLElement>("[data-close]")?.focus();
    }
    show();
    narrow?.addEventListener("change", show);
    const controller = new AbortController();
    const { signal } = controller;
    void loadPreview(selection.file, signal)
      .then((result) => {
        if (signal.aborted) return;
        if ("image" in result) image = URL.createObjectURL(result.image);
        else if ("text" in result) text = result.text;
        else error = result.error;
      })
      .catch(() => {
        if (!signal.aborted) error = failure;
      });
    return () => {
      narrow?.removeEventListener("change", show);
      controller.abort();
      if (image) URL.revokeObjectURL(image);
    };
  });
</script>

<svelte:window
  onkeydown={(e) => {
    if (
      e.key === "Escape" &&
      !e.defaultPrevented &&
      dialog.contains(document.activeElement)
    ) {
      e.preventDefault();
      close();
    }
  }}
/>
<dialog
  bind:this={dialog}
  aria-label={`Preview: ${selection.file.name}`}
  oncancel={close}
>
  <header>
    <strong><bdi>{selection.file.name}</bdi></strong>
    <Button
      size="sm"
      href={selection.file.downloadUrl}
      download={selection.file.name}
    >
      Download
    </Button>
    <Button size="sm" data-close onclick={close} aria-label="Close preview">
      Close
    </Button>
  </header>
  <!-- The scroll pane needs keyboard focus for Page Up/Down and arrow keys. -->
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <section aria-label="File contents" tabindex="0">
    {#if error}
      <p role="status">{error}</p>
    {:else if image}
      <img
        src={image}
        alt={selection.file.name}
        onerror={() => (error = failure)}
      />
    {:else if text !== undefined}
      <pre>{text || "This file is empty."}</pre>
    {:else}
      <p role="status">Loading preview…</p>
    {/if}
  </section>
</dialog>

<style>
  dialog {
    position: fixed;
    inset: 0 0 0 auto;
    margin: 0;
    box-sizing: border-box;
    width: min(38vw, 36rem);
    height: var(--app-height, 100dvh);
    max-height: none;
    max-width: none;
    padding: 0;
    border: none;
    border-left: 1px solid var(--color-border);
    color: var(--color-text);
    background: var(--color-surface);
  }
  dialog[open] {
    display: flex;
    flex-direction: column;
  }
  dialog:modal {
    width: 100%;
    border: 0;
  }
  header {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    padding: calc(var(--space-3) + env(safe-area-inset-top))
      calc(var(--space-4) + env(safe-area-inset-right)) var(--space-3)
      calc(var(--space-4) + env(safe-area-inset-left));
    border-bottom: 1px solid var(--color-border);
  }
  strong {
    flex: 1;
    min-width: 0;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  section {
    overflow: auto;
    overscroll-behavior: contain;
    flex: 1;
    padding: var(--space-4) calc(var(--space-4) + env(safe-area-inset-right))
      calc(var(--space-4) + var(--safe-bottom))
      calc(var(--space-4) + env(safe-area-inset-left));
  }
  pre {
    margin: 0;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
    font-size: var(--text-sm);
    line-height: 1.55;
  }
  img {
    max-width: 100%;
    height: auto;
  }
</style>
