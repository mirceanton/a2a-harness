<script lang="ts">
  /**
   * Styled single-select popover/bottom-sheet picker.
   *
   * On desktop a popover opens below/above the trigger button; on narrow
   * viewports (<640 px) a bottom-sheet with scrim replaces the popover,
   * matching the composer picker and T39 phone patterns.
   */

  export interface Option {
    value: string;
    label: string;
    description?: string;
    disabled?: boolean;
  }

  let {
    options = [],
    value = $bindable(""),
    disabled = false,
    placeholder = "Select…",
    id = "",
    ariaLabel = "",
    onchange,
  }: {
    options: Option[];
    value?: string;
    disabled?: boolean;
    placeholder?: string;
    id?: string;
    ariaLabel?: string;
    onchange?: (value: string) => void;
  } = $props();

  let open = $state(false);
  let triggerEl = $state<HTMLElement>();
  let popoverEl = $state<HTMLElement>();
  let isPhone = $state(false);
  let activeIndex = $state(-1);

  const selectedOption = $derived(options.find((o) => o.value === value));

  function checkPhone() {
    isPhone = window.innerWidth < 640;
  }

  function toggle() {
    if (disabled) return;
    open = !open;
    if (open) {
      checkPhone();
      activeIndex = options.findIndex((o) => o.value === value);
      if (activeIndex < 0) activeIndex = -1;
    }
  }

  function pick(opt: Option) {
    if (opt.disabled) return;
    value = opt.value;
    open = false;
    onchange?.(opt.value);
    triggerEl?.focus();
  }

  function close() {
    open = false;
    triggerEl?.focus();
  }

  function onKeydown(e: KeyboardEvent) {
    if (e.key === "Escape") {
      close();
      return;
    }
    if (e.key === "Enter" || e.key === " ") {
      e.preventDefault();
      toggle();
      return;
    }
    if (!open) return;
    const items = options.filter((o) => !o.disabled);
    if (e.key === "ArrowDown") {
      e.preventDefault();
      activeIndex = Math.min(activeIndex + 1, items.length - 1);
      scrollActive();
    } else if (e.key === "ArrowUp") {
      e.preventDefault();
      activeIndex = Math.max(activeIndex - 1, 0);
      scrollActive();
    } else if (e.key === "Enter" && activeIndex >= 0) {
      e.preventDefault();
      pick(items[activeIndex]);
    }
  }

  function scrollActive() {
    const el = popoverEl?.querySelector(
      `[data-index="${activeIndex}"]`,
    ) as HTMLElement | null;
    el?.scrollIntoView({ block: "nearest" });
  }

  function onResize() {
    checkPhone();
  }

  // Close on outside click / resize
  $effect(() => {
    if (!open) return;
    window.addEventListener("resize", onResize);
    const handler = (e: MouseEvent) => {
      const target = e.target as Node;
      if (triggerEl?.contains(target) || popoverEl?.contains(target)) return;
      close();
    };
    // Use a microtask so the opening click doesn't immediately close us.
    queueMicrotask(() => document.addEventListener("click", handler));
    return () => {
      window.removeEventListener("resize", onResize);
      document.removeEventListener("click", handler);
    };
  });
</script>

<button
  bind:this={triggerEl}
  type="button"
  class="trigger"
  class:placeholder={!selectedOption}
  class:open
  aria-haspopup="listbox"
  aria-expanded={open}
  aria-label={ariaLabel || undefined}
  {disabled}
  onclick={toggle}
  onkeydown={onKeydown}
  {id}
>
  <span class="label" class:placeholder-label={!selectedOption}>
    {selectedOption?.label ?? placeholder}
  </span>
  <svg
    class="chevron"
    aria-hidden="true"
    width="12"
    height="12"
    viewBox="0 0 24 24"
    fill="none"
    stroke="currentColor"
    stroke-width="2"
    stroke-linecap="round"
    stroke-linejoin="round"
  >
    <path d="M6 9l6 6 6-6" />
  </svg>
</button>

