<!-- Trampoline: creates the chat server-side, then hands off to the real ChatView at /chat/{id}.
     The home page navigated here *before* any network work, so the transition felt instant (T56).
     The submitted message is shown while the chat is being created; attachments are listed by name. -->
<script lang="ts">
  import { onMount } from "svelte";
  import { goto } from "$app/navigation";
  import { clients } from "#lib/api/clients.ts";
  import { ConnectError } from "@connectrpc/connect";
  import { history } from "#lib/chat/history.svelte.ts";
  import {
    recoverDraft,
    setDraft,
    type PendingSend,
  } from "#lib/chat/draft.svelte.ts";

  let error = $state("");
  /** True while createChat is in flight. */
  let creating = $state(false);
  /** The draft message being sent; shown while creating or on error. */
  let draft: PendingSend | undefined = $state();
  /** True when attachments were lost because the draft came from
   * sessionStorage after a page refresh. */
  let lostAttachments = $state(false);

  onMount(() => {
    const recovered = recoverDraft();
    if (recovered) {
      draft = recovered.draft;
      lostAttachments = recovered.lostAttachments;
    }
    void createAndRedirect();
  });

  async function createAndRedirect() {
    if (!draft) {
      error = "No message to send. Return home and try again.";
      return;
    }
    error = "";
    creating = true;
    try {
      const { chat } = await clients.chat.createChat({
        target: draft.target,
      });
      if (!chat) throw new Error("no chat returned");
      // Re-set the draft so ChatView can consume it on the /chat/{id} page.
      setDraft(draft);
      history.refreshSoon(0);
      try {
        await goto(`/chat/${chat.id}`, { replaceState: true });
      } catch (navErr) {
        // goto can reject if navigation is cancelled by a hook or the
        // browser — surface it rather than silently leaving the user stuck.
        error = `Chat created, but couldn't open it: ${navErr instanceof Error ? navErr.message : "navigation failed"}.`;
        creating = false;
      }
    } catch (err) {
      error = `Couldn't create your chat: ${ConnectError.from(err).rawMessage}. Please try again.`;
      // Don't discard the draft — the user may want to retry.  Re-store it so
      // a reload of this page can retry without losing the message.
      setDraft(draft);
      creating = false;
    }
  }
</script>

<svelte:head><title>New chat</title></svelte:head>

<div class="new-chat-page">
  {#if error}
    <div class="error-block" role="alert">
      <p class="error-text">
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
    </div>
  {:else if creating && draft}
    <div class="pending-card" role="status" aria-label="Creating chat">
      <p class="pending-message">{draft.text}</p>
      {#if lostAttachments}
        <p class="attachment-warn" role="alert">
          Attachments were lost on refresh and will not be sent.
        </p>
      {:else if draft.attachments.length > 0}
        <ul class="attachment-list">
          {#each draft.attachments as file (file.name)}
            <li class="attachment-name">{file.name}</li>
          {/each}
        </ul>
      {/if}
      <p class="creating-label">Creating chat…</p>
    </div>
  {:else}
    <p class="status">Creating chat…</p>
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

  /* -- Pending card: shows the submitted message while createChat runs -- */

  .pending-card {
    max-width: 560px;
    width: 100%;
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
  }

  .pending-message {
    margin: 0;
    padding: var(--space-3) var(--space-4);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md);
    background: var(--color-surface);
    font-size: var(--text-base);
    line-height: 1.5;
    overflow-wrap: anywhere;
    opacity: 0.7;
  }

  .attachment-warn {
    margin: 0;
    padding: var(--space-2) var(--space-3);
    border: 1px solid var(--color-warning-border);
    border-radius: var(--radius-sm);
    background: var(--color-warning-surface);
    font-size: var(--text-sm);
    color: var(--color-warning-text, inherit);
  }

  .attachment-list {
    margin: 0;
    padding: 0;
    list-style: none;
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }

  .attachment-name {
    font-size: var(--text-xs);
    padding: 2px var(--space-2);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-sm);
    background: var(--color-surface);
    color: var(--color-text-muted);
  }

  .creating-label {
    margin: var(--space-2) 0 0;
    font-size: var(--text-sm);
    color: var(--color-text-muted);
  }

  /* -- Error -- */

  .error-block {
    max-width: 560px;
    width: 100%;
  }

  .error-text {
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
