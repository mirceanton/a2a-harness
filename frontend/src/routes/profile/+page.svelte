<!--
  Profile Usage tab (mockups/screenshots/Profile.png): KPIs, yearly activity
  grid (GitHub-style), by model, by agent and most used agent. Data comes from
  ProfileService.GetUsage.
-->
<script lang="ts">
  import { onMount } from "svelte";
  import { clients } from "#lib/api/clients.ts";
  import {
    type GetUsageResponse,
    type UsageDay,
    type UsageBreakdown,
    type UsageTotals,
  } from "#lib/gen/harness/v1/profile_pb.ts";

  let resp: GetUsageResponse | undefined = $state();
  let loading = $state(true);
  let error = $state("");
  const ranges: { label: string; days: number }[] = [
    { label: "Last 7 days", days: 7 },
    { label: "Last 30 days", days: 30 },
    { label: "Last 90 days", days: 90 },
  ];
  let selectedRange = $state(1); // index into ranges
  const currentYear = new Date().getUTCFullYear();
  let activityYear = $state(currentYear);

  async function load() {
    error = "";
    loading = true;
    try {
      const days = ranges[selectedRange].days;
      const now = Date.now();
      const endSec = BigInt(Math.floor(now / 1000));
      const startSec = BigInt(Math.floor((now - days * 86400000) / 1000));
      resp = await clients.profile.getUsage({
        startTime: { seconds: startSec, nanos: 0 },
        endTime: { seconds: endSec, nanos: 0 },
        activityYear,
      });
    } catch (e) {
      error = String(e);
    } finally {
      loading = false;
    }
  }

  function fmtTokens(n: bigint): string {
    if (n >= 1_000_000n) return `${(Number(n) / 1_000_000).toFixed(1)}M`;
    if (n >= 1_000n) return `${(Number(n) / 1_000).toFixed(1)}K`;
    return String(n);
  }

  function fmtCost(n: number): string {
    if (n === 0) return "$0";
    return `$${n.toFixed(2)}`;
  }

  function fmtNum(n: bigint): string {
    return n.toLocaleString();
  }

  const totals = $derived(resp?.totals);
  const activity = $derived(resp?.activity ?? []);
  const byModel = $derived(resp?.byModel ?? []);
  const byAgent = $derived(resp?.byAgent ?? []);
  const byClient = $derived(resp?.byClient ?? []);
  const sources = $derived(resp?.sources);
  const mostUsed = $derived(resp?.mostUsedAgent);

  /** Interval token total, the base for the source split. */
  const totalTokens = $derived(
    (totals?.inputTokens ?? 0n) + (totals?.outputTokens ?? 0n),
  );

  function srcTokens(t?: UsageTotals): bigint {
    return (t?.inputTokens ?? 0n) + (t?.outputTokens ?? 0n);
  }

  /** Exact share for bar widths; the legend rounds. */
  function srcShare(t?: UsageTotals): number {
    if (totalTokens === 0n) return 0;
    return (Number(srcTokens(t)) / Number(totalTokens)) * 100;
  }

  function srcPct(t?: UsageTotals): number {
    return Math.round(srcShare(t));
  }

  /** Max value across all by-client entries for bar scaling. */
  const maxClientTokens = $derived(
    byClient.reduce((m, b) => {
      const t = (b.totals?.inputTokens ?? 0n) + (b.totals?.outputTokens ?? 0n);
      return t > m ? t : m;
    }, 0n),
  );

  function clientPct(b: UsageBreakdown): number {
    if (maxClientTokens === 0n) return 0;
    const t = (b.totals?.inputTokens ?? 0n) + (b.totals?.outputTokens ?? 0n);
    return Math.round((Number(t) / Number(maxClientTokens)) * 100);
  }

  /** Max value across all by-model entries for bar scaling. */
  const maxModelTokens = $derived(
    byModel.reduce((m, b) => {
      const t = (b.totals?.inputTokens ?? 0n) + (b.totals?.outputTokens ?? 0n);
      return t > m ? t : m;
    }, 0n),
  );

  /** Max runs across all by-agent entries for bar scaling. */
  const maxAgentRuns = $derived(
    byAgent.reduce((m, b) => {
      const r = b.totals?.agentRuns ?? 0n;
      return r > m ? r : m;
    }, 0n),
  );

  function heatLevel(day: UsageDay): string {
    const t =
      (day.totals?.inputTokens ?? 0n) + (day.totals?.outputTokens ?? 0n);
    if (t === 0n) return "l0";
    const max = activity.reduce((m, d) => {
      const v = (d.totals?.inputTokens ?? 0n) + (d.totals?.outputTokens ?? 0n);
      return v > m ? v : m;
    }, 0n);
    if (max === 0n) return "l0";
    const pct = Number(t) / Number(max);
    if (pct > 0.75) return "l4";
    if (pct > 0.5) return "l3";
    if (pct > 0.25) return "l2";
    if (pct > 0) return "l1";
    return "l0";
  }

  function modelPct(b: UsageBreakdown): number {
    if (maxModelTokens === 0n) return 0;
    const t = (b.totals?.inputTokens ?? 0n) + (b.totals?.outputTokens ?? 0n);
    return Math.round((Number(t) / Number(maxModelTokens)) * 100);
  }

  function agentPct(b: UsageBreakdown): number {
    if (maxAgentRuns === 0n) return 0;
    return Math.round(
      (Number(b.totals?.agentRuns ?? 0n) / Number(maxAgentRuns)) * 100,
    );
  }

  function initials(name: string): string {
    return name.slice(0, 2).toUpperCase();
  }

  function agentColor(name: string): string {
    const palettes = [
      "var(--avatar-teal-bg)",
      "var(--avatar-blue-bg)",
      "var(--avatar-purple-bg)",
      "var(--avatar-orange-bg)",
      "var(--avatar-green-bg)",
    ];
    let h = 0;
    for (let i = 0; i < name.length; i++) h = (h * 31 + name.charCodeAt(i)) | 0;
    return palettes[Math.abs(h) % palettes.length];
  }

  function agentFgColor(name: string): string {
    const palettes = [
      "var(--avatar-teal-fg)",
      "var(--avatar-blue-fg)",
      "var(--avatar-purple-fg)",
      "var(--avatar-orange-fg)",
      "var(--avatar-green-fg)",
    ];
    let h = 0;
    for (let i = 0; i < name.length; i++) h = (h * 31 + name.charCodeAt(i)) | 0;
    return palettes[Math.abs(h) % palettes.length];
  }

  /** Generate weeks of day cells for a year (GitHub-style layout). */
  function yearWeeks(year: number): (UsageDay | null)[][] {
    const startMs = Date.UTC(year, 0, 1);
    const endMs = Date.UTC(year + 1, 0, 1);
    const startDay = Math.floor(startMs / 86400000);
    const endDay = Math.floor(endMs / 86400000);
    // Move start back to the preceding Sunday
    const firstDay = startDay - (new Date(startMs).getUTCDay() || 0);
    const weeks: (UsageDay | null)[][] = [];
    let current = firstDay;
    while (current < endDay) {
      const week: (UsageDay | null)[] = [];
      for (let d = 0; d < 7; d++) {
        const dateStr = new Date(current * 86400000).toISOString().slice(0, 10);
        week.push(activity.find((a) => a.date === dateStr) ?? null);
        current++;
      }
      weeks.push(week);
    }
    return weeks;
  }

  const weeks = $derived(yearWeeks(activityYear));

  let prevYear = $state(false);
  let nextYear = $state(false);
  function updateYearNav() {
    prevYear = activityYear > 2024;
    nextYear = activityYear < currentYear;
  }
  $effect(() => {
    updateYearNav();
  });

  onMount(() => {
    void load();
  });
