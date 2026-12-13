# Frontend shell notes

- **Add a page**: edit the thin `src/routes/<path>/+page.svelte`; the shell (sidebar, drawer, top bar) comes from `+layout.svelte`. Replace `PagePlaceholder` with the real content; desktop pages own their heading, the top bar below 1024px shows `pageTitle()` from `layout/nav.ts`.
- **Call the API**: `import { clients } from "#lib/api/clients.ts"`, e.g. `await clients.chat.listChats({})`. One typed client per service; `unauthenticated` redirects to login automatically.
- **Mocks**: `VITE_MOCK_API=1 npm run dev` (or build) swaps the transport for `lib/mock/handlers.ts`, an in-memory router transport. Add a handler there for the methods your page needs.
- **Styling**: use only the variables in `theme/tokens.css`; branding overrides them from `/branding/custom.css`, loaded after the app CSS.
- **Composer** (`composer/Composer.svelte`): message input with integrated target picker, MCP picker, `@`-mention suggestions, attach/dictate/voice buttons. Used by the home page (`/`) and chat view (`/chat/{id}`). See `composer/README.md` for the full contract.
- **Contracts assumed**: `GET /api/config` (shape: `AppConfig` in `config.ts`), `GET /api/auth/login?return_to=<path>`, `GET /api/auth/logout`.
- **E2E**: `make frontend-e2e` builds in mock mode, runs Playwright and writes screenshots to `frontend/tests/screenshots/<viewport>/`.
