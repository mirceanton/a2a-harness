import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { fireEvent, render, screen, within } from "@testing-library/svelte";
import { afterEach, expect, it, vi } from "vitest";
import { approvals } from "#lib/approvals/client.ts";
import { clients } from "#lib/api/clients.ts";
import {
  ApprovalSchema,
  ApprovalState,
} from "#lib/gen/harness/v1/common_pb.ts";
import { mockListRuns } from "#lib/mock/runs.ts";
import type { ListRunsRequest } from "#lib/gen/harness/v1/inbox_pb.ts";
import Page from "./+page.svelte";

afterEach(() => vi.restoreAllMocks());

function approval(overrides: Record<string, unknown> = {}) {
  return create(ApprovalSchema, {
    id: "a",
    title: "First approval",
    state: ApprovalState.PENDING,
    ...overrides,
  });
}

it("shows personal approvals before runs and tolerates unimplemented runs", async () => {
  vi.spyOn(approvals, "list").mockResolvedValue({
    $typeName: "harness.v1.ListApprovalsResponse",
    approvals: [approval()],
    nextPageToken: "",
    totalPending: 1,
  });
  vi.spyOn(clients.inbox, "listRuns").mockRejectedValue(
    new ConnectError("not implemented", Code.Unimplemented),
  );
  const { container } = render(Page);
  await screen.findByText("First approval");
  const headings = [...container.querySelectorAll("h2")].map(
    (h) => h.textContent,
  );
  expect(headings[0]).toContain("Needs your attention");
  expect(headings[1]).toContain("Recent runs");
  expect(screen.queryByRole("alert")).toBeNull();
  // The inbox is personal: no admin oversight of other users.
  expect(screen.queryByRole("button", { name: "All users" })).toBeNull();
});

it("links an automation approval to its run detail", async () => {
  vi.spyOn(approvals, "list").mockResolvedValue({
    $typeName: "harness.v1.ListApprovalsResponse",
    approvals: [approval({ chatId: "rc-alert-0" })],
    nextPageToken: "",
    totalPending: 1,
  });
  vi.spyOn(clients.inbox, "listRuns").mockImplementation(async (req) => ({
    $typeName: "harness.v1.ListRunsResponse",
    ...mockListRuns(req as ListRunsRequest),
  }));
  render(Page);
  const view = await screen.findByRole("link", { name: /View run/ });
  expect(view.getAttribute("href")).toBe("/inbox/runs/run-alert-0");
  // Recent runs link into the inbox run scope too.
  const rows = screen.getAllByRole("link", { name: /Alertmanager triage/ });
  expect(
    rows.some((a) => a.getAttribute("href") === "/inbox/runs/run-alert-0"),
  ).toBe(true);
});

it("filters recent runs by state", async () => {
  vi.spyOn(approvals, "list").mockResolvedValue({
    $typeName: "harness.v1.ListApprovalsResponse",
    approvals: [],
    nextPageToken: "",
    totalPending: 0,
  });
  vi.spyOn(clients.inbox, "listRuns").mockImplementation(async (req) => ({
    $typeName: "harness.v1.ListRunsResponse",
    ...mockListRuns(req as ListRunsRequest),
  }));
  render(Page);
  await screen.findByText("Recent runs");
  const section = screen.getByText("Recent runs").closest("section")!;
  expect(within(section).getAllByRole("link").length).toBeGreaterThan(1);
  await fireEvent.click(screen.getByRole("button", { name: "Failed" }));
  const links = within(section).getAllByRole("link");
  expect(links.length).toBeGreaterThan(0);
  for (const link of links)
    expect(within(link).getByText("Failed")).toBeTruthy();
  expect(links.map((link) => link.getAttribute("href"))).toContain(
    "/inbox/runs/run-backup-1",
  );
});
