<!-- Global run history: metrics and runs across every automation. -->
<script lang="ts">
  import PageHeader from "#lib/layout/PageHeader.svelte";
  import { onMount } from "svelte";
  import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
  import type { Run } from "#lib/gen/harness/v1/common_pb.ts";
  import { fetchAllRuns } from "#lib/runs/client.ts";
  import RunOverview from "#lib/runs/RunOverview.svelte";

  let runs = $state<Run[]>([]);
  let loading = $state(true);
  let error = $state("");

  onMount(async () => {
    try {
      runs = await fetchAllRuns();
    } catch (e) {
      if (!redirectIfUnauthenticated(e)) error = "Runs couldn’t be loaded.";
    } finally {
      loading = false;
    }
  });
</script>

<svelte:head><title>Run history</title></svelte:head>

<div class="page">
  <PageHeader
    back={{ href: "/automations", label: "All automations" }}
    eyebrow="Automations"
    title="Run history"
    lead="Review the activity and output of your scheduled and webhook runs."
  />
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if loading}
    <p class="muted">Loading runs…</p>
  {:else}
    <RunOverview {runs} base="runs" />
  {/if}
</div>

<style>
  .error {
    color: var(--color-danger);
  }
</style>
