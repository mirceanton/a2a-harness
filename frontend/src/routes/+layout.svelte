<script lang="ts">
  import "#lib/theme/base.css";
  import { page } from "$app/state";
  import { onMount } from "svelte";
  import { clients } from "#lib/api/clients.ts";
  import { applyBranding } from "#lib/config.ts";
  import { applyAppearance } from "#lib/theme/appearance.ts";
  import { setImageOrigins } from "#lib/chat/markdown.ts";
  import AppShell from "#lib/layout/AppShell.svelte";
  import PwaStatus from "#lib/pwa/PwaStatus.svelte";
  import {
    inboxCount,
    refreshInboxCount,
  } from "#lib/layout/inbox-count.svelte.ts";

  let { data, children } = $props();

  onMount(() => {
    // Applies to signed-out shared chats too, so it sits outside the profile gate.
    setImageOrigins(data.config.imageOrigins);
    if (data.profile) {
      applyBranding(data.config);
      void refreshInboxCount();
      void clients.profile
        .getSettings({})
        .then((res) => res.settings && applyAppearance(res.settings))
        .catch(() => {});
    }
  });
</script>

{#if data.offline}
  <main class="offline">
    <h1>You’re offline</h1>
    <p>Reconnect to load your chats and start a new one.</p>
    <button type="button" onclick={() => window.location.reload()}>
      Retry
    </button>
  </main>
{:else if !data.redirecting && data.profile}
  <PwaStatus />
  <AppShell
    appName={data.config.appName}
    iconUrl={data.config.iconUrl}
    displayName={data.profile.displayName || data.profile.username}
    isAdmin={data.profile.isAdmin}
    pathname={page.url.pathname}
    inboxCount={inboxCount.value}
  >
    {@render children()}
  </AppShell>
{/if}

<style>
  .offline {
    margin: var(--space-6) auto;
    max-width: 32rem;
    padding: var(--space-6);
  }
  button {
    min-height: 44px;
    padding: 0 var(--space-4);
    border: 1px solid var(--color-warning-border);
    border-radius: var(--radius-md);
  }
</style>
