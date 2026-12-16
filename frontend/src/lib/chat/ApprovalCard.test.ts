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
  it("answers choice questions through the option rows", async () => {
    const a = create(ApprovalSchema, {
      id: "q",
      state: ApprovalState.PENDING,
      kind: ApprovalKind.ASK_USER,
      questions: [
        { question: "Where?", choices: ["Here", "There"], multiple: false },
        {
          question: "Which checks?",
          choices: ["Smoke", "Full"],
          multiple: true,
        },
      ],
    });
    const action = vi
      .spyOn(approvals, "answer")
      .mockResolvedValue({ ...a, state: ApprovalState.APPROVED });
    render(ApprovalCard, { approval: a });
    const submit = screen.getByRole("button", { name: "Submit answer" });
    expect(submit.hasAttribute("disabled")).toBe(true);
    expect(screen.getByText("0 of 2 answered")).toBeTruthy();
    await fireEvent.click(screen.getByLabelText("Here"));
    expect(screen.getByText("1 of 2 answered")).toBeTruthy();
    expect(submit.hasAttribute("disabled")).toBe(true);
    await fireEvent.click(screen.getByLabelText("Smoke"));
    await fireEvent.click(screen.getByLabelText("Full"));
    expect(screen.getByText("2 of 2 answered")).toBeTruthy();
    await fireEvent.click(submit);
    expect(action).toHaveBeenCalledWith("q", [["Here"], ["Smoke", "Full"]]);
  });
  it("summarizes the chosen answers once decided", async () => {
    const a = create(ApprovalSchema, {
      id: "q",
      state: ApprovalState.PENDING,
      kind: ApprovalKind.ASK_USER,
      questions: [
        { question: "Where?", choices: ["Here", "There"], multiple: false },
      ],
    });
    vi.spyOn(approvals, "answer").mockResolvedValue({
      ...a,
      state: ApprovalState.APPROVED,
    });
    const view = render(ApprovalCard, { approval: a });
    await fireEvent.click(screen.getByLabelText("Here"));
    await fireEvent.click(
      screen.getByRole("button", { name: "Submit answer" }),
    );
    await view.rerender({ approval: { ...a, state: ApprovalState.APPROVED } });
    expect(screen.queryByRole("radio")).toBeNull();
    expect(screen.getByText("Here")).toBeTruthy();
    expect(screen.queryByText("There")).toBeNull();
  });
  it("hides a hint that only repeats the questions", () => {
    render(ApprovalCard, {
      approval: create(ApprovalSchema, {
        id: "q",
        state: ApprovalState.PENDING,
        kind: ApprovalKind.ASK_USER,
        description: "Where?; When?",
        questions: [
          { question: "Where?", choices: ["Here"], multiple: false },
          { question: "When?", choices: ["Now"], multiple: false },
        ],
      }),
    });
    expect(screen.queryByText("Where?; When?")).toBeNull();
    expect(screen.getAllByText("Where?").length).toBe(1);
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
