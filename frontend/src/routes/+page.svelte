<!-- Home / new chat: the composer (T15) creates the chat, sends the first message and opens /chat/{id} (T14). -->
<script lang="ts">
  import Composer from "$lib/composer/Composer.svelte";
  import { clients } from "$lib/api/clients";
  import { onMount } from "svelte";
  import type { Target } from "$lib/gen/harness/v1/common_pb";
  import { goto } from "$app/navigation";
  import { ConnectError } from "@connectrpc/connect";
  import { history } from "$lib/chat/history.svelte";

  let firstName = $state("");
  onMount(async () => {
    const profile = await clients.profile.getProfile({});
    firstName = profile.displayName.split(" ")[0];
  });

  let error = $state("");

  /** Creates the chat, sends the first message (a leading @agent picks the agent) and opens the chat. */
  async function onsubmit(msg: { text: string; target: Target }) {
    error = "";
    try {
      const { chat } = await clients.chat.createChat({ target: msg.target });
      if (!chat) throw new Error("no chat returned");
      // T13 uploads attachments; until then only the text is sent.
      await clients.chat.sendMessage({
        chatId: chat.id,
        requestId: crypto.randomUUID(),
        parts: [{ content: { case: "text", value: msg.text } }],
        target: msg.target,
      });
      history.refreshSoon(0);
      await goto(`/chat/${chat.id}`);
    } catch (err) {
      error = `Couldn't send your message: ${ConnectError.from(err).rawMessage}. It was: ${msg.text}`;
    }
  }
</script>

<svelte:head><title>New chat</title></svelte:head>
<div class="home">
  <div class="home-content">
    <h1>How can I help{firstName ? `, ${firstName}` : ""}?</h1>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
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
  .error {
    margin: 0;
    padding: 10px var(--space-4);
    border: 1px solid var(--color-warning-border);
    background: var(--color-warning-surface);
    border-radius: var(--radius-md);
    font-size: var(--text-sm);
    overflow-wrap: anywhere;
  }
  h1 {
    margin: 0;
    text-align: center;
    font-size: 30px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
</style>