</script>

<svelte:head><title>Usage</title></svelte:head>

<div class="tab-body">
  {#if error}
    <p class="error" role="alert">{error}</p>
  {:else if loading}
    <p class="muted">Loading usage…</p>
  {:else if resp}
    <div class="row-space">
      <h3 class="sec">Last {ranges[selectedRange].days} days</h3>
      <div class="range-pills">
        {#each ranges as r, i (i)}
          <button
            type="button"
            class="pk"
            class:pk-on={selectedRange === i}
            onclick={() => {
              selectedRange = i;
              void load();
            }}
          >
            {r.label}
          </button>
        {/each}
      </div>
    </div>

    {#if totals}
      <div class="kpis">
        <div class="kpi">
          <div class="kpi-label">Tokens</div>
          <div class="kpi-value">
            {fmtTokens(
              (totals.inputTokens ?? 0n) + (totals.outputTokens ?? 0n),
            )}
          </div>
        </div>
        <div class="kpi">
          <div class="kpi-label">API spend</div>
          <div class="kpi-value">{fmtCost(totals.cost)}</div>
        </div>
        <div class="kpi">
          <div class="kpi-label">Chats</div>
          <div class="kpi-value">{fmtNum(totals.chats)}</div>
        </div>
        <div class="kpi">
          <div class="kpi-label">Agent runs</div>
          <div class="kpi-value">{fmtNum(totals.agentRuns ?? 0n)}</div>
        </div>
      </div>
    {/if}

    {#if sources && totalTokens > 0n}
      <div class="sources">
        <div class="row-space">
          <span class="fw500">Where tokens went</span>
          <span class="subtle">share of {fmtTokens(totalTokens)} tokens</span>
        </div>
        <div
          class="src-bar"
          role="img"
          aria-label="Token share by source: chats {srcPct(
            sources.chats,
          )}%, automations {srcPct(
            sources.automations,
          )}%, other clients {srcPct(sources.otherClients)}%"
        >
          <i class="src-chat" style="width: {srcShare(sources.chats)}%"></i>
          <i class="src-auto" style="width: {srcShare(sources.automations)}%"
          ></i>
          <i class="src-other" style="width: {srcShare(sources.otherClients)}%"
          ></i>
        </div>
        <div class="src-legend">
          <span>
            <i class="dot src-chat"></i>Chats {srcPct(sources.chats)}%
          </span>
          <span>
            <i class="dot src-auto"></i>Automations {srcPct(
              sources.automations,
            )}%
          </span>
          <span>
            <i class="dot src-other"></i>Other clients {srcPct(
              sources.otherClients,
            )}%
          </span>
        </div>
      </div>
    {/if}

    {#if activity.length}
      <div class="activity-section">
        <div class="row-space">
          <span class="fw500">Activity</span>
          <span class="subtle">{activity.length} days in the last year</span>
        </div>
        <div class="year-nav">
          <button
            type="button"
            class="yr-btn"
            disabled={!prevYear}
            onclick={() => {
              activityYear--;
              updateYearNav();
              void load();
            }}
          >
            ←
          </button>
          <span class="yr-label">{activityYear}</span>
          <button
            type="button"
            class="yr-btn"
            disabled={!nextYear}
            onclick={() => {
              activityYear++;
              updateYearNav();
              void load();
            }}
          >
            →
          </button>
        </div>
        <div
          class="hm"
          role="img"
          aria-label="Daily activity over the last year"
        >
          {#each weeks as week, wi (wi)}
            {#each week as day, di (di)}
              <i class={day ? heatLevel(day) : "l0"}></i>
            {/each}
          {/each}
        </div>
      </div>
    {:else}
      <p class="muted">No activity data yet for {activityYear}.</p>
    {/if}

    <div class="two-col">
      <div class="col">
        <h3 class="sec">By model</h3>
        {#if byModel.length}
          <div class="bars">
            {#each byModel as b (b.id)}
              <div class="bar-row">
                <div class="bar-label">
                  <span>{b.displayName}</span>
                  <span class="subtle">
                    {fmtTokens(
                      (b.totals?.inputTokens ?? 0n) +
                        (b.totals?.outputTokens ?? 0n),
                    )} tokens · {fmtCost(b.totals?.cost ?? 0)}
                  </span>
                </div>
                <div class="bar-track">
                  <div class="bar-fill" style="width: {modelPct(b)}%"></div>
                </div>
              </div>
            {/each}
          </div>
        {:else}
          <p class="subtle">No model data yet.</p>
        {/if}
      </div>
      <div class="col">
        <h3 class="sec">By agent</h3>
        {#if byAgent.length}
          <div class="bars">
            {#each byAgent as b (b.id)}
              <div class="bar-row">
                <div class="bar-label">
                  <span class="agent-chip">
                    <span
                      class="ac"
                      style="background: {agentColor(
                        b.displayName,
                      )}; color: {agentFgColor(b.displayName)}"
                    >
                      {initials(b.displayName)}
                    </span>
                    {b.displayName}
                  </span>
                  <span class="subtle">
                    {fmtNum(b.totals?.agentRuns ?? 0n)} runs
                  </span>
                </div>
                <div class="bar-track">
                  <div
                    class="bar-fill"
                    style="width: {agentPct(b)}%; background: {agentFgColor(
                      b.displayName,
                    )}"
                  ></div>
                </div>
              </div>
            {/each}
          </div>
        {:else}
          <p class="subtle">No agent data yet.</p>
        {/if}
      </div>
    </div>

    {#if byClient.length}
      <div class="col">
        <h3 class="sec">By client</h3>
        <p class="subtle client-note">
          Gateway model calls from other apps using your identity.
        </p>
        <div class="bars">
          {#each byClient as b (b.id)}
            <div class="bar-row">
              <div class="bar-label">
                <span>{b.displayName}</span>
                <span class="subtle">
                  {fmtTokens(
                    (b.totals?.inputTokens ?? 0n) +
                      (b.totals?.outputTokens ?? 0n),
                  )} tokens · {fmtCost(b.totals?.cost ?? 0)}
                </span>
              </div>
              <div class="bar-track">
                <div class="bar-fill" style="width: {clientPct(b)}%"></div>
              </div>
            </div>
          {/each}
        </div>
      </div>
    {/if}

    {#if mostUsed}
      <div class="most-used">
        <span
          class="mu-avatar"
          style="background: {agentColor(
            mostUsed.displayName,
          )}; color: {agentFgColor(mostUsed.displayName)}"
        >
          {initials(mostUsed.displayName)}
        </span>
        <div>
          <div class="mu-label">Most used agent</div>
          <div class="mu-name">
            {mostUsed.displayName} · {fmtNum(mostUsed.totals?.agentRuns ?? 0n)} runs
          </div>
        </div>
      </div>
    {/if}
  {:else}
    <p class="muted">No usage data.</p>
  {/if}
</div>

<style>
  .tab-body {
    padding: 22px 24px 26px;
    display: flex;
    flex-direction: column;
    gap: 22px;
  }
  .row-space {
    display: flex;
    justify-content: space-between;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  }
  .sec {
    margin: 0;
    font-size: var(--text-xs);
    font-weight: 600;
    color: var(--color-text-muted);
    text-transform: uppercase;
    letter-spacing: 0.06em;
  }
  .range-pills {
    display: flex;
    gap: 2px;
    padding: 3px;
    background: var(--color-bg);
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-md);
  }
  .pk {
    height: 34px;
    padding: 0 14px;
    border: 0;
    border-radius: var(--radius-xs);
    font: 500 var(--text-sm) var(--font-sans);
    background: transparent;
    color: var(--color-text-nav);
    cursor: pointer;
  }
  .pk-on {
    background: var(--color-surface-strong);
    color: var(--color-text);
  }

  .kpis {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(150px, 1fr));
    gap: 12px;
  }
  .kpi {
    border: 1px solid var(--color-border);
    border-radius: var(--radius-lg);
    padding: 14px 16px;
  }
  .kpi-label {
    font-size: var(--text-xs);
    color: var(--color-text-muted);
  }
  .kpi-value {
    font-size: 24px;
    font-weight: 600;
    margin-top: 4px;
  }

  .activity-section {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .fw500 {
    font-weight: 500;
    font-size: var(--text-sm);
  }
  .subtle {
    color: var(--color-text-muted);
    font-size: var(--text-sm);
  }
  .year-nav {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .yr-btn {
    background: transparent;
    border: 1px solid var(--color-border-strong);
    border-radius: var(--radius-xs);
    color: var(--color-text-nav);
    cursor: pointer;
    padding: 2px 8px;
    font-size: var(--text-xs);
  }
  .yr-btn:disabled {
    opacity: 0.3;
    cursor: default;
  }
  .yr-label {
    font-size: var(--text-sm);
    font-weight: 500;
  }

  .hm {
    display: grid;
    grid-template-rows: repeat(7, 11px);
    grid-auto-flow: column;
    grid-auto-columns: 11px;
    gap: 3px;
    overflow-x: auto;
    padding-bottom: 4px;
  }
  .hm i {
    display: block;
    width: 11px;
    height: 11px;
    border-radius: 2px;
  }
  .l0 {
    background: var(--color-surface-hover);
  }
  .l1 {
    background: var(--color-accent-soft);
  }
  .l2 {
    background: var(--color-accent-strong);
  }
  .l3 {
    background: var(--color-accent-ring);
  }
  .l4 {
    background: var(--color-accent);
  }

  .two-col {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(280px, 1fr));
    gap: 20px;
  }

  .sources {
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .src-bar {
    display: flex;
    height: 8px;
    border-radius: 4px;
    overflow: hidden;
    background: var(--color-surface-active);
  }
  .src-bar i {
    display: block;
    height: 8px;
  }
  .src-chat {
    background: var(--color-accent);
  }
  .src-auto {
    background: var(--avatar-purple-fg);
  }
  .src-other {
    background: var(--avatar-orange-fg);
  }
  .src-legend {
    display: flex;
    flex-wrap: wrap;
    gap: 6px 18px;
    font-size: var(--text-sm);
    color: var(--color-text-muted);
  }
  .src-legend span {
    display: inline-flex;
    align-items: center;
    gap: 6px;
  }
  .dot {
    width: 8px;
    height: 8px;
    border-radius: 2px;
    display: inline-block;
  }
  .client-note {
    margin: 0;
  }
  .col {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .bars {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .bar-row {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .bar-label {
    display: flex;
    justify-content: space-between;
    gap: 10px;
    font-size: var(--text-sm);
  }
  .bar-track {
    height: 6px;
    border-radius: 3px;
    background: var(--color-surface-active);
  }
  .bar-fill {
    height: 6px;
    border-radius: 3px;
    background: var(--color-accent);
  }
  .agent-chip {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .ac {
    width: 20px;
    height: 20px;
    flex-shrink: 0;
    border-radius: var(--radius-xs);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font: 600 10px var(--font-sans);
  }

  .most-used {
    display: flex;
    align-items: center;
    gap: 14px;
    border: 1px solid var(--avatar-blue-bg);
    background: var(--color-surface);
    border-radius: var(--radius-lg);
    padding: 14px 16px;
  }
  .mu-avatar {
    width: 40px;
    height: 40px;
    flex-shrink: 0;
    border-radius: var(--radius-md);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    font: 600 13px var(--font-sans);
  }
  .mu-label {
    font-size: var(--text-xs);
    color: var(--color-text-muted);
  }
  .mu-name {
    font-size: var(--text-md);
    font-weight: 600;
    margin-top: 2px;
  }

  .error {
    color: var(--color-danger);
    margin: 0;
  }
  .muted {
    color: var(--color-text-muted);
    margin: 0;
  }

  @media (max-width: 700px) {
    .tab-body {
      padding: 16px;
    }
  }
</style>
