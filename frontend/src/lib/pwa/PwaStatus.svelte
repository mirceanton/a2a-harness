<script lang="ts">
  import { onMount } from "svelte";
  import { IOS_PUSH_HINT, isIOS, isStandalone } from "./install";

  const dismissKey = "harness:ios-install-dismissed";
  let online = $state(true);
  let updateReady = $state(false);
  let updating = $state(false);
  let showInstallHint = $state(false);
  let registration: ServiceWorkerRegistration | undefined;

  onMount(() => {
    const ua = navigator.userAgent;
    const safari =
      /Version\/[\d.]+.*Safari\//.test(ua) &&
      !/CriOS|FxiOS|EdgiOS|OPiOS/.test(ua);
    if (isIOS() && safari && !isStandalone()) {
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
        .then((reg) => {
          if (signal.aborted) return;
          registration = reg;
          const checkWaiting = () => {
            updateReady = !!reg.waiting && !!navigator.serviceWorker.controller;
          };
          const watchInstall = () => {
            reg.installing?.addEventListener("statechange", checkWaiting, {
              signal,
            });
          };
          checkWaiting();
          watchInstall();
          reg.addEventListener("updatefound", watchInstall, { signal });
        })
        .catch((error) =>
          console.warn("Could not register the app worker", error),
        );
      document.addEventListener(
        "visibilitychange",
        () => {
          if (document.visibilityState === "visible") {
            registration?.update().catch(() => {});
          }
        },
        { signal },
      );
    }
    return () => listeners.abort();
  });

  function updateAndReload() {
    if (updating) return;
    updating = true;
    let done = false;
    const safetyTimer = setTimeout(() => {
      if (!done) {
        done = true;
        updating = false;
      }
    }, 10_000);
    const controllerChange = () => {
      if (done) return;
      done = true;
      clearTimeout(safetyTimer);
      window.location.reload();
    };
    navigator.serviceWorker.addEventListener(
      "controllerchange",
      controllerChange,
      {
        once: true,
      },
    );
    if (registration?.waiting) {
      registration.waiting.postMessage({ type: "SKIP_WAITING" });
    } else {
      // Another tab already promoted the worker; just reload.
      controllerChange();
    }
  }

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
      <p role="status">A new version of Harness is ready.</p>
      <button
        type="button"
        class="update-button"
        disabled={updating}
        onclick={updateAndReload}
      >
        {updating ? "Updating…" : "Update and reload"}
      </button>
    {/if}
    {#if showInstallHint}
      <div>
        <p>
          {IOS_PUSH_HINT}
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
  .update-button {
    text-decoration: none;
    background: var(--color-warning);
    color: var(--color-on-warning);
    border: 0;
    border-radius: var(--radius-sm);
    padding: 0 var(--space-4);
    font-weight: 600;
    cursor: pointer;
    font-size: var(--text-sm);
    min-height: 44px;
  }
  .update-button:disabled {
    opacity: 0.55;
    cursor: not-allowed;
  }
</style>
