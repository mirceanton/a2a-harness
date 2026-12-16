<script lang="ts">
  import { Code, ConnectError } from "@connectrpc/connect";
  import { onDestroy, tick, type Snippet } from "svelte";
  import { approvals } from "#lib/approvals/client.ts";
  import { refreshInboxCount } from "#lib/layout/inbox-count.svelte.ts";
  import { clients } from "#lib/api/clients.ts";
  import { redirectIfUnauthenticated } from "../auth/guard";
  import type { Agent } from "../gen/harness/v1/agent_pb";
  import {
    ChatErrorCode,
    type Chat,
    type ChatEvent,
  } from "../gen/harness/v1/chat_pb";
  import {
    AgentKind,
    TaskState,
    type Target,
  } from "../gen/harness/v1/common_pb";
  import {
    NO_VOICE,
    voicePreferences,
    type VoiceCapabilities,
  } from "#lib/voice/api.ts";
  import { playFromGesture } from "#lib/voice/playback.ts";
  import AgentAvatar from "./AgentAvatar.svelte";
  import ApprovalCard from "./ApprovalCard.svelte";
  import Composer from "#lib/composer/Composer.svelte";
  import FindingsBlock from "./FindingsBlock.svelte";
  import Markdown from "./Markdown.svelte";
  import Notice from "./Notice.svelte";
  import ShareDialog from "./ShareDialog.svelte";
  import ToolCallRow from "./ToolCallRow.svelte";
  import { messageParts } from "./attachments";
  import FileChip from "./FileChip.svelte";
  import FilePreview from "./FilePreview.svelte";
  import type { Selection } from "./preview";
  import { renderMarkdown } from "./markdown";
  import { takeDraft } from "./draft.svelte";
  import { followChat, type ChatClient } from "./stream";
  import { ChatStore, type Item } from "./store.svelte";

  interface Props {
    chatId: string;
    chatClient?: ChatClient;
    agentClient?: Pick<typeof clients.agent, "listAgents">;
    attachmentsAvailable?: boolean;
    voiceCaps?: VoiceCapabilities;
    /** Called when the chat had activity, so the history list can refresh. */
    onactivity?: () => void;
    /** T26 fills this with the Connect prompt shown for a not-connected app. */
    connect?: Snippet<[string]>;
    /** Milliseconds before reconnect attempt n; tests shorten it. */
    backoff?: (n: number) => number;
  }
  let {
    chatId,
    chatClient = clients.chat,
    agentClient = clients.agent,
    attachmentsAvailable,
    voiceCaps = NO_VOICE,
    onactivity,
    connect,
    backoff,
  }: Props = $props();

  const store = new ChatStore();
  let preview = $state<Selection>();
  let chat = $state<Chat>();
  let agent = $state<Agent>();
  let loadError = $state("");
  let lost = $state(false);
  let sending = $state(false);
  let timeline = $state<HTMLElement>();
  let pinned = true;
  let voiceActive = $state(false);
  let playbackId = $state("");
  let playbackStatus = $state("");
  let playbackError = $state("");
  let playback: AbortController | undefined;
  let voiceEvent: ((event: ChatEvent) => void) | undefined;
  onDestroy(() => playback?.abort());

  const agentTarget = $derived(
    chat?.target?.target.case === "agent"
      ? chat.target.target.value
      : undefined,
  );
  const modelTarget = $derived(
    chat?.target?.target.case === "model"
      ? chat.target.target.value
      : undefined,
  );
  const subtitle = $derived(
    agentTarget
      ? `with ${agentTarget.name}` +
          (agent?.kind === AgentKind.TEAM && agent.memberNames.length > 0
            ? ` · lead plus ${agent.memberNames.length} agents`
            : "")
      : "",
  );
  const meta = $derived(
    modelTarget
      ? [modelTarget.modelId, modelTarget.mcpServerIds.join(", ")]
          .filter(Boolean)
          .join(" · ")
      : "",
  );
  const blocked = $derived(sending || store.running || store.pendingApproval);

  $effect(() => {
    const ac = new AbortController();
    void run(ac.signal);
    return () => ac.abort();
  });

  async function run(signal: AbortSignal) {
    try {
      const snapshot = await chatClient.getChat({ chatId }, { signal });
      chat = snapshot.chat;
      store.load(snapshot);
      void loadAgent(signal);
      void resolveApprovals();

      // T56: If the home page handed off a pending first message, send it now
      // while the stream starts. The message appears as pending (opacity: 0.7)
      // and is confirmed once sendMessage returns; if it fails, the message
      // is marked "Not sent" and an error notice appears.
      const draft = takeDraft();
      if (draft && !signal.aborted) {
        void send(draft);
      }

      await followChat({
        client: chatClient,
        chatId,
        store,
        signal,
        onTitle: (title) => {
          if (!chat || chat.title === title) return;
          chat = { ...chat, title };
          onactivity?.();
        },
        onActivity: (event) => {
          voiceEvent?.(event);
          onactivity?.();
          if (
            event.event.case === "approvalRequested" ||
            event.event.case === "approvalDecided"
          )
            void resolveApprovals();
        },
        onConnection: (isLost) => (lost = isLost),
        backoff,
      });
    } catch (err) {
      if (signal.aborted || redirectIfUnauthenticated(err)) return;
      loadError =
        ConnectError.from(err).code === Code.NotFound
          ? "This chat doesn't exist."
          : "This chat couldn't be loaded.";
    }
  }

  async function resolveApprovals() {
    try {
      let token = "";
      const all = [];
      do {
        const page = await approvals.list(chatId, true, token);
        all.push(...page.approvals);
        token = page.nextPageToken;
      } while (token);
      for (const item of store.items) {
        if (item.kind !== "approval") continue;
        const match =
          all.find((a) => a.id === item.approval.id && !!a.id) ??
          all.find(
            (a) =>
              a.taskId === item.approval.taskId &&
              ((!!a.requestId && a.requestId === item.approval.requestId) ||
                a.tools.some((t) =>
                  item.approval.tools.some((old) => old.id === t.id),
                )),
          ) ??
          all.find((a) => a.taskId === item.approval.taskId);
        if (match) item.approval = match;
      }
      void refreshInboxCount();
    } catch {
      /* Keep the streamed card visible and retry on the next event. */
    }
  }

  function updateApproval(
    item: Extract<Item, { kind: "approval" }>,
    approval: typeof item.approval,
  ) {
    item.approval = approval;
    onactivity?.();
  }

  async function loadAgent(signal: AbortSignal) {
    if (chat?.target?.target.case !== "agent") return;
    const name = chat.target.target.value.name;
    try {
      const res = await agentClient.listAgents({ pageSize: 200 }, { signal });
      agent = res.agents.find((a) => a.name === name);
    } catch {
      // The header works without the member count.
    }
  }

  async function send(msg: {
    text: string;
    target: Target;
    attachments: File[];
  }) {
    const requestId = crypto.randomUUID();
    const cursor = store.cursor;
    sending = true;
    try {
      const parts = await messageParts(chatId, msg.text, msg.attachments);
      store.addPendingUser(requestId, msg.text);
      const res = await chatClient.sendMessage({
        chatId,
        requestId,
        parts,
        // Only model chats can change target after the first message.
        target: modelTarget || !chat?.targetLocked ? msg.target : undefined,
      });
      if (chat && modelTarget && msg.target.target.case === "model") {
        chat = { ...chat, target: msg.target };
      }
      store.confirmUser(requestId, res.message);
      if (store.cursor === cursor) store.markSubmitted();
      onactivity?.();
      if (!chat?.targetLocked) void refreshChat();
    } catch (err) {
      if (redirectIfUnauthenticated(err)) return false;
      store.failUser(requestId);
      const e = ConnectError.from(err);
      store.notify(
        e.code === Code.ResourceExhausted
          ? ChatErrorCode.BUDGET_REACHED
          : ChatErrorCode.OTHER,
        e.rawMessage,
      );
      return false;
    } finally {
      sending = false;
    }
  }

  async function sendVoice(text: string, target: Target, signal: AbortSignal) {
    signal.throwIfAborted();
    if (blocked)
      throw new Error("Wait for this chat to finish before using voice mode.");
    const before = new Set(store.items.map((item) => item.id));
    let dispose = () => {};
    const reply = new Promise<string>((resolve, reject) => {
      function finish(error?: Error) {
        dispose();
        if (error) reject(error);
        else
          resolve(
            spokenText(
              turnText(store.items.filter((item) => !before.has(item.id))),
            ),
          );
      }
      const abort = () => finish(signal.reason);
      function onEvent(event: ChatEvent) {
        const e = event.event;
        if (e.case === "error") finish(new Error(e.value.message));
        if (e.case === "approvalRequested")
          finish(
            new Error("Voice mode stopped. Respond to the approval in chat."),
          );
        if (e.case !== "taskStateChange") return;
        switch (e.value.state) {
          case TaskState.COMPLETED:
            finish();
            break;
          case TaskState.INPUT_REQUIRED:
          case TaskState.AUTH_REQUIRED:
            finish(
              new Error("Voice mode stopped. This chat needs your input."),
            );
            break;
          case TaskState.CANCELED:
          case TaskState.FAILED:
          case TaskState.REJECTED:
            finish(
              new Error(
                "The voice turn did not finish. Check the conversation.",
              ),
            );
            break;
        }
      }
      dispose = () => {
        if (voiceEvent === onEvent) voiceEvent = undefined;
        signal.removeEventListener("abort", abort);
      };
      voiceEvent = onEvent;
      signal.addEventListener("abort", abort, { once: true });
    });
    try {
      const request = send({ text, target, attachments: [] }).then((sent) => {
        if (sent === false)
          throw new Error(
            "Couldn't send the voice turn. Check the conversation.",
          );
      });
      const [answer] = await Promise.all([reply, request]);
      return answer;
    } finally {
      dispose();
    }
  }

  function onVoiceActive(active: boolean) {
    voiceActive = active;
    if (active) playback?.abort();
  }

  async function readAloud(id: string, text: string) {
    const same = playbackId === id;
    playback?.abort();
    if (same) return;
    const current = new AbortController();
    playback = current;
    playbackId = id;
    playbackStatus = "Preparing audio…";
    playbackError = "";
    try {
      await playFromGesture(
        spokenText(text),
        async () => (await voicePreferences(voiceCaps, current.signal)).voice,
        current.signal,
        () => {
          playbackStatus = "Reading aloud…";
        },
      );
    } catch (err) {
      if (!current.signal.aborted)
        playbackError =
          err instanceof Error ? err.message : "Couldn't play this reply.";
    } finally {
      if (playback === current) {
        playback = undefined;
        playbackId = "";
        playbackStatus = "";
      }
    }
  }

  function spokenText(text: string) {
    const template = document.createElement("template");
    template.innerHTML = renderMarkdown(text).replace(
      /<\/(p|li|h[1-6]|pre|tr)>/g,
      "</$1> ",
    );
    return template.content.textContent?.trim() ?? "";
  }

  async function refreshChat() {
    try {
      const current = (await chatClient.getChat({ chatId })).chat;
      // A newer title may already have arrived over the stream.
      if (current) chat = { ...current, title: chat?.title || current.title };
    } catch {
      // The old header stays.
    }
  }

  /** T26 Connect prompt Retry: resend the last user message after connecting. */
  async function retry() {
    if (sending || voiceActive) return; // a double click must not send the message twice
    const last = [...store.items]
      .reverse()
      .find((i) => i.kind === "user" && i.text);
    if (!last || last.kind !== "user" || !chat?.target) return;
    await send({ text: last.text, target: chat.target, attachments: [] });
  }

  async function stop() {
    try {
      await chatClient.cancelTurn({ chatId });
    } catch (err) {
      store.notify(ChatErrorCode.OTHER, ConnectError.from(err).rawMessage);
    }
  }

  type Turn =
    | { kind: "user"; item: Extract<Item, { kind: "user" }> }
    | { kind: "agent"; id: string; name: string; items: Item[] };

  /** Consecutive non-user items form one agent turn. */
  const turns = $derived.by(() => {
    const out: Turn[] = [];
    for (const item of store.items) {
      if (item.kind === "user") {
        out.push({ kind: "user", item });
        continue;
      }
      let last = out[out.length - 1];
      if (!last || last.kind === "user") {
        last = {
          kind: "agent",
          id: `turn-${out.length}`,
          name: "",
          items: [],
        };
        out.push(last);
      }
      last.items.push(item);
      if (!last.name && item.kind === "agent") last.name = item.agentName;
    }
    return out;
  });

  function turnText(items: Item[]): string {
    return items
      .filter((i) => i.kind === "agent")
      .map((i) => i.text)
      .join("\n\n");
  }

  async function copy(text: string) {
    await navigator.clipboard?.writeText(text);
  }

  function onScroll() {
    if (!timeline) return;
    pinned =
      timeline.scrollHeight - timeline.scrollTop - timeline.clientHeight < 80;
  }

  // Follow the conversation while the reader is at the bottom.
  $effect(() => {
    void store.items.length;
    void store.items[store.items.length - 1];
    const last = store.items[store.items.length - 1];
    if (last?.kind === "agent") void last.text;
    void tick().then(() => {
      if (pinned && timeline) timeline.scrollTop = timeline.scrollHeight;
    });
  });
