<!--
  Chat library (mockups/workspace "All chats"): every conversation, active and
  archived, with bulk rename / archive / restore / delete. Mutations go through
  ChatService.UpdateChat / DeleteChat; the sidebar list and search index are
  refreshed afterwards.
-->
<script lang="ts">
  import { onMount } from "svelte";
  import { SvelteSet } from "svelte/reactivity";
  import { clients } from "#lib/api/clients.ts";
  import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
  import AgentAvatar from "#lib/chat/AgentAvatar.svelte";
  import { history } from "#lib/chat/history.svelte.ts";
  import { browserTimeZone } from "#lib/chat/history.svelte.ts";
  import { ArchiveFilter, type Chat } from "#lib/gen/harness/v1/chat_pb.ts";
  import Icon from "#lib/layout/Icon.svelte";
  import { openSearch } from "#lib/search/search.svelte.ts";
  import { invalidateIndex } from "#lib/search/engine.ts";

  type LibraryFilter = "Active" | "Archived" | "All";
  const FILTER_NAMES = ["Active", "Archived", "All"] as const;
  const FILTERS: Record<LibraryFilter, ArchiveFilter> = {
    Active: ArchiveFilter.ACTIVE,
    Archived: ArchiveFilter.ARCHIVED,
    All: ArchiveFilter.ALL,
  };

  let chats = $state<Chat[]>([]);
  let filter = $state<LibraryFilter>("Active");
  let loading = $state(true);
  let error = $state("");
  let notice = $state("");
  let selected = new SvelteSet<string>();
  let busy = $state(false);

  // Dialogs: rename (one input per selected chat) and delete confirmation.
  let renaming = $state(false);
  let renameTitles = $state<Record<string, string>>({});
  let deleting = $state(false);
  let dialogError = $state("");
  let selectAllEl = $state<HTMLInputElement>();

  const selectedChats = $derived(chats.filter((c) => selected.has(c.id)));
  const allSelected = $derived(
    chats.length > 0 && selectedChats.length === chats.length,
  );
  const someSelected = $derived(selectedChats.length > 0 && !allSelected);

  $effect(() => {
    if (selectAllEl) selectAllEl.indeterminate = someSelected;
  });

  function agentName(chat: Chat): string {
    const t = chat.target?.target;
    return t?.case === "agent" ? t.value.name : "Model chat";
  }

  function updated(chat: Chat): string {
    if (!chat.updatedAt) return "";
    return new Date(Number(chat.updatedAt.seconds) * 1000).toLocaleString(
      undefined,
      {
        month: "short",
        day: "numeric",
        hour: "2-digit",
        minute: "2-digit",
      },
    );
  }

  async function load() {
    loading = true;
    error = "";
    const generation = ++loadGeneration;
    try {
      const all: Chat[] = [];
      let pageToken = "";
      do {
        const page = await clients.chat.listChats({
          pageSize: 100,
          pageToken,
          timeZone: browserTimeZone(),
          archiveFilter: FILTERS[filter],
        });
        for (const group of page.groups) all.push(...group.chats);
        pageToken = page.nextPageToken;
      } while (pageToken);
      if (generation !== loadGeneration) return;
      chats = all;
      selected.clear();
    } catch (e) {
      if (generation !== loadGeneration) return;
      if (!redirectIfUnauthenticated(e)) error = "Chats couldn’t be loaded.";
    } finally {
      if (generation === loadGeneration) loading = false;
    }
  }
  let loadGeneration = 0;

  /** Open a <dialog> as a modal: native focus handling and Esc to close. */
  function modal(node: HTMLDialogElement) {
    node.showModal();
  }

  function setFilter(f: LibraryFilter) {
    filter = f;
    void load();
  }

  function toggle(id: string) {
    if (selected.has(id)) selected.delete(id);
    else selected.add(id);
  }

  function toggleAll() {
    if (allSelected) selected.clear();
    else for (const c of chats) selected.add(c.id);
  }

  function afterMutation(message: string) {
    notice = message;
    invalidateIndex();
    history.refreshSoon(300);
    void load();
  }

  function openRename() {
    renameTitles = Object.fromEntries(
      selectedChats.map((c) => [c.id, c.title]),
    );
    dialogError = "";
    renaming = true;
  }

  async function saveRenames() {
    const entries = Object.entries(renameTitles).map(([id, title]) => ({
      id,
      title: title.trim(),
    }));
    if (entries.some((e) => !e.title || [...e.title].length > 120)) {
      dialogError = "Titles must be 1–120 characters.";
      return;
    }
    busy = true;
    dialogError = "";
    try {
      const results = await Promise.allSettled(
        entries.map((e) =>
          clients.chat.updateChat({ chatId: e.id, title: e.title }),
        ),
      );
      const failed = results.filter((r) => r.status === "rejected").length;
      renaming = false;
      afterMutation(
        failed
          ? `${entries.length - failed} renamed, ${failed} failed.`
          : `${entries.length} ${entries.length === 1 ? "chat" : "chats"} renamed.`,
      );
    } finally {
      busy = false;
    }
  }

  async function setArchived(archived: boolean) {
    const targets = selectedChats.filter((c) => c.archived !== archived);
    if (!targets.length) return;
    busy = true;
    try {
      const results = await Promise.allSettled(
        targets.map((c) => clients.chat.updateChat({ chatId: c.id, archived })),
      );
      const failed = results.filter((r) => r.status === "rejected").length;
      const done = targets.length - failed;
      afterMutation(
        `${done} ${done === 1 ? "chat" : "chats"} ${archived ? "archived" : "restored"}${failed ? `, ${failed} failed` : ""}.`,
      );
    } finally {
      busy = false;
    }
  }

  async function confirmDelete() {
    const targets = [...selectedChats];
    busy = true;
    dialogError = "";
    try {
      const results = await Promise.allSettled(
        targets.map((c) => clients.chat.deleteChat({ chatId: c.id })),
      );
      const failed = results.filter((r) => r.status === "rejected").length;
      deleting = false;
      afterMutation(
        `${targets.length - failed} ${targets.length - failed === 1 ? "chat" : "chats"} deleted${failed ? `, ${failed} failed` : ""}.`,
      );
    } catch (e) {
      dialogError = String(e);
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    void load();
  });
