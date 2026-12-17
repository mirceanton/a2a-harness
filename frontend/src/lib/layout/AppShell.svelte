<script lang="ts">
  import { pageTitle as largeTitle } from "./page-title.svelte";
  import { onMount, type Snippet } from "svelte";
  import { afterNavigate } from "$app/navigation";
  import Icon from "./Icon.svelte";
  import Sidebar from "./Sidebar.svelte";
  import SearchDialog from "#lib/search/SearchDialog.svelte";
  import { focusTrap } from "./focus-trap";
  import { trackKeyboard } from "./viewport";
  import { pageTitle } from "./nav";

  interface Props {
    appName: string;
    iconUrl?: string;
    displayName: string;
    pathname: string;
    inboxCount: number;
    isAdmin?: boolean;
    children: Snippet;
  }
  let {
    appName,
    iconUrl,
    displayName,
    pathname,
    inboxCount,
    isAdmin = false,
    children,
  }: Props = $props();

  let open = $state(false);
  const title = $derived(pageTitle(pathname, appName));

  afterNavigate(({ shallow, type }) => {
    if (shallow && type === "goto") return;

    return (open = false);
  });

  // ── Sidebar collapse ──
  let collapsed = $state(false);
  let sidebarWidth = $state(248);
  let preCollapseWidth = $state(248);

  function toggleCollapse() {
    if (collapsed) {
      collapsed = false;
      sidebarWidth = preCollapseWidth;
    } else {
      preCollapseWidth = sidebarWidth;
      collapsed = true;
    }
  }

  const dockWidth = $derived(
    collapsed ? "var(--sidebar-collapsed-width)" : `${sidebarWidth}px`,
  );

  // ── Sidebar resize ──
  let resizing = $state(false);
  let resizeStartX = $state(0);
  let resizeStartWidth = $state(0);

  function onResizeStart(e: MouseEvent) {
    if (collapsed) return;
    resizing = true;
    resizeStartX = e.clientX;
    resizeStartWidth = sidebarWidth;
    e.preventDefault();
  }

  function onResizeMove(e: MouseEvent) {
    if (!resizing) return;
    const delta = e.clientX - resizeStartX;
    const min = 220;
    const max = 420;
    sidebarWidth = Math.min(max, Math.max(min, resizeStartWidth + delta));
  }

  function onResizeEnd() {
    resizing = false;
  }

  let drawerEl = $state<HTMLElement>();
  let menuButton = $state<HTMLButtonElement>();
  onMount(() => {
    const stopTracking = trackKeyboard();
    const docked = window.matchMedia("(min-width: 1024px)");
    const closeWhenDocked = () => {
      if (docked.matches) open = false;
    };
    docked.addEventListener("change", closeWhenDocked);
    return () => {
      stopTracking();
      docked.removeEventListener("change", closeWhenDocked);
    };
  });
  // Modal while open: Tab cycles inside the drawer, focus returns to the menu button on close.
  $effect(() => {
    if (!open || !drawerEl) return;
    let release: (() => void) | undefined;
    // Captured now, not a frame later, so a fast backdrop tap still restores focus correctly.
    const opener = menuButton;
    // Wait a frame: the drawer is still visibility:hidden when this effect first runs.
    const frame = requestAnimationFrame(() => {
      release = focusTrap(drawerEl!, opener);
    });
    return () => {
      cancelAnimationFrame(frame);
      if (release) release();
      else opener?.focus();
    };
  });
</script>

<svelte:window
  onkeydown={(e) => e.key === "Escape" && (open = false)}
  onmousemove={onResizeMove}
  onmouseup={onResizeEnd}
/>

