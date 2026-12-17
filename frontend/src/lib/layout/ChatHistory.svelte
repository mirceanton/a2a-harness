<script lang="ts">
  import { afterNavigate, goto } from "$app/navigation";
  import { page } from "$app/state";
  import { onMount } from "svelte";
  import { clients } from "../api/clients";
  import {
    describeActionError,
    MAX_TITLE_LENGTH,
    validateTitle,
    type ChatAction,
  } from "../chat/actions";
  import AgentAvatar from "../chat/AgentAvatar.svelte";
  import { GROUP_LABELS, history, type Filter } from "../chat/history.svelte";
  import type { Chat } from "../gen/harness/v1/chat_pb";
  import ChatContextMenu from "./ChatContextMenu.svelte";
  import Button from "../ui/Button.svelte";
  import ConfirmDialog from "../ui/ConfirmDialog.svelte";
  import Select from "../ui/Select.svelte";
  import Icon from "./Icon.svelte";

  let sentinel = $state<HTMLElement>();
  let scroller = $state<HTMLElement>();
  let canScroll = $state(false);

  function updateFade() {
    if (!scroller) return;
    canScroll =
      scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight > 4;
  }
  $effect(() => {
    void history.groups;
    void history.hasMore;
    queueMicrotask(updateFade);
  });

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

  // ---- row actions -------------------------------------------------------------------------------------
  let menu = $state<{ chat: Chat; x: number; y: number } | null>(null);
  let menuInvoker: HTMLElement | null = null;
  let renameTarget = $state<Chat | null>(null);
  let renameValue = $state("");
  let renameError = $state("");
  let deleteTarget = $state<Chat | null>(null);
  let deleteError = $state("");
  let renameDialog = $state<HTMLDialogElement>();
  const uid = $props.id();
  const renameHeading = `${uid}-rename-heading`;
  const renameInputId = `${uid}-rename-input`;
  let busy = $state(false);
  let error = $state("");
  let status = $state("");
  let undoId = $state("");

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

  const filterOptions = $derived([
    { value: "all", label: "All" },
    { value: "models", label: "Model chats" },
    { value: "archived", label: "Archived" },
    ...history.agents.map((name) => ({ value: `agent:${name}`, label: name })),
  ]);

  function pick(v: string) {
    const f: Filter =
      v === "models"
        ? { kind: "models" }
        : v === "archived"
          ? { kind: "archived" }
          : v.startsWith("agent:")
            ? { kind: "agent", name: v.slice(6) }
            : { kind: "all" };
    void history.setFilter(f);
  }

  function openMenu(chat: Chat, x: number, y: number, invoker: HTMLElement) {
    menuInvoker = invoker;
    menu = { chat, x, y };
  }

  function closeMenu() {
    menu = null;
    if (menuInvoker?.isConnected) menuInvoker.focus();
    menuInvoker = null;
  }

  function onRowContextMenu(e: MouseEvent, chat: Chat) {
    e.preventDefault();
    openMenu(chat, e.clientX, e.clientY, e.currentTarget as HTMLElement);
  }

  function onKebabClick(e: MouseEvent, chat: Chat) {
    const btn = e.currentTarget as HTMLElement;
    const r = btn.getBoundingClientRect();
    openMenu(chat, r.left, r.bottom + 4, btn);
  }

  // The keyboard equivalent of right-click, on the row link itself.
  function onRowKeydown(e: KeyboardEvent, chat: Chat) {
    if (e.key !== "ContextMenu" && !(e.shiftKey && e.key === "F10")) return;
    e.preventDefault();
    const r = (e.currentTarget as HTMLElement).getBoundingClientRect();
    openMenu(chat, r.left + 24, r.top + 8, e.currentTarget as HTMLElement);
  }

  function onMenuAction(action: ChatAction) {
    const chat = menu?.chat;
    menu = null;
    const invoker = menuInvoker;
    menuInvoker = null;
    // Focus returns to the opener; a dialog opened next takes it from there and gives it back on close.
    if (invoker?.isConnected) invoker.focus();
    if (!chat) return;
    error = "";
    status = "";
    undoId = "";
    switch (action) {
      case "rename":
        renameTarget = chat;
        renameValue = chat.title;
        renameError = "";
        renameDialog?.showModal();
        break;
      case "delete":
        deleteTarget = chat;
        deleteError = "";
        break;
      case "archive":
        void archive(chat.id);
        break;
      case "unarchive":
        void unarchive(chat.id);
        break;
      case "regenerate":
        void regenerate(chat.id);
        break;
    }
  }

  async function archive(chatId: string) {
    busy = true;
    error = "";
    try {
      await clients.chat.archiveChat({ chatId });
      status = "Chat archived.";
      undoId = chatId;
      await history.refresh();
    } catch (err) {
      error = describeActionError(err, "Couldn’t archive the chat.");
    } finally {
      busy = false;
    }
  }

  async function unarchive(chatId: string) {
    busy = true;
    error = "";
    try {
      await clients.chat.unarchiveChat({ chatId });
      status = "Chat restored to your history.";
      undoId = "";
      await history.refresh();
    } catch (err) {
      error = describeActionError(err, "Couldn’t restore the chat.");
    } finally {
      busy = false;
    }
  }

  async function regenerate(chatId: string) {
    busy = true;
    error = "";
    try {
      await clients.chat.regenerateChatTitle({ chatId });
      status = "A new title is being generated.";
      history.refreshSoon(3000);
    } catch (err) {
      error = describeActionError(err, "Couldn’t regenerate the title.");
    } finally {
      busy = false;
    }
  }

  async function saveRename(e: SubmitEvent) {
    e.preventDefault();
    if (!renameTarget || busy) return;
    const problem = validateTitle(renameValue);
    if (problem) {
      renameError = problem;
      return;
    }
    busy = true;
    renameError = "";
    try {
      await clients.chat.renameChat({
        chatId: renameTarget.id,
        title: renameValue.trim(),
      });
      renameDialog?.close();
      status = "Chat renamed.";
      await history.refresh();
    } catch (err) {
      renameError = describeActionError(err, "Couldn’t rename the chat.");
    } finally {
      busy = false;
    }
  }

  async function confirmDelete() {
    if (!deleteTarget || busy) return;
    busy = true;
    deleteError = "";
    const id = deleteTarget.id;
    try {
      await clients.chat.deleteChat({ chatId: id });
      deleteTarget = null;
      status = "Chat deleted.";
      if (activeId === id) await goto("/");
      await history.refresh();
    } catch (err) {
      deleteError = describeActionError(err, "Couldn’t delete the chat.");
    } finally {
      busy = false;
    }
  }
