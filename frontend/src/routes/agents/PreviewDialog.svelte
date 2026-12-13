<script lang="ts">
  import type {
    PreviewFile,
    ValidationMessage,
  } from "#lib/gen/harness/v1/agent_pb.ts";

  let {
    files,
    messages = [],
    deletedPaths = [],
    onclose,
  }: {
    files: PreviewFile[];
    messages?: ValidationMessage[];
    deletedPaths?: string[];
    onclose: () => void;
  } = $props();

  let active = $state(0);
  let copied = $state(false);
  let copyError = $state("");
  const file = $derived(files[active]);

  async function copy() {
    copyError = "";
    try {
      await navigator.clipboard.writeText(file?.yaml ?? "");
      copied = true;
      setTimeout(() => (copied = false), 1500);
    } catch {
      copyError = "Could not copy to clipboard.";
    }
  }

  function onkey(e: KeyboardEvent) {
    if (e.key === "Escape") onclose();
  }
</script>

<svelte:window onkeydown={onkey} />

<div class="scrim" onclick={onclose} role="presentation">
  <div
    class="dialog"
    role="dialog"
    aria-modal="true"
    aria-label="Preview YAML"
    tabindex="-1"
    onclick={(e) => e.stopPropagation()}
    onkeydown={(e) => e.stopPropagation()}
  >
    <header>
      <h2>Preview YAML</h2>
      <button type="button" onclick={onclose}>Close</button>
    </header>
    {#if messages.length}
      <ul class="checks" aria-label="Validation results">
        {#each messages as msg (msg.file + msg.message)}
          <li class={msg.severity === "ERROR" ? "error" : "warn"}>
            <strong>{msg.severity}</strong>
            {#if msg.file}<code>{msg.file}</code>{/if}
            {msg.message}
          </li>
        {/each}
      </ul>
    {/if}
    {#if deletedPaths.length}
      <div class="deleted">
        <h3>Removed by this change</h3>
        <ul>
          {#each deletedPaths as path (path)}
            <li class="mono">{path}</li>
          {/each}
        </ul>
      </div>
    {/if}
    <div class="body">
      <nav aria-label="Generated files">
        {#each files as f, i (f.path)}
          <button
            type="button"
            class="file mono"
            class:active={i === active}
            aria-current={i === active}
            onclick={() => {
              active = i;
              copied = false;
            }}
          >
            {f.path}
          </button>
        {/each}
      </nav>
      <section>
        <div class="bar">
          <span class="mono path">{file?.path}</span>
          <button type="button" onclick={copy}>
            {copied ? "Copied" : "Copy"}
          </button>
        </div>
        {#if copyError}<p class="error" role="alert">{copyError}</p>{/if}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <pre class="mono" tabindex="0">{file?.yaml}</pre>
      </section>
    </div>
    <p class="note">
      Read-only: these are the exact files the pull request will contain.
    </p>
  </div>
</div>

<style>
  .scrim {
    position: fixed;
    inset: 0;
    z-index: 80;
    background: var(--color-overlay);
    display: flex;
    align-items: center;
    justify-content: center;
    padding: 24px;
  }
  .dialog {
    display: flex;
    flex-direction: column;
    width: min(960px, 100%);
    max-height: min(720px, 100%);
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-lg);
    box-shadow: var(--shadow-modal);
    padding: 20px;
    gap: 14px;
  }
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }
  h2 {
    margin: 0;
    font-size: var(--text-lg);
  }
  header button,
  .bar button {
    background: none;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    color: var(--color-text);
    padding: 8px 12px;
    cursor: pointer;
  }
  .body {
    display: grid;
    grid-template-columns: 260px 1fr;
    gap: 14px;
    min-height: 0;
    flex: 1;
  }
  nav {
    display: flex;
    flex-direction: column;
    gap: 4px;
    overflow: auto;
  }
  .file {
    text-align: left;
    background: none;
    border: 0;
    border-radius: var(--radius-xs);
    color: var(--color-text-nav);
    font-size: var(--text-xs);
    padding: 8px 10px;
    cursor: pointer;
    overflow-wrap: anywhere;
  }
  .file.active {
    background: var(--color-surface-active);
    color: var(--color-text);
  }
  section {
    display: flex;
    flex-direction: column;
    min-width: 0;
    min-height: 0;
    gap: 8px;
  }
  .bar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }
  .path {
    font-size: var(--text-xs);
    color: var(--color-text-muted);
    overflow-wrap: anywhere;
  }
  pre {
    flex: 1;
    margin: 0;
    overflow: auto;
    background: var(--color-surface-input);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-sm);
    padding: 12px;
    font-size: var(--text-xs);
    line-height: 1.5;
    white-space: pre;
  }
  .note {
    margin: 0;
    color: var(--color-text-muted);
    font-size: var(--text-xs);
  }
  .checks {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 6px;
    max-height: 140px;
    overflow: auto;
  }
  .checks li {
    font-size: var(--text-sm);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-sm);
    padding: 8px 12px;
  }
  .checks li.error {
    border-color: var(--color-danger);
    color: var(--color-danger);
  }
  .checks li.warn {
    border-color: var(--color-warning-border);
    color: var(--color-warning);
  }
  .checks code {
    font-family: var(--font-mono);
    font-size: var(--text-xs);
    margin: 0 6px;
  }
  .deleted h3 {
    margin: 0 0 6px;
    font-size: var(--text-sm);
    color: var(--color-text-muted);
  }
  .deleted ul {
    list-style: none;
    margin: 0;
    padding: 0;
    display: grid;
    gap: 2px;
    max-height: 120px;
    overflow: auto;
  }
  .deleted li {
    font-size: var(--text-xs);
    color: var(--color-danger);
  }
  .error {
    margin: 0;
    color: var(--color-danger);
    font-size: var(--text-sm);
  }
  @media (max-width: 700px) {
    .scrim {
      padding: 0;
    }
    .dialog {
      width: 100%;
      height: 100%;
      max-height: none;
      border-radius: 0;
      border: 0;
    }
    .body {
      grid-template-columns: 1fr;
      grid-template-rows: auto 1fr;
    }
    nav {
      flex-direction: row;
      overflow-x: auto;
    }
    .file {
      white-space: nowrap;
    }
  }
</style>
