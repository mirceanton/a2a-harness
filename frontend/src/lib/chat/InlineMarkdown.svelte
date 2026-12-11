<script lang="ts">
  import { renderInline } from "./markdown";

  let { text }: { text: string } = $props();
  // renderInline sanitises with DOMPurify against a fixed allowlist; see markdown.ts.
  const html = $derived(renderInline(text));
</script>

<!-- eslint-disable-next-line svelte/no-at-html-tags -->
<span class="inline">{@html html}</span>

<style>
  .inline :global(code) {
    font-family: var(--font-mono);
    font-size: var(--text-xs);
  }
</style>
