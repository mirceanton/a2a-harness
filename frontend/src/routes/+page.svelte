<!-- Home / new chat: the composer creates the chat, navigates immediately, and ChatView sends the first message in the background (T56). -->
<script lang="ts">
  import Composer from "#lib/composer/Composer.svelte";
  import { clients } from "#lib/api/clients.ts";
  import { onMount } from "svelte";
  import { create } from "@bufbuild/protobuf";
  import {
    AgentTargetSchema,
    TargetSchema,
    type Target,
  } from "#lib/gen/harness/v1/common_pb.ts";
  import { goto } from "$app/navigation";
  import { page } from "$app/state";
  import { ConnectError } from "@connectrpc/connect";
  import { history } from "#lib/chat/history.svelte.ts";
  import { setDraft } from "#lib/chat/draft.svelte.ts";
  import { SHARE_PREFIX, takeSharedDraft } from "#lib/pwa/share.ts";

  let firstName = $state("");
  let sharedDraft = $state("");
  /** Agents page "Chat" links land here with ?agent=<name>; preselect it. */
  let initialTarget: Target | undefined = $state();
  onMount(async () => {
    sharedDraft = takeSharedDraft(window.location.hash);
    if (window.location.hash.startsWith(SHARE_PREFIX)) {
      goto(window.location.pathname + window.location.search, {
        shallow: true,
        replace: true,
        state: page.state,
      });
    }
    const profile = await clients.profile.getProfile({});
    firstName = profile.displayName.split(" ")[0];
    const wanted = page.url?.searchParams.get("agent");
    if (wanted) {
      const { agents } = await clients.agent.listAgents({ pageSize: 200 });
      // Only an agent that exists and is not a pending PR can be chatted with.
      const hit = agents.find(
        (a) =>
          a.name === wanted &&
          !["pr_open", "merged", "failed", "closed"].includes(a.status),
      );
      if (hit)
        initialTarget = create(TargetSchema, {
          target: {
            case: "agent",
            value: create(AgentTargetSchema, {
              name: hit.name,
              kind: hit.kind,
            }),
          },
        });
    }
  });

  let error = $state("");
  let draftChatId: string | undefined;

  /**
   * Creates the chat (or reuses a draft), navigates to the chat view
   * immediately, and lets ChatView send the first message in the background
   * while showing it as pending. This makes the transition feel instant:
   * the user sees the chat view right away, without waiting for the
   * sendMessage network round-trip (T56).
   */
  async function onsubmit(msg: {
    text: string;
    target: Target;
    attachments: File[];
  }) {
    error = "";
    try {
      if (!draftChatId) {
        const { chat } = await clients.chat.createChat({ target: msg.target });
        if (!chat) throw new Error("no chat returned");
        draftChatId = chat.id;
      }
      // Hand off to ChatView: it will show the message as pending, send it,
      // and stream the reply. Navigate before any sendMessage network work.
      setDraft({
        text: msg.text.trim(),
        target: msg.target,
        attachments: msg.attachments,
      });
      history.refreshSoon(0);
      await goto(`/chat/${draftChatId}`);
      draftChatId = undefined;
    } catch (err) {
      error = `Couldn't create your chat: ${ConnectError.from(err).rawMessage}. Please try again.`;
      return false;
    }
  }

  async function createVoiceChat(target: Target, signal: AbortSignal) {
    const { chat } = await clients.chat.createChat({ target }, { signal });
    if (!chat) throw new Error("Couldn't open a chat for voice mode.");
    history.refreshSoon(0);
    return chat.id;
  }
</script>

<svelte:head><title>New chat</title></svelte:head>
<div class="home">
  <div class="home-content">
    <h1>How can I help{firstName ? `, ${firstName}` : ""}?</h1>
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <Composer
      mode="new"
      initialText={sharedDraft}
      target={initialTarget}
      attachmentsAvailable={page.data.config?.features?.attachments ?? false}
      voiceCaps={page.data?.voice}
      {createVoiceChat}
      navigateToVoiceChat={(id) => goto(`/chat/${id}`)}
      {onsubmit}
    />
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
  /* Phone (mockup PhoneHome): headline centred in the free space, composer pinned to the bottom. */
  @media (max-width: 639.98px) {
    .home {
      padding: var(--space-3);
      padding-bottom: calc(var(--space-3) + var(--safe-bottom));
      align-items: stretch;
    }
    .home-content {
      margin-bottom: 0;
      gap: var(--space-3);
      justify-content: flex-end;
    }
    h1 {
      flex: 1;
      display: flex;
      align-items: center;
      justify-content: center;
    }
  }
  h1 {
    margin: 0;
    text-align: center;
    font-size: 30px;
    font-weight: 600;
    letter-spacing: -0.01em;
  }
</style>
