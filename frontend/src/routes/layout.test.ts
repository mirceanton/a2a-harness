import { create } from "@bufbuild/protobuf";
import { render, screen, within } from "@testing-library/svelte";
import { createRawSnippet } from "svelte";
import { expect, it, vi } from "vitest";
import { history } from "#lib/chat/history.svelte.ts";
import { DEFAULT_CONFIG } from "#lib/config.ts";
import { NO_VOICE } from "#lib/voice/api.ts";
import { GetProfileResponseSchema } from "#lib/gen/harness/v1/profile_pb.ts";
import Layout from "./+layout.svelte";

vi.mock("$app/state", () => ({ page: { url: new URL("http://localhost/") } }));
vi.mock("$app/navigation", () => ({ afterNavigate: vi.fn() }));
vi.mock("#lib/layout/inbox-count.svelte.ts", () => ({
  inboxCount: { value: 0 },
  refreshInboxCount: vi.fn(),
}));

it.each([
  { displayName: "Alice Example", username: "alice", label: "Alice Example" },
  { displayName: "", username: "alice", label: "alice" },
])(
  "shows $label in the sidebar profile link",
  ({ displayName, username, label }) => {
    const init = vi.spyOn(history, "init").mockResolvedValue();
    try {
      render(Layout, {
        data: {
          config: DEFAULT_CONFIG,
          voice: NO_VOICE,
          profile: create(GetProfileResponseSchema, { displayName, username }),
          redirecting: false,
        },
        children: createRawSnippet(() => ({ render: () => "<p>Body</p>" })),
      });
      const sidebar = within(
        screen.getByRole("navigation", { name: "Primary" }),
      );
      expect(sidebar.getByRole("link", { name: label })).toHaveProperty(
        "pathname",
        "/profile",
      );
    } finally {
      init.mockRestore();
    }
  },
);
