import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { render, screen } from "@testing-library/svelte";
import { afterEach, expect, it, vi } from "vitest";
import { approvals } from "$lib/approvals/client";
import { clients } from "$lib/api/clients";
import { ApprovalSchema, ApprovalState } from "$lib/gen/harness/v1/common_pb";
import Page from "./+page.svelte";

afterEach(() => vi.restoreAllMocks());
it("shows pending approvals before runs and tolerates unimplemented runs", async () => {
  vi.spyOn(approvals, "list").mockResolvedValue({
    $typeName: "harness.v1.ListApprovalsResponse",
    approvals: [
      create(ApprovalSchema, {
        id: "a",
        title: "First approval",
        state: ApprovalState.PENDING,
      }),
    ],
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
  expect(headings[0]).toContain("Waiting for approval");
  expect(headings[1]).toContain("Recent runs");
  expect(screen.queryByRole("alert")).toBeNull();
});
