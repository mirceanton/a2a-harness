<script lang="ts">
  import { agentAvatarStyle, agentInitials } from "./avatar";
  let {
    name,
    iconUrl = "",
    size = 26,
  }: { name: string; iconUrl?: string; size?: number } = $props();
  let failedUrl = $state("");
</script>

<span
  aria-hidden="true"
  class="avatar"
  style={agentAvatarStyle(name)}
  style:width="{size}px"
  style:height="{size}px"
>
  {#if iconUrl && failedUrl !== iconUrl}<img
      src={iconUrl}
      alt=""
      onerror={() => (failedUrl = iconUrl)}
    />{:else}{agentInitials(name)}{/if}
</span>

<style>
  .avatar {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    flex-shrink: 0;
    overflow: hidden;
  }
  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
</style>
