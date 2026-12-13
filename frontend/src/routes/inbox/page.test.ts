import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { render, screen } from "@testing-library/svelte";
import { afterEach, expect, it, vi } from "vitest";
import { approvals } from "#lib/approvals/client.ts";
import { clients } from "#lib/api/clients.ts";
import {
  ApprovalSchema,
  ApprovalState,
} from "#lib/gen/harness/v1/common_pb.ts";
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

it("lets an admin find another owner's approval and offers only cancel", async () => {
  const { fireEvent, within } = await import("@testing-library/svelte");
  const { GetProfileResponseSchema } =
    await import("#lib/gen/harness/v1/profile_pb.ts");
  vi.spyOn(clients.profile, "getProfile").mockResolvedValue(
    create(GetProfileResponseSchema, { isAdmin: true }),
  );
  const other = create(ApprovalSchema, {
    id: "other",
    ownerDisplayName: "Alice Example",
    title: "Deploy config",
    isOwn: false,
    state: ApprovalState.PENDING,
  });
  const list = vi
    .spyOn(approvals, "list")
    .mockImplementation(async (_chat, _decided, _token, allUsers) => ({
      $typeName: "harness.v1.ListApprovalsResponse",
      approvals: allUsers ? [other] : [],
      nextPageToken: "",
      totalPending: allUsers ? 1 : 0,
    }));
  vi.spyOn(clients.inbox, "listRuns").mockRejectedValue(
    new ConnectError("not implemented", Code.Unimplemented),
  );
  const cancel = vi
    .spyOn(approvals, "cancel")
    .mockResolvedValue({ ...other, state: ApprovalState.CANCELED });
  render(Page);
  await fireEvent.click(
    await screen.findByRole("button", { name: "All users" }),
  );
  const section = await screen.findByRole("region", {
    name: "All users approvals",
  });
  expect(within(section).getByText("Owner: Alice Example")).toBeTruthy();
  expect(within(section).queryByRole("button", { name: "Approve" })).toBeNull();
  expect(within(section).queryByRole("button", { name: "Reject" })).toBeNull();
  await fireEvent.click(
    within(section).getByRole("button", { name: "Cancel" }),
  );
  expect(cancel).toHaveBeenCalledWith("other");
  expect(list).toHaveBeenCalledWith("", false, "", true);
});
