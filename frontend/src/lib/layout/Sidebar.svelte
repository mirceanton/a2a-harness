<script lang="ts">
  import { searchShortcut } from "#lib/search/shortcut.ts";
  import ChatHistory from "./ChatHistory.svelte";
  import Icon from "./Icon.svelte";
  import { NAV_ITEMS, isActive, navActive } from "./nav";
  import { openSearch } from "#lib/search/search.svelte.ts";

  interface Props {
    appName: string;
    iconUrl?: string;
    displayName: string;
    pathname: string;
    inboxCount: number;
    isAdmin?: boolean;
    /** Set in the drawer layout: shows a close button. */
    onclose?: () => void;
    /** Collapsed to icon-only mode (dock on desktop). */
    collapsed?: boolean;
    /** Toggle collapse (only passed in dock mode). */
    onToggleCollapse?: () => void;
  }
  let {
    appName,
    iconUrl,
    displayName,
    pathname,
    inboxCount,
    isAdmin = false,
    onclose,
    collapsed = false,
    onToggleCollapse,
  }: Props = $props();
  // A branding icon that fails to load (missing file, blocked) falls back to the letter tile.
  let iconFailed = $state(false);
  $effect(() => {
    void iconUrl;
    iconFailed = false;
  });
  const initial = $derived((displayName || "?").charAt(0).toUpperCase());
</script>

