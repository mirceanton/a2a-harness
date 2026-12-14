<script lang="ts">
  import { onMount } from "svelte";
  import { Code, ConnectError } from "@connectrpc/connect";
  import { clients } from "#lib/api/clients.ts";
  import { approvals } from "#lib/approvals/client.ts";
  import ApprovalCard from "#lib/chat/ApprovalCard.svelte";
  import { inboxCount } from "#lib/layout/inbox-count.svelte.ts";
  import {
    ApprovalState,
    TaskState,
    type Approval,
    type Run,
  } from "#lib/gen/harness/v1/common_pb.ts";
  let items = $state<Approval[]>([]),
    runs = $state<Run[]>([]),
    filter = $state("All"),
    error = $state(""),
    loading = $state(true),
    isAdmin = $state(false),
    showAllUsers = $state(false),
    otherItems = $state<Approval[]>([]),
    otherLoading = $state(false),
    otherError = $state("");
  const filtered = $derived(
    runs.filter(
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
    void loadProfile();
  });
  async function loadProfile() {
    try {
      isAdmin = (await clients.profile.getProfile({})).isAdmin;
    } catch {
      /* Personal inbox remains available. */
    }
  }
  async function toggleAllUsers() {
    showAllUsers = !showAllUsers;
    if (!showAllUsers) return;
    otherLoading = true;
    otherError = "";
    try {
      let token = "";
      const all: Approval[] = [];
      do {
        const page = await approvals.list("", false, token, true);
        all.push(...page.approvals.filter((a) => !a.isOwn));
        token = page.nextPageToken;
      } while (token);
      otherItems = all;
    } catch {
      otherError = "Other users' approvals could not be loaded.";
    } finally {
      otherLoading = false;
    }
  }
  function updateOther(a: Approval) {
    otherItems = otherItems.map((item) => (item.id === a.id ? a : item));
  }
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
    } catch {
      error = "Approvals could not be loaded.";
    }
    try {
      runs = (await clients.inbox.listRuns({})).runs;
    } catch (e) {
      if (ConnectError.from(e).code !== Code.Unimplemented)
        error = error || "Runs could not be loaded.";
    }
    loading = false;
  }
  function update(a: Approval) {
    items = items.map((i) => (i.id === a.id ? a : i));
  }
</script>

<svelte:head><title>Inbox</title></svelte:head>
<div class="inbox">
  <header>
    <div>
      <h1>Inbox</h1>
      <p>Runs started by schedules, webhooks and approvals waiting on you</p>
    </div>
    <nav aria-label="Filter runs">
      {#each ["All", "Waiting", "Running", "Failed"] as option (option)}<button
          class:active={filter === option}
          onclick={() => (filter = option)}
        >
          {option}
        </button>{/each}
    </nav>
  </header>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if loading}<p>Loading…</p>{:else}
    {#if filter === "All" || filter === "Waiting"}<section>
        <h2>
          Waiting for approval · {items.filter(
            (a) => a.state === ApprovalState.PENDING,
          ).length}
        </h2>
        <div class="cards">
          {#each items as item (item.id)}<div>
              <ApprovalCard
                approval={item}
                onchange={update}
              />{#if item.chatId}<a class="open" href="/chat/{item.chatId}">
                  Open chat
                </a>{/if}
            </div>{:else}<p>Nothing waiting for approval.</p>{/each}
        </div>
      </section>{/if}
    {#if isAdmin && (filter === "All" || filter === "Waiting")}
      <section aria-label="All users approvals">
        <button aria-expanded={showAllUsers} onclick={toggleAllUsers}>
          All users
        </button>
        {#if showAllUsers}
          <h2>Other users' pending approvals</h2>
          {#if otherError}<p role="alert">{otherError}</p>{/if}
          {#if otherLoading}<p>Loading…</p>{:else}
            <div class="cards">
              {#each otherItems as item (item.id)}<ApprovalCard
                  approval={item}
                  adminOnly={!item.isOwn}
                  onchange={updateOther}
                />{:else}<p>No other users' pending approvals.</p>{/each}
            </div>
          {/if}
        {/if}
      </section>
    {/if}
    <section>
      <h2>Recent runs</h2>
      {#if filtered.length}<div class="runs">
          {#each filtered as run (run.id)}<a
              class="run"
              href="/chat/{run.chatId}"
            >
              <strong>{run.title || "Run"}</strong><span>
                {run.triggerDescription}
              </span><span>{run.target?.name}</span><span>
                {TaskState[run.state]?.toLowerCase().replaceAll("_", " ")}
              </span>
            </a>{/each}
        </div>{:else}<p>No recent runs.</p>{/if}
    </section>
  {/if}
</div>

<style>
  .inbox {
    padding: 28px 32px;
    overflow: auto;
    height: 100%;
    box-sizing: border-box;
    max-width: 1100px;
    margin: 0 auto;
  }
  header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-4);
  }
  h1 {
    font-size: 24px;
    margin: 0;
  }
  header p {
    color: var(--color-text-muted);
    margin: 6px 0 0;
  }
  nav {
    display: flex;
    gap: 6px;
    flex-wrap: wrap;
  }
  button,
  .open {
    background: transparent;
    color: var(--color-text);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    padding: 10px 14px;
    cursor: pointer;
    font-size: var(--text-sm);
  }
  button.active {
    background: var(--color-surface-active);
  }
  section {
    margin-top: 28px;
  }
  h2 {
    font-size: var(--text-xs);
    text-transform: uppercase;
    color: var(--color-text-muted);
    letter-spacing: 0.05em;
  }
  section:first-of-type h2 {
    color: var(--color-warning);
  }
  .cards {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: var(--space-3);
  }
  .open {
    display: inline-block;
    text-decoration: none;
    margin-top: var(--space-2);
  }
  .runs {
    border: 1px solid var(--color-border);
    border-radius: var(--radius-lg);
  }
  .run {
    display: grid;
    grid-template-columns: 2fr 1fr 1fr 1fr;
    gap: var(--space-3);
    padding: var(--space-3);
    color: var(--color-text);
    text-decoration: none;
    border-bottom: 1px solid var(--color-border);
  }
  .run:last-child {
    border: 0;
  }
  @media (max-width: 1023.98px), (pointer: coarse) {
    .open {
      display: inline-flex;
      align-items: center;
      min-height: var(--tap-target);
    }
    .run {
      min-height: var(--tap-target);
    }
  }
  @media (max-width: 700px) {
    .inbox {
      padding: var(--space-4);
    }
    header {
      display: block;
    }
    h1,
    header p {
      display: none;
    }
    .cards {
      grid-template-columns: 1fr;
    }
    .run {
      grid-template-columns: 1fr auto;
    }
  }
</style>
