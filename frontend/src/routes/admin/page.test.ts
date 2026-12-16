import { create } from "@bufbuild/protobuf";
import { render, screen } from "@testing-library/svelte";
import { afterEach, expect, it, vi } from "vitest";
import { clients } from "#lib/api/clients.ts";
import { ApprovalSchema } from "#lib/gen/harness/v1/common_pb.ts";
import { ListApprovalsResponseSchema } from "#lib/gen/harness/v1/inbox_pb.ts";
import Page from "./+page.svelte";

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it("shows user statistics and read-only approvals", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn().mockResolvedValue({
      ok: true,
      json: async () => ({
        users: [
          {
            id: "1",
            name: "Alice",
            username: "alice",
            chats: 2,
            automations: 1,
            lastActivity: null,
            usage: null,
          },
        ],
        truncated: false,
      }),
    }),
  );
  vi.spyOn(clients.inbox, "listApprovals").mockResolvedValue(
    create(ListApprovalsResponseSchema, {
      approvals: [
        create(ApprovalSchema, {
          id: "a",
          title: "Deploy",
          ownerDisplayName: "Alice",
        }),
      ],
      totalPending: 1,
    }),
  );
  render(Page);
  expect(await screen.findByText("Deploy")).toBeTruthy();
  expect(screen.getByText("Unavailable")).toBeTruthy();
  expect(screen.queryByRole("button", { name: /approve|reject/i })).toBeNull();
  expect(clients.inbox.listApprovals).toHaveBeenCalledWith({
    allUsers: true,
    pageSize: 50,
    pageToken: "",
  });
});

it("denies access without fetching approvals", async () => {
  vi.stubGlobal("fetch", vi.fn().mockResolvedValue({ ok: false, status: 403 }));
  const list = vi.spyOn(clients.inbox, "listApprovals");
  render(Page);
  expect((await screen.findByRole("alert")).textContent).toContain(
    "Administrator access required",
  );
  expect(list).not.toHaveBeenCalled();
});
