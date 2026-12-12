# Checkpoint 5: your own accounts (credential store and connected apps, T24)

Users connect their own accounts (GitHub first) on **Profile → Connected apps**. The backend keeps each user's token **encrypted in Postgres**, tests it against the provider, and marks it Expired when the provider rejects it. Tokens are write-only: no API response, log line, trace attribute or River job argument contains one. T25 (credential injection on AgentGateway) reads them through the store's `TokenFor`; T26 is the UI.

This note covers T24. The AgentGateway hook (`/check/{server}`), the Connect prompt in chats and the cluster check ("its tools act as you") arrive with T25 and T26.

## What is stored, and where

- **No external vault is needed.** Credentials live in Postgres table `credentials` (migration `00009`), one row per user and app, with the secret **envelope-encrypted**: a random 256-bit data key per record encrypts the payload (AES-256-GCM); the data key is wrapped by the key-encryption key (KEK) from `HARNESS_CREDENTIALS_KEY` (AES-256-GCM too). Both layers authenticate the user ID and the app ID, so a row copied onto another user or app does not decrypt. `connected_apps` holds only metadata (status, scopes, account name, last used) and is what the API lists; the blobs are never loaded for listing.
- The payload is JSON `{access_token, refresh_token?, expires_at?}`, encrypted as a whole. A database dump, a backup or a `SELECT` shows only ciphertext and wrapped keys.
- Each row names the KEK that wrapped it (`kek_id`, a fingerprint of the key), so rotating the KEK never makes old rows unreadable (see below).
- **OpenBao** (or another vault) can replace the table later: the rest of the backend only uses `Service.TokenFor`, `MarkExpired` and the RPCs. Nothing in the code needs it now.

## Settings

| Environment variable | Required | Purpose |
| --- | --- | --- |
| `HARNESS_CREDENTIALS_KEY` | **yes**, API and worker | Base64 of exactly 32 bytes: the KEK. A **separate** key from `HARNESS_SESSION_KEY`, so rotating sessions never loses stored tokens. Without it the store is off: the app starts, and every connected-apps call answers "the credential store is not configured". |
| `HARNESS_CREDENTIALS_KEY_OLD` | no | Space-separated older KEKs (base64), decrypt-only, kept until the re-wrap job has moved every record to the new key. |
| `HARNESS_CONNECTED_APPS` or `HARNESS_CONNECTED_APPS_FILE` | for any app to show up | The catalog YAML (below), inline or from a mounted ConfigMap. Without it the list is empty. |
| `HARNESS_CONNECTED_APP_<ID>_CLIENT_ID`, `..._CLIENT_SECRET` | per OAuth app | The OAuth client of an app. `<ID>` is the catalog `id` upper-cased with `-` as `_`: `HARNESS_CONNECTED_APP_GITHUB_CLIENT_ID`. Use the `_FILE` variants to read them from mounted Secret files. An OAuth app without a client still lists, and *Connect* answers "not configured". |
| `HARNESS_PUBLIC_URL` | for OAuth | Public origin; the OAuth redirect URI is `{origin}/api/connected-apps/oauth/callback`. Defaults to the origin of `HARNESS_OIDC_REDIRECT_URL`. |

The worker needs `HARNESS_CREDENTIALS_KEY` (and `_OLD`) too: the periodic **re-wrap job** (`credentials.rewrap`, every 6 hours and at start) runs there.

The backend must be able to reach the provider over https: `github.com` (token exchange) and `api.github.com` (Test), so check the egress NetworkPolicy from checkpoint 1.

### Generating the KEK (ExternalSecrets)

Generate once, never regenerate: a new key would make every stored token unreadable (users would have to reconnect). The Password generator re-rolls on every refresh, so `refreshInterval` must be `"0"` and `creationPolicy: Orphan` keeps the Secret if the ExternalSecret is ever removed. 32 alphanumeric characters base64-encoded are 32 bytes (about 190 bits of entropy).

