<script lang="ts">
  import { onMount } from "svelte";
  import { clients } from "#lib/api/clients.ts";
  import type { Approval } from "#lib/gen/harness/v1/common_pb.ts";

  type User = {
    id: string;
    name: string;
    username: string;
    chats: number;
    automations: number;
    lastActivity: string | null;
    usage: {
      input: number;
      output: number;
      requests: number;
      cost: number;
    } | null;
  };
  let users = $state<User[]>([]);
  let items = $state<Approval[]>([]);
  let total = $state(0);
  let next = $state("");
  let truncated = $state(false);
  let loadingUsers = $state(false);
  let loading = $state(true);
  let error = $state("");
  let approvalError = $state("");

  async function loadApprovals(token = "") {
    try {
      const result = await clients.inbox.listApprovals({
        allUsers: true,
        pageSize: 50,
        pageToken: token,
      });
      items = token ? [...items, ...result.approvals] : result.approvals;
      total = result.totalPending;
      next = result.nextPageToken;
      approvalError = "";
    } catch {
      approvalError = "Pending approvals could not be loaded.";
    }
  }
  async function loadUsers(offset = 0) {
    loadingUsers = true;
    try {
      const response = await fetch(`/api/admin/users?offset=${offset}`, {
        credentials: "same-origin",
      });
      if (!response.ok)
        throw new Error(
          response.status === 403
            ? "Administrator access required."
            : "User statistics could not be loaded.",
        );
      const data = await response.json();
      users = offset ? [...users, ...(data.users ?? [])] : (data.users ?? []);
      truncated = data.truncated;
    } finally {
      loadingUsers = false;
    }
  }
  onMount(async () => {
    try {
      await loadUsers();
      await loadApprovals();
    } catch (e) {
      error = e instanceof Error ? e.message : "Administration is unavailable.";
    } finally {
      loading = false;
    }
  });
</script>

<svelte:head><title>Administration</title></svelte:head>
<div class="admin">
  <header>
    <h1>Administration</h1>
    <p>Users, activity and pending approvals</p>
  </header>
  {#if loading}<p>Loading…</p>
  {:else if error}<p role="alert">{error}</p>
  {:else}
    <section>
      <h2>Users</h2>
      <p>
        Chat and automation counts are current. Usage is for the last 30 days;
        cost is estimated. Last activity reflects chat or automation activity,
        not login time.
      </p>
      <p>
        Budget consumption is unavailable: budget counters are managed by the
        gateway.
      </p>
      <div class="table-wrap">
        <table>
          <thead>
            <tr>
              <th>User</th><th>Chats</th><th>Automations</th><th>
                Last activity
              </th><th>30-day usage</th>
            </tr>
          </thead>
          <tbody>
            {#each users as user (user.id)}
              <tr>
                <td>
                  {user.name || user.username}<small>@{user.username}</small>
                </td>
                <td>{user.chats}</td><td>{user.automations}</td>
                <td>
                  {user.lastActivity
                    ? new Date(user.lastActivity).toLocaleString()
                    : "—"}
                </td>
                <td>
                  {#if user.usage}{(
                      user.usage.input + user.usage.output
                    ).toLocaleString()} tokens · ${user.usage.cost.toFixed(
                      2,
                    )}{:else}Unavailable{/if}
                </td>
              </tr>
            {:else}<tr><td colspan="5">No users found.</td></tr>{/each}
          </tbody>
        </table>
      </div>
      {#if truncated}
        <button
          type="button"
          disabled={loadingUsers}
          onclick={async () => {
            try {
              await loadUsers(users.length);
            } catch {
              error = "User statistics could not be loaded.";
            }
          }}
        >
          Load more users
        </button>
      {/if}
    </section>
    <section>
      <h2>Pending approvals · {total}</h2>
      <p>
        Read-only overview. Only the owner may approve or reject a request;
        details for other users are redacted.
      </p>
      {#if approvalError}<p role="alert">{approvalError}</p>{/if}
      <ul>
        {#each items as item (item.id)}
          <li>
            <strong>{item.title || "Approval requested"}</strong> · {item.ownerDisplayName ||
              "Unknown user"} · {item.agentName}
          </li>
        {:else}<li>No pending approvals.</li>{/each}
      </ul>
      {#if next}<button type="button" onclick={() => loadApprovals(next)}>
          Load more
        </button>{/if}
    </section>
  {/if}
</div>

<style>
  .admin {
    max-width: 1100px;
    margin: 0 auto;
    padding: var(--space-6);
  }
  header,
  section {
    margin-bottom: var(--space-6);
  }
  p,
  small {
    color: var(--color-text-muted);
  }
  small {
    display: block;
  }
  .table-wrap {
    overflow-x: auto;
  }
  table {
    width: 100%;
    border-collapse: collapse;
    text-align: left;
  }
  th,
  td {
    padding: 12px;
    border-bottom: 1px solid var(--color-border);
  }
  li {
    padding: 8px 0;
  }
  button {
    min-height: 44px;
    padding: 0 16px;
  }
</style>
