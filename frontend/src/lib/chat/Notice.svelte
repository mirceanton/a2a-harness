<script lang="ts">
  import type { Snippet } from "svelte";
  import { ChatErrorCode } from "../gen/harness/v1/chat_pb";
  import ConnectPrompt from "./ConnectPrompt.svelte";
  import { safeConnectHref } from "./connect-url";

  interface Props {
    code: ChatErrorCode;
    message: string;
    appId?: string;
    /** The MCP server behind the error; older events carry it in appId. */
    serverId?: string;
    /** Where the credential service says to connect the app; used only when it is a path on this app. */
    connectUrl?: string;
    /** Overrides the built-in T26 Connect prompt for a not-connected app. */
    connect?: Snippet<[string]>;
    /** T26: resends the last user message from the Connect prompt's Retry. */
    onretry?: () => void;
  }
  let {
    code,
    message,
    appId = "",
    serverId = "",
    connectUrl = "",
    connect,
    onretry,
  }: Props = $props();
  const connectHref = $derived(
    safeConnectHref(
      connectUrl,
      `/profile/apps${appId ? `?connect=${encodeURIComponent(appId)}` : ""}`,
    ),
  );
</script>

<div class="notice" role="alert" data-code={ChatErrorCode[code]}>
  {#if code === ChatErrorCode.BUDGET_REACHED}
    <strong>Budget reached.</strong>
    You've used your allowance for now. It resets with your budget window.
  {:else if code === ChatErrorCode.SESSION_EXPIRED}
    <strong>Session expired.</strong>
    {message || "Your sign-in ran out during the turn."} Send the message again.
  {:else if code === ChatErrorCode.RATE_LIMITED}
    <strong>Model busy.</strong>
    {message || "The model is rate limited right now. Try again in a moment."}
  {:else if code === ChatErrorCode.NOT_CONNECTED}
    {#if connect}{@render connect(appId)}{:else}
      <ConnectPrompt {appId} {serverId} {connectUrl} {onretry} />
    {/if}
  {:else if code === ChatErrorCode.UPSTREAM_UNAUTHORIZED}
    {#if appId}
      <strong>Reconnect {appId}.</strong>
      Its saved sign-in was rejected.
      <a href={connectHref}>Open connected apps</a>
    {:else}
      <strong>Sign in again.</strong>
      {message || "The gateway rejected your session."}
    {/if}
  {:else}
    {message || "Something went wrong."}
  {/if}
</div>

<style>
  .notice {
    border: 1px solid var(--color-warning-border);
    background: var(--color-warning-surface);
    border-radius: var(--radius-md);
    padding: 10px var(--space-4);
    font-size: var(--text-sm);
    line-height: 1.5;
    color: var(--color-text-secondary);
  }
  strong {
    color: var(--color-warning);
  }
  [data-code="OTHER"],
  [data-code="UNSPECIFIED"] {
    border-color: var(--color-border-strong);
    background: var(--color-surface);
  }
</style>
