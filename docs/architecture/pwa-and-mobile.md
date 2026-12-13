# PWA and mobile

nginx serves a static SvelteKit SPA. The backend serves the runtime branding config, manifest, icons and custom CSS; operators can change name/theme overrides without rebuilding the SPA. See [`frontend/nginx.conf`](../../frontend/nginx.conf), [`frontend/svelte.config.js`](../../frontend/svelte.config.js), [`branding/handler.go`](../../backend/internal/branding/handler.go) and [operator guide §11](../operations.md#11-branding).

## Service worker lifecycle

`@vite-pwa/sveltekit` builds the custom Workbox worker. Its injected precache is the SPA fallback and immutable JS/CSS; navigation fallback applies to a known-route allowlist (home, chat, agents/teams forms, automations, Inbox and profile paths). `/api` is never cached, and links to shared chats/auth routes do not match the offline navigation rules. Offline UI warns that live data is unavailable. Production registers `/sw.js`; when an update waits behind an active worker, the app advises closing all app windows/tabs and reopening it. It does not force a reload over an active chat. See [`vite.config.ts`](../../frontend/vite.config.ts), [`pwa-worker.ts`](../../frontend/src/pwa-worker.ts), [`PwaStatus.svelte`](../../frontend/src/lib/pwa/PwaStatus.svelte).

## Android share target

The manifest registers a multipart POST to `/share-target` for **title, text and URL**. The worker converts those fields into a `303` to a fragment on `/`, which the new-chat composer consumes into a draft; a per-tab session-storage handoff can preserve the draft through sign-in. There is no file-share payload support. If a browser posts before the worker controls the app, nginx issues a `303` to `/`; that fallback opens the app but loses the payload. This flow is separate from [publishing a chat link](sharing.md).

Sources: [`branding/handler.go`](../../backend/internal/branding/handler.go), [`pwa-worker.ts`](../../frontend/src/pwa-worker.ts), [`pwa/share.ts`](../../frontend/src/lib/pwa/share.ts), [`nginx.conf`](../../frontend/nginx.conf).

## Responsive layout and iOS

The sidebar docks at widths of at least 1024 px; narrower layouts use a drawer, and mobile controls include a bottom-sheet picker and 44 px touch targets on key actions. The app accounts for safe-area insets. Android Chrome can resize the layout viewport (`interactive-widget=resizes-content`); for iOS the shell measures `visualViewport`, uses its height for layout and removes the bottom safe-area padding while the keyboard is open. The app gives an iOS Safari Home Screen install hint, and Push settings explain the standalone requirement. The T40 real-device login/keyboard/push checks are still unverified.

Sources: [`AppShell.svelte`](../../frontend/src/lib/layout/AppShell.svelte), [`viewport.ts`](../../frontend/src/lib/layout/viewport.ts), [`Composer.svelte`](../../frontend/src/lib/composer/Composer.svelte), [`app.html`](../../frontend/src/app.html), [`pwa/install.ts`](../../frontend/src/lib/pwa/install.ts).