```yaml
apiVersion: generators.external-secrets.io/v1alpha1
kind: Password
metadata: {name: harness-credentials-key}
spec: {length: 32, digits: 8, symbols: 0, noUpper: false, allowRepeat: true}
---
apiVersion: external-secrets.io/v1
kind: ExternalSecret
metadata: {name: harness-credentials-key}
spec:
  refreshInterval: "0"
  target:
    name: harness-credentials-key
    creationPolicy: Orphan
    template:
      data:
        credentials_key: "{{ .password | b64enc }}"
  dataFrom:
  - sourceRef:
      generatorRef: {apiVersion: generators.external-secrets.io/v1alpha1, kind: Password, name: harness-credentials-key}
```

Mount the Secret key as a file and set `HARNESS_CREDENTIALS_KEY_FILE`, or map it to the env var. (These manifests are not applied or tested here; adapt them to the cluster's ExternalSecrets version.) Keep a copy of the key in 1Password: losing it loses the tokens. The alternative is a 1Password field with `openssl rand -base64 32`, exactly like the session key.

### Rotating the KEK

1. Generate a new key. Set `HARNESS_CREDENTIALS_KEY` to it and put the previous value in `HARNESS_CREDENTIALS_KEY_OLD` (API and worker). Roll out. Everything keeps working: records still wrapped by the old key are read with it.
2. The re-wrap job moves each record to the new key without decrypting the secret (it unwraps and re-wraps the data key only). It logs `credentials: records re-wrapped with the active key` with a count. `SELECT kek_id, count(*) FROM credentials GROUP BY 1` shows when only the new key's ID is left.
3. Remove the old key from `HARNESS_CREDENTIALS_KEY_OLD`.

## The catalog

Which apps exist, how each connects, and which MCP servers act through it. Mount it from a ConfigMap and set `HARNESS_CONNECTED_APPS_FILE`.

```yaml
apps:
  - id: github                       # lower case, [a-z0-9-], at most 40 characters; stored with every connection
    name: GitHub
    description: Repos, issues and pull requests as you
    credentialType: OAUTH            # OAUTH (Connect button) or TOKEN (pasted token)
    mcpServers: [github]             # MCP servers (AgentGateway targets) whose credential mode is "user"; one server, one app
    authScheme: Bearer               # optional, default Bearer: the Authorization scheme T25 injects
    oauth:                           # OAUTH apps only
      authorizeURL: https://github.com/login/oauth/authorize
      tokenURL: https://github.com/login/oauth/access_token
      scopes: [repo, read:org]
      pkce: true                     # S256 code challenge
    test:                            # the request that proves a token works
      url: https://api.github.com/user
      accountField: login            # JSON field shown as the account name
      scopesHeader: X-OAuth-Scopes   # response header listing the token's scopes (optional)
      headers: {Accept: application/vnd.github+json}   # optional extra request headers
  - id: grafana
    name: Grafana
    credentialType: TOKEN
    mcpServers: [grafana]
    test: {url: "https://grafana.home.mirceanton.com/api/user", accountField: login}
```

Unknown keys, duplicate ids, a server listed under two apps, and non-http(s) URLs are startup errors. Client IDs and secrets never go in this file.

**One source of truth for the credential mode.** The mode (`agent` or `user`) of each MCP server is read from the AgentGateway policies in Git (the access module). The catalog only says which app serves a user-mode server. `Catalog.CrossCheck(modes)` compares the two and reports a catalog server that is missing or not in user mode, and a user-mode server no app serves; T25 runs it where it reads the modes.

## Creating the GitHub OAuth App

1. GitHub → *Settings → Developer settings → OAuth Apps → New OAuth App* (under your account or an organisation).
2. Application name `harness`; Homepage URL `https://harness.home.mirceanton.com`; **Authorization callback URL `https://harness.home.mirceanton.com/api/connected-apps/oauth/callback`** (it must match `{HARNESS_PUBLIC_URL}/api/connected-apps/oauth/callback` exactly). Leave device flow off.
3. Register, copy the **Client ID**, *Generate a new client secret* and copy it (shown once).
4. 1Password: item `Harness - GitHub OAuth` with fields `client_id` and `client_secret`. An ExternalSecret maps them to a Secret `harness-github-oauth`, mounted as files and read through `HARNESS_CONNECTED_APP_GITHUB_CLIENT_ID_FILE` and `HARNESS_CONNECTED_APP_GITHUB_CLIENT_SECRET_FILE`.
5. The `scopes` in the catalog are what users are asked to grant; `repo read:org` lets the GitHub MCP server read and write on the user's behalf. Narrow them to taste.

OAuth Apps issue tokens that do not expire and no refresh token. A **GitHub App** (user-to-server tokens, 8-hour expiry with refresh tokens) also works with this catalog entry: the store refreshes access tokens a minute before they expire, under a row lock so two replicas never spend the same refresh token, and marks the app Expired when the provider refuses the refresh.

## Behaviour

- **States.** *Not connected* (no row), *Connected*, *Expired* (the provider rejected the token; the credential is kept so the user sees what to reconnect). A connected app turns Expired when **Test** gets a `401`, when a refresh is refused, or when T25 reports an upstream `401` (`MarkExpired`). Other Test failures (5xx, rate limit, unreachable) say so but change nothing. A successful Test, a Replace or a new OAuth connect turns it Connected again.
- **Tokens (TOKEN apps).** `AddToken` connects, `ReplaceToken` replaces (also the way to reconnect an Expired app). Both ask the provider once first: a `401` refuses the token (it is not stored); an unreachable provider does not block saving. A token must be 1 to 4096 visible ASCII characters (it goes into an HTTP header; whitespace and control characters are refused).
- **OAuth.** `StartOAuth` returns the provider URL and sets an **encrypted, HttpOnly, SameSite=Lax cookie** (`harness_oauth_state`, 10 minutes, `Secure` on https) holding the state, the PKCE verifier and the app, bound to the signed-in user. `GET /api/connected-apps/oauth/callback` (needs a session) checks the cookie, the state and the user, exchanges the code, tests the new token for the account name and scopes, stores it, clears the cookie and redirects to `/profile/apps?connected=<app>` or `/profile/apps?error=<code>`, with codes `invalid_state`, `access_denied`, `provider_error`, `exchange_failed`, `unavailable`. Nothing about a flow is stored on the server. The callback is a plain GET, so it needs no CSRF exemption.
- **Remove** deletes the credential and the connection. Cached grants in AgentGateway last up to the T25 grant TTL (about 30 s).
- **Audit.** `audit_log` entries (`subject_type` `connected_app`, `subject_id` `<user-id>/<app-id>`, actor the user): `connected_app.add`, `.replace`, `.remove`, `.test` (with the result), `.oauth_connect`, `.expire` (with the reason). Details never contain a token.
- **Last used** is recorded by the lookup at most once a minute per user and app.

## Secrets hygiene

- Tokens are plain request fields only on `AddToken`/`ReplaceToken` and never returned: `ConnectedApp` carries metadata only. A test walks every response message of the service and fails on any token-like field, and the RPC tests scan every response, header, error and log line for the tokens they used.
- The in-memory payload type prints as `[redacted]`; provider errors are reduced to their RFC 6749 error code and status; the OAuth code, state and tokens are never logged.
- Traces: the Connect interceptor records no message bodies. The callback's query string (`code`, `state`) would be recorded by the HTTP instrumentation as `url.query`; the handler overwrites it with `[redacted]` (tested with a span recorder). The request log records only the path.
- River jobs: the only job (`credentials.rewrap`) has no arguments.

## Checks (T24 part of Checkpoint 5)

- [ ] `credentials` has rows with `kek_id` set and no readable token: `SELECT * FROM credentials` shows only bytes.
- [ ] Connect GitHub on Profile → Connected apps (T26): the redirect to GitHub, the grant, and back to `/profile/apps?connected=github` with the account name shown.
- [ ] Revoke the authorization on GitHub, press Test: the app shows Expired.
- [ ] Grep the API and worker logs and the traces for the token and for the OAuth `code`: no hit.
- [ ] After a KEK rotation, `SELECT kek_id, count(*) FROM credentials GROUP BY 1` ends with only the new key's ID.
