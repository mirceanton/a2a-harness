<!--
  T26 Connect prompt: shown in a chat turn that failed with not_connected.
  Names the app and the MCP server it unlocks, offers Connect (OAuth start with
  a full-page redirect, or a link to the Connected apps tab) and, once the app
  is connected, Retry — which resends the last user message (ChatView wires it).
-->
<script lang="ts">
  import { onMount } from "svelte";
  import Button from "#lib/ui/Button.svelte";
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
        <Button variant="primary" disabled={busy} onclick={connect}>
          {busy ? "Connecting…" : "Connect"}
        </Button>
      {:else}
        <Button variant="primary" {href}>Connect</Button>
      {/if}
    {/if}
    {#if onretry}
      <Button variant={connected ? "primary" : "secondary"} onclick={onretry}>
        Retry
      </Button>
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
  .error {
    margin: 0;
    color: var(--color-danger);
    font-size: var(--text-xs);
  }
</style>
