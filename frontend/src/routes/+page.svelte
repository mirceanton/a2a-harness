<!-- Home / new chat. T14 owns the composer and target picker. -->
<script lang="ts">
  import { clients } from "$lib/api/clients";
  import { onMount } from "svelte";

  let firstName = $state("");
  onMount(async () => {
    const profile = await clients.profile.getProfile({});
    firstName = profile.displayName.split(" ")[0];
  });
</script>

<svelte:head><title>New chat</title></svelte:head>
<div class="home">
  <h1>How can I help{firstName ? `, ${firstName}` : ""}?</h1>
</div>

<style>
  .home {
    height: 100%;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: var(--space-6);
  }
  h1 {
    margin: 0;
    text-align: center;
    font-size: var(--text-title);
    font-weight: 600;
    line-height: 1.25;
  }
</style>
