<script lang="ts">
  import Button from "#lib/ui/Button.svelte";
  import { clients } from "#lib/api/clients.ts";
  import { formatDateTime } from "#lib/format/time.ts";
  import type { Share } from "#lib/gen/harness/v1/share_pb.ts";

  let {
    chatId,
    client = clients.share,
  }: {
    chatId: string;
    client?: Pick<
      typeof clients.share,
      "createShare" | "listShares" | "revokeShare"
    >;
  } = $props();

  let dialog: HTMLDialogElement;
  const heading = $props.id();
  let shares = $state<Share[]>([]);
  let nextPageToken = $state("");
  let includePendingApprovals = $state(false);
  let includeToolDetails = $state(false);
  let includeAttachments = $state(false);
  let busy = $state(false);
  let error = $state("");
  let status = $state("");

  function open() {
    error = "";
    status = "";
    dialog.showModal();
    void load();
  }

  async function load(token = "") {
    busy = true;
    error = "";
    try {
      const page = await client.listShares({ chatId, pageToken: token });
      shares = token ? [...shares, ...page.shares] : page.shares;
      nextPageToken = page.nextPageToken;
    } catch {
      error = "Couldn’t load share links.";
    } finally {
      busy = false;
    }
  }

  async function createShare() {
    busy = true;
    error = "";
    status = "";
    try {
      const { share } = await client.createShare({
        chatId,
        options: {
          includePendingApprovals,
          includeToolDetails,
          includeAttachments,
        },
      });
      if (!share) throw new Error("Missing share");
      shares = [share, ...shares];
      status = "Share link created.";
      includePendingApprovals = includeToolDetails = includeAttachments = false;
    } catch {
      error = "Couldn’t create a share link.";
    } finally {
      busy = false;
    }
  }

  async function copy(share: Share) {
    error = "";
    status = "";
    try {
      await navigator.clipboard.writeText(absoluteUrl(share));
      status = "Link copied.";
    } catch {
      error = "Couldn’t copy the link. You can select the address and copy it.";
    }
  }

  function absoluteUrl(share: Share) {
    return new URL(share.url, window.location.origin).href;
  }

  function inclusions(share: Share) {
    const options = share.options;
    return [
      options?.includePendingApprovals && "Pending approvals",
      options?.includeToolDetails && "Tool call details",
      options?.includeAttachments && "Attachments",
    ]
      .filter(Boolean)
      .join(", ");
  }

  async function revoke(share: Share) {
    busy = true;
    error = "";
    status = "";
    try {
      await client.revokeShare({ shareId: share.id });
      shares = shares.map((item) =>
        item.id === share.id ? { ...item, url: "" } : item,
      );
      status = "Share link revoked.";
    } catch {
      error = "Couldn’t revoke the share link.";
    } finally {
      busy = false;
    }
  }
</script>

<Button disabled={busy} onclick={open}>Share</Button>
<dialog bind:this={dialog} aria-labelledby={heading}>
  <header>
    <h2 id={heading}>Share this chat</h2>
    <Button size="sm" onclick={() => dialog.close()}>Close</Button>
  </header>
  <p>
    Anyone signed in with the link can view a read-only copy of this chat as it
    is now.
  </p>
  <fieldset disabled={busy}>
    <legend>Include in this snapshot</legend>
    <label>
      <input type="checkbox" bind:checked={includePendingApprovals} /> Pending approvals
    </label>
    <label>
      <input type="checkbox" bind:checked={includeToolDetails} /> Tool call details
    </label>
    <label>
      <input type="checkbox" bind:checked={includeAttachments} /> Attachments
    </label>
  </fieldset>
  <Button variant="primary" disabled={busy} onclick={createShare}>
    Create link
  </Button>

  <h3>Existing links</h3>
  {#if !shares.length && !busy && !error}<p>No share links yet.</p>{/if}
  {#if shares.length}
    <ul>
      {#each shares as share (share.id)}
        <li>
          <div class="meta">
            {#if share.createdAt}{formatDateTime(share.createdAt)}{/if}
            {#if !share.url}<strong>Revoked</strong>{/if}
          </div>
          <div class="meta">{inclusions(share) || "Standard exclusions"}</div>
          {#if share.url}
            <div class="actions">
              <input
                aria-label="Share link"
                type="url"
                readonly
                value={absoluteUrl(share)}
              />
              <Button
                size="sm"
                href={share.url}
                data-sveltekit-preload-data="false"
              >
                View
              </Button>
              <Button size="sm" disabled={busy} onclick={() => copy(share)}>
                Copy link
              </Button>
              <Button size="sm" disabled={busy} onclick={() => revoke(share)}>
                Revoke
              </Button>
            </div>
          {/if}
        </li>
      {/each}
    </ul>
  {/if}
  {#if nextPageToken}<Button
      disabled={busy}
      onclick={() => load(nextPageToken)}
    >
      Load more
    </Button>{/if}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if status}<p role="status">{status}</p>{/if}
</dialog>

<style>
  dialog {
    width: min(36rem, calc(100% - 2rem));
    max-height: calc(100% - 2rem);
    box-sizing: border-box;
    background: var(--color-surface);
    color: var(--color-text);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-md);
    padding: var(--space-5);
  }
  dialog::backdrop {
    background: var(--color-overlay);
  }
  /* Phone: a bottom sheet pinned to the visible viewport, clear of the home indicator. */
  @media (max-width: 639.98px) {
    dialog {
      position: fixed;
      inset: auto 0 max(0px, calc(100dvh - var(--app-height, 100dvh))) 0;
      width: 100%;
      max-width: none;
      margin: 0;
      max-height: calc(var(--app-height, 100dvh) * 0.9);
      overflow-y: auto;
      overscroll-behavior: contain;
      border-radius: var(--radius-xl) var(--radius-xl) 0 0;
      border-bottom: 0;
      padding: var(--space-4) calc(var(--space-4) + env(safe-area-inset-right))
        calc(var(--space-5) + var(--safe-bottom))
        calc(var(--space-4) + env(safe-area-inset-left));
    }
    dialog::before {
      content: "";
      display: block;
      width: 40px;
      height: 5px;
      border-radius: var(--radius-2xs);
      background: var(--color-border-hover);
      margin: 0 auto var(--space-3);
    }
  }
  header,
  .actions {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: var(--space-2);
  }
  header {
    justify-content: space-between;
  }
  h2 {
    margin: 0;
    font-size: var(--text-md);
  }
  h3 {
    margin-bottom: var(--space-2);
    font-size: var(--text-base);
  }
  p,
  label {
    font-size: var(--text-sm);
  }
  fieldset {
    margin: 0 0 var(--space-3);
    padding: var(--space-2) var(--space-3);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
  }
  legend,
  .meta {
    font-size: var(--text-xs);
    color: var(--color-text-muted);
  }
  label {
    display: block;
    padding-block: var(--space-1);
  }
  ul {
    list-style: none;
    padding: 0;
    margin: 0 0 var(--space-3);
  }
  li {
    border-top: 1px solid var(--color-border);
    padding: var(--space-2) 0;
  }
  .meta {
    margin-bottom: var(--space-1);
  }
  .meta strong {
    margin-left: var(--space-2);
  }
  input[type="url"] {
    font: inherit;
    font-size: var(--text-sm);
    border-radius: var(--radius-sm);
    padding: var(--space-2) var(--space-3);
    border: 1px solid var(--color-border-strong);
    background: var(--color-surface);
    color: var(--color-text);
  }
  input[type="url"] {
    flex: 1 1 10rem;
    min-width: 0;
  }
  .error {
    color: var(--color-danger);
  }
</style>
