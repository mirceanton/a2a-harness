<!--
  Personal Inbox (mockups/workspace): approvals waiting on you, each with a
  View run link when it came from an automation run, plus recent runs filtered
  by state. Admin oversight of other users' approvals is intentionally absent.
-->
<script lang="ts">
  import { onMount } from "svelte";
  import { Code, ConnectError } from "@connectrpc/connect";
  import { clients } from "#lib/api/clients.ts";
  import { approvals } from "#lib/approvals/client.ts";
  import ApprovalCard from "#lib/chat/ApprovalCard.svelte";
  import {
    ApprovalState,
    TaskState,
    type Approval,
    type Run,
  } from "#lib/gen/harness/v1/common_pb.ts";
  import { inboxCount } from "#lib/layout/inbox-count.svelte.ts";
  import Icon from "#lib/layout/Icon.svelte";
  import {
    fetchAllRuns,
    runDate,
    runStateClass,
    runStateLabel,
  } from "#lib/runs/client.ts";

  let items = $state<Approval[]>([]);
  let runs = $state<Run[]>([]);
  let filter = $state("All");
  let error = $state("");
  let loading = $state(true);
  /** chatId → newest run id, for the View run links on automation approvals. */
  let runByChat = $state<Record<string, string>>({});

  const pending = $derived(
    items.filter((a) => a.state === ApprovalState.PENDING),
  );
  const recent = $derived(
    runs.filter(
      (r) =>
        r.startedAt &&
        Number(r.startedAt.seconds) * 1000 > Date.now() - 7 * 86400000,
    ),
  );
  const filtered = $derived(
    recent.filter(
      (r) =>
        filter === "All" ||
        (filter === "Waiting" && r.state === TaskState.INPUT_REQUIRED) ||
        (filter === "Running" &&
          (r.state === TaskState.WORKING || r.state === TaskState.SUBMITTED)) ||
        (filter === "Failed" && r.state === TaskState.FAILED),
    ),
  );

  onMount(() => {
    void load();
  });

  async function load() {
    try {
      let token = "";
      const all: Approval[] = [];
      do {
        const page = await approvals.list("", false, token);
        all.push(...page.approvals);
        inboxCount.value = page.totalPending;
        token = page.nextPageToken;
      } while (token);
      items = all;
      void resolveRuns(all);
    } catch {
      error = "Approvals could not be loaded.";
    }
    try {
      runs = await fetchAllRuns();
    } catch (e) {
      if (ConnectError.from(e).code !== Code.Unimplemented)
        error = error || "Runs could not be loaded.";
    }
    loading = false;
  }

  /** Resolve each approval's chat to its newest run, when one exists. */
  async function resolveRuns(list: Approval[]) {
    const chatIds = [...new Set(list.map((a) => a.chatId).filter(Boolean))];
    const resolved: Record<string, string> = {};
    await Promise.allSettled(
      chatIds.map(async (chatId) => {
        try {
          const page = await clients.inbox.listRuns({ chatId, pageSize: 1 });
          if (page.runs[0]) resolved[chatId] = page.runs[0].id;
        } catch {
          /* No run (plain chat) or runs unavailable: fall back to Open chat. */
        }
      }),
    );
    runByChat = resolved;
  }

  function update(a: Approval) {
    items = items.map((i) => (i.id === a.id ? a : i));
  }
</script>

<svelte:head><title>Inbox</title></svelte:head>
<div class="page">
  <header class="page-heading">
    <div>
      <p class="eyebrow">Personal queue</p>
      <h1 class="page-title">Inbox</h1>
      <p class="lead">Handle requests from your chats and automations.</p>
    </div>
  </header>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if loading}
    <p class="muted">Loading…</p>
  {:else}
    <section class="history-section">
      <div class="section-title">
        <h2>Needs your attention</h2>
        <span class="tag">{pending.length}</span>
      </div>
      {#if items.length}
        <div class="cards">
          {#each items as item (item.id)}
            <div class="request">
              <ApprovalCard approval={item} onchange={update} />
              {#if item.chatId}
                <div class="request-links">
                  {#if runByChat[item.chatId]}
                    <a
                      class="button"
                      href="/inbox/runs/{runByChat[item.chatId]}"
                    >
                      View run <Icon name="arrow" size={15} />
                    </a>
                  {:else}
                    <a class="button" href="/chat/{item.chatId}">Open chat</a>
                  {/if}
                </div>
              {/if}
            </div>
          {/each}
        </div>
      {:else}
        <p class="empty">You’re caught up. No requests are waiting.</p>
      {/if}
    </section>

    <section class="history-section">
      <div class="section-title with-actions">
        <h2>Recent runs</h2>
        <div class="segments" role="group" aria-label="Filter runs">
          {#each ["All", "Waiting", "Running", "Failed"] as option (option)}
            <button
              type="button"
              aria-pressed={filter === option}
              onclick={() => (filter = option)}
            >
              {option}
            </button>
          {/each}
        </div>
      </div>
      {#if filtered.length}
        <div class="history runs">
          {#each filtered as run (run.id)}
            <a href="/inbox/runs/{run.id}">
              <strong>{run.title || "Run"}</strong>
              <span class="run-trigger">{run.triggerDescription}</span>
              <time>{runDate(run)}</time>
              <span class="tag state {runStateClass(run.state)}">
                {runStateLabel(run.state)}
              </span>
            </a>
          {/each}
        </div>
      {:else}
        <p class="empty">
          {filter === "All"
            ? "No runs in the last 7 days."
            : `No ${filter.toLowerCase()} runs in the last 7 days.`}
        </p>
      {/if}
    </section>
  {/if}
</div>

<style>
  .error {
    color: var(--color-danger);
  }
  .cards {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--space-3);
    align-items: start;
  }
  .request {
    display: grid;
    gap: var(--space-2);
    min-width: 0;
  }
  .request-links {
    display: flex;
    gap: 6px;
  }
  .runs .run-trigger {
    color: var(--color-text-subtle);
    font-size: var(--text-xs);
  }
  @media (max-width: 700px) {
    .cards {
      grid-template-columns: 1fr;
    }
    .runs .run-trigger {
      display: none;
    }
  }
</style>
