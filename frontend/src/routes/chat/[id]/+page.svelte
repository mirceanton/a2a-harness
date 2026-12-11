<script lang="ts">
  import { page } from "$app/state";
  import ChatView from "$lib/chat/ChatView.svelte";
  import { history } from "$lib/chat/history.svelte";
</script>

{#key page.params.id}
  <ChatView
    chatId={page.params.id ?? ""}
    onactivity={() => history.refreshSoon()}
  />
{/key}
