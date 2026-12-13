<script lang="ts">
  import { page } from "$app/state";
  import SharedChat from "./SharedChat.svelte";
</script>

{#key page.params.id}
  <SharedChat shareId={page.params.id ?? ""} />
{/key}
