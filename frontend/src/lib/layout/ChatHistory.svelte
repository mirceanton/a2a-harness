<script lang="ts">
  import { afterNavigate } from "$app/navigation";
  import { page } from "$app/state";
  import { onMount } from "svelte";
  import AgentAvatar from "../chat/AgentAvatar.svelte";
  import { GROUP_LABELS, history, type Filter } from "../chat/history.svelte";
  import Icon from "./Icon.svelte";

  let sentinel = $state<HTMLElement>();

  const activeId = $derived(
    page.url.pathname.startsWith("/chat/")
      ? decodeURIComponent(page.url.pathname.slice("/chat/".length))
      : "",
  );

  const value = $derived(
    history.filter.kind === "agent"
      ? `agent:${history.filter.name}`
      : history.filter.kind,
  );

  onMount(() => {
    void history.init();
    if (typeof IntersectionObserver === "undefined" || !sentinel) return;
    const io = new IntersectionObserver((entries) => {
      if (entries.some((e) => e.isIntersecting)) void history.loadMore();
    });
    io.observe(sentinel);
    return () => io.disconnect();
  });

  afterNavigate(({ shallow, type }) => {
    if (shallow && type === "goto") return;
    if (history.loaded) void history.refresh();
  });

  function pick(e: Event) {
    const v = (e.target as HTMLSelectElement).value;
    const f: Filter =
      v === "models"
        ? { kind: "models" }
        : v.startsWith("agent:")
          ? { kind: "agent", name: v.slice(6) }
          : { kind: "all" };
    void history.setFilter(f);
  }
</script>

<!--
  Grouped chat history (Today / Yesterday / This week / Earlier) with the
  All / model / agent filter. One shared list (lib/chat/history) serves the
  docked sidebar and the drawer.
-->

<section class="history" aria-label="Chats">
  <div class="head">
    <span class="title">Chats</span>
    <label class="sr-only" for="chat-filter">Filter chats</label>
    <select id="chat-filter" {value} onchange={pick}>
      <option value="all">All</option>
      <option value="models">Model chats</option>
      {#each history.agents as name (name)}
        <option value="agent:{name}">{name}</option>
      {/each}
    </select>
  </div>

  {#each history.groups as g (g.group)}
    <div class="group">{GROUP_LABELS[g.group]}</div>
    {#each g.chats as chat (chat.id)}
      <a
        class="row"
        class:on={chat.id === activeId}
        href="/chat/{chat.id}"
        aria-current={chat.id === activeId ? "page" : undefined}
      >
        {#if chat.target?.target.case === "agent"}
          <AgentAvatar name={chat.target.target.value.name} />
        {:else}
          <span class="glyph" aria-hidden="true">
            <Icon name="chat" size={13} />
          </span>
        {/if}
        <span class="label">{chat.title || "New chat"}</span>
        {#if chat.waitingForApproval}
          <span class="dot" role="img" aria-label="Needs approval"></span>
        {/if}
      </a>
    {/each}
  {/each}

  {#if history.loaded && history.groups.length === 0}
    <p class="empty">Your chats will appear here.</p>
  {:else if history.failed && !history.loaded}
    <p class="empty">Chats couldn't be loaded.</p>
  {/if}
  {#if history.hasMore}
    <button
      type="button"
      class="more"
      onclick={() => history.loadMore()}
      disabled={history.loading}
    >
      Load more
    </button>
  {/if}
  <div bind:this={sentinel} class="sentinel"></div>
</section>

<style>
  .history {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    padding: 18px 4px 0 12px;
  }
  .title {
    font-size: var(--text-sm);
    font-weight: 600;
    color: var(--color-text-secondary);
  }
  select {
    width: 117px;
    min-width: 0;
    background: var(--color-surface);
    color: var(--color-text-nav);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-xs);
    height: 28px;
    padding: 0 6px;
    font-size: var(--text-xs);
  }
  .group {
    padding: 14px 12px 4px;
    font-size: var(--text-xs);
    font-weight: 500;
    color: var(--color-text-subtle);
  }
  .row {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 7px 12px;
    border-radius: var(--radius-sm);
    font-size: var(--text-sm);
    font-weight: 400;
    color: var(--color-text-nav);
    text-decoration: none;
  }
  .row:hover {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }
  .row.on {
    background: var(--color-surface-active);
    color: var(--color-text);
  }
  .glyph {
    width: 22px;
    height: 22px;
    flex-shrink: 0;
    border-radius: var(--radius-xs);
    background: var(--color-surface-active);
    color: var(--color-text-subtle);
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .label {
    flex: 1;
    min-width: 0;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .dot {
    width: 8px;
    height: 8px;
    border-radius: 50%;
    background: var(--color-warning);
    flex-shrink: 0;
  }
  .empty {
    margin: 0;
    padding: 14px 12px;
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
  }
  .more {
    margin: var(--space-2) 12px;
    background: transparent;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    color: var(--color-text-nav);
    font-size: var(--text-xs);
    height: 28px;
    padding: 0 var(--space-3);
    cursor: pointer;
  }
  .sentinel {
    height: 1px;
  }
  @media (max-width: 1023px), (pointer: coarse) {
    .row {
      min-height: var(--tap-target);
    }
  }
</style>
