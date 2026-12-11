<script lang="ts">
  import { initials, paletteFor } from "./format";

  interface Props {
    name: string;
    size?: number;
    /** Load /api/agents/{name}/icon (served by T12) over the initials when it exists. */
    icon?: boolean;
  }
  let { name, size = 22, icon = true }: Props = $props();
  let loaded = $state(false);
  const palette = $derived(paletteFor(name));
</script>

<span
  class="avatar {palette}"
  style:width="{size}px"
  style:height="{size}px"
  style:font-size="{Math.round(size * 0.45)}px"
  aria-hidden="true"
>
  {#if !loaded}{initials(name)}{/if}
  {#if icon}
    <img
      class:shown={loaded}
      src="/api/agents/{encodeURIComponent(name)}/icon"
      alt=""
      onload={() => (loaded = true)}
      onerror={() => (loaded = false)}
    />
  {/if}
</span>

<style>
  .avatar {
    flex-shrink: 0;
    border-radius: var(--radius-xs);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font-weight: 600;
    position: relative;
    overflow: hidden;
  }
  img {
    position: absolute;
    inset: 0;
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: none;
  }
  img.shown {
    display: block;
  }
  .teal {
    background: var(--avatar-teal-bg);
    color: var(--avatar-teal-fg);
  }
  .orange {
    background: var(--avatar-orange-bg);
    color: var(--avatar-orange-fg);
  }
  .green {
    background: var(--avatar-green-bg);
    color: var(--avatar-green-fg);
  }
  .purple {
    background: var(--avatar-purple-bg);
    color: var(--avatar-purple-fg);
  }
  .blue {
    background: var(--avatar-blue-bg);
    color: var(--avatar-blue-fg);
  }
</style>
