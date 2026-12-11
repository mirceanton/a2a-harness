<!-- Home / new chat. The composer and target picker (T15) are mounted here. -->
<script lang="ts">
  import Composer from "$lib/composer/Composer.svelte";
  import { clients } from "$lib/api/clients";
  import { onMount } from "svelte";
  import type { Target } from "$lib/gen/harness/v1/common_pb";
  import { goto } from "$app/navigation";

  let firstName = $state("");
  onMount(async () => {
    const profile = await clients.profile.getProfile({});
    firstName = profile.displayName.split(" ")[0];
  });

  async function onsubmit(msg: { text: string; target: Target }) {
    // T14 will route to /chat/{id} after creating the chat via API.
    // For now, navigate to a placeholder chat route.
    try {
      const resp = await clients.chat.createChat({ target: msg.target });
      await clients.chat.sendMessage({
        chatId: resp.chat!.id,
        parts: [{ content: { case: "text", value: msg.text } }],
        target: msg.target,
      });
      goto(`/chat/${resp.chat!.id}`);
    } catch {
      // In mock mode or without backend, navigate to a demo chat
      goto("/chat/c1");
    }
  }
</script>

<svelte:head><title>New chat</title></svelte:head>
<div class="home">
  <div class="home-content">
    <h1>How can I help{firstName ? `, ${firstName}` : ""}?</h1>
    <Composer mode="new" {onsubmit} />
  </div>
</div>

<style>
  .home {
    height: 100%;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: var(--space-6);
  }
  .home-content {
    width: 100%;
    max-width: 720px;
    display: flex;
    flex-direction: column;
    gap: 22px;
    margin-bottom: 220px;
  }
  h1 {
    margin: 0;
    text-align: center;
    font-size: 30px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
</style>
