# Branding folder format

Place a `branding.yaml`, optional `custom.css` and icon files in a folder
mounted at `HARNESS_BRANDING_DIR` (default `/config/branding`). The backend
re-reads files on every request with a short cache (5 s), so Kubernetes
ConfigMap updates (which swap symlinks) take effect without a restart.

## branding.yaml

```yaml
appName: My Lab          # shown in the sidebar, document title, top bar (default: "harness")
shortName: Lab           # PWA short_name (default: appName)
themeColor: "#0e1116"    # PWA theme_color (default: "#0e1116")
backgroundColor: "#0e1116" # PWA background_color (default: "#0e1116")
features:                # feature flags exposed via /api/config
  inbox: true
  automations: false
  voice: false
```

All fields are optional. Missing values fall back to the defaults shown above.

`/api/config` also exposes deployment settings that do not come from
branding.yaml: `oidc` (issuer/realm, from `HARNESS_OIDC_ISSUER` /
`HARNESS_OIDC_REALM`), `features.attachments` (set by the backend from the S3
configuration, ignoring your value) and `imageOrigins` (from
`HARNESS_IMAGE_ORIGINS`: the origins whose images agent markdown renders
inline; see the operations guide §3.6).

## custom.css

Optional; served as `text/css` at `/api/branding/custom.css`. The frontend
loads it after the app's own CSS so overrides on equal specificity win.
Empty 200 if the file is absent.

## Icons

| File                    | Route                            | Purpose                             |
| ----------------------- | -------------------------------- | ----------------------------------- |
| `icon.svg`              | `/api/branding/icon.svg`         | Default icon (sidebar, favicon)     |
| `icon.png`              | `/api/branding/icon.png`         | PNG fallback                        |
| `icon-192.png`          | `/api/branding/icon-192.png`     | PWA 192×192 (any + maskable)        |
| `icon-512.png`          | `/api/branding/icon-512.png`     | PWA 512×512 (any + maskable)        |
| `apple-touch-icon.png`  | `/api/branding/apple-touch-icon.png` | Apple touch icon               |

Only whitelisted filenames are served; path traversal is rejected. If a file is
missing, the backend falls back to a bundled default icon (a teal "H" tile).

**Image processing is not included.** The operator must provide correctly sized
PNGs. SVG is recommended for `icon.svg` since it scales to any size.

## Endpoint listing

| Method | Path                                        | Content-Type               | Auth |
| ------ | ------------------------------------------- | --------------------------- | ---- |
| GET    | `/api/config`                               | `application/json`          | none |
| GET    | `/api/branding/custom.css`                  | `text/css`                  | none |
| GET    | `/api/branding/manifest.webmanifest`        | `application/manifest+json` | none |
| GET    | `/api/branding/icon.svg`                    | `image/svg+xml`             | none |
| GET    | `/api/branding/icon.png`                    | `image/png`                 | none |
| GET    | `/api/branding/icon-192.png`                | `image/png`                 | none |
| GET    | `/api/branding/icon-512.png`                | `image/png`                 | none |
| GET    | `/api/branding/apple-touch-icon.png`        | `image/png`                 | none |

All endpoints support HEAD. Config, CSS and manifest use `Cache-Control: no-cache`
with ETags; icons use `Cache-Control: public, max-age=300`.

## Routing decision

The gateway (HTTPRoute) sends `/api` to the backend and `/` to the frontend
nginx. Because `/branding/*` and `/manifest.webmanifest` would route to the
frontend, branding assets live under `/api/branding/`. The public runtime
config is at `/api/config`; Vite proxies both paths under `/api`.
