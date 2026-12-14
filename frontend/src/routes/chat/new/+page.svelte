<!-- Trampoline: creates the chat server-side, then hands off to the real ChatView at /chat/{id}.
     The home page navigated here *before* any network work, so the transition felt instant (T56). -->
<script lang="ts">
  import { onMount } from "svelte";
  import { goto } from "$app/navigation";
  import { clients } from "#lib/api/clients.ts";
  import { ConnectError } from "@connectrpc/connect";
  import { history } from "#lib/chat/history.svelte.ts";
  import { takeDraft, recoverDraft, setDraft } from "#lib/chat/draft.svelte.ts";

  let error = $state("");

  onMount(() => {
    void createAndRedirect();
  });

  async function createAndRedirect() {
    // Grab the draft that the home page stored.  If it was lost (direct URL
    // navigation), try sessionStorage; attachments are lost across refresh.
    const draft = takeDraft() ?? recoverDraft();
    if (!draft) {
      error = "No message to send. Return home and try again.";
      return;
    }
    try {
      const { chat } = await clients.chat.createChat({
        target: draft.target,
      });
      if (!chat) throw new Error("no chat returned");
      // Re-set the draft so ChatView can consume it on the /chat/{id} page.
      setDraft(draft);
      history.refreshSoon(0);
      await goto(`/chat/${chat.id}`, { replaceState: true });
    } catch (err) {
      error = `Couldn't create your chat: ${ConnectError.from(err).rawMessage}. Please try again.`;
      // Don't discard the draft — the user may want to retry.  Re-store it so
      // a reload of this page can retry without losing the message.
      setDraft(draft);
    }
  }
</script>

<svelte:head><title>New chat</title></svelte:head>

<div class="new-chat-page">
  {#if error}
    <p class="error" role="alert">
      {error}
      <a href="/" class="home-link">Start a new chat</a>
      <button
        type="button"
        class="retry"
        onclick={() => {
          error = "";
          void createAndRedirect();
        }}
      >
        Retry
      </button>
    </p>
  {:else}
    <p class="status" role="status">Creating chat…</p>
  {/if}
</div>

<style>
  .new-chat-page {
    height: 100%;
    display: flex;
    align-items: center;
    justify-content: center;
    padding: var(--space-6);
  }
  .status {
    color: var(--color-text-muted);
    font-size: var(--text-base);
  }
  .error {
    margin: 0;
    padding: 10px var(--space-4);
    border: 1px solid var(--color-warning-border);
    background: var(--color-warning-surface);
    border-radius: var(--radius-md);
    font-size: var(--text-sm);
    overflow-wrap: anywhere;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: var(--space-3);
  }
  .home-link {
    color: var(--color-accent);
  }
  .retry {
    height: 28px;
    padding: 0 var(--space-3);
    border: 1px solid var(--color-border-hover);
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--color-text);
    cursor: pointer;
    font-size: var(--text-xs);
  }
  .retry:hover {
    background: var(--color-surface-active);
  }
</style>
