<script lang="ts">
  import { page } from "$app/state";
  import { clients } from "#lib/api/clients.ts";
  import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
  import type { Run } from "#lib/gen/harness/v1/common_pb.ts";
  import RunDetail from "#lib/runs/RunDetail.svelte";

  let run = $state<Run>();
  let error = $state("");

  $effect(() => {
    const id = page.params.id ?? "";
    run = undefined;
    error = "";
    clients.inbox
      .getRun({ runId: id })
      .then((res) => (run = res.run))
      .catch((e) => {
        if (!redirectIfUnauthenticated(e))
          error = "This run couldn’t be loaded.";
      });
  });
</script>

{#if run}
  {#key run.id}
    <RunDetail
      {run}
      backHref="/inbox"
      backTitle="Inbox"
      base="inbox/runs"
      showAutomationLink
    />
  {/key}
{:else if error}
  <div class="page"><p class="error" role="alert">{error}</p></div>
{:else}
  <div class="page"><p class="muted">Loading run…</p></div>
{/if}

<style>
  .error {
    color: var(--color-danger);
  }
</style>