</script>

<svelte:head><title>All chats</title></svelte:head>

<div class="page">
  <header class="page-heading">
    <div>
      <p class="eyebrow">Chat library</p>
      <h1 class="page-title">All chats</h1>
      <p class="lead">Find, organize, and revisit your conversations.</p>
    </div>
    <a class="button primary" href="/">
      <Icon name="plus" size={17} /> New chat
    </a>
  </header>

  <div class="toolbar">
    <div class="segments" role="group" aria-label="Filter chats">
      {#each FILTER_NAMES as f (f)}
        <button
          type="button"
          aria-pressed={filter === f}
          onclick={() => setFilter(f)}
        >
          {f}
        </button>
      {/each}
    </div>
    <button type="button" class="button" onclick={openSearch}>
      <Icon name="search" size={16} /> Search chats <kbd>⌘K</kbd>
    </button>
  </div>

  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if notice}<p class="notice" role="status">{notice}</p>{/if}

  <div class="selection-bar">
    {#if selectedChats.length}
      <strong>{selectedChats.length} selected</strong>
      <div class="batch-actions">
        <button type="button" class="small-button" onclick={openRename}>
          <Icon name="edit" size={15} /> Rename
        </button>
        {#if selectedChats.some((c) => !c.archived)}
          <button
            type="button"
            class="small-button"
            disabled={busy}
            onclick={() => void setArchived(true)}
          >
            <Icon name="archive" size={15} /> Archive
          </button>
        {/if}
        {#if selectedChats.some((c) => c.archived)}
          <button
            type="button"
            class="small-button"
            disabled={busy}
            onclick={() => void setArchived(false)}
          >
            <Icon name="archive" size={15} /> Restore
          </button>
        {/if}
        <button
          type="button"
          class="small-button danger"
          onclick={() => {
            dialogError = "";
            deleting = true;
          }}
        >
          <Icon name="trash" size={15} /> Delete
        </button>
      </div>
    {:else}
      <span>
        {chats.length}
        {chats.length === 1 ? "conversation" : "conversations"}
      </span>
      <span class="selection-hint">Select chats to manage them together</span>
    {/if}
  </div>

  {#if loading}
    <p class="muted">Loading chats…</p>
  {:else}
    <table class="chat-table">
      <thead>
        <tr>
          <th class="select-cell">
            <input
              bind:this={selectAllEl}
              type="checkbox"
              aria-label="Select all visible chats"
              checked={allSelected}
              disabled={!chats.length}
              onchange={toggleAll}
            />
          </th>
          <th>Conversation</th>
          <th class="agent-cell">Agent</th>
          <th>Updated</th>
        </tr>
      </thead>
      <tbody>
        {#each chats as chat (chat.id)}
          <tr class:selected={selected.has(chat.id)}>
            <td class="select-cell">
              <label class="row-select">
                <input
                  type="checkbox"
                  aria-label="Select {chat.title || 'New chat'}"
                  checked={selected.has(chat.id)}
                  onchange={() => toggle(chat.id)}
                />
              </label>
            </td>
            <td class="title-cell">
              <a class="row-title" href="/chat/{chat.id}">
                {chat.title || "New chat"}
                {#if chat.archived}<span class="tag">Archived</span>{/if}
              </a>
            </td>
            <td class="agent-cell">
              <span class="row-agent">
                {#if chat.target?.target.case === "agent"}
                  <AgentAvatar name={chat.target.target.value.name} size={20} />
                {:else}
                  <Icon name="chat" size={14} />
                {/if}
                {agentName(chat)}
              </span>
            </td>
            <td class="date-cell">{updated(chat)}</td>
          </tr>
        {/each}
      </tbody>
    </table>
    {#if !chats.length}
      <p class="empty">
        No {filter === "Archived" ? "archived " : ""}conversations here yet.
      </p>
    {/if}
  {/if}
</div>

{#if renaming}
  <dialog
    class="form-dialog"
    aria-label="Rename chats"
    use:modal
    onclose={() => (renaming = false)}
  >
    <form
      onsubmit={(e) => {
        e.preventDefault();
        void saveRenames();
      }}
    >
      <h2>
        Rename {selectedChats.length}
        {selectedChats.length === 1 ? "chat" : "chats"}
      </h2>
      <p>Set a new title for each selected conversation.</p>
      <div class="rename-fields">
        {#each selectedChats as chat (chat.id)}
          <label>
            {chat.title || "New chat"}
            <input
              bind:value={renameTitles[chat.id]}
              maxlength={120}
              required
            />
          </label>
        {/each}
      </div>
      {#if dialogError}<p class="error" role="alert">{dialogError}</p>{/if}
      <div class="dialog-actions">
        <button type="button" class="button" onclick={() => (renaming = false)}>
          Cancel
        </button>
        <button type="submit" class="button primary" disabled={busy}>
          {busy ? "Saving…" : "Save titles"}
        </button>
      </div>
    </form>
  </dialog>
{/if}

{#if deleting}
  <dialog
    class="form-dialog"
    aria-label="Delete chats"
    use:modal
    onclose={() => (deleting = false)}
  >
    <h2>
      Delete {selectedChats.length}
      {selectedChats.length === 1 ? "chat" : "chats"}?
    </h2>
    <p>
      These conversations and their messages will be permanently removed. This
      cannot be undone.
    </p>
    {#if dialogError}<p class="error" role="alert">{dialogError}</p>{/if}
    <div class="dialog-actions">
      <button type="button" class="button" onclick={() => (deleting = false)}>
        Cancel
      </button>
      <button
        type="button"
        class="button destructive"
        disabled={busy}
        onclick={() => void confirmDelete()}
      >
        {busy ? "Deleting…" : "Delete chats"}
      </button>
    </div>
  </dialog>
{/if}

<style>
  .toolbar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 10px;
    flex-wrap: wrap;
  }
  .error {
    color: var(--color-danger);
  }
  .notice {
    color: var(--color-success);
    font-size: var(--text-sm);
    margin: 10px 0 0;
  }
  .selection-bar {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 8px;
    margin: 12px 0 0;
    padding: 5px 2px;
    min-height: 43px;
    color: var(--color-text-subtle);
    font-size: var(--text-xs);
  }
  .selection-bar strong {
    flex: none;
    color: var(--color-accent);
  }
  .batch-actions {
    display: flex;
    flex-wrap: wrap;
    justify-content: flex-end;
    gap: 2px;
  }
  .chat-table {
    width: 100%;
    border-collapse: separate;
    border-spacing: 0;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-md);
    text-align: left;
    overflow-wrap: anywhere;
  }
  .chat-table th,
  .chat-table td {
    border-bottom: 1px solid var(--color-border);
  }
  .chat-table tbody tr:last-child td {
    border-bottom: 0;
  }
  .chat-table th {
    background: var(--color-surface);
    color: var(--color-text-subtle);
    font-size: 10px;
    font-weight: 700;
    text-transform: uppercase;
    letter-spacing: 0.09em;
    height: 38px;
    padding: 0 10px;
  }
  .chat-table td {
    height: var(--row);
    padding: 0 10px;
  }
  .select-cell {
    padding: 0;
    text-align: center;
    width: 42px;
  }
  .row-select {
    display: grid;
    min-height: var(--row);
    place-items: center;
    cursor: pointer;
  }
  input[type="checkbox"] {
    width: 15px;
    height: 15px;
    cursor: pointer;
  }
  .chat-table tbody tr:hover {
    background: var(--color-surface-input);
  }
  .chat-table tbody tr.selected {
    background: color-mix(in srgb, var(--color-accent) 9%, var(--color-bg));
  }
  .title-cell {
    width: 56%;
  }
  .row-title {
    display: inline-flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 5px 8px;
    font-weight: 550;
    padding: 8px 0;
    color: var(--color-text);
    text-decoration: none;
  }
  .row-title:hover {
    color: var(--color-accent);
  }
  .row-agent {
    color: var(--color-text-muted);
    display: flex;
    align-items: center;
    gap: 7px;
    font-size: var(--text-xs);
  }
  .date-cell {
    white-space: nowrap;
    color: var(--color-text-subtle);
    font-size: var(--text-xs);
  }
  .rename-fields {
    max-height: 47dvh;
    overflow: auto;
    padding: 3px;
    display: grid;
    gap: 9px;
  }
  .rename-fields label {
    display: grid;
    gap: 4px;
    color: var(--color-text-muted);
    font-size: var(--text-xs);
    overflow-wrap: anywhere;
  }
  @media (max-width: 700px) {
    .agent-cell {
      display: none;
    }
    .title-cell {
      width: auto;
    }
  }
</style>
