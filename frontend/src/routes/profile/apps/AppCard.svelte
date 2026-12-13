<!--
  One connected app row (mockups/screenshots/ProfileApps.png): icon, name,
  credential chip, state badge, usage subtitle and the actions for that state.
  The token form is write-only: a saved token is never displayed again.
-->
<script lang="ts">
  import { onMount } from "svelte";
  import {
    connectedApps,
    connectedAppError,
    supportsTokenNote,
  } from "#lib/connected-apps/client.ts";
  import { redirect } from "#lib/chat/connect-url.ts";
  import { agentColors } from "#lib/composer/avatar.ts";
  import { dayAt, relative, shortDate } from "./format";
  import {
    ConnectedAppStatus,
    CredentialType,
    type ConnectedApp,
  } from "#lib/gen/harness/v1/connected_app_pb.ts";

  interface Props {
    app: ConnectedApp;
    onchanged?: (app: ConnectedApp) => void;
    onremoved?: (id: string) => void;
    /** Open the token form on mount: /profile/apps?connect=<id> or #<id>. */
    startOpen?: boolean;
    /** Start the OAuth flow on mount: the same entry points, OAuth apps. */
    autoConnect?: boolean;
  }
  let {
    app,
    onchanged,
    onremoved,
    startOpen = false,
    autoConnect = false,
  }: Props = $props();

  let formOpen = $state(false);
  let token = $state("");
  let note = $state("");
  let busy = $state(false);
  let confirming = $state(false);
  let error = $state("");
  let result = $state<{ success: boolean; message: string }>();

  const oauth = $derived(app.credentialType === CredentialType.OAUTH);
  const adding = $derived(app.status === ConnectedAppStatus.NOT_CONNECTED);
  const badge = $derived(
    app.status === ConnectedAppStatus.CONNECTED
      ? { label: "Connected", cls: "ok", dot: true }
      : app.status === ConnectedAppStatus.EXPIRED
        ? { label: "Expired", cls: "warn", dot: true }
        : { label: "Not connected", cls: "off", dot: false },
  );

  onMount(() => {
    if (startOpen && app.credentialType === CredentialType.TOKEN)
      formOpen = true;
    // Never re-run the provider flow for an app that is already connected (a stale link or prompt).
    if (autoConnect && oauth && app.status !== ConnectedAppStatus.CONNECTED)
      void connect();
  });

  async function connect() {
    busy = true;
    error = "";
    try {
      const res = await connectedApps.startOAuth(app.id);
      redirect(res.authorizationUrl);
    } catch (e) {
      error = connectedAppError(e);
    } finally {
      busy = false;
    }
  }

  async function test() {
    busy = true;
    error = "";
    result = undefined;
    try {
      const res = await connectedApps.test(app.id);
      result = { success: res.success, message: res.message };
      if (res.app) onchanged?.(res.app);
    } catch (e) {
      error = connectedAppError(e);
    } finally {
      busy = false;
    }
  }

  async function save() {
    if (!token.trim()) {
      error = "Paste a token first.";
      return;
    }
    busy = true;
    error = "";
    try {
      // AddToken/ReplaceToken verify against the provider themselves (T24):
      // a 401 refuses the token, success returns the connected app with its
      // account_name. No separate Test call is needed.
      const saved = adding
        ? await connectedApps.addToken(app.id, token.trim(), note.trim())
        : await connectedApps.replaceToken(app.id, token.trim(), note.trim());
      result = {
        success: true,
        message: saved.app?.accountName
          ? `${app.name} accepted the token.`
          : `${app.name} token saved.`,
      };
      if (saved.app) onchanged?.(saved.app);
      formOpen = false;
      note = "";
    } catch (e) {
      error = connectedAppError(e);
    } finally {
      // Write-only: whatever the outcome, the pasted token does not stay in the page's state.
      token = "";
      busy = false;
    }
  }

  async function remove() {
    busy = true;
    error = "";
    try {
      await connectedApps.remove(app.id);
      onremoved?.(app.id);
    } catch (e) {
      error = connectedAppError(e);
    } finally {
      busy = false;
    }
  }

  /* Brand chips from the mockup; unknown apps fall back to name initials and
     the shared avatar palettes. */
  const BRAND: Record<string, { initials: string; colors: [string, string] }> =
    {
      github: {
        initials: "GH",
        colors: ["var(--color-text)", "var(--color-surface-active)"],
      },
      grafana: {
        initials: "GF",
        colors: ["var(--avatar-orange-fg)", "var(--avatar-orange-bg)"],
      },
      proxmox: {
        initials: "PX",
        colors: ["var(--avatar-orange-fg)", "var(--avatar-orange-bg)"],
      },
      homeassistant: {
        initials: "HA",
        colors: ["var(--avatar-blue-fg)", "var(--avatar-blue-bg)"],
      },
    };
  const icon = $derived.by(() => {
    const brand = BRAND[app.id];
    if (brand) return brand;
    const words = app.name.split(/\s+/).filter(Boolean);
    return {
      initials:
        words.length >= 2
          ? (words[0][0] + words[1][0]).toUpperCase()
          : app.name.slice(0, 2).toUpperCase(),
      colors: agentColors(app.name),
    };
  });

  const subtitle = $derived.by(() => {
    const servers = app.mcpServerIds.join(", ");
    let base = servers ? `Used by the ${servers} tools` : app.description;
    if (app.automationCount > 0)
      base += ` in your chats and ${app.automationCount} automation${app.automationCount === 1 ? "" : "s"}`;
    const parts = [base];
    if (app.accountName) parts.push(`account ${app.accountName}`);
    if (app.status === ConnectedAppStatus.NOT_CONNECTED)
      parts.push("not connected yet");
    else if (app.status === ConnectedAppStatus.EXPIRED)
      parts.push(
        app.rejectedAt
          ? `rejected by ${app.name} ${dayAt(app.rejectedAt)}`
          : "the saved credential was rejected",
      );
    else {
      if (app.scopes.length) parts.push(`scopes ${app.scopes.join(", ")}`);
      if (app.addedAt) parts.push(`added ${shortDate(app.addedAt)}`);
      if (app.lastUsedAt) parts.push(`last used ${relative(app.lastUsedAt)}`);
    }
    return parts.join(" · ");
  });
