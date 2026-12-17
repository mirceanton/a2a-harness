<script lang="ts">
  import { page } from "$app/state";
  import Button from "#lib/ui/Button.svelte";
</script>

<main style="padding: var(--space-6)">
  <h1>{page.status}</h1>
  <p>{page.error?.message}</p>
  <Button href="/">Back to start</Button>
</main>
