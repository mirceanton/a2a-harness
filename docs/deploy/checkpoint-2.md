# Checkpoint 2 deploy guide · Chat with models

Start with the [Checkpoint 1 deployment](checkpoint-1.md).

## Attachments (T13)

Set these variables on the API. If either the endpoint or bucket is unset,
the API still starts and the composer disables Attach.

| Environment variable | Value or default |
| --- | --- |
| `HARNESS_S3_ENDPOINT` | `https://s3.eu-central-003.backblazeb2.com` |
| `HARNESS_S3_REGION` | `eu-central-003` |
| `HARNESS_S3_BUCKET` | `mirceanton-harness-attachments` |
| `HARNESS_S3_ACCESS_KEY` | Backblaze application key ID |
| `HARNESS_S3_SECRET_KEY` | Backblaze application key secret |
| `HARNESS_S3_PATH_STYLE` | `true` (default); `false` uses a bucket-prefixed hostname |
| `HARNESS_S3_INLINE_LIMIT_BYTES` | `1048576` (1 MiB); larger files use presigned GET URLs |
| `HARNESS_S3_UPLOAD_LIMIT_BYTES` | `33554432` (32 MiB) per file |
| `HARNESS_S3_PRESIGN_TTL` | `15m` |

Every setting also accepts a `_FILE` variant that takes precedence. Mount the
credentials from the 1Password vault `kubernetes-home-ops-cloud`, item
`Backblaze - Harness Attachments`: `username` is the access key ID and
`password` is the secret.

Cloud-terraform PR #77 provisions the bucket with a lifecycle that hides
objects after 30 days and deletes them one day after hiding. Chat history
retains the file metadata and shows **Expired** once the object is no longer
available. Presigned URL expiry is separate from object retention.

With storage enabled, model chats can attach files. An agent card must
advertise a mode other than `text` or `text/plain` to accept files; Kagent
v1alpha3 cards advertise only `text`.

<!-- T16 and T17 deployment sections follow. -->
