<script lang="ts">
  import type { Snippet } from "svelte";
  import { afterNavigate } from "$app/navigation";
  import Icon from "./Icon.svelte";
  import Sidebar from "./Sidebar.svelte";
  import { pageTitle } from "./nav";

  interface Props {
    appName: string;
    iconUrl?: string;
    displayName: string;
    pathname: string;
    inboxCount: number;
    children: Snippet;
  }
  let { appName, iconUrl, displayName, pathname, inboxCount, children }: Props =
    $props();

  let open = $state(false);
  const title = $derived(pageTitle(pathname, appName));

  afterNavigate(() => (open = false));
</script>

<svelte:window onkeydown={(e) => e.key === "Escape" && (open = false)} />

<div class="shell">
  <aside class="dock">
    <Sidebar {appName} {iconUrl} {displayName} {pathname} {inboxCount} />
  </aside>

  <div class="column">
    <header class="topbar">
      <button
        type="button"
        class="icon"
        aria-label="Open menu"
        onclick={() => (open = true)}
      >
        <Icon name="menu" size={20} />
      </button>
      <span class="title">{title}</span>
      <a class="icon" href="/" aria-label="New chat"
        ><Icon name="plus" size={20} /></a
      >
    </header>
    <main>{@render children()}</main>
  </div>

  {#if open}
    <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
    <div class="scrim" onclick={() => (open = false)}></div>
  {/if}
  <div
    class="drawer"
    class:open
    role="dialog"
    aria-label="Menu"
    aria-hidden={!open}
    inert={!open}
  >
    <Sidebar
      {appName}
      {iconUrl}
      {displayName}
      {pathname}
      {inboxCount}
      onclose={() => (open = false)}
    />
  </div>
</div>

<style>
  .shell {
    display: flex;
    height: 100vh;
    height: 100dvh;
    overflow: hidden;
  }
  .dock {
    display: none;
    width: var(--sidebar-width);
    flex-shrink: 0;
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
  }
  .topbar {
    display: flex;
    align-items: center;
    gap: var(--space-1);
    padding: var(--space-2);
    border-bottom: 1px solid var(--color-surface-active);
    flex-shrink: 0;
  }
  .title {
    flex: 1;
    text-align: center;
    font-size: var(--text-lg);
    font-weight: 600;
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
    transition:
      transform 0.2s ease,
      visibility 0.2s;
    box-shadow: var(--shadow-modal);
  }
  .drawer.open {
    transform: none;
    visibility: visible;
  }

  @media (min-width: 1024px) {
    .dock {
      display: block;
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
  }
</style>