<div class="shell">
  <aside class="dock" class:collapsed class:resizing style:width={dockWidth}>
    <Sidebar
      {appName}
      {iconUrl}
      {displayName}
      {pathname}
      {inboxCount}
      {isAdmin}
      {collapsed}
      onToggleCollapse={toggleCollapse}
    />
    {#if !collapsed}
      <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
      <div
        class="resize-handle"
        onmousedown={onResizeStart}
        role="separator"
        aria-orientation="vertical"
        aria-label="Resize sidebar"
      ></div>
    {/if}
  </aside>

  <div class="column" inert={open}>
    <header class="topbar">
      <button
        type="button"
        class="icon"
        aria-label="Open menu"
        aria-haspopup="dialog"
        aria-expanded={open}
        bind:this={menuButton}
        onclick={() => (open = true)}
      >
        <Icon name="menu" size={20} />
      </button>

      <span class="title" class:offstage={largeTitle.onScreen}>{title}</span>
      <!-- Balances the menu button so the title stays centred. -->
      <span class="icon" aria-hidden="true"></span>
    </header>
    <main>{@render children()}</main>
  </div>

  {#if open}
    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
    <div
      class="scrim"
      data-testid="drawer-backdrop"
      onclick={() => (open = false)}
    ></div>
  {/if}
  <div
    class="drawer"
    class:open
    role="dialog"
    aria-modal="true"
    aria-label="Menu"
    bind:this={drawerEl}
    aria-hidden={!open}
    inert={!open}
  >
    <Sidebar
      {appName}
      {iconUrl}
      {displayName}
      {pathname}
      {inboxCount}
      {isAdmin}
      onclose={() => (open = false)}
    />
  </div>

  <SearchDialog />
</div>

<style>
  .shell {
    display: flex;
    height: 100vh;
    height: 100dvh;
    height: var(--app-height, 100dvh);
    overflow: hidden;
  }
  .dock {
    display: none;
    flex-shrink: 0;
    position: relative;
    overflow: hidden;
    transition: width 0.25s ease;
  }
  .dock.resizing {
    transition: none;
  }
  .resize-handle {
    position: absolute;
    inset: 0 0 0 auto;
    width: 4px;
    cursor: col-resize;
    z-index: 10;
    transition: background 0.15s;
  }
  .resize-handle:hover,
  .dock.resizing .resize-handle {
    background: var(--color-accent);
    opacity: 0.5;
  }
  /*
   * Prevent text selection while resizing the sidebar.
   * Applying it on .shell avoids a global :global selector.
   */
  .dock.resizing ~ .column {
    user-select: none;
  }
  .column {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  main {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
    position: relative;
    padding-left: env(safe-area-inset-left);
    padding-right: env(safe-area-inset-right);
  }
  .topbar {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    padding: var(--space-2);
    padding-top: calc(var(--space-2) + env(safe-area-inset-top));
    padding-left: calc(var(--space-2) + env(safe-area-inset-left));
    padding-right: calc(var(--space-2) + env(safe-area-inset-right));
    border-bottom: 1px solid var(--color-surface-active);
    flex-shrink: 0;
  }
  .title {
    flex: 1;
    text-align: center;
    font-size: var(--text-lg);
    font-weight: 600;
    transition: opacity 0.15s ease;
  }
  /* The page's own large title is visible; don't show the name twice. */
  .title.offstage {
    opacity: 0;
  }
  .icon {
    width: var(--tap-target);
    height: var(--tap-target);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border: 0;
    border-radius: var(--radius-md);
    background: transparent;
    color: var(--color-text-secondary);
    cursor: pointer;
  }
  .scrim {
    position: fixed;
    inset: 0;
    background: var(--color-overlay);
    z-index: 40;
  }
  .drawer {
    position: fixed;
    inset: 0 auto 0 0;
    width: min(306px, 85vw);
    z-index: 50;
    transform: translateX(-100%);
    visibility: hidden;
    /* Hide after the slide-out finishes; show immediately on open so focus can move in. */
    transition:
      transform 0.2s ease,
      visibility 0s linear 0.2s;
    box-shadow: var(--shadow-modal);
    /* Clear the notch and home indicator when installed (viewport-fit=cover). */
    padding-top: env(safe-area-inset-top);
    padding-bottom: env(safe-area-inset-bottom);
    padding-left: env(safe-area-inset-left);
    background: var(--color-surface);
    overscroll-behavior: contain;
  }
  .drawer.open {
    transform: none;
    visibility: visible;
    transition-delay: 0s;
  }

  @media (max-width: 1023.98px), (pointer: coarse) {
    main {
      overscroll-behavior: contain;
    }
  }
  @media (min-width: 1024px) {
    .dock {
      display: block;
      padding-top: env(safe-area-inset-top);
      padding-bottom: env(safe-area-inset-bottom);
      padding-left: env(safe-area-inset-left);
    }
    .topbar,
    .drawer,
    .scrim {
      display: none;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .drawer {
      transition: none;
    }
    .dock {
      transition: none;
    }
  }
</style>
