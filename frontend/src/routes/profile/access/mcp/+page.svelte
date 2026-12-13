<!--
  Profile Access tab — MCP servers sub-tab (mockups/screenshots/ProfileAccessMcp.png).
  Data from ProfileService.ListAccess filtered to ACCESS_KIND_MCP_SERVER.
-->
<script lang="ts">
  import { onMount } from "svelte";
  import { getContext } from "svelte";
  import { clients } from "$lib/api/clients";
  import { AccessKind, type AccessEntry } from "$lib/gen/harness/v1/profile_pb";

  const counts = getContext<
    { model: number; mcp: number; agent: number } | undefined
  >("access-counts");

  let entries: AccessEntry[] = $state([]);
  let roles: string[] = $state([]);
  let loading = $state(true);
  let error = $state("");

  async function load() {
    error = "";
    loading = true;
    try {
      const res = await clients.profile.listAccess({
        kind: AccessKind.MCP_SERVER,
        pageSize: 50,
      });
      entries = res.entries;
      roles = res.roles;
      if (counts) counts.mcp = res.entries.length;
    } catch (e) {
      error = String(e);
    } finally {
      loading = false;
    }
  }

  onMount(() => {
    void load();
  });
</script>

<svelte:head><title>Access · MCP servers</title></svelte:head>

<div class="tab-content">
  {#if error}
    <p class="error" role="alert">{error}</p>
  {:else if loading}
    <p class="muted">Loading access…</p>
  {:else}
    {#if roles.length}
      <div class="roles-banner">
        <span class="check" aria-hidden="true">✓</span>
        <span>
          Worked out from your Keycloak roles
          {#each roles as role (role)}
            <span class="role">{role}</span>
          {/each}
          . Roles are managed in Keycloak; this list is read-only.
        </span>
      </div>
    {/if}

    {#if entries.length}
      <div class="table-wrap">
        <table class="t">
          <thead>
            <tr>
              <th scope="col">Server</th>
              <th scope="col">Tools</th>
              <th scope="col">Granted by</th>
              <th scope="col">Why</th>
            </tr>
          </thead>
          <tbody>
            {#each entries as e (e.id)}
              <tr>
                <th scope="row">
                  <span class="mono">{e.displayName}</span>
                </th>
                <td>
                  {e.mcpServer?.tools?.length
                    ? `${e.mcpServer.tools.length} tools`
                    : "—"}
                </td>
                <td>
                  {#each e.grantingRoles as role (role)}
                    <span class="role">{role}</span>
                  {/each}
                  {#if !e.grantingRoles.length}
                    <span class="subtle">—</span>
                  {/if}
                </td>
                <td class="why">
                  {#if e.unknownReason}
                    <span class="why-text">{e.unknownReason}</span>
                  {:else}
                    <span class="subtle">—</span>
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else}
      <p class="muted">No MCP servers available for your roles.</p>
    {/if}
  {/if}
</div>

<style>
  .tab-content {
    display: flex;
    flex-direction: column;
    gap: 22px;
  }
  .table-wrap {
    overflow-x: auto;
    border: 1px solid var(--color-border);
    border-radius: var(--radius-lg);
  }
  .t {
    border-collapse: separate;
    border-spacing: 0;
    overflow: clip;
    width: 100%;
    min-width: 520px;
    font-size: var(--text-sm);
  }
  .t th,
  .t td {
    padding: 12px 16px;
    border-bottom: 1px solid var(--color-border);
    text-align: left;
    font-weight: 400;
    color: var(--color-text-secondary);
  }
  .t thead th {
    font-size: var(--text-xs);
    color: var(--color-text-muted);
    font-weight: 500;
    background: var(--color-surface);
  }
  .t tbody th {
    color: var(--color-text);
    font-weight: 500;
  }
  .t tbody tr:last-child th,
  .t tbody tr:last-child td {
    border-bottom: 0;
  }
  .mono {
    font-family: var(--font-mono);
  }
  .role {
    display: inline-block;
    font-family: var(--font-mono);
    font-size: 11px;
    color: var(--color-text-secondary);
    background: var(--color-surface-active);
    border-radius: var(--radius-xs);
    padding: 3px 7px;
    margin-right: 4px;
    margin-bottom: 2px;
  }
  .roles-banner {
    display: flex;
    gap: 12px;
    align-items: flex-start;
    border: 1px solid var(--color-border);
    background: var(--color-surface);
    border-radius: var(--radius-lg);
    padding: 14px 16px;
    font-size: var(--text-sm);
    line-height: 1.5;
    color: var(--color-text-secondary);
  }
  .check {
    color: var(--color-accent);
    margin-top: 2px;
  }
  .subtle {
    color: var(--color-text-muted);
  }
  .why {
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
    max-width: 180px;
  }
  .why-text {
    color: var(--color-text-subtle);
    font-size: var(--text-xs);
  }
  .error {
    color: var(--color-danger);
    margin: 0;
  }
  .muted {
    color: var(--color-text-muted);
    margin: 0;
  }
</style>
