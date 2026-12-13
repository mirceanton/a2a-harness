<script lang="ts">
  import { onMount } from "svelte";
  import { goto } from "$app/navigation";
  import { page } from "$app/state";
  import {
    connectedApps,
    connectedAppError,
  } from "#lib/connected-apps/client.ts";
  import { CredentialType } from "#lib/gen/harness/v1/connected_app_pb.ts";
  import type { ConnectedApp } from "#lib/gen/harness/v1/connected_app_pb.ts";
  import AppCard from "./AppCard.svelte";

  /** The callback's ?error=<code> values (backend/internal/credentials/oauth.go). */
  const OAUTH_ERRORS: Record<string, string> = {
    invalid_state:
      "The connection attempt expired or was started in another browser. Connect again.",
    access_denied: "The connection was declined on the provider's site.",
    provider_error: "The provider reported an error. Try connecting again.",
    exchange_failed:
      "Could not complete the connection with the provider. Try again.",
    unavailable: "The credential store is unavailable. Try again later.",
  };

  /** #<id> entry point; a malformed escape must not break the page. */
  function hashId(hash: string): string {
    try {
      return decodeURIComponent(hash.slice(1));
    } catch {
      return "";
    }
  }

  let apps = $state<ConnectedApp[]>([]);
  let loading = $state(true);
  let error = $state("");
  let banner = $state<{ kind: "ok" | "err"; text: string }>();
  let focusId = $state("");

  onMount(async () => {
    const params = page.url.searchParams;
    const connectedId = params.get("connected") ?? "";
    const oauthError = params.get("error") ?? "";
    const connectId = params.get("connect") ?? hashId(page.url.hash);
    if (connectedId || oauthError || connectId) {
      // One-shot params: strip them so a refresh does not replay the banner.
      goto("/profile/apps", { shallow: true, replace: true });
    }
    focusId = connectId;
    await refresh();
    // Banner text comes from fixed strings and the catalog, never from the URL.
    const done = apps.find((a) => a.id === connectedId);
    if (done) banner = { kind: "ok", text: `${done.name} connected.` };
    if (oauthError)
      banner = {
        kind: "err",
        text: OAUTH_ERRORS[oauthError] ?? "The connection failed. Try again.",
      };
  });

  async function refresh() {
    try {
      apps = await connectedApps.list();
    } catch (e) {
      error = connectedAppError(e);
    } finally {
      loading = false;
    }
  }

  /** ?connect= names an app, or the MCP server the chat's Connect prompt knows (ChatError.app_id). */
  function focuses(app: ConnectedApp): boolean {
    return (
      focusId !== "" &&
      (app.id === focusId || app.mcpServerIds.includes(focusId))
    );
  }

  function changed(app: ConnectedApp) {
    apps = apps.map((a) => (a.id === app.id ? app : a));
  }
  function removed() {
    // The app stays in the catalog as not connected (T24); re-read the list.
    void refresh();
  }
</script>

<!--
  Connected apps tab (mockups/screenshots/ProfileApps.png). Lists the apps an
  MCP server in Git runs with each user's own credentials, in every state, and
  handles the OAuth return: the T24 callback (/api/connected-apps/oauth/callback)
  lands here with ?connected=<id> or ?error=<code>, which becomes a one-shot
  banner. ?connect=<id> and #<id> (chat Connect prompt fallbacks) open that
  app's form or OAuth flow.
-->

<div class="apps">
  {#if banner}
    <p
      class="banner {banner.kind}"
      role={banner.kind === "err" ? "alert" : "status"}
    >
      <span>{banner.text}</span>
      <button
        type="button"
        aria-label="Dismiss"
        onclick={() => (banner = undefined)}
      >
        ×
      </button>
    </p>
  {/if}

  <div class="intro">
    <svg
      aria-hidden="true"
      width="16"
      height="16"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="1.75"
      stroke-linecap="round"
      stroke-linejoin="round"
    >
      <path d="M5 12l5 5L20 7"></path>
    </svg>
    <span>
      Some tools act as you, so they need your own account. Tokens are stored
      encrypted and added to tool calls by AgentGateway. Agents and models never
      see them. Automations you own use them when they run.
    </span>
  </div>

  {#if error}<p class="error" role="alert">{error}</p>{/if}

  {#if loading}
    <p class="loading" role="status">Loading…</p>
  {:else}
    <div class="list">
      {#each apps as app (app.id)}
        <AppCard
          {app}
          onchanged={changed}
          onremoved={removed}
          startOpen={focuses(app) &&
            app.credentialType === CredentialType.TOKEN}
          autoConnect={focuses(app) &&
            app.credentialType === CredentialType.OAUTH}
        />
      {:else}
        <p class="empty">No apps to connect yet.</p>
      {/each}
    </div>
  {/if}

  <p class="foot">
    Apps appear here when an MCP server in Git is set to use each user's own
    credentials.
  </p>
</div>

<style>
  .apps {
    padding: 22px var(--space-6) 26px;
    display: flex;
    flex-direction: column;
    gap: var(--space-5);
  }
  .banner {
    margin: 0;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-3);
    border: 1px solid var(--color-accent-strong);
    background: var(--color-surface);
    border-radius: var(--radius-md);
    padding: 10px var(--space-4);
    font-size: var(--text-sm);
    color: var(--color-text-secondary);
  }
  .banner.err {
    border-color: var(--color-warning-border);
    background: var(--color-warning-surface);
  }
  .banner button {
    border: 0;
    background: transparent;
    color: var(--color-text-nav);
    font-size: var(--text-lg);
    cursor: pointer;
    width: var(--tap-target);
    height: var(--tap-target);
    flex-shrink: 0;
  }
  .intro {
    display: flex;
    gap: var(--space-3);
    align-items: flex-start;
    border: 1px solid var(--color-border);
    background: var(--color-surface);
    border-radius: var(--radius-lg);
    padding: 14px var(--space-4);
    font-size: var(--text-sm);
    line-height: 1.5;
    color: var(--color-text-secondary);
  }
  .intro svg {
    color: var(--color-accent);
    flex-shrink: 0;
    margin-top: 2px;
  }
  .list {
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
  }
  .error {
    margin: 0;
    color: var(--color-danger);
    font-size: var(--text-sm);
  }
  .loading,
  .empty {
    margin: 0;
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  .foot {
    margin: 0;
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
  }
  @media (max-width: 1023.98px) {
    .apps {
      padding: var(--space-4);
    }
  }
</style>
