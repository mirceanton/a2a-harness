<!--
  Slot for the grouped chat history (Today / Yesterday / This week / Earlier)
  with the All / model / agent filter. T14 replaces this component's body;
  the Sidebar only depends on its (prop-less) interface.
-->
<section class="history" aria-label="Chats">
  <div class="head">
    <span class="title">Chats</span>
    <label class="sr-only" for="chat-filter">Filter chats</label>
    <select id="chat-filter" disabled><option>All</option></select>
  </div>
  <p class="empty">Your chats will appear here.</p>
</section>

<style>
  .history {
    flex: 1;
    min-height: 0;
    overflow-y: auto;
  }
  .head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--space-2);
    padding: 18px 4px 0 12px;
  }
  .title {
    font-size: var(--text-sm);
    font-weight: 600;
    color: var(--color-text-secondary);
  }
  select {
    background: var(--color-surface);
    color: var(--color-text-nav);
    border: 1px solid var(--color-border);
    border-radius: var(--radius-xs);
    height: 28px;
    padding: 0 6px;
    font-size: var(--text-xs);
  }
  .empty {
    margin: 0;
    padding: 14px 12px;
    font-size: var(--text-xs);
    color: var(--color-text-subtle);
  }
</style>
