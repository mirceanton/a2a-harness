<script lang="ts">
  import ChatHistory from "./ChatHistory.svelte";
  import Icon from "./Icon.svelte";
  import { NAV_ITEMS, isActive } from "./nav";

  interface Props {
    appName: string;
    iconUrl?: string;
    displayName: string;
    pathname: string;
    inboxCount: number;
    isAdmin?: boolean;
    /** Set in the drawer layout: shows a close button. */
    onclose?: () => void;
  }
  let {
    appName,
    iconUrl,
    displayName,
    pathname,
    inboxCount,
    isAdmin = false,
    onclose,
  }: Props = $props();
  // A branding icon that fails to load (missing file, blocked) falls back to the letter tile.
  let iconFailed = $state(false);
  $effect(() => {
    void iconUrl;
    iconFailed = false;
  });
  const initial = $derived((displayName || "?").charAt(0).toUpperCase());
</script>

<nav class="sidebar" aria-label="Primary">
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

  {#each NAV_ITEMS as item (item.href)}
    <a
      class="nav"
      class:on={isActive(pathname, item.href)}
      href={item.href}
      aria-current={isActive(pathname, item.href) ? "page" : undefined}
    >
      {item.label}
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
      Administration
    </a>
  {/if}

  <ChatHistory />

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
  .new-chat {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    min-height: 38px;
    padding: 0 12px;
    margin-bottom: 10px;
    border-radius: var(--radius-sm);
    background: var(--color-accent);
    color: var(--color-on-accent);
    font-size: var(--text-base);
    font-weight: 600;
    text-decoration: none;
  }
  .new-chat:hover {
    background: var(--color-accent-hover);
    color: var(--color-on-accent);
  }
  .nav,
  .profile {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 9px 12px;
    border-radius: var(--radius-sm);
    color: var(--color-text-nav);
    text-decoration: none;
    font-size: var(--text-base);
    font-weight: 500;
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
    border-radius: 10px;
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

  /* Touch layouts (drawer): 44px tap targets. */
  @media (max-width: 1023.98px), (pointer: coarse) {
    .nav,
    .profile,
    .new-chat {
      min-height: var(--tap-target);
    }
  }
</style>
