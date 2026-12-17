<!-- New team, or edit when ?edit=<name> preselects a catalogue entry. -->
<script lang="ts">
  import Button from "#lib/ui/Button.svelte";
  import { page } from "$app/state";
  import type { Agent } from "#lib/gen/harness/v1/agent_pb.ts";
  import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";
  import TeamForm from "../../agents/TeamForm.svelte";
  import { agentError, agentsApi } from "../../agents/client";

  const editName = $derived(page.url?.searchParams.get("edit") ?? "");
  let edit: Agent | undefined = $state();
  let loading = $state(!!page.url?.searchParams.get("edit"));
  let error = $state("");

  $effect(() => {
    if (!editName) return;
    loading = true;
    error = "";
    void (async () => {
      try {
        const all = await agentsApi.list();
        const found = all.find(
          (a) => a.name === editName && a.kind === AgentKind.TEAM,
        );
        if (!found) error = `No team named ${editName} in the catalogue.`;
        else edit = found;
      } catch (e) {
        error = agentError(e);
      } finally {
        loading = false;
      }
    })();
  });
</script>

<svelte:head><title>{editName ? "Edit team" : "New team"}</title></svelte:head>

{#if loading}
  <div class="wait"><p>Loading the team…</p></div>
{:else if error}
  <div class="wait">
    <p class="error" role="alert">{error}</p>
    <Button variant="ghost" size="sm" icon="left" href="/agents">
      Back to agents
    </Button>
  </div>
{:else}
  {#key editName}
    <TeamForm {edit} />
  {/key}
{/if}

<style>
  .wait {
    padding: 32px;
    max-width: 1000px;
    margin: 0 auto;
    color: var(--color-text-muted);
  }
  .error {
    color: var(--color-danger);
  }
</style>
