<!--
  Profile modal frame (mockups/screenshots/Profile*.png): identity header, Sign out,
  close, and the Usage / Settings / Connected apps / Access tabs. The tab bodies
  are the child routes. Sign out assumes `GET /api/auth/logout` (T05).
-->
<script lang="ts">
  import { goto } from "$app/navigation";
  import { page } from "$app/state";
  import Icon from "$lib/layout/Icon.svelte";
  import { isActive } from "$lib/layout/nav";

  let { data, children } = $props();

  const tabs = [
    { href: "/profile", label: "Usage" },
    { href: "/profile/settings", label: "Settings" },
    { href: "/profile/apps", label: "Connected apps" },
    { href: "/profile/access", label: "Access" },
  ];
  const path = $derived(page.url.pathname);
  const displayName = $derived(
    data.profile?.displayName || data.profile?.username || "",
  );
  const current = (href: string) =>
    href === "/profile" ? path === "/profile" : isActive(path, href);
  const close = () => goto("/");
</script>

<svelte:window onkeydown={(e) => e.key === "Escape" && close()} />

<div class="backdrop">
  <div class="modal" role="dialog" aria-modal="true" aria-label="Profile">
    <header>
      <span class="avatar" aria-hidden="true">{displayName.charAt(0)}</span>
      <div class="who">
        <div class="name">{displayName}</div>
        <div class="sub">
          {data.profile?.username} · signed in with Keycloak, realm
          <span class="mono">{data.profile?.realm}</span>
        </div>
      </div>
      <a class="signout" href="/api/auth/logout">Sign out</a>
      <button type="button" class="x" aria-label="Close" onclick={close}>
        <Icon name="close" size={18} />
      </button>
    </header>
    <nav class="tabs" aria-label="Profile">
      {#each tabs as tab (tab.href)}
        <a
          href={tab.href}
          class:on={current(tab.href)}
          aria-current={current(tab.href) ? "page" : undefined}>{tab.label}</a
        >
      {/each}
    </nav>
    <div class="body">{@render children()}</div>
  </div>
</div>

<style>
  .backdrop {
    position: fixed;
    inset: 0;
    z-index: 30;
    display: flex;
    justify-content: center;
    align-items: flex-start;
    padding: var(--space-6);
    overflow-y: auto;
    background: var(--color-overlay);
  }
  .modal {
    width: min(920px, 100%);
    min-height: 240px;
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-xl);
    box-shadow: var(--shadow-modal);
    margin: 16px 0;
  }
  header {
    display: flex;
    align-items: center;
    gap: var(--space-4);
    padding: var(--space-6) var(--space-6) var(--space-3);
  }
  .avatar {
    width: 48px;
    height: 48px;
    border-radius: 50%;
    background: var(--color-surface-strong);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-size: 18px;
    font-weight: 600;
    flex-shrink: 0;
  }
  .who {
    flex: 1;
    min-width: 0;
  }
  .name {
    font-size: 18px;
    font-weight: 600;
  }
  .sub {
    font-size: var(--text-xs);
    color: var(--color-text-muted);
    margin-top: 2px;
  }
  .signout {
    padding: 9px 14px;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    color: var(--color-text);
    text-decoration: none;
    font-size: var(--text-base);
  }
  .x {
    width: var(--tap-target);
    height: var(--tap-target);
    border: 0;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--color-text-nav);
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    justify-content: center;
  }
  .tabs {
    display: flex;
    gap: var(--space-1);
    padding: 0 var(--space-5);
    border-bottom: 1px solid var(--color-border);
    overflow-x: auto;
  }
  .tabs a {
    padding: 12px 8px 11px;
    color: var(--color-text-nav);
    text-decoration: none;
    font-size: var(--text-base);
    font-weight: 500;
    border-bottom: 2px solid transparent;
    white-space: nowrap;
    min-height: var(--tap-target);
    box-sizing: border-box;
  }
  .tabs a.on {
    color: var(--color-text);
    border-bottom-color: var(--color-accent);
  }
  @media (max-width: 1023.98px), (pointer: coarse) {
    .signout,
    .x {
      min-height: var(--tap-target);
      display: inline-flex;
      align-items: center;
    }
  }
  @media (max-width: 1023.98px) {
    .backdrop {
      padding: 0;
    }
    .modal {
      margin: 0;
      border-radius: 0;
      border-width: 0;
      min-height: 100%;
    }
    header {
      padding: var(--space-4);
      padding-top: calc(var(--space-4) + env(safe-area-inset-top));
    }
    .modal {
      padding-bottom: env(safe-area-inset-bottom);
    }
    .signout,
    .x {
      min-height: var(--tap-target);
      display: inline-flex;
      align-items: center;
    }
  }
</style>
