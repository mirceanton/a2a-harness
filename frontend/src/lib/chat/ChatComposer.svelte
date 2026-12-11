<script lang="ts">
  import type { Target } from "../gen/harness/v1/common_pb";

  /**
   * Stand-in with T15's Composer contract, so the chat page can swap one import when T15 lands.
   * It is only a textarea and a send button.
   */
  interface Props {
    mode: "new" | "chat";
    target?: Target;
    locked?: boolean;
    disabled?: boolean;
    acceptsAttachments?: boolean;
    onsubmit: (msg: {
      text: string;
      target: Target;
      attachments: File[];
    }) => void | Promise<void>;
    ontargetchange?: (t: Target) => void;
  }
  let { target, disabled = false, onsubmit }: Props = $props();
  let text = $state("");

  async function submit() {
    const value = text.trim();
    if (!value || disabled || !target) return;
    text = "";
    await onsubmit({ text: value, target, attachments: [] });
  }
  function key(e: KeyboardEvent) {
    if (e.key === "Enter" && !e.shiftKey && !e.isComposing) {
      e.preventDefault();
      void submit();
    }
  }
</script>

<form
  class="composer"
  onsubmit={(e) => {
    e.preventDefault();
    void submit();
  }}
>
  <label class="sr-only" for="chat-reply">Reply</label>
  <textarea
    id="chat-reply"
    rows="2"
    placeholder="Reply..."
    bind:value={text}
    onkeydown={key}
    {disabled}
  ></textarea>
  <button
    type="submit"
    class="send"
    aria-label="Send"
    disabled={disabled || !text.trim()}
  >
    <svg
      aria-hidden="true"
      width="18"
      height="18"
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      stroke-width="2"
      stroke-linecap="round"
      stroke-linejoin="round"><path d="M12 19V5M5 12l7-7 7 7" /></svg
    >
  </button>
</form>

<style>
  .composer {
    position: relative;
    background: var(--color-surface-input);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-lg);
    padding: var(--space-3) var(--space-4) var(--space-3);
    display: flex;
    align-items: flex-end;
    gap: var(--space-3);
  }
  textarea {
    flex: 1;
    min-height: 56px;
    resize: none;
    background: transparent;
    border: 0;
    outline: none;
    font-size: var(--text-md);
    color: var(--color-text);
  }
  textarea::placeholder {
    color: var(--color-text-subtle);
  }
  .send {
    width: 36px;
    height: 36px;
    border: 0;
    border-radius: var(--radius-md);
    background: var(--color-accent);
    color: var(--color-on-accent);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    cursor: pointer;
    flex-shrink: 0;
  }
  .send:disabled {
    opacity: 0.4;
    cursor: default;
  }
</style>
