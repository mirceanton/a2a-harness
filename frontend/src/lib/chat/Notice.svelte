<script lang="ts">
  import type { Snippet } from "svelte";
  import { ChatErrorCode } from "../gen/harness/v1/chat_pb";

  interface Props {
    code: ChatErrorCode;
    message: string;
    appId?: string;
    /** Where the credential service says to connect the app; used only when it is a path on this app. */
    connectUrl?: string;
    /** T26 fills this with the Connect prompt for a not-connected app. */
    connect?: Snippet<[string]>;
  }
  let { code, message, appId = "", connectUrl = "", connect }: Props = $props();
  const connectHref = $derived.by(() => {
    const fallback = `/profile/apps${appId ? `?connect=${encodeURIComponent(appId)}` : ""}`;
    // Only a path on this app, parsed the way the browser parses it: a string check alone would
    // let "/\evil.example" or an embedded newline through, which the URL parser turns off-site.
    if (connectUrl.startsWith("/")) {
      try {
        if (
          new URL(connectUrl, window.location.origin).origin ===
          window.location.origin
        ) {
          return connectUrl;
        }
      } catch {
        // not a usable URL: fall back
      }
    }
    return fallback;
  });
</script>

<div class="notice" role="alert" data-code={ChatErrorCode[code]}>
  {#if code === ChatErrorCode.BUDGET_REACHED}
    <strong>Budget reached.</strong>
    You've used your allowance for now. It resets with your budget window.
  {:else if code === ChatErrorCode.NOT_CONNECTED}
    <strong>{appId ? `Connect ${appId}` : "Connect an app"}</strong>
    to let the agent use it for you.
    {#if connect}{@render connect(appId)}{:else}
      <a href={connectHref}>Open connected apps</a>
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
