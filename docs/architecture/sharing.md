# Sharing

Share links publish a point-in-time, read-only view of a chat to signed-in viewers with the URL. The owner creates, lists and revokes links. Sharing does not grant access to the underlying chat RPC or the ability to approve, reply or cancel.

`CreateShare` reads the owned chat and approval state in a repeatable-read transaction, projects messages and selected events, creates a random share ID, and stores the snapshot, options, optional attachment grants and an audit row together. The projection folds partial text streams into the snapshot. Pending approvals, detailed tool events/arguments and attachments are separate opt-ins; filtering does not redact sensitive text a participant typed or that an agent wrote in a message.

`/share/<id>` requires sign-in; `GetSharedView` returns the immutable stored projection for an active link. There is no live stream or role check against the chat's target. Shared files are served through `/api/shares/<id>/attachments/<file>` after verifying the session and active grant. They refer to the original S3 object and can expire under bucket retention. The share RPC and attachment route use `private, no-store`.

Revocation marks the share revoked, removes attachment grants and writes an audit entry; owner retries succeed without a second entry. Subsequent reads/downloads fail; already delivered copies cannot be recalled.

Sources: [`share.proto`](../../proto/harness/v1/share.proto), [`shares/service.go`](../../backend/internal/shares/service.go), [`shares/snapshot.go`](../../backend/internal/shares/snapshot.go), [`shares/module.go`](../../backend/internal/shares/module.go), [`shares.sql`](../../backend/queries/shares.sql), [`ShareDialog.svelte`](../../frontend/src/lib/chat/ShareDialog.svelte). For the operating system's incoming share action, see [PWA and mobile](pwa-and-mobile.md#android-share-target).
