<script lang="ts">
  import { page } from "$app/state";
</script>

<main style="padding: var(--space-6)">
  <h1>{page.status}</h1>
  <p>{page.error?.message}</p>
  <a href="/">Back to start</a>
</main>
