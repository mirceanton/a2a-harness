<script lang="ts">
  import "$lib/theme/base.css";
  import { page } from "$app/state";
  import { onMount } from "svelte";
  import { applyBranding } from "$lib/config";
  import AppShell from "$lib/layout/AppShell.svelte";
  import {
    inboxCount,
    refreshInboxCount,
  } from "$lib/layout/inbox-count.svelte";

  let { data, children } = $props();

  onMount(() => {
    applyBranding(data.config);
    if (!data.redirecting) void refreshInboxCount();
  });
</script>

{#if !data.redirecting && data.profile}
  <AppShell
    appName={data.config.appName}
    iconUrl={data.config.iconUrl}
    displayName={data.profile.username || data.profile.displayName}
    pathname={page.url.pathname}
    inboxCount={inboxCount.value}
  >
    {@render children()}
  </AppShell>
{/if}
