<!--- Access sub-tabs: Models / MCP servers / Agents and teams with count badges. -->
<script lang="ts">
  import { page } from "$app/state";
  import { setContext } from "svelte";

  let { children } = $props();

  let counts = $state({ model: 0, mcp: 0, agent: 0 });
  setContext("access-counts", counts);

  const tabs = [
    { href: "/profile/access", label: "Models", key: "model" as const },
    {
      href: "/profile/access/mcp",
      label: "MCP servers",
      key: "mcp" as const,
    },
    {
      href: "/profile/access/agents",
      label: "Agents and teams",
      key: "agent" as const,
    },
  ];
</script>

<nav class="sub" aria-label="Access">
  {#each tabs as tab (tab.href)}
    <a
      href={tab.href}
      class:on={page.url.pathname === tab.href}
      aria-current={page.url.pathname === tab.href ? "page" : undefined}
    >
      {tab.label}
      {#if counts[tab.key] > 0}
        <span class="badge">{counts[tab.key]}</span>
      {/if}
    </a>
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
    padding: 6px 14px;
    border-radius: var(--radius-xs);
    font-size: var(--text-sm);
    font-weight: 500;
    color: var(--color-text-nav);
    text-decoration: none;
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }
  a.on {
    background: var(--color-surface-strong);
    color: var(--color-text);
  }
  .badge {
    background: var(--color-surface-active);
    color: var(--color-text-muted);
    font-size: var(--text-2xs);
    font-weight: 600;
    border-radius: var(--radius-md);
    padding: 1px 7px;
    min-width: 18px;
    text-align: center;
    line-height: 16px;
  }
  a.on .badge {
    background: var(--color-accent);
    color: var(--color-on-accent);
  }
</style>
