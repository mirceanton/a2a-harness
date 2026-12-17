<script lang="ts">
  import { renderMarkdown } from "./markdown";

  let { text }: { text: string } = $props();
  // renderMarkdown sanitises with DOMPurify against a fixed allowlist; see markdown.ts.
  const html = $derived(renderMarkdown(text));
</script>

<!-- eslint-disable-next-line svelte/no-at-html-tags -->
<div class="md">{@html html}</div>

<style>
  .md {
    font-size: var(--text-base);
    line-height: 1.6;
    color: var(--color-text-secondary);
    overflow-wrap: anywhere;
  }
  .md :global(> :first-child) {
    margin-top: 0;
  }
  .md :global(> :last-child) {
    margin-bottom: 0;
  }
  .md :global(p) {
    margin: 0 0 10px;
  }
  .md :global(ol),
  .md :global(ul) {
    margin: 0 0 10px;
    padding-left: 20px;
    line-height: 1.8;
  }
  .md :global(code) {
    font-family: var(--font-mono);
    font-size: 0.93em;
  }
  .md :global(pre) {
    margin: 0 0 10px;
    padding: 12px 14px;
    background: var(--color-surface);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md);
    overflow-x: auto;
  }
  .md :global(pre code) {
    font-size: var(--text-xs);
    line-height: 1.6;
  }
  .md :global(blockquote) {
    margin: 0 0 10px;
    padding-left: 12px;
    border-left: 2px solid var(--color-border-strong);
    color: var(--color-text-muted);
  }
  .md :global(table) {
    border-collapse: collapse;
    margin: 0 0 10px;
    font-size: var(--text-sm);
  }
  .md :global(th),
  .md :global(td) {
    border: 1px solid var(--color-border);
    padding: 6px 10px;
    text-align: left;
  }
  .md :global(h1),
  .md :global(h2),
  .md :global(h3),
  .md :global(h4) {
    font-size: var(--text-md);
    margin: 14px 0 6px;
  }
  .md :global(hr) {
    border: 0;
    border-top: 1px solid var(--color-border);
  }
  .md :global(img) {
    display: block;
    max-width: 100%;
    height: auto;
    margin: 0 0 10px;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md);
  }
</style>
