<!--
  T26 Connect prompt: shown in a chat turn that failed with not_connected.
  Names the app and the MCP server it unlocks, offers Connect (OAuth start with
  a full-page redirect, or a link to the Connected apps tab) and, once the app
  is connected, Retry — which resends the last user message (ChatView wires it).
-->
<script lang="ts">
  import { onMount } from "svelte";
  import {
    connectedApps,
    connectedAppError,
  } from "#lib/connected-apps/client.ts";
  import {
    ConnectedAppStatus,
    CredentialType,
    type ConnectedApp,
  } from "#lib/gen/harness/v1/connected_app_pb.ts";
  import { redirect, safeConnectHref } from "./connect-url";

  interface Props {
    /** The connected app's id; events from before server_id carried the MCP server name here. */
    appId?: string;
    /** The MCP server behind the error (ChatError.server_id). */
    serverId?: string;
    connectUrl?: string;
    /** Resends the last user message; provided by ChatView. */
    onretry?: () => void;
  }
  let { appId = "", serverId = "", connectUrl = "", onretry }: Props = $props();
  /** What names the app when the list cannot be read. */
  const fallbackId = $derived(appId || serverId);

  let app = $state<ConnectedApp>();
  let busy = $state(false);
  let error = $state("");

  async function load() {
    try {
      // Prefer the app id; otherwise (gateway-originated errors) match the app
      // that serves the MCP server, which older events carried in app_id.
      const apps = await connectedApps.list();
      const server = serverId || appId;
      app =
        apps.find((a) => appId !== "" && a.id === appId) ??
        apps.find((a) => server !== "" && a.mcpServerIds.includes(server));
    } catch {
      // The prompt still works with the id alone.
    }
  }
  onMount(load);

  const name = $derived(app?.name || fallbackId);
  const server = $derived(app?.mcpServerIds.join(", ") ?? "");
  const connected = $derived(app?.status === ConnectedAppStatus.CONNECTED);
  const oauth = $derived(app?.credentialType === CredentialType.OAUTH);
  const href = $derived(
    safeConnectHref(
      connectUrl,
      `/profile/apps?connect=${encodeURIComponent(app?.id ?? fallbackId)}`,
    ),
  );

  async function connect() {
    busy = true;
    error = "";
    try {
      const res = await connectedApps.startOAuth(app?.id ?? fallbackId);
      redirect(res.authorizationUrl);
    } catch (e) {
      error = connectedAppError(e);
    } finally {
      busy = false;
    }
  }
</script>

<svelte:window onfocus={load} />

<div class="prompt">
  <span>
    {#if connected}
      <strong>{name} is connected.</strong>
      Retry to let the agent use {server || "it"} as you.
    {:else}
      <strong>Connect {name}</strong>
      to let the agent use {server || "it"} as you.
    {/if}
  </span>
  <div class="actions">
    {#if !connected}
      {#if oauth}
        <button type="button" class="primary" disabled={busy} onclick={connect}>
          {busy ? "Connecting…" : "Connect"}
        </button>
      {:else}
        <a class="primary" {href}>Connect</a>
      {/if}
    {/if}
    {#if onretry}
      <button type="button" class:primary={connected} onclick={onretry}>
        Retry
      </button>
    {/if}
  </div>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
</div>

<style>
  .prompt {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    margin-top: var(--space-2);
  }
  strong {
    color: var(--color-warning);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  button,
  a {
    height: 36px;
    padding: 0 var(--space-4);
    border: 1px solid var(--color-border-hover);
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--color-text);
    font: 500 var(--text-sm) var(--font-sans);
    cursor: pointer;
    display: inline-flex;
    align-items: center;
    text-decoration: none;
    box-sizing: border-box;
  }
  button:hover,
  a:hover {
    border-color: var(--color-accent);
  }
  .primary {
    background: var(--color-accent);
    border: 0;
    color: var(--color-on-accent);
    font-weight: 600;
  }
  .primary:hover {
    background: var(--color-accent-hover);
  }
  button:disabled {
    opacity: 0.6;
    cursor: default;
  }
  .error {
    margin: 0;
    color: var(--color-danger);
    font-size: var(--text-xs);
  }
  @media (max-width: 560px) {
    button,
    a {
      min-height: var(--tap-target);
      flex: 1;
      justify-content: center;
    }
  }
</style>
