<!--
  ⌘K chat search: keyword matches over titles, agents and message text
  (archived chats included), plus opt-in in-browser semantic search.
  Mounted once in AppShell; opened from the sidebar, the chats toolbar or ⌘K.
-->
<script lang="ts">
  import { goto } from "$app/navigation";
  import Icon from "#lib/layout/Icon.svelte";
  import { searchDialog } from "./search.svelte.ts";
  import {
    getIndex,
    keywordSearch,
    semanticSearch,
    type IndexedChat,
    type KeywordHit,
    type SemanticHit,
  } from "./engine.ts";

  let dialogEl = $state<HTMLDialogElement>();
  let inputEl = $state<HTMLInputElement>();
  let query = $state("");
  let semanticEnabled = $state(false);
  let index = $state<IndexedChat[]>([]);
  let indexState = $state<"loading" | "ready" | "error">("loading");
  let hits = $state<KeywordHit[]>([]);
  let related = $state<SemanticHit[]>([]);
  let relatedState = $state<"idle" | "loading" | "ready" | "error">("idle");
  let active = $state(0);
  let debounce: ReturnType<typeof setTimeout> | undefined;
  let semanticDelay: ReturnType<typeof setTimeout> | undefined;

  const rows = $derived([
    ...hits.map((h) => ({
      chat: h.chat,
      message:
        h.messageIndex >= 0 ? h.chat.messages[h.messageIndex] : undefined,
    })),
    ...related.map((h) => ({
      chat: h.chat,
      message: h.chat.messages[h.messageIndex],
    })),
  ]);

  function close() {
    searchDialog.open = false;
  }

  function openResult(i: number) {
    const row = rows[i];
    if (!row) return;
    close();
    void goto(`/chat/${encodeURIComponent(row.chat.id)}`);
  }

  function runSemantic() {
    clearTimeout(semanticDelay);
    related = [];
    relatedState = "idle";
    const q = query;
    if (!semanticEnabled || !q.trim() || indexState !== "ready") return;
    relatedState = "loading";
    const literal = new Set(hits.map((h) => h.chat.id));
    const isCurrent = () => searchDialog.open && semanticEnabled && query === q;
    semanticDelay = setTimeout(async () => {
      try {
        const matches = await semanticSearch(
          q,
          index.filter((c) => !literal.has(c.id)),
          isCurrent,
        );
        if (!isCurrent()) return;
        related = matches;
        relatedState = "ready";
      } catch {
        if (isCurrent()) relatedState = "error";
      }
    }, 250);
  }

  function runSearch() {
    clearTimeout(debounce);
    debounce = setTimeout(() => {
      hits = keywordSearch(index, query);
      active = 0;
      runSemantic();
    }, 120);
  }

  // Open/close follows the shared state; loading the index starts on open.
  $effect(() => {
    if (searchDialog.open) {
      query = "";
      hits = [];
      related = [];
      relatedState = "idle";
      active = 0;
      dialogEl?.showModal();
      inputEl?.focus();
      if (indexState !== "ready") {
        indexState = "loading";
        getIndex()
          .then((chats) => {
            index = chats;
            indexState = "ready";
            hits = keywordSearch(chats, "");
          })
          .catch(() => (indexState = "error"));
      } else {
        hits = keywordSearch(index, "");
      }
    } else {
      clearTimeout(debounce);
      clearTimeout(semanticDelay);
      if (dialogEl?.open) dialogEl.close();
    }
  });

  function onKeydown(e: KeyboardEvent) {
    if (e.key === "ArrowDown") {
      e.preventDefault();
      active = Math.min(active + 1, rows.length - 1);
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      active = Math.max(active - 1, 0);
    } else if (e.key === "Enter") {
      e.preventDefault();
      openResult(active);
    } else if (e.key === "Escape") {
      // The search input consumes Escape to clear its value, so close here
      // rather than relying on the dialog's native cancel.
      e.preventDefault();
      close();
    }
  }

  function toggleSemantic() {
    semanticEnabled = !semanticEnabled;
    runSemantic();
  }

  const shortcut =
    typeof navigator !== "undefined" &&
    /Mac|iPhone|iPad/.test(navigator.platform)
      ? "⌘K"
      : "Ctrl K";
</script>

<svelte:window
  onkeydown={(e) => {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
      e.preventDefault();
      searchDialog.open = !searchDialog.open;
    }
  }}
/>

<dialog
  bind:this={dialogEl}
  class="search-dialog"
  aria-label="Search chats"
  onclose={close}
  onclick={(e) => e.target === dialogEl && close()}
  onkeydown={onKeydown}
