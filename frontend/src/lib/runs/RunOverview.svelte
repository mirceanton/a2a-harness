<!--
  Run metrics + run list, shared by /runs (scope "all") and automation detail
  (scoped to one automation). Ported from mockups/workspace renderRunOverview:
  7/30-day toggle, failure-rate metric filters the list to failed runs, the
  waiting metric links to the Inbox. Rows link into the matching run scope.
-->
<script lang="ts">
  import type { Run } from "#lib/gen/harness/v1/common_pb.ts";
  import Icon from "#lib/layout/Icon.svelte";
  import { runDate, runStateClass, runStateLabel } from "./client.ts";
  import { runMetrics } from "./metrics.ts";

  let {
    runs,
    base = "runs",
  }: {
    runs: Run[];
    /** Route prefix for run detail links: "runs" or "automations/{id}/runs". */
    base?: string;
  } = $props();

  let days = $state(7);
  let failedOnly = $state(false);

  const metrics = $derived(runMetrics(runs, days));
  const list = $derived(failedOnly ? metrics.failures : metrics.inRange);
</script>

<section
  class="run-overview history-section"
  aria-labelledby="run-overview-title"
>
  <div class="section-title with-actions">
    <h2 id="run-overview-title">Run metrics</h2>
    <div class="segments" role="group" aria-label="Run date range">
      {#each [7, 30] as range (range)}
        <button
          type="button"
          aria-pressed={range === days}
          onclick={() => (days = range)}
        >
          Last {range} days
        </button>
      {/each}
    </div>
  </div>

  <div class="run-metrics">
    <div class="metric">
      <span>Total runs</span>
      <strong>{metrics.inRange.length}</strong>
      <small>All statuses</small>
    </div>
    {#if metrics.failures.length}
      <button
        type="button"
        class="metric metric-action failure-metric"
        aria-pressed={failedOnly}
        aria-label="Filter failed runs: {metrics.failureRate}, {metrics.failures
          .length} of {metrics.finished.length} finished"
        onclick={() => (failedOnly = !failedOnly)}
      >
        <span>Failure rate</span>
        <strong>{metrics.failureRate}</strong>
        <small>
          {metrics.failures.length} of {metrics.finished.length} finished runs
        </small>
        <Icon name="arrow" size={15} />
      </button>
    {:else}
      <div class="metric">
        <span>Failure rate</span>
        <strong>{metrics.failureRate}</strong>
        <small>
          {metrics.finished.length
            ? `0 of ${metrics.finished.length} finished runs`
            : "No finished runs"}
        </small>
      </div>
    {/if}
    <div class="metric">
      <span>Typical duration</span>
      <strong>{metrics.median}</strong>
      <small>
        {metrics.median === "—"
          ? "No finished runs with timing"
          : "Median · excludes approval waits"}
      </small>
    </div>
    {#if metrics.waiting}
      <a class="metric metric-action waiting-metric" href="/inbox">
        <span>Waiting for approval</span>
        <strong>{metrics.waiting}</strong>
        <small>Right now · all dates</small>
        <Icon name="arrow" size={15} />
      </a>
    {:else}
      <div class="metric">
        <span>Waiting for approval</span>
        <strong>{metrics.waiting}</strong>
        <small>Right now · all dates</small>
      </div>
    {/if}
  </div>

  <div class="section-title with-actions run-list-title">
    <div>
      <h2>{failedOnly ? "Failed runs" : "Runs"}</h2>
      <p class="muted">
        {list.length}
        {list.length === 1 ? "run" : "runs"} in the last {days} days
      </p>
    </div>
    {#if failedOnly}
      <button type="button" class="button" onclick={() => (failedOnly = false)}>
        <Icon name="close" size={15} /> Clear filter
      </button>
    {/if}
  </div>

  {#if list.length}
    <div class="history runs">
      {#each list as run (run.id)}
        <a href="/{base}/{run.id}">
          <strong>{run.title || "Run"}</strong>
          <span class="run-trigger">{run.triggerDescription}</span>
          <time>{runDate(run)}</time>
          <span class="tag state {runStateClass(run.state)}">
            {runStateLabel(run.state)}
          </span>
        </a>
      {/each}
    </div>
  {:else}
    <p class="empty">
      {failedOnly
        ? "No failed runs in this date range."
        : "No runs in this date range."}
    </p>
  {/if}
</section>

<style>
  .run-metrics {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 8px;
  }
  .metric {
    min-width: 0;
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 4px;
    padding: var(--unit);
    border: 1px solid var(--color-border);
    border-radius: 9px;
    background: var(--color-surface-input);
    color: var(--color-text);
    text-align: left;
    text-decoration: none;
    font: inherit;
    cursor: default;
  }
  .metric > span {
    color: var(--color-text-muted);
    font-size: var(--text-xs);
    font-weight: 550;
  }
  .metric > strong {
    font: 32px/1.1 var(--font-serif);
    font-variant-numeric: lining-nums tabular-nums;
  }
  .metric > small {
    font-size: 11px;
    color: var(--color-text-subtle);
  }
  .metric-action {
    padding-right: calc(var(--unit) + 10px);
    cursor: pointer;
  }
  .metric-action > :global(svg) {
    position: absolute;
    top: 50%;
    right: 8px;
    color: var(--color-text-subtle);
  }
  .metric-action:hover {
    border-color: var(--color-border-strong);
    background: var(--color-surface-hover);
    color: var(--color-text);
  }
  .failure-metric > strong {
    color: var(--color-danger);
  }
  .failure-metric[aria-pressed="true"] {
    border-color: var(--color-danger);
    background: color-mix(
      in srgb,
      var(--color-danger) 9%,
      var(--color-surface-input)
    );
  }
  .waiting-metric > strong {
    color: var(--color-warning);
  }
  .run-list-title {
    margin-top: 21px;
  }
  .run-list-title .muted {
    font-size: var(--text-xs);
    margin: 2px 0 0;
  }
  .runs .run-trigger {
    color: var(--color-text-subtle);
    font-size: var(--text-xs);
  }
  @media (max-width: 1050px) {
    .run-metrics {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
  }
  @media (max-width: 700px) {
    .runs .run-trigger {
      display: none;
    }
  }
</style>