<!-- Desktop popover -->
{#if open && !isPhone}
  <div
    bind:this={popoverEl}
    role="listbox"
    aria-label={ariaLabel || placeholder}
    class="popover"
  >
    {#each options.filter((o) => !o.disabled) as opt, i (opt.value)}
      <button
        type="button"
        role="option"
        aria-selected={opt.value === value}
        data-index={i}
        class="picker-item"
        class:selected={opt.value === value}
        class:active={i === activeIndex}
        onclick={() => pick(opt)}
      >
        <span class="item-label">{opt.label}</span>
        {#if opt.description}
          <span class="item-desc">{opt.description}</span>
        {/if}
        {#if opt.value === value}
          <span class="checkmark">
            <svg
              aria-hidden="true"
              width="16"
              height="16"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="1.75"
              stroke-linecap="round"
              stroke-linejoin="round"
            >
              <path d="M20 6L9 17l-5-5" />
            </svg>
          </span>
        {/if}
      </button>
    {/each}
  </div>
{/if}

<!-- Phone bottom-sheet scrim + picker -->
{#if open && isPhone}
  <button type="button" class="scrim" aria-label="Close picker" onclick={close}
  ></button>
  <div
    bind:this={popoverEl}
    role="dialog"
    aria-label={ariaLabel || placeholder}
    class="sheet"
  >
    <div aria-hidden="true" class="sheet-handle"></div>
    {#each options.filter((o) => !o.disabled) as opt, i (opt.value)}
      <button
        type="button"
        role="option"
        aria-selected={opt.value === value}
        data-index={i}
        class="sheet-item"
        class:sheet-item-on={opt.value === value}
        onclick={() => pick(opt)}
      >
        <span class="sheet-text">
          <span class="sheet-name">{opt.label}</span>
          {#if opt.description}
            <span class="sheet-desc">{opt.description}</span>
          {/if}
        </span>
        {#if opt.value === value}
          <span class="checkmark">
            <svg
              aria-hidden="true"
              width="18"
              height="18"
              viewBox="0 0 24 24"
              fill="none"
              stroke="currentColor"
              stroke-width="1.75"
              stroke-linecap="round"
              stroke-linejoin="round"
            >
              <path d="M20 6L9 17l-5-5" />
            </svg>
          </span>
        {/if}
      </button>
    {/each}
  </div>
{/if}

<style>
  /* ── Trigger ─────────────────────────────────────────────── */
  .trigger {
    width: 100%;
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
    height: 37px;
    padding: 0 10px;
    box-sizing: border-box;
    font: inherit;
    color: var(--color-text);
    background: var(--color-surface-input);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-sm);
    cursor: pointer;
    text-align: left;
  }
  .trigger:disabled {
    opacity: 0.5;
    cursor: not-allowed;
  }
  .trigger:hover:not(:disabled) {
    border-color: var(--color-accent);
  }
  .trigger.open {
    border-color: var(--color-accent);
  }
  .label {
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .placeholder-label {
    color: var(--color-text-muted);
  }
  .chevron {
    flex-shrink: 0;
    color: var(--color-text-muted);
    transition: transform 0.15s;
  }
  .open .chevron {
    transform: rotate(180deg);
  }

  /* ── Popover (desktop) ───────────────────────────────────── */
  .popover {
    position: absolute;
    z-index: 6;
    min-width: 100%;
    max-width: 340px;
    background: var(--color-surface-raised);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-lg);
    padding: 6px;
    box-shadow: var(--shadow-popover);
    max-height: 320px;
    overflow-y: auto;
    margin-top: 4px;
  }
  .picker-item {
    width: 100%;
    display: flex;
    align-items: center;
    gap: 10px;
    height: 36px;
    padding: 0 10px;
    border: 0;
    border-radius: var(--radius-sm);
    background: transparent;
    color: var(--color-text);
    text-align: left;
    cursor: pointer;
    font: inherit;
    font-size: var(--text-sm);
  }
  .picker-item:hover,
  .picker-item.active {
    background: var(--color-surface-active);
  }
  .item-label {
    font-weight: 500;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .item-desc {
    min-width: 0;
    flex-grow: 1;
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .checkmark {
    color: var(--color-accent);
    display: inline-flex;
    flex-shrink: 0;
  }

  /* ── Phone scrim & sheet ─────────────────────────────────── */
  .scrim {
    position: fixed;
    inset: 0;
    background: var(--color-overlay);
    border: 0;
    z-index: 50;
  }
  .sheet {
    position: fixed;
    left: 0;
    right: 0;
    bottom: max(0px, calc(100dvh - var(--app-height, 100dvh)));
    background: var(--color-surface-raised);
    border-radius: var(--radius-xl) var(--radius-xl) 0 0;
    border-top: 1px solid var(--color-border-strong);
    padding: 10px calc(12px + env(safe-area-inset-right))
      calc(24px + var(--safe-bottom)) calc(12px + env(safe-area-inset-left));
    display: flex;
    flex-direction: column;
    gap: 2px;
    z-index: 51;
    max-height: 70vh;
    max-height: calc(var(--app-height, 100dvh) * 0.7);
    overflow-y: auto;
    overscroll-behavior: contain;
  }
  .sheet-handle {
    flex-shrink: 0;
    width: 40px;
    height: 5px;
    border-radius: var(--radius-pill);
    background: var(--color-border-hover);
    align-self: center;
    margin-bottom: 10px;
  }
  .sheet-item {
    width: 100%;
    display: flex;
    align-items: center;
    flex-shrink: 0;
    gap: 12px;
    min-height: 52px;
    padding: 8px;
    box-sizing: border-box;
    border: 0;
    border-radius: var(--radius-md);
    background: transparent;
    color: var(--color-text);
    text-align: left;
    font: inherit;
    font-size: var(--text-md);
    cursor: pointer;
  }
  .sheet-item-on {
    background: var(--color-surface-strong);
  }
  .sheet-text {
    flex-grow: 1;
    min-width: 0;
  }
  .sheet-name {
    display: block;
    font-weight: 500;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .sheet-desc {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
    overflow-wrap: anywhere;
    line-height: 1.4;
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
  }

  @media (pointer: coarse) {
    .trigger {
      height: var(--tap-target, 44px);
    }
  }
</style>
