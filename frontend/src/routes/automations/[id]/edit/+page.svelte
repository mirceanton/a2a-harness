<script lang="ts">
  import { page } from "$app/state";
  import { automations, automationError } from "#lib/automations/client.ts";
  import AutomationForm from "#lib/automations/AutomationForm.svelte";
  import { redirectIfUnauthenticated } from "#lib/auth/guard.ts";
  import type { Automation } from "#lib/gen/harness/v1/automation_pb.ts";

  let automation = $state<Automation>();
  let error = $state("");

  $effect(() => {
    const id = page.params.id ?? "";
    automation = undefined;
    error = "";
    automations
      .get(id)
      .then((a) => (automation = a))
      .catch((e) => {
        if (!redirectIfUnauthenticated(e)) error = automationError(e);
      });
  });
</script>

<svelte:head><title>Edit automation</title></svelte:head>
{#if automation}
  {#key automation.id}
    <AutomationForm initial={automation} />
  {/key}
{:else if error}
  <div class="page"><p class="error" role="alert">{error}</p></div>
{:else}
  <div class="page"><p class="muted">Loading automation…</p></div>
{/if}

<style>
  .error {
    color: var(--color-danger);
  }
</style>
