<!-- Empty page body for screens whose content a later task owns (see docs/tasks.md). -->
<script lang="ts">
  let { title, subtitle = "" }: { title: string; subtitle?: string } = $props();
</script>

<svelte:head><title>{title}</title></svelte:head>
<div class="page">
  <h1>{title}</h1>
  {#if subtitle}<p>{subtitle}</p>{/if}
</div>

<style>
  .page {
    padding: var(--space-6) 28px;
  }
  h1 {
    margin: 0;
    font-size: 24px;
    font-weight: 600;
  }
  p {
    margin: 4px 0 0;
    color: var(--color-text-muted);
  }
  @media (max-width: 1023.98px) {
    .page {
      padding: var(--space-6) var(--space-4);
    }
  }
</style>
