<!--
  The one button. Renders an <a> when `href` is set, otherwise a <button>
  (type="button" unless told otherwise). Looks come from the shared
  .button classes in theme/base.css, so markup that cannot use the component
  (e.g. a <summary>) can still opt in with class="button …".

  Variants
    secondary   bordered, neutral (default)
    primary     filled accent; one per view, for the main action
    ghost       borderless, muted; toolbars and low-emphasis actions
    danger      bordered, red text; a destructive action that asks first
    destructive filled red; the confirm button inside a confirmation
  Sizes: md (35px) and sm (30px); touch layouts raise both to 44px.
-->
<script lang="ts">
  import type { Snippet } from "svelte";
  import type {
    HTMLAnchorAttributes,
    HTMLButtonAttributes,
  } from "svelte/elements";
  import Icon, { type IconName } from "../layout/Icon.svelte";

  type Variant = "secondary" | "primary" | "ghost" | "danger" | "destructive";

  type Common = {
    variant?: Variant;
    size?: "md" | "sm";
    /** Icon before the label. */
    icon?: IconName;
    /** Icon after the label, e.g. "arrow" for "View run →". */
    iconAfter?: IconName;
    /** Icon-only buttons must pass a label for screen readers. */
    "aria-label"?: string;
    class?: string;
    children?: Snippet;
  };
  type Props = Common &
    (
      | ({ href: string } & Omit<HTMLAnchorAttributes, "class" | "children">)
      | ({ href?: undefined } & Omit<
          HTMLButtonAttributes,
          "class" | "children"
        >)
    );

  let {
    variant = "secondary",
    size = "md",
    icon,
    iconAfter,
    class: extra = "",
    children,
    ...rest
  }: Props = $props();

  const iconSize = $derived(size === "sm" ? 15 : 16);
  const iconOnly = $derived(!children && !!(icon || iconAfter));
  const classes = $derived(
    [
      "button",
      variant !== "secondary" && variant,
      size === "sm" && "sm",
      iconOnly && "icon-only",
      extra,
    ]
      .filter(Boolean)
      .join(" "),
  );
</script>

{#snippet content()}
  {#if icon}<Icon name={icon} size={iconSize} />{/if}
  {@render children?.()}
  {#if iconAfter}<Icon name={iconAfter} size={iconSize} />{/if}
{/snippet}

{#if rest.href !== undefined}
  <a class={classes} {...rest as HTMLAnchorAttributes}>{@render content()}</a>
{:else}
  <button
    class={classes}
    {...rest as HTMLButtonAttributes}
    type={(rest as HTMLButtonAttributes).type ?? "button"}
  >
    {@render content()}
  </button>
{/if}
