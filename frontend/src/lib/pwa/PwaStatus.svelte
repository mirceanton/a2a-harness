<script lang="ts">
  import { onMount } from "svelte";

  const dismissKey = "harness:ios-install-dismissed";
  let online = $state(true);
  let updateReady = $state(false);
  let showInstallHint = $state(false);

  onMount(() => {
    const ua = navigator.userAgent;
    const ios =
      /iPad|iPhone|iPod/.test(ua) ||
      (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
    const safari =
      /Version\/[\d.]+.*Safari\//.test(ua) &&
      !/CriOS|FxiOS|EdgiOS|OPiOS/.test(ua);
    const standalone =
      window.matchMedia?.("(display-mode: standalone)").matches ||
      ("standalone" in navigator && navigator.standalone === true);
    if (ios && safari && !standalone) {
      try {
        showInstallHint = localStorage.getItem(dismissKey) !== "1";
      } catch {
        showInstallHint = true;
      }
    }

    const listeners = new AbortController();
    if (import.meta.env.PROD && "serviceWorker" in navigator) {
      const { signal } = listeners;
      void navigator.serviceWorker
        .register("/sw.js")
        .then((registration) => {
          if (signal.aborted) return;
          const checkWaiting = () => {
            updateReady =
              !!registration.waiting && !!navigator.serviceWorker.controller;
          };
          const watchInstall = () => {
            registration.installing?.addEventListener(
              "statechange",
              checkWaiting,
              { signal },
            );
          };
          checkWaiting();
          watchInstall();
          registration.addEventListener("updatefound", watchInstall, {
            signal,
          });
        })
        .catch((error) =>
          console.warn("Could not register the app worker", error),
        );
    }
    return () => listeners.abort();
  });

  function dismiss() {
    showInstallHint = false;
    try {
      localStorage.setItem(dismissKey, "1");
    } catch {
      // The hint can still be dismissed when storage is disabled.
    }
  }
</script>

<svelte:window bind:online />

{#if !online || updateReady || showInstallHint}
  <aside class="pwa-status" aria-label="App status">
    {#if !online}
      <p role="status">
        You’re offline. Open chats may be out of date. Reconnect for live data.
      </p>
    {/if}
    {#if updateReady}
      <p role="status">
        An update is ready. When you’re done, close all Harness tabs and app
        windows, then reopen Harness to update.
      </p>
    {/if}
    {#if showInstallHint}
      <div>
        <p>
          To receive Web Push on iPhone or iPad, tap Share in Safari, then Add
          to Home Screen. Open Harness from its Home Screen icon.
        </p>
        <button type="button" onclick={dismiss}>Dismiss</button>
      </div>
    {/if}
  </aside>
{/if}

<style>
  .pwa-status {
    position: fixed;
    z-index: 20;
    top: max(var(--space-2), env(safe-area-inset-top));
    right: var(--space-3);
    max-width: min(390px, calc(100vw - 2 * var(--space-3)));
    padding: var(--space-3);
    border: 1px solid var(--color-warning-border);
    border-radius: var(--radius-md);
    background: var(--color-warning-surface);
    color: var(--color-text);
    font-size: var(--text-sm);
  }
  p {
    margin: 0;
  }
  .pwa-status > * + * {
    margin-top: var(--space-2);
  }
  button {
    min-height: 44px;
    text-decoration: underline;
  }
</style>
