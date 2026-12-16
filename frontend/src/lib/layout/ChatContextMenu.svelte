<script lang="ts">
  import { onMount } from "svelte";
  import type { ChatAction } from "../chat/actions";
  import type { Chat } from "../gen/harness/v1/chat_pb";

  let {
    chat,
    x,
    y,
    onaction,
    onclose,
  }: {
    chat: Chat;
    x: number;
    y: number;
    onaction: (action: ChatAction) => void;
    onclose: () => void;
  } = $props();

  let menu = $state<HTMLDivElement>();
  let size = $state({ w: 0, h: 0 });
  // Keep the menu on screen no matter where the row sits; measured once mounted.
  const left = $derived(
    Math.max(8, Math.min(x, window.innerWidth - size.w - 8)),
  );
  const top = $derived(
    Math.max(8, Math.min(y, window.innerHeight - size.h - 8)),
  );

  const items = $derived<
    { action: ChatAction; label: string; danger?: boolean }[]
  >([
    { action: "rename", label: "Rename…" },
    { action: "regenerate", label: "Regenerate title" },
    chat.archived
      ? { action: "unarchive", label: "Unarchive" }
      : { action: "archive", label: "Archive" },
    { action: "delete", label: "Delete…", danger: true },
  ]);

  function buttons(): HTMLElement[] {
    return Array.from(
      menu?.querySelectorAll<HTMLElement>('[role="menuitem"]') ?? [],
    );
  }

  // APG menu keyboard contract: arrows cycle, Home/End jump, Escape and Tab close.
  function onKeydown(e: KeyboardEvent) {
    const list = buttons();
    const i = list.indexOf(document.activeElement as HTMLElement);
    switch (e.key) {
      case "ArrowDown":
        e.preventDefault();
        list[(i + 1) % list.length]?.focus();
        break;
      case "ArrowUp":
        e.preventDefault();
        list[(i - 1 + list.length) % list.length]?.focus();
        break;
      case "Home":
        e.preventDefault();
        list[0]?.focus();
        break;
      case "End":
        e.preventDefault();
        list.at(-1)?.focus();
        break;
      case "Escape":
      case "Tab":
        e.preventDefault();
        onclose();
        break;
    }
  }

  onMount(() => {
    const rect = menu!.getBoundingClientRect();
    size = { w: rect.width, h: rect.height };
    buttons()[0]?.focus();
    const onOutside = (e: MouseEvent) => {
      if (menu && !menu.contains(e.target as Node)) onclose();
    };
    document.addEventListener("mousedown", onOutside);
    return () => document.removeEventListener("mousedown", onOutside);
  });
</script>

<!--
  The chat row context menu: right-click, the row's actions button, or
  Shift+F10 / the ContextMenu key on the row link. Focus lands on the first
  item; closing returns focus to whatever opened it (the parent handles that).
-->
<div
  bind:this={menu}
  class="menu"
  role="menu"
  tabindex="-1"
  aria-label="Chat actions"
  style="left: {left}px; top: {top}px"
  onkeydown={onKeydown}
>
  {#each items as item (item.action)}
    <button
      type="button"
      role="menuitem"
      tabindex="-1"
      class:danger={item.danger}
      onclick={() => onaction(item.action)}
    >
      {item.label}
    </button>
  {/each}
</div>

<style>
  .menu {
    position: fixed;
    z-index: 60;
    display: flex;
    flex-direction: column;
    min-width: 11rem;
    padding: 4px;
    background: var(--color-surface);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    box-shadow: var(--shadow-modal);
  }
  button {
    display: block;
    text-align: left;
    padding: 8px 10px;
    border: 0;
    background: transparent;
    color: var(--color-text);
    font-size: var(--text-sm);
    border-radius: var(--radius-xs);
    cursor: pointer;
  }
  button:hover,
  button:focus-visible {
    background: var(--color-surface-hover);
  }
  button.danger {
    color: var(--color-danger);
  }
  @media (max-width: 1023.98px), (pointer: coarse) {
    button {
      min-height: var(--tap-target);
    }
  }
</style>
