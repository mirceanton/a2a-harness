<script lang="ts">
  import { page } from "$app/state";
  import { goto } from "$app/navigation";
  import { clients } from "#lib/api/clients.ts";
  import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
  import type { Run } from "#lib/gen/harness/v1/common_pb.ts";
  import RunDetail from "#lib/runs/RunDetail.svelte";

  let run = $state<Run>();
  let error = $state("");

  $effect(() => {
    const automationId = page.params.id ?? "";
    const runId = page.params.runId ?? "";
    run = undefined;
    error = "";
    clients.inbox
      .getRun({ runId })
      .then((res) => {
        // A run viewed under the wrong automation belongs in the global scope.
        if (res.run && res.run.automationId !== automationId) {
          void goto(`/runs/${runId}`);
          return;
        }
        run = res.run;
      })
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
      backHref="/automations/{page.params.id}"
      backTitle="Automation details"
      base="automations/{page.params.id}/runs"
      showAutomationLink={false}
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
