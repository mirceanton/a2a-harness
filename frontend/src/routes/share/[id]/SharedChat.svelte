<script lang="ts">
  import { Code, ConnectError } from "@connectrpc/connect";
  import { clients } from "#lib/api/clients.ts";
  import { isUnauthenticated } from "#lib/auth/guard.ts";
  import Markdown from "#lib/chat/Markdown.svelte";
  import FileChip from "#lib/chat/FileChip.svelte";
  import FilePreview from "#lib/chat/FilePreview.svelte";
  import type { Selection } from "#lib/chat/preview.ts";
  import ToolCallRow from "#lib/chat/ToolCallRow.svelte";
  import { partsText, type ToolItem } from "#lib/chat/store.svelte.ts";
  import {
    ApprovalState,
    MessageAuthor,
    type Approval,
    type Message,
    type Part,
  } from "#lib/gen/harness/v1/common_pb.ts";
  import type { GetSharedViewResponse } from "#lib/gen/harness/v1/share_pb.ts";

  let {
    shareId,
    client = clients.share,
  }: { shareId: string; client?: Pick<typeof clients.share, "getSharedView"> } =
    $props();
  let snapshot = $state<GetSharedViewResponse>();
  let preview = $state<Selection>();
  let error = $state("");
  let revision = $state(0);

  $effect(() => {
    void revision;
    const request = new AbortController();
    void load(shareId, request.signal);
    return () => request.abort();
  });

  async function load(id: string, signal: AbortSignal) {
    snapshot = undefined;
    preview = undefined;
    error = "";
    try {
      const view = await client.getSharedView({ shareId: id }, { signal });
      if (!signal.aborted) snapshot = view;
    } catch (err) {
      if (signal.aborted || isUnauthenticated(err)) return;
      error =
        ConnectError.from(err).code === Code.NotFound
          ? "This share link is invalid or has been revoked."
          : "This shared chat couldn’t be loaded.";
    }
  }

  type Entry =
    | { kind: "message"; message: Message }
    | { kind: "finding"; agent: string; parts: Part[] }
    | { kind: "tool"; call: ToolItem }
    | { kind: "approval"; approval: Approval };

  function time(ts?: { seconds: bigint; nanos: number }): number {
    return ts ? Number(ts.seconds) * 1_000 + ts.nanos / 1e6 : 0;
  }

  const entries = $derived.by(() => {
    if (!snapshot) return [];
    const rows: { key: string; at: number; entry: Entry }[] =
      snapshot.messages.map((message) => ({
        key: `message-${message.id}`,
        at: time(message.createdAt),
        entry: { kind: "message", message },
      }));
    // This temporary index is rebuilt with the transcript.
    // eslint-disable-next-line svelte/prefer-svelte-reactivity
    const tools = new Map<string, ToolItem>();
    for (const [i, ev] of snapshot.events.entries()) {
      const e = ev.event;
      const key = `event-${i}`;
      const at = time(ev.createdAt);
      if (e.case === "subAgentFinding") {
        rows.push({
          key,
          at,
          entry: {
            kind: "finding",
            agent: e.value.agentName,
            parts: e.value.parts,
          },
        });
      } else if (
        e.case === "approvalRequested" ||
        e.case === "approvalDecided"
      ) {
        rows.push({ key, at, entry: { kind: "approval", approval: e.value } });
      } else if (
        e.case === "toolCallStarted" ||
        e.case === "toolCallFinished"
      ) {
        const c = e.value;
        const call = tools.get(c.id) ?? {
          kind: "tool",
          id: c.id,
          agentName: c.agentName,
          serverId: c.serverId,
          toolName: c.toolName,
          args: c.arguments,
          result: undefined,
          summary: "",
          durationMs: 0,
          error: "",
          done: false,
        };
        if (!tools.has(c.id)) {
          tools.set(c.id, call);
          rows.push({ key, at, entry: { kind: "tool", call } });
        }
        if (e.case === "toolCallFinished") {
          call.result = c.result;
          call.summary = c.summary;
          call.durationMs = Number(c.durationMs);
          call.error = c.error;
          call.done = true;
        }
      }
    }
    return rows.sort((a, b) => a.at - b.at);
  });

  const approvalStates: Record<ApprovalState, string> = {
    [ApprovalState.UNSPECIFIED]: "Unknown",
    [ApprovalState.PENDING]: "Pending at share time",
    [ApprovalState.APPROVED]: "Approved",
    [ApprovalState.REJECTED]: "Rejected",
    [ApprovalState.EXPIRED]: "Expired",
    [ApprovalState.CANCELED]: "Cancelled",
  };