</script>

<!--
  Grouped chat history (Today / Yesterday / This week / Earlier) with the
  All / model / agent / archived filter. One shared list (lib/chat/history)
  serves the docked sidebar and the drawer. Every row offers Rename,
  Regenerate title, Archive/Unarchive and Delete through a context menu
  (right-click, the actions button, or Shift+F10 on the row link).
-->

<section
  class="chat-list"
  aria-label="Chats"
  bind:this={scroller}
  onscroll={updateFade}
>
  <div class="head">
    <span class="title">Chats</span>
    <div class="filter">
      <Select
        id="chat-filter"
        ariaLabel="Filter chats"
        options={filterOptions}
        {value}
        onchange={pick}
      />
    </div>
  </div>

  {#if error}<p class="action-error" role="alert">{error}</p>{/if}
  {#if status}
    <p class="action-status" role="status">
      {status}
      {#if undoId}
        <button
          type="button"
          class="undo"
          disabled={busy}
          onclick={() => void unarchive(undoId)}
        >
          Undo
        </button>
      {/if}
    </p>
  {/if}

  {#each history.groups as g (g.group)}
    <div class="group">{GROUP_LABELS[g.group]}</div>
    {#each g.chats as chat (chat.id)}
      <div class="row-wrap" class:on={chat.id === activeId}>
        <a
          class="row"
          href="/chat/{chat.id}"
          aria-current={chat.id === activeId ? "page" : undefined}
          onkeydown={(e) => onRowKeydown(e, chat)}
          oncontextmenu={(e) => onRowContextMenu(e, chat)}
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
        <button
          type="button"
          class="kebab"
          class:open={menu?.chat.id === chat.id}
          aria-haspopup="menu"
          aria-expanded={menu?.chat.id === chat.id}
          aria-label="Actions for {chat.title || 'New chat'}"
          onclick={(e) => onKebabClick(e, chat)}
          oncontextmenu={(e) => onRowContextMenu(e, chat)}
        >
          <Icon name="more" size={14} />
        </button>
      </div>
    {/each}
  {/each}

  {#if history.loaded && history.groups.length === 0}
    <p class="empty">
      {history.filter.kind === "archived"
        ? "No archived chats."
        : "Your chats will appear here."}
    </p>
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
  <div class="fade" class:hidden={!canScroll} aria-hidden="true"></div>

  {#if menu}
    <ChatContextMenu
      chat={menu.chat}
      x={menu.x}
      y={menu.y}
      onaction={onMenuAction}
      onclose={closeMenu}
    />
  {/if}
</section>

<dialog
  bind:this={renameDialog}
  aria-labelledby={renameHeading}
  onclose={() => (renameTarget = null)}
>
  <form onsubmit={saveRename}>
    <h2 id={renameHeading}>Rename chat</h2>
    <label for={renameInputId}>Title</label>
    <input
      id={renameInputId}
      type="text"
      bind:value={renameValue}
      maxlength={MAX_TITLE_LENGTH}
      autocomplete="off"
    />
    {#if renameError}<p class="error" role="alert">{renameError}</p>{/if}
    <div class="dialog-actions">
      <Button onclick={() => renameDialog?.close()}>Cancel</Button>
      <Button type="submit" variant="primary" disabled={busy}>Save</Button>
    </div>
  </form>
</dialog>

{#if deleteTarget}
  <ConfirmDialog
    title="Delete this chat?"
    message="“{deleteTarget.title ||
      'New chat'}” and all its messages will be permanently deleted. This can’t be undone."
    confirmLabel="Delete chat"
    destructive
    {busy}
    error={deleteError}
    onconfirm={confirmDelete}
    oncancel={() => (deleteTarget = null)}
  />
{/if}

<style>
  .chat-list {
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
  .filter {
    position: relative;
    width: 117px;
    min-width: 0;
    font-size: var(--text-xs);
  }
  .filter :global(.trigger) {
    background: transparent;
    color: var(--color-text-nav);
    border-color: transparent;
    border-radius: var(--radius-xs);
    height: 28px;
    padding: 0 6px;
    font-size: var(--text-xs);
    gap: 4px;
  }
  .filter :global(.trigger:hover),
  .filter :global(.trigger:focus-visible),
  .filter :global(.trigger[aria-expanded="true"]) {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }
  .filter :global(.popover) {
    width: max-content;
  }
  /* Bottom fade: the list is clipped by the sidebar, so hint "scroll for more". */
  .fade {
    position: sticky;
    bottom: 0;
    height: 32px;
    margin-top: -32px;
    pointer-events: none;
    background: linear-gradient(to bottom, transparent, var(--color-surface));
    opacity: 1;
    transition: opacity 0.15s;
  }
  .fade.hidden {
    opacity: 0;
  }
  .group {
    padding: 14px 12px 4px;
    font-size: var(--text-xs);
    font-weight: 500;
    color: var(--color-text-subtle);
  }
  .row-wrap {
    display: flex;
    align-items: center;
    border-radius: var(--radius-sm);
  }
  .row-wrap:hover {
    background: var(--color-surface-hover);
  }
  .row-wrap.on {
    background: var(--color-surface-active);
  }
  .row {
    flex: 1;
    min-width: 0;
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 7px 4px 7px 12px;
    font-size: var(--text-sm);
    font-weight: 400;
    color: var(--color-text-nav);
    text-decoration: none;
  }
  .row-wrap:hover .row,
  .row-wrap.on .row {
    color: var(--color-text);
  }
  .kebab {
    flex-shrink: 0;
    width: 24px;
    height: 24px;
    margin-right: 4px;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    background: transparent;
    border: 0;
    border-radius: var(--radius-xs);
    color: var(--color-text-subtle);
    cursor: pointer;
    opacity: 0;
  }
  .row-wrap:hover .kebab,
  .kebab:focus-visible,
  .kebab.open {
    opacity: 1;
  }
  .kebab:hover {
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
  .action-error,
  .action-status {
    margin: 0;
    padding: 8px 12px 0;
    font-size: var(--text-xs);
  }
  .action-error {
    color: var(--color-danger);
  }
  .action-status {
    color: var(--color-text-secondary);
  }
  .undo {
    background: transparent;
    border: 0;
    padding: 0 0 0 6px;
    font-size: var(--text-xs);
    color: var(--color-accent);
    text-decoration: underline;
    cursor: pointer;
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
  dialog {
    width: min(26rem, calc(100% - 2rem));
    box-sizing: border-box;
    background: var(--color-surface);
    color: var(--color-text);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-md);
    padding: var(--space-5);
  }
  dialog::backdrop {
    background: var(--color-overlay);
  }
  dialog h2 {
    margin: 0 0 var(--space-3);
    font-size: var(--text-md);
  }
  dialog p,
  dialog label {
    font-size: var(--text-sm);
  }
  dialog label {
    display: block;
    margin-bottom: var(--space-1);
    color: var(--color-text-secondary);
  }
  dialog input[type="text"] {
    width: 100%;
    box-sizing: border-box;
    font: inherit;
    font-size: var(--text-sm);
    background: var(--color-surface);
    color: var(--color-text);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    padding: var(--space-2) var(--space-3);
  }
  .error {
    color: var(--color-danger);
  }
  /* Phone: bottom sheets, like ShareDialog. */
  @media (max-width: 639.98px) {
    dialog {
      position: fixed;
      inset: auto 0 max(0px, calc(100dvh - var(--app-height, 100dvh))) 0;
      width: 100%;
      max-width: none;
      margin: 0;
      max-height: calc(var(--app-height, 100dvh) * 0.9);
      overflow-y: auto;
      overscroll-behavior: contain;
      border-radius: var(--radius-xl) var(--radius-xl) 0 0;
      border-bottom: 0;
      padding: var(--space-4) calc(var(--space-4) + env(safe-area-inset-right))
        calc(var(--space-5) + var(--safe-bottom))
        calc(var(--space-4) + env(safe-area-inset-left));
    }
  }
  @media (max-width: 1023px), (pointer: coarse) {
    .row {
      min-height: var(--tap-target);
    }
    .kebab {
      opacity: 1;
      width: var(--tap-target);
      height: var(--tap-target);
    }
  }
</style>
