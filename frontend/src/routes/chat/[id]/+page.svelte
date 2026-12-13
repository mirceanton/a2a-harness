<script lang="ts">
  import { page } from "$app/state";
  import ChatView from "#lib/chat/ChatView.svelte";
  import { history } from "#lib/chat/history.svelte.ts";
</script>

{#key page.params.id}
  <ChatView
    chatId={page.params.id ?? ""}
    attachmentsAvailable={page.data.config?.features?.attachments ?? false}
    voiceCaps={page.data.voice}
    onactivity={() => history.refreshSoon()}
  />
{/key}