<nav class="sidebar" class:collapsed aria-label="Primary">
  <div class="brand">
    {#if iconUrl && !iconFailed}
      <img
        class="logo"
        src={iconUrl}
        alt=""
        onerror={() => (iconFailed = true)}
      />
    {:else}
      <div class="logo tile mono" aria-hidden="true">
        {appName.charAt(0).toLowerCase()}
      </div>
    {/if}
    <span class="name">{appName}</span>
    {#if onclose}
      <button
        type="button"
        class="close"
        aria-label="Close menu"
        onclick={onclose}
      >
        <Icon name="close" size={18} />
      </button>
    {/if}
  </div>

  <a class="new-chat" href="/"><Icon name="plus" />New chat</a>

  <button type="button" class="nav search" onclick={openSearch}>
    <span class="nav-label"><Icon name="search" />Search chats</span>
    <kbd class="shortcut">{searchShortcut}</kbd>
  </button>

  {#each NAV_ITEMS as item (item.href)}
    <a
      class="nav"
      class:on={navActive(pathname, item.href)}
      href={item.href}
      aria-current={navActive(pathname, item.href) ? "page" : undefined}
    >
      <span class="nav-label">
        {#if item.icon}<Icon name={item.icon} />{/if}
        {item.label}
      </span>
      {#if item.href === "/inbox" && inboxCount > 0}
        <span class="badge" aria-label="{inboxCount} waiting">
          {inboxCount}
        </span>
      {/if}
    </a>
  {/each}
  {#if isAdmin}
    <a
      class="nav"
      class:on={isActive(pathname, "/admin")}
      href="/admin"
      aria-current={isActive(pathname, "/admin") ? "page" : undefined}
    >
      <span class="nav-label">
        <Icon name="shield" />Administration
      </span>
    </a>
  {/if}

  {#if !collapsed}
    <ChatHistory />
  {/if}

  {#if onToggleCollapse}
    <button
      type="button"
      class="toggle"
      aria-label={collapsed ? "Expand sidebar" : "Collapse sidebar"}
      onclick={onToggleCollapse}
    >
      <Icon name={collapsed ? "right" : "left"} size={16} />
      {#if !collapsed}<span class="toggle-label">Collapse</span>{/if}
    </button>
  {/if}

  <a class="profile" class:on={isActive(pathname, "/profile")} href="/profile">
    <span class="avatar" aria-hidden="true">{initial}</span>
    <span>{displayName}</span>
  </a>
</nav>

<style>
  .sidebar {
    height: 100%;
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: var(--space-5) var(--space-3);
    background: var(--color-surface);
    border-right: 1px solid var(--color-border);
  }
  .brand {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 4px 12px 18px;
  }
  .logo {
    width: 28px;
    height: 28px;
    border-radius: var(--radius-sm);
    object-fit: cover;
  }
  .tile {
    background: var(--color-accent);
    color: var(--color-on-accent);
    display: flex;
    align-items: center;
    justify-content: center;
    font-weight: 600;
  }
  .name {
    font-weight: 600;
    font-size: var(--text-md);
    flex: 1;
  }
  .close {
    width: var(--tap-target);
    height: var(--tap-target);
    margin: -8px -8px -8px 0;
    display: inline-flex;
    align-items: center;
    justify-content: center;
    border: 0;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--color-text-nav);
    cursor: pointer;
  }
  .toggle {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: var(--space-2);
    min-height: var(--nav-row);
    padding: 6px 12px;
    border-radius: var(--radius-sm);
    border: 0;
    background: transparent;
    color: var(--color-text-nav);
    cursor: pointer;
    font: inherit;
    font-size: var(--text-base);
    font-weight: 500;
    width: 100%;
    margin-top: auto;
  }
  @media (pointer: coarse) {
    .toggle {
      min-height: var(--tap-target);
    }
  }
  .toggle:hover {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }
  .toggle-label {
    flex: 1;
    text-align: left;
  }
  .new-chat {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-height: var(--nav-row);
    padding: 6px 12px;
    margin-bottom: 6px;
    border-radius: var(--radius-sm);
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border);
    color: var(--color-text);
    font-size: var(--text-base);
    font-weight: 600;
    text-decoration: none;
  }
  .new-chat:hover {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }
  .nav,
  .profile {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    min-height: var(--nav-row);
    padding: 6px 12px;
    border-radius: var(--radius-sm);
    color: var(--color-text-nav);
    text-decoration: none;
    font-size: var(--text-base);
    font-weight: 500;
  }
  .nav-label {
    display: inline-flex;
    align-items: center;
    gap: 10px;
    min-width: 0;
  }
  .nav.on .nav-label > :global(svg) {
    color: var(--color-accent);
  }
  button.nav {
    width: 100%;
    border: 0;
    background: transparent;
    cursor: pointer;
    font: inherit;
    font-size: var(--text-base);
    font-weight: 500;
    text-align: left;
  }
  .nav:hover,
  .profile:hover {
    background: var(--color-surface-hover);
    color: var(--color-text);
  }
  .on {
    background: var(--color-surface-active);
    color: var(--color-text);
  }
  .badge {
    background: var(--color-warning);
    color: var(--color-on-warning);
    font-size: var(--text-xs);
    font-weight: 600;
    padding: 1px 7px;
    border-radius: var(--radius-md);
  }
  .profile {
    justify-content: flex-start;
    gap: 10px;
    font-size: var(--text-sm);
    font-weight: 400;
    margin-top: var(--space-2);
  }
  .avatar {
    width: 26px;
    height: 26px;
    border-radius: 50%;
    background: var(--color-surface-strong);
    color: var(--color-text-secondary);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: var(--text-xs);
    font-weight: 600;
  }

  /* Collapsed sidebar — icon-only mode. */
  .sidebar.collapsed {
    align-items: center;
    gap: 4px;
    padding: var(--space-5) var(--space-2);
    overflow: hidden;
  }
  .sidebar.collapsed .name,
  .sidebar.collapsed kbd,
  .sidebar.collapsed .badge,
  .sidebar.collapsed .toggle-label {
    display: none;
  }
  .sidebar.collapsed .new-chat,
  .sidebar.collapsed .nav,
  .sidebar.collapsed .profile,
  .sidebar.collapsed .toggle {
    justify-content: center;
    padding-left: 6px;
    padding-right: 6px;
    font-size: 0;
    gap: 0;
  }
  .sidebar.collapsed .nav-label {
    gap: 0;
    font-size: 0;
  }
  .sidebar.collapsed .profile > span:not(.avatar) {
    display: none;
  }
  .sidebar.collapsed .brand {
    justify-content: center;
    padding: 4px 0 18px;
    gap: 0;
  }

  /* Touch layouts (drawer): 44px tap targets. */
  @media (max-width: 1023.98px), (pointer: coarse) {
    .nav,
    .profile,
    .new-chat {
      min-height: var(--tap-target);
    }
  }
</style>