</script>

<svelte:head>
  <title>Shared chat</title>
  <meta name="referrer" content="no-referrer" />
</svelte:head>

<svelte:window
  onpageshow={(event) => {
    if (event.persisted) revision += 1;
  }}
/>

{#snippet files(parts: Part[])}
  {#each parts as part, index (index)}
    {#if part.content.case === "file"}
      {@const file = part.content.value}
      <div class="file">
        <FileChip
          {file}
          {shareId}
          onpreview={(selection) => (preview = selection)}
        />
      </div>
    {/if}
  {/each}
{/snippet}

{#key preview}
  {#if preview}
    <FilePreview selection={preview} onclose={() => (preview = undefined)} />
  {/if}
{/key}
<div class="shared" class:preview={!!preview}>
  <header>
    <h1>{snapshot?.chat?.title || "Shared chat"}</h1>
    <p>Read-only snapshot</p>
  </header>
  {#if error}
    <p role="alert">{error}</p>
  {:else if snapshot}
    <ol aria-label="Shared conversation">
      {#each entries as { key, entry } (key)}
        <li
          class:user={entry.kind === "message" &&
            entry.message.author === MessageAuthor.USER}
        >
          {#if entry.kind === "message"}
            {@const message = entry.message}
            {@render files(message.parts)}
            {#if message.author === MessageAuthor.USER}
              <div class="bubble">{partsText(message.parts)}</div>
            {:else}
              {#if message.agentName}<strong>{message.agentName}</strong>{/if}
              <Markdown text={partsText(message.parts)} />
            {/if}
          {:else if entry.kind === "finding"}
            <strong>{entry.agent} · Finding</strong>
            {@render files(entry.parts)}
            <Markdown text={partsText(entry.parts)} />
          {:else if entry.kind === "tool"}
            <ToolCallRow call={entry.call} frozen />
          {:else if entry.kind === "approval"}
            {@const approval = entry.approval}
            <section class="approval" aria-label="Approval">
              <strong>{approval.title || "Approval"}</strong>
              <div class="muted">{approvalStates[approval.state]}</div>
              {#if approval.description}<p>{approval.description}</p>{/if}
              {#if approval.decisionReason}<p>{approval.decisionReason}</p>{/if}
              {#if approval.diff}<pre>{approval.diff}</pre>{/if}
              {#each approval.questions as question, index (index)}
                <p>
                  {question.question}{#if question.choices.length}: {question.choices.join(
                      ", ",
                    )}{/if}
                </p>
              {/each}
              {#each approval.tools as tool, index (index)}
                <details>
                  <summary>{tool.name}</summary>
                  <pre>{JSON.stringify(tool.args ?? {}, null, 2)}</pre>
                </details>
              {/each}
            </section>
          {/if}
        </li>
      {:else}
        <li class="muted">No messages in this snapshot.</li>
      {/each}
    </ol>
  {:else}
    <p role="status">Loading shared chat…</p>
  {/if}
</div>

<style>
  .shared {
    box-sizing: border-box;
    max-width: 860px;
    padding: var(--space-5);
    padding-top: calc(var(--space-5) + env(safe-area-inset-top));
    padding-right: calc(var(--space-5) + env(safe-area-inset-right));
    padding-bottom: calc(var(--space-5) + var(--safe-bottom));
    padding-left: calc(var(--space-5) + env(safe-area-inset-left));
    margin: 0 auto;
    overflow-wrap: anywhere;
  }
  header {
    border-bottom: 1px solid var(--color-border);
    margin-bottom: var(--space-4);
  }
  header p,
  .muted {
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  h1 {
    font-size: var(--text-lg);
    margin: 0;
  }
  ol {
    list-style: none;
    margin: 0;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: var(--space-4);
  }
  li.user {
    align-self: flex-end;
    max-width: 85%;
  }
  .bubble {
    white-space: pre-wrap;
    padding: var(--space-3);
    background: var(--color-surface-active);
    border-radius: var(--radius-lg) var(--radius-lg) var(--radius-2xs)
      var(--radius-lg);
  }
  .bubble:empty {
    display: none;
  }
  .file {
    margin-bottom: var(--space-2);
  }
  @media (min-width: 1100px) {
    .shared.preview {
      margin-right: min(38vw, 36rem);
    }
  }
  .approval {
    padding: var(--space-3);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md);
  }
  pre {
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
</style>
