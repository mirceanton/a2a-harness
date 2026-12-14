<!-- Home / new chat: the composer (T15) creates the chat, sends the first message and opens /chat/{id} (T14). -->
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
  import { messageParts } from "#lib/chat/attachments.ts";
  import { SHARE_PREFIX, takeSharedDraft } from "#lib/pwa/share.ts";
  import { pickGreetingTemplate, renderGreeting } from "#lib/chat/greeting.ts";

  let firstName = $state("");
  let sharedDraft = $state("");
  /** Template picked once per page visit, before the profile loads. */
  const greetingTemplate = pickGreetingTemplate();
  /** Rendered greeting text, stable after the profile arrives. */
  let greetingText = $state(renderGreeting(greetingTemplate, ""));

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
    greetingText = renderGreeting(greetingTemplate, firstName);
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

  /** Creates the chat, sends the first message (a leading @agent picks the agent) and opens the chat. */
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
      const parts = await messageParts(draftChatId, msg.text, msg.attachments);
      await clients.chat.sendMessage({
        chatId: draftChatId,
        requestId: crypto.randomUUID(),
        parts,
        target: msg.target,
      });
      history.refreshSoon(0);
      await goto(`/chat/${draftChatId}`);
      draftChatId = undefined;
    } catch (err) {
      error = `Couldn't send your message: ${ConnectError.from(err).rawMessage}. It was: ${msg.text}`;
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
    <h1>{greetingText}</h1>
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