</script>

<svelte:document
  onvisibilitychange={() => {
    if (document.hidden) playback?.abort();
  }}
/>
<svelte:head><title>{chat?.title || "Chat"}</title></svelte:head>

{#key preview}
  {#if preview}
    <FilePreview selection={preview} onclose={() => (preview = undefined)} />
  {/if}
{/key}
<div class="chat" class:preview={!!preview} class:agent={!!agentTarget}>
  {#if loadError}
    <p class="load-error" role="alert">
      {loadError} <a href="/">Start a new chat</a>
    </p>
  {:else if chat}
    <header class="head">
      <div class="head-inner">
        <div class="who">
          {#if agentTarget}<AgentAvatar
              name={agentTarget.name}
              size={32}
            />{/if}
          <div class="titles">
            <h1>{chat.title || "New chat"}</h1>
            {#if subtitle}<div class="sub">{subtitle}</div>{/if}
          </div>
        </div>
        {#if chat.archived}<span class="tag">Archived</span>{/if}
        {#if meta}<span class="meta">{meta}</span>{/if}
        <ShareDialog {chatId} />
      </div>
    </header>

    <div
      class="timeline"
      bind:this={timeline}
      onscroll={onScroll}
      role="log"
      aria-label="Conversation"
      aria-live="polite"
    >
      <div class="column">
        {#each turns as turn (turn.kind === "user" ? turn.item.id : turn.id)}
          {#if turn.kind === "user"}
            <div class="user" class:pending={turn.item.pending}>
              {#each turn.item.files ?? [] as file, i (`${file.id}-${i}`)}
                <FileChip
                  {file}
                  {chatId}
                  onpreview={(selection) => (preview = selection)}
                />
              {/each}
              {#if turn.item.text}<div class="bubble">
                  {turn.item.text}
                </div>{/if}
              {#if turn.item.failed}<span class="failed">Not sent</span>{/if}
            </div>
          {:else}
            <div class="turn">
              {#if agentTarget}
                <AgentAvatar name={turn.name || agentTarget.name} size={30} />
              {/if}
              <div class="stack">
                {#if agentTarget && turn.name}
                  <div class="name">{turn.name}</div>
                {/if}
                {#each turn.items as item (item.id)}
                  {#if item.kind === "agent"}
                    {#if item.text}<Markdown text={item.text} />{/if}
                    {#each item.files ?? [] as file, i (`${file.id}-${i}`)}
                      <FileChip
                        {file}
                        {chatId}
                        onpreview={(selection) => (preview = selection)}
                      />
                    {/each}
                  {:else if item.kind === "findings"}
                    <FindingsBlock findings={item.findings} />
                  {:else if item.kind === "tool"}
                    <ToolCallRow call={item} />
                  {:else if item.kind === "approval"}
                    <ApprovalCard
                      approval={item.approval}
                      onchange={(approval) => updateApproval(item, approval)}
                    />
                  {:else if item.kind === "notice"}
                    <Notice
                      code={item.code}
                      message={item.message}
                      appId={item.appId}
                      serverId={item.serverId}
                      connectUrl={item.connectUrl}
                      {connect}
                      onretry={retry}
                    />
                  {/if}
                {/each}
                {#if turnText(turn.items)}
                  <div class="actions">
                    <button
                      type="button"
                      class="ib"
                      aria-label="Copy"
                      onclick={() => copy(turnText(turn.items))}
                    >
                      <svg
                        aria-hidden="true"
                        width="16"
                        height="16"
                        viewBox="0 0 24 24"
                        fill="none"
                        stroke="currentColor"
                        stroke-width="1.75"
                        stroke-linecap="round"
                        stroke-linejoin="round"
                      >
                        <rect x="9" y="9" width="11" height="11" rx="2" /><path
                          d="M5 15V5a2 2 0 0 1 2-2h10"
                        />
                      </svg>
                    </button>
                    {#if turn.items.every((item) => item.kind !== "agent" || item.done)}
                      <button
                        type="button"
                        class="ib read-aloud"
                        aria-label={playbackId === turn.id
                          ? "Stop reading aloud"
                          : "Read aloud"}
                        title={voiceCaps.speech
                          ? undefined
                          : voiceCaps.speechReason ||
                            "Read aloud is not configured"}
                        disabled={!voiceCaps.speech || voiceActive}
                        onclick={() => readAloud(turn.id, turnText(turn.items))}
                      >
                        <svg
                          aria-hidden="true"
                          width="16"
                          height="16"
                          viewBox="0 0 24 24"
                          fill="none"
                          stroke="currentColor"
                          stroke-width="1.75"
                          stroke-linecap="round"
                          stroke-linejoin="round"
                        >
                          {#if playbackId === turn.id}
                            <rect x="6" y="6" width="12" height="12" rx="1" />
                          {:else}
                            <path
                              d="M11 5 6 9H3v6h3l5 4V5ZM15 9a4 4 0 0 1 0 6m3-9a8 8 0 0 1 0 12"
                            />
                          {/if}
                        </svg>
                      </button>
                    {/if}
                    {#if playbackId === turn.id}<span
                        class="playback-status"
                        role="status"
                      >
                        {playbackStatus}
                      </span>{/if}
                  </div>
                {/if}
              </div>
            </div>
          {/if}
        {/each}
        {#if store.running}
          <div class="running" role="status">
            <span class="dots" aria-hidden="true"><i></i><i></i><i></i></span>
            Working…
            <button type="button" class="stop" onclick={stop}>Stop</button>
          </div>
        {/if}
      </div>
    </div>

    <div class="dock">
      <div class="column">
        {#if lost}
          <p class="lost" role="status">Connection lost. Reconnecting…</p>
        {/if}
        {#if playbackError}<p class="hint" role="alert">{playbackError}</p>{/if}
        {#if store.pendingApproval}
          <p class="hint">
            Waiting for your approval before this chat continues.
          </p>
        {/if}
        {#if chat.archived}
          <p class="archived-note" role="status">
            This chat is archived.
            <a href="/chats">Restore it from All chats</a> to continue.
          </p>
        {:else}
          <Composer
            mode="chat"
            target={chat.target}
            locked={chat.targetLocked}
            disabled={blocked}
            {attachmentsAvailable}
            {voiceCaps}
            voiceChatId={chatId}
            onvoiceturn={sendVoice}
            onvoiceactive={onVoiceActive}
            onsubmit={send}
          />
        {/if}
      </div>
    </div>
  {:else}
    <p class="loading" role="status">Loading…</p>
  {/if}
</div>

<style>
  .chat {
    position: absolute;
    inset: 0;
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .head {
    border-bottom: 1px solid var(--color-border);
    flex-shrink: 0;
  }
  .head-inner {
    width: 100%;
    max-width: 860px;
    box-sizing: border-box;
    margin: 0 auto;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-3);
    padding: 18px 28px;
  }
  .who {
    display: flex;
    align-items: center;
    gap: var(--space-3);
    min-width: 0;
  }
  h1 {
    margin: 0;
    font-size: 17px;
    font-weight: 600;
    overflow-wrap: anywhere;
  }
  .sub {
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
    margin-top: 3px;
  }
  .meta {
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
  }
  .timeline {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .column {
    width: 100%;
    max-width: 860px;
    margin: 0 auto;
    padding: 24px 28px;
    box-sizing: border-box;
    display: flex;
    flex-direction: column;
    gap: 18px;
  }
  .dock :global(.composer-outer) {
    max-width: none;
  }
  .dock .column {
    padding-top: var(--space-4);
    padding-bottom: calc(var(--space-6) + var(--safe-bottom));
    gap: var(--space-2);
  }
  .user {
    align-self: flex-end;
    max-width: 80%;
    display: flex;
    flex-direction: column;
    align-items: flex-end;
    gap: 6px;
  }
  @media (min-width: 1100px) {
    .chat.preview {
      right: min(38vw, 36rem);
    }
  }
  .bubble {
    background: var(--color-surface-active);
    border-radius: 14px 14px 4px 14px;
    padding: var(--space-3) var(--space-4);
    font-size: var(--text-base);
    line-height: 1.5;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .user.pending .bubble {
    opacity: 0.7;
  }
  .failed {
    font-size: var(--text-xs);
    color: var(--color-danger);
  }
  .turn {
    display: flex;
    gap: var(--space-3);
  }
  .stack {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .name {
    font-size: var(--text-sm);
    font-weight: 600;
  }
  .actions {
    display: flex;
    align-items: center;
    gap: 2px;
    margin-left: -8px;
  }
  .ib {
    width: 36px;
    height: 36px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border: 0;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--color-text-nav);
    cursor: pointer;
  }
  .ib:hover:not(:disabled) {
    background: var(--color-surface-active);
    color: var(--color-text);
  }
  .ib:disabled {
    opacity: 0.4;
    cursor: not-allowed;
  }
  .playback-status {
    color: var(--color-text-muted);
    font-size: var(--text-xs);
  }
  @media (max-width: 639.98px) {
    .read-aloud {
      width: 44px;
      height: 44px;
    }
  }
  .running {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    font-size: var(--text-sm);
    color: var(--color-text-muted);
  }
  .agent .running {
    padding-left: 42px;
  }
  .dots {
    display: inline-flex;
    gap: 3px;
  }
  .dots i {
    width: 5px;
    height: 5px;
    border-radius: 50%;
    background: var(--color-accent);
    animation: pulse 1.2s infinite ease-in-out;
  }
  .dots i:nth-child(2) {
    animation-delay: 0.15s;
  }
  .dots i:nth-child(3) {
    animation-delay: 0.3s;
  }
  @keyframes pulse {
    0%,
    80%,
    100% {
      opacity: 0.25;
    }
    40% {
      opacity: 1;
    }
  }
  .stop {
    margin-left: var(--space-2);
    height: 28px;
    padding: 0 var(--space-3);
    border: 1px solid var(--color-border-hover);
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--color-text);
    cursor: pointer;
  }
  .dock {
    flex-shrink: 0;
  }
  .hint,
  .lost {
    margin: 0;
    font-size: var(--text-xs);
    color: var(--color-warning);
  }
  .archived-note {
    margin: 0;
    padding: 16px 0 20px;
    text-align: center;
    font-size: var(--text-sm);
    color: var(--color-text-muted);
  }
  .archived-note a {
    color: var(--color-accent);
  }
  .load-error,
  .loading {
    margin: var(--space-6);
    color: var(--color-text-muted);
  }
  /* Phone: a small avatar and the agent's name on one line, content below at full width. */
  @media (max-width: 560px) {
    .turn {
      display: grid;
      grid-template-columns: 20px 1fr;
      column-gap: var(--space-2);
      row-gap: 10px;
      align-items: center;
    }
    .stack {
      display: contents;
    }
    .stack > :global(*) {
      grid-column: 1 / -1;
    }
    .stack > .name {
      grid-column: 2;
      grid-row: 1;
    }
    .turn > :global(.avatar) {
      grid-row: 1;
      width: 20px !important;
      height: 20px !important;
      font-size: 9px !important;
    }
    .agent .running {
      padding-left: 0;
    }
  }
  @media (max-width: 1023px) {
    .head-inner {
      padding: var(--space-3) var(--space-4);
    }
    .column {
      padding: var(--space-4);
    }
    /* Composer stays pinned at the bottom of the flex column (the shell tracks the visible
       viewport, so it rides above the keyboard); clear the home indicator when it is showing. */
    .dock .column {
      padding-bottom: calc(var(--space-3) + var(--safe-bottom));
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .dots i {
      animation: none;
      opacity: 0.6;
    }
  }
</style>
