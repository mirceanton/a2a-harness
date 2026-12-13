<script lang="ts">
  import AgentAvatar from "#lib/chat/AgentAvatar.svelte";
  import type { Agent } from "#lib/gen/harness/v1/agent_pb.ts";
  import { AgentKind } from "#lib/gen/harness/v1/common_pb.ts";

  let {
    agents,
    selected = $bindable([]),
  }: {
    agents: Agent[];
    selected: string[];
  } = $props();

  // One level deep: a team never joins a team (CI enforces it too).
  // An agent that is only a pending PR is not in Git yet, so a team cannot use it.
  const members = $derived(
    agents.filter((a) => a.kind === AgentKind.AGENT && a.status !== "pr_open"),
  );

  function toggle(name: string, on: boolean) {
    selected = on ? [...selected, name] : selected.filter((n) => n !== name);
  }
</script>

<div class="members" role="group" aria-label="Team members">
  {#each members as agent (agent.name)}
    <label class="member" class:on={selected.includes(agent.name)}>
      <input
        type="checkbox"
        checked={selected.includes(agent.name)}
        onchange={(e) => toggle(agent.name, e.currentTarget.checked)}
      />
      <AgentAvatar name={agent.name} size={26} />
      <span class="text">
        <span class="name">{agent.displayName || agent.name}</span>
        <span class="desc">{agent.description}</span>
      </span>
    </label>
  {/each}
</div>
<p class="note">
  Only specialized agents that are in Git can join a team; an agent whose pull
  request is still open appears once it is merged.
</p>

<style>
  .members {
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 12px;
  }
  .member {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 12px;
    min-height: var(--tap-target);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-md);
    background: var(--color-surface-input);
    cursor: pointer;
  }
  .member.on {
    border-color: var(--color-accent-ring);
    background: var(--color-accent-soft);
  }
  .member input {
    width: 16px;
    height: 16px;
    accent-color: var(--color-accent-ring);
    flex-shrink: 0;
  }
  .text {
    display: grid;
    gap: 2px;
    min-width: 0;
  }
  .name {
    font-weight: 600;
  }
  .desc {
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  .note {
    color: var(--color-text-muted);
    font-size: var(--text-sm);
    margin: 8px 0 0;
  }
  @media (max-width: 700px) {
    .members {
      grid-template-columns: 1fr;
    }
  }
</style>
