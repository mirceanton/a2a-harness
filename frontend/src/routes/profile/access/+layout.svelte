<!-- Access sub-tabs: Models / MCP servers / Agents and teams. -->
<script lang="ts">
  import { page } from "$app/state";

  let { children } = $props();
  const tabs = [
    { href: "/profile/access", label: "Models" },
    { href: "/profile/access/mcp", label: "MCP servers" },
    { href: "/profile/access/agents", label: "Agents and teams" },
  ];
</script>

<nav class="sub" aria-label="Access">
  {#each tabs as tab (tab.href)}
    <a
      href={tab.href}
      class:on={page.url.pathname === tab.href}
      aria-current={page.url.pathname === tab.href ? "page" : undefined}
      >{tab.label}</a
    >
  {/each}
</nav>
{@render children()}

<style>
  .sub {
    display: inline-flex;
    gap: var(--space-1);
    margin: var(--space-6) var(--space-6) 0;
    padding: 3px;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-md);
    background: var(--color-surface);
    max-width: calc(100% - 48px);
    overflow-x: auto;
  }
  a {
    padding: 8px 14px;
    border-radius: var(--radius-sm);
    color: var(--color-text-nav);
    text-decoration: none;
    font-size: var(--text-base);
    font-weight: 500;
    white-space: nowrap;
    min-height: var(--tap-target);
    box-sizing: border-box;
    display: inline-flex;
    align-items: center;
  }
  a.on {
    background: var(--color-surface-active);
    color: var(--color-text);
  }
</style>