</script>

<div class="card" id={app.id}>
  <div class="row">
    <span
      class="icon"
      style="background:{icon.colors[1]};color:{icon.colors[0]}"
      aria-hidden="true"
    >
      {icon.initials}
    </span>
    <div class="who">
      <div class="line">
        <span class="name">{app.name}</span>
        {#if app.credentialType !== CredentialType.UNSPECIFIED}
          <span class="chip">{oauth ? "OAuth" : "Token"}</span>
        {/if}
        <span class="state {badge.cls}">
          {#if badge.dot}●{/if}
          {badge.label}
        </span>
      </div>
      <div class="sub">{subtitle}</div>
    </div>
    <div class="actions">
      {#if app.status === ConnectedAppStatus.CONNECTED}
        {#if oauth}
          <button type="button" disabled={busy} onclick={test}>Test</button>
          <button
            type="button"
            disabled={busy}
            onclick={() => (confirming = true)}
          >
            Disconnect
          </button>
        {:else}
          <button
            type="button"
            disabled={busy}
            onclick={() => {
              formOpen = true;
              error = "";
            }}
          >
            Replace
          </button>
          <button
            type="button"
            disabled={busy}
            onclick={() => (confirming = true)}
          >
            Remove
          </button>
        {/if}
      {:else if app.status === ConnectedAppStatus.EXPIRED}
        <button
          type="button"
          class="primary"
          disabled={busy}
          onclick={() => {
            error = "";
            if (oauth) void connect();
            else formOpen = true;
          }}
        >
          Reconnect
        </button>
      {:else if oauth}
        <button type="button" class="primary" disabled={busy} onclick={connect}>
          {busy ? "Connecting…" : "Connect"}
        </button>
      {:else}
        <button
          type="button"
          class="primary"
          aria-expanded={formOpen}
          onclick={() => {
            formOpen = !formOpen;
            error = "";
          }}
        >
          {formOpen ? "Cancel" : "Add token"}
        </button>
      {/if}
    </div>
  </div>

  {#if result}
    <p class="test" class:ok={result.success} role="status">
      {result.success ? "Test passed" : "Test failed"}: {result.message}
    </p>
  {/if}
  {#if error}<p class="err" role="alert">{error}</p>{/if}

  {#if confirming}
    <div class="confirm">
      <span>Remove {app.name}? The agent loses access to its tools.</span>
      <div class="actions">
        <button type="button" class="danger" disabled={busy} onclick={remove}>
          Confirm remove
        </button>
        <button type="button" onclick={() => (confirming = false)}>
          Cancel
        </button>
      </div>
    </div>
  {/if}

  {#if formOpen}
    <form
      class="tokenform"
      onsubmit={(e) => {
        e.preventDefault();
        void save();
      }}
    >
      <label for="token-{app.id}">
        {adding ? "Long-lived access token" : "New long-lived access token"}
      </label>
      <div class="inputs">
        <input
          id="token-{app.id}"
          type="password"
          bind:value={token}
          autocomplete="off"
          placeholder="Paste a token from your {app.name} profile"
        />
        <button type="submit" class="primary" disabled={busy}>
          {busy ? "Saving…" : "Save and test"}
        </button>
      </div>
      {#if supportsTokenNote()}
        <label for="note-{app.id}">Note (optional)</label>
        <input
          id="note-{app.id}"
          bind:value={note}
          placeholder="What this token is for"
        />
      {/if}
      <small>
        Encrypted when saved. You can replace it later but never view it again.
      </small>
    </form>
  {/if}
</div>

<style>
  .card {
    border: 1px solid var(--color-border);
    border-radius: var(--radius-lg);
    padding: var(--space-4);
    display: flex;
    flex-direction: column;
    gap: var(--space-3);
  }
  .row {
    display: flex;
    align-items: center;
    gap: 14px;
    flex-wrap: wrap;
  }
  .icon {
    width: 40px;
    height: 40px;
    flex-shrink: 0;
    border-radius: var(--radius-md);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font: 600 var(--text-sm) var(--font-sans);
  }
  .who {
    flex: 1 1 220px;
    min-width: 0;
  }
  .line {
    display: flex;
    align-items: center;
    gap: var(--space-2);
    flex-wrap: wrap;
  }
  .name {
    font-size: var(--text-md);
    font-weight: 600;
  }
  .chip {
    font-size: 11px;
    color: var(--color-text-secondary);
    background: var(--color-surface-active);
    border-radius: var(--radius-xs);
    padding: 3px 7px;
  }
  .state {
    font-size: var(--text-xs);
  }
  .state.ok {
    color: var(--color-success);
  }
  .state.warn {
    color: var(--color-warning);
  }
  .state.off {
    color: var(--color-text-subtle);
  }
  .sub {
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
    margin-top: var(--space-1);
    overflow-wrap: anywhere;
  }
  .actions {
    display: flex;
    gap: var(--space-2);
    flex-wrap: wrap;
  }
  button {
    height: 36px;
    padding: 0 14px;
    border: 1px solid var(--color-border-hover);
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--color-text);
    font: 500 var(--text-sm) var(--font-sans);
    cursor: pointer;
  }
  button:hover {
    border-color: var(--color-accent);
  }
  button:disabled {
    opacity: 0.6;
    cursor: default;
  }
  .primary {
    border: 0;
    background: var(--color-accent);
    color: var(--color-on-accent);
    font-weight: 600;
  }
  .primary:hover {
    background: var(--color-accent-hover);
  }
  .danger {
    border-color: var(--color-danger);
    color: var(--color-danger);
  }
  .test,
  .err {
    margin: 0;
    font-size: var(--text-xs);
  }
  .test {
    color: var(--color-warning);
  }
  .test.ok {
    color: var(--color-success);
  }
  .err {
    color: var(--color-danger);
  }
  .confirm {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-3);
    flex-wrap: wrap;
    border-top: 1px solid var(--color-border);
    padding-top: var(--space-3);
    font-size: var(--text-sm);
    color: var(--color-text-secondary);
  }
  .tokenform {
    display: flex;
    flex-direction: column;
    gap: var(--space-2);
    border-top: 1px solid var(--color-border);
    padding-top: var(--space-3);
  }
  label {
    font-size: var(--text-xs);
    font-weight: 500;
    color: var(--color-text-muted);
  }
  .inputs {
    display: flex;
    gap: var(--space-2);
    flex-wrap: wrap;
  }
  input {
    flex: 1 1 260px;
    min-width: 0;
    height: 38px;
    padding: 0 var(--space-3);
    background: var(--color-bg);
    color: var(--color-text);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    font: var(--text-sm) var(--font-sans);
    box-sizing: border-box;
  }
  .inputs button {
    height: 38px;
    padding: 0 var(--space-4);
  }
  small {
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
  }
  /* Phone: actions drop below the name and grow to tap targets. */
  @media (max-width: 560px) {
    .actions {
      width: 100%;
    }
    .actions button {
      flex: 1;
      min-height: var(--tap-target);
    }
    .confirm {
      flex-direction: column;
      align-items: stretch;
    }
  }
</style>
