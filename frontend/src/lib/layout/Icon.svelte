<script module lang="ts">
  export type IconName =
    | "plus"
    | "menu"
    | "close"
    | "chat"
    | "search"
    | "inbox"
    | "clock"
    | "agents"
    | "right"
    | "left"
    | "arrow"
    | "edit"
    | "archive"
    | "trash"
    | "spark"
    | "check"
    | "more"
    | "shield";
</script>

<script lang="ts">
  type Name = IconName;
  let { name, size = 16 }: { name: Name; size?: number } = $props();
  const paths: Record<Name, string> = {
    plus: "M12 5v14M5 12h14",
    menu: "M4 7h16M4 12h16M4 17h16",
    close: "M6 6l12 12M18 6L6 18",
    chat: "M21 12a8 8 0 0 1-11.6 7.1L4 20l1-4.6A8 8 0 1 1 21 12z",
    search: "M21 21l-4.4-4.4M19 11a8 8 0 1 1-16 0 8 8 0 0 1 16 0Z",
    inbox: "M4 13l3-7h10l3 7v5H4v-5Zm0 0h5l1 2h4l1-2h5",
    clock: "M12 7v5l3 2m6-2a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z",
    agents: "M12 3 3 8v8l9 5 9-5V8l-9-5ZM3 8l9 5 9-5m-9 5v8",
    right: "m10 7 5 5-5 5",
    left: "m14 7-5 5 5 5",
    arrow: "M5 12h14m-6-6 6 6-6 6",
    edit: "m4 16 12-12 4 4L8 20H4v-4Zm10-10 4 4",
    archive: "M5 9v11h14V9M3 4h18v5H3zm6 9h6",
    trash: "M4 7h16M9 7V4h6v3M6 7l1 13h10l1-13M10 10v7m4-7v7",
    spark: "M12 2c0 6 4 10 10 10-6 0-10 4-10 10 0-6-4-10-10-10 6 0 10-4 10-10Z",
    check: "m5 12 5 5L19 8",
    more: "M12 5h.01M12 12h.01M12 19h.01",
    shield: "M12 3 4 6v6c0 4.5 3.4 8 8 9 4.6-1 8-4.5 8-9V6l-8-3Zm-3 9 2 2 4-4",
  };
</script>

<svg
  aria-hidden="true"
  width={size}
  height={size}
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-width="1.75"
  stroke-linecap="round"
  stroke-linejoin="round"
>
  <path d={paths[name]} />
</svg>
