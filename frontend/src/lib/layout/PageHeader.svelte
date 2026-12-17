<!--
  Shared page header: optional back link, optional leading visual (avatar),
  eyebrow + serif title + lead, and an actions slot on the right. Every
  full-page route uses this so headings look and behave the same; the
  typography lives in theme/base.css (.eyebrow, .page-title, .lead).
-->
<script lang="ts">
  import type { Snippet } from "svelte";
  import Icon from "./Icon.svelte";
  import { trackPageTitle } from "./page-title.svelte";

  interface Props {
    title: string;
    eyebrow?: string;
    /** Plain-text lead; pass `leadContent` instead for rich content. */
    lead?: string;
    leadContent?: Snippet;
    back?: { href: string; label: string };
    /** Visual shown left of the title block, e.g. an avatar. */
    leading?: Snippet;
    actions?: Snippet;
  }

  let { title, eyebrow, lead, leadContent, back, leading, actions }: Props =
    $props();
</script>

{#if back}
  <a class="back-link" href={back.href}>
    <Icon name="left" size={15} />
    {back.label}
  </a>
{/if}
<header class="page-heading" class:has-leading={!!leading}>
  <div class="identity">
    {@render leading?.()}
    <div class="text">
      {#if eyebrow}<p class="eyebrow">{eyebrow}</p>{/if}
      <h1 class="page-title" use:trackPageTitle>{title}</h1>
      {#if leadContent}
        <p class="lead">{@render leadContent()}</p>
      {:else if lead}
        <p class="lead">{lead}</p>
      {/if}
    </div>
  </div>
  {#if actions}
    <div class="heading-actions">{@render actions()}</div>
  {/if}
</header>

<style>
  .page-heading {
    flex-wrap: wrap;
  }
  .has-leading {
    align-items: flex-start;
  }
  .identity {
    display: flex;
    align-items: flex-start;
    gap: 16px;
    min-width: 0;
    flex: 1 1 320px;
  }
  .text {
    min-width: 0;
  }
  .page-title {
    overflow-wrap: anywhere;
  }
  .heading-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 7px;
    align-items: center;
  }
</style>
