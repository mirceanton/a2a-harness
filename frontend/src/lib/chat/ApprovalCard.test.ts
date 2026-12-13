import { create } from "@bufbuild/protobuf";
import { Code, ConnectError } from "@connectrpc/connect";
import { fireEvent, render, screen, waitFor } from "@testing-library/svelte";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { approvals } from "#lib/approvals/client.ts";
import {
  ApprovalKind,
  ApprovalSchema,
  ApprovalState,
} from "../gen/harness/v1/common_pb";
import ApprovalCard from "./ApprovalCard.svelte";

const item = () =>
  create(ApprovalSchema, {
    id: "a",
    state: ApprovalState.PENDING,
    kind: ApprovalKind.TOOL_APPROVAL,
    agentName: "agent",
    tools: [{ id: "t", name: "run", args: { x: 1 } }],
  });
beforeEach(() => vi.restoreAllMocks());
describe("ApprovalCard", () => {
  it("approves", async () => {
    const a = item();
    const action = vi
      .spyOn(approvals, "approve")
      .mockResolvedValue({ ...a, state: ApprovalState.APPROVED });
    const changed = vi.fn();
    render(ApprovalCard, { approval: a, onchange: changed });
    expect(screen.getByText("Arguments preview")).toBeTruthy();
    await fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    await waitFor(() => expect(changed).toHaveBeenCalled());
    expect(action).toHaveBeenCalledWith("a");
  });
  it("shows why a decided approval was settled", () => {
    render(ApprovalCard, {
      approval: {
        ...item(),
        state: ApprovalState.APPROVED,
        decisionReason: "Approved automatically by the automation policy",
      },
    });
    expect(
      screen.getByText("Approved automatically by the automation policy"),
    ).toBeTruthy();
  });
  it("rejects with an optional reason", async () => {
    const a = item();
    const action = vi
      .spyOn(approvals, "reject")
      .mockResolvedValue({ ...a, state: ApprovalState.REJECTED });
    render(ApprovalCard, { approval: a });
    await fireEvent.click(screen.getByRole("button", { name: "Reject" }));
    await fireEvent.input(screen.getByLabelText("Reason (optional)"), {
      target: { value: "not now" },
    });
    await fireEvent.click(
      screen.getByRole("button", { name: "Confirm reject" }),
    );
    expect(action).toHaveBeenCalledWith("a", "not now");
  });
  it("reports an expired race", async () => {
    const a = item();
    vi.spyOn(approvals, "approve").mockRejectedValue(
      new ConnectError("expired", Code.FailedPrecondition),
    );
    vi.spyOn(approvals, "get").mockResolvedValue({
      ...a,
      state: ApprovalState.EXPIRED,
    });
    render(ApprovalCard, { approval: a });
    await fireEvent.click(screen.getByRole("button", { name: "Approve" }));
    expect((await screen.findByRole("alert")).textContent).toContain(
      "Already decided or expired",
    );
  });
  it("answers questions", async () => {
    const a = create(ApprovalSchema, {
      id: "q",
      state: ApprovalState.PENDING,
      kind: ApprovalKind.ASK_USER,
      questions: [{ question: "Where?", choices: [], multiple: false }],
    });
    const action = vi
      .spyOn(approvals, "answer")
      .mockResolvedValue({ ...a, state: ApprovalState.APPROVED });
    render(ApprovalCard, { approval: a });
    await fireEvent.input(screen.getByLabelText("Where?"), {
      target: { value: "here" },
    });
    await fireEvent.click(
      screen.getByRole("button", { name: "Submit answer" }),
    );
    expect(action).toHaveBeenCalledWith("q", [["here"]]);
  });
  it("offers only cancel for an administrator of another approval", async () => {
    const a = item();
    const action = vi
      .spyOn(approvals, "cancel")
      .mockResolvedValue({ ...a, state: ApprovalState.CANCELED });
    render(ApprovalCard, { approval: a, adminOnly: true });
    expect(screen.queryByRole("button", { name: "Approve" })).toBeNull();
    expect(screen.getByText("run")).toBeTruthy();
    expect(screen.queryByText("Arguments preview")).toBeNull();
    await fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(action).toHaveBeenCalledWith("a");
  });
});