>
  <div class="search-input">
    <Icon name="search" size={22} />
    <input
      bind:this={inputEl}
      bind:value={query}
      type="search"
      aria-label="Search chats"
      placeholder="Search titles, messages, or agents…"
      autocomplete="off"
      oninput={runSearch}
    />
    <button
      type="button"
      class="icon-button"
      aria-label="Close search"
      onclick={close}
    >
      <Icon name="close" size={18} />
    </button>
  </div>
  <div class="search-mode">
    <button
      type="button"
      class="small-button"
      aria-pressed={semanticEnabled}
      onclick={toggleSemantic}
    >
      <Icon name="spark" size={15} /> Search by meaning
    </button>
    <span>
      About 25 MB on first use. Chat text and searches stay in this browser.
    </span>
  </div>
  <div class="results">
    {#if indexState === "loading"}
      <p class="eyebrow" role="status">Loading chats…</p>
    {:else if indexState === "error"}
      <p class="empty" role="alert">Chats couldn’t be loaded for search.</p>
    {:else}
      <p class="eyebrow" role="status">
        {query.trim()
          ? `${hits.length} keyword ${hits.length === 1 ? "match" : "matches"}`
          : "Recent chats"}
      </p>
      {#each hits as hit, i (hit.chat.id)}
        {@const row = rows[i]}
        <a
          class="search-result"
          class:active={active === i}
          href="/chat/{hit.chat.id}"
          onclick={(e) => {
            e.preventDefault();
            openResult(i);
          }}
          onmousemove={() => (active = i)}
        >
          <Icon name="chat" size={18} />
          <div>
            <strong>{hit.chat.title}</strong>
            <small>
              {hit.chat.agentName}{row.message ? ` · ${row.message.text}` : ""}
            </small>
          </div>
          {#if hit.chat.archived}<span class="tag">Archived</span>{/if}
          <Icon name="right" size={15} />
        </a>
      {:else}
        <p class="empty">No keyword matches.</p>
      {/each}
      {#if relatedState !== "idle"}
        <section class="related-results" aria-label="Semantic results">
          {#if relatedState === "loading"}
            <p class="eyebrow" role="status">Finding related messages…</p>
          {:else if relatedState === "error"}
            <p class="empty" role="status">
              The search model couldn’t load or run. Keyword search is still
              available.
            </p>
          {:else}
            <p class="eyebrow" role="status">
              Related by meaning · {related.length}
            </p>
            {#each related as hit, i (hit.chat.id)}
              {@const rowIndex = hits.length + i}
              <a
                class="search-result"
                class:active={active === rowIndex}
                href="/chat/{hit.chat.id}"
                onclick={(e) => {
                  e.preventDefault();
                  openResult(rowIndex);
                }}
                onmousemove={() => (active = rowIndex)}
              >
                <Icon name="chat" size={18} />
                <div>
                  <strong>{hit.chat.title}</strong>
                  <small>
                    {hit.chat.agentName} · {hit.chat.messages[hit.messageIndex]
                      ?.text}
                  </small>
                </div>
                {#if hit.chat.archived}<span class="tag">Archived</span>{/if}
                <Icon name="right" size={15} />
              </a>
            {:else}
              <p class="empty">No close matches by meaning.</p>
            {/each}
          {/if}
        </section>
      {/if}
    {/if}
  </div>
  <footer class="search-footer">
    <span>Search includes archived chats</span>
    <span>
      <kbd>↵</kbd> Open &nbsp; <kbd>Esc</kbd> Close &nbsp; <kbd>{shortcut}</kbd> Toggle
    </span>
  </footer>
</dialog>

<style>
  .search-dialog {
    margin: min(16vh, 130px) auto auto;
  }
  .search-input {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 10px 13px;
    color: var(--color-text-muted);
    border-bottom: 1px solid var(--color-border);
  }
  .search-input input {
    min-width: 0;
    width: 100%;
    border: 0;
    padding: 5px 0;
    outline: none;
    color: var(--color-text);
    background: transparent;
    font-size: var(--text-md);
  }
  .icon-button {
    display: inline-grid;
    place-items: center;
    width: 32px;
    height: 32px;
    padding: 0;
    background: transparent;
    color: var(--color-text-muted);
    border: 0;
    border-radius: var(--radius-xs);
    cursor: pointer;
  }
  .icon-button:hover {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }
  .search-mode {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 3px 10px;
    padding: 6px 12px;
    border-bottom: 1px solid var(--color-border);
    color: var(--color-text-muted);
    font-size: 11px;
  }
  .search-mode button[aria-pressed="true"] {
    color: var(--color-accent);
    background: var(--color-surface-active);
  }
  .results {
    padding: 8px 9px;
    max-height: min(58dvh, 420px);
    overflow: auto;
  }
  .results .eyebrow {
    color: var(--color-text-subtle);
    padding: 4px 7px 6px;
    margin: 0;
  }
  .search-result {
    display: flex;
    align-items: center;
    gap: 9px;
    padding: 8px;
    border-radius: 7px;
    min-height: 49px;
    color: var(--color-text);
    text-decoration: none;
  }
  .search-result:hover,
  .search-result.active {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }
  .search-result div {
    min-width: 0;
    flex: 1;
  }
  .search-result strong,
  .search-result small {
    display: block;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  }
  .search-result small {
    color: var(--color-text-muted);
  }
  .search-result > :global(svg) {
    color: var(--color-text-muted);
    flex: none;
  }
  .related-results {
    border-top: 1px solid var(--color-border);
    margin-top: 8px;
    padding-top: 5px;
  }
  .search-footer {
    border-top: 1px solid var(--color-border);
    color: var(--color-text-subtle);
    display: flex;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 5px;
    padding: 8px 13px;
    font-size: 11px;
  }
  .empty {
    margin: 4px 7px;
  }
</style>
